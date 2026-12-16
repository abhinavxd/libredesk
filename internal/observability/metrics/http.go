package metrics

import (
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fasthttp/router"
	"github.com/valyala/fasthttp"
)

// FastHTTPHeaderGetter adapts *fasthttp.RequestHeader to HeaderGetter.
type FastHTTPHeaderGetter struct {
	Header *fasthttp.RequestHeader
}

// Get returns the value of the named HTTP request header, or an empty string if absent.
func (g FastHTTPHeaderGetter) Get(key string) string {
	if g.Header == nil {
		return ""
	}
	return string(g.Header.Peek(key))
}

// HTTPMiddleware wraps a fasthttp.RequestHandler to record HTTP RED metrics.
func HTTPMiddleware(next fasthttp.RequestHandler, reg Registry) fasthttp.RequestHandler {
	if reg == nil || !reg.IsHTTPEnabled() || next == nil {
		return next
	}

	return func(ctx *fasthttp.RequestCtx) {
		start := time.Now()
		method := sanitizeMethod(string(ctx.Method()))
		proto := detectProtocol(ctx)

		reg.HTTPRequestsInFlightGauge().Add(1)

		panicked := true
		defer func() {
			reg.HTTPRequestsInFlightGauge().Add(-1)

			statusCode := ctx.Response.StatusCode()
			// Record a 500 when the handler panics before setting an error status.
			if panicked && statusCode < fasthttp.StatusBadRequest {
				statusCode = fasthttp.StatusInternalServerError
			}

			labels := make([]string, 0, 8)
			labels = append(labels,
				"code", strconv.Itoa(statusCode),
				"method", method,
				"protocol", proto,
			)
			if reg.IsRouteLabelsEnabled() {
				labels = append(labels, "route", matchedRoute(ctx))
			}

			reg.HTTPRequestDurationHistogram().With(labels...).ObserveFromStart(start)
			reg.HTTPRequestsCounter().With(FastHTTPHeaderGetter{Header: &ctx.Request.Header}, labels...).Add(1)
			reg.HTTPRequestSizeBytesCounter().With(labels...).Add(float64(len(ctx.Request.Body())))
			reg.HTTPResponseSizeBytesCounter().With(labels...).Add(float64(len(ctx.Response.Body())))
		}()

		next(ctx)
		panicked = false
	}
}

func matchedRoute(ctx *fasthttp.RequestCtx) string {
	if route, ok := ctx.UserValue(router.MatchedRoutePathParam).(string); ok && route != "" {
		return route
	}
	return "unmatched"
}

func sanitizeMethod(method string) string {
	if !utf8.ValidString(method) {
		return "NON_UTF8_HTTP_METHOD"
	}
	switch method {
	case fasthttp.MethodGet,
		fasthttp.MethodHead,
		fasthttp.MethodPost,
		fasthttp.MethodPut,
		fasthttp.MethodDelete,
		fasthttp.MethodConnect,
		fasthttp.MethodOptions,
		fasthttp.MethodTrace,
		fasthttp.MethodPatch,
		"PRI",
		"QUERY":
		return method
	default:
		return "EXTENSION_METHOD"
	}
}

func detectProtocol(ctx *fasthttp.RequestCtx) string {
	conn := string(ctx.Request.Header.Peek("Connection"))
	upgrade := string(ctx.Request.Header.Peek("Upgrade"))
	if headerHasToken(conn, "upgrade") && headerHasToken(upgrade, "websocket") {
		return "websocket"
	}
	accept := string(ctx.Request.Header.Peek("Accept"))
	if headerHasMediaType(accept, "text/event-stream") {
		return "sse"
	}
	return "http"
}

func headerHasToken(headerVal, target string) bool {
	for part := range strings.SplitSeq(headerVal, ",") {
		if strings.EqualFold(strings.TrimSpace(part), target) {
			return true
		}
	}
	return false
}

func headerHasMediaType(headerVal, target string) bool {
	for part := range strings.SplitSeq(headerVal, ",") {
		mediaType, _, _ := strings.Cut(part, ";")
		if strings.EqualFold(strings.TrimSpace(mediaType), target) {
			return true
		}
	}
	return false
}
