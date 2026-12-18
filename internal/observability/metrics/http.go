package metrics

import (
	"bytes"
	"io"
	"strconv"
	"strings"
	"sync/atomic"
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
		reqSize, reqStreamCounter := captureRequestSize(ctx)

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

			if reqStreamCounter != nil {
				reqSize = int(reqStreamCounter.n.Load())
			}

			reg.HTTPRequestDurationHistogram().With(labels...).ObserveFromStart(start)
			reg.HTTPRequestsCounter().With(FastHTTPHeaderGetter{Header: &ctx.Request.Header}, labels...).Add(1)
			reg.HTTPRequestSizeBytesCounter().With(labels...).Add(float64(reqSize))
			recordResponseSize(ctx, reg.HTTPResponseSizeBytesCounter().With(labels...))
		}()

		next(ctx)
		panicked = false
	}
}

type requestCountingReader struct {
	r io.Reader
	n atomic.Int64
}

func (c *requestCountingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if n > 0 {
		c.n.Add(int64(n))
	}
	return n, err
}

type responseCountingReader struct {
	r       io.Reader
	counter Counter
}

func (c *responseCountingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if n > 0 {
		c.counter.Add(float64(n))
	}
	return n, err
}

func isStreamCloser(r io.Reader) bool {
	if _, ok := r.(io.Closer); ok {
		return true
	}
	if _, ok := r.(fasthttp.ReadCloserWithError); ok {
		return true
	}
	return false
}

func isMultipartContentType(ct []byte) bool {
	if len(ct) < len("multipart/") {
		return false
	}
	return bytes.EqualFold(ct[:len("multipart/")], []byte("multipart/"))
}

// captureRequestSize reads request size non-destructively from Content-Length metadata when
// available, avoiding Request.Body() on streams and multipart uploads. For unknown-length
// non-closer streams, it installs a counting reader wrapper so bytes are counted as read.
func captureRequestSize(ctx *fasthttp.RequestCtx) (int, *requestCountingReader) {
	cl := ctx.Request.Header.ContentLength()
	if ctx.Request.IsBodyStream() {
		if cl >= 0 {
			return cl, nil
		}
		// fasthttp's SetBodyStream calls ResetBody(), which closes any existing io.Closer stream.
		// Only wrap non-closer readers so we never close a live stream prematurely.
		if orig := ctx.Request.BodyStream(); orig != nil && !isStreamCloser(orig) {
			cr := &requestCountingReader{r: orig}
			ctx.Request.SetBodyStream(cr, -1)
			return 0, cr
		}
		return 0, nil
	}
	if cl > 0 {
		return cl, nil
	}
	if cl != -1 && isMultipartContentType(ctx.Request.Header.ContentType()) {
		return 0, nil
	}
	return len(ctx.Request.Body()), nil
}

// recordResponseSize records response body bytes without buffering or consuming body streams.
// Known-length streams (e.g. fasthttp.ServeFile) use Header.ContentLength(); unknown-length
// non-closer streams are wrapped to count bytes as fasthttp writes them out.
func recordResponseSize(ctx *fasthttp.RequestCtx, counter Counter) {
	if !ctx.Response.IsBodyStream() {
		counter.Add(float64(len(ctx.Response.Body())))
		return
	}
	if cl := ctx.Response.Header.ContentLength(); cl >= 0 {
		counter.Add(float64(cl))
		return
	}
	// fasthttp's SetBodyStream calls ResetBody(), which closes any existing io.Closer stream.
	// Only wrap non-closer readers so we never break an open file or stream-writer response.
	if orig := ctx.Response.BodyStream(); orig != nil && !isStreamCloser(orig) {
		ctx.Response.SetBodyStream(&responseCountingReader{
			r:       orig,
			counter: counter,
		}, -1)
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
