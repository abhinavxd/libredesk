package main

import (
	"strings"

	amodels "github.com/abhinavxd/libredesk/internal/auth/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/idempotency"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

// idempotencyKeyHeader names the header a client sets so that retrying a request does not repeat it.
const idempotencyKeyHeader = "Idempotency-Key"

// idempotent replays the stored response when a request comes again with the same Idempotency-Key.
// It goes inside perm or auth, which set the user the key belongs to. Requests without the header run as usual.
func idempotent(handler fastglue.FastRequestHandler) fastglue.FastRequestHandler {
	return func(r *fastglue.Request) error {
		app := r.Context.(*App)
		key := strings.TrimSpace(string(r.RequestCtx.Request.Header.Peek(idempotencyKeyHeader)))
		if key == "" || app.idempotency == nil {
			return handler(r)
		}
		if len(key) > idempotency.MaxKeyLength {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.Ts("api.idempotency.keyTooLong", "max", "255"), nil, envelope.InputError)
		}
		user, ok := r.RequestCtx.UserValue("user").(amodels.User)
		if !ok || user.ID <= 0 {
			return handler(r)
		}

		hash := idempotency.Hash(string(r.RequestCtx.Method()), string(r.RequestCtx.RequestURI()), r.RequestCtx.PostBody())
		outcome, stored, err := app.idempotency.Begin(user.ID, key, hash)
		if err != nil {
			app.lo.Error("error claiming idempotency key", "error", err)
			return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, app.i18n.T("globals.messages.somethingWentWrong"), nil, envelope.GeneralError)
		}
		switch outcome {
		case idempotency.Replay:
			r.RequestCtx.Response.Header.Set("Idempotent-Replayed", "true")
			if stored.ContentType != "" {
				r.RequestCtx.SetContentType(stored.ContentType)
			}
			r.RequestCtx.SetStatusCode(stored.StatusCode)
			r.RequestCtx.SetBody(stored.Body)
			return nil
		case idempotency.InProgress:
			return r.SendErrorEnvelope(fasthttp.StatusConflict, app.i18n.T("api.idempotency.inProgress"), nil, envelope.ConflictError)
		case idempotency.Mismatch:
			return r.SendErrorEnvelope(fasthttp.StatusUnprocessableEntity, app.i18n.T("api.idempotency.mismatch"), nil, envelope.InputError)
		}

		herr := handler(r)
		status := r.RequestCtx.Response.StatusCode()
		// Server errors may be transient, so the key is freed for the retry. Everything else is the answer.
		if herr != nil || status >= fasthttp.StatusInternalServerError || status == fasthttp.StatusTooManyRequests {
			if err := app.idempotency.Release(user.ID, key); err != nil {
				app.lo.Error("error releasing idempotency key", "error", err)
			}
			return herr
		}
		res := idempotency.Response{
			StatusCode:  status,
			ContentType: string(r.RequestCtx.Response.Header.ContentType()),
			Body:        append([]byte(nil), r.RequestCtx.Response.Body()...),
		}
		if err := app.idempotency.Complete(user.ID, key, res); err != nil {
			app.lo.Error("error storing idempotent response", "error", err)
		}
		return nil
	}
}
