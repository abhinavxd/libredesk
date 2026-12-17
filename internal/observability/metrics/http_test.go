package metrics

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	otypes "github.com/abhinavxd/libredesk/internal/observability/types"
	"github.com/fasthttp/router"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"
)

func scrapeMetrics(t *testing.T, reg Registry) string {
	t.Helper()
	rec := httptest.NewRecorder()
	reg.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	return rec.Body.String()
}

func TestHTTPMiddlewareRecordsMatchedAndUnmatchedRoutes(t *testing.T) {
	cfg := otypes.DefaultPrometheus()
	cfg.HeaderLabels = map[string]string{"client": "X-Client"}
	reg, err := RegisterPrometheus(cfg)
	require.NoError(t, err)

	r := router.New()
	r.SaveMatchedRoutePath = true
	r.GET("/api/v1/conversations/{uuid}", func(ctx *fasthttp.RequestCtx) {
		ctx.SetStatusCode(fasthttp.StatusOK)
		ctx.SetBodyString("ok-body")
	})

	handler := HTTPMiddleware(r.Handler, reg)

	// Matched route with UUID param -> recorded under route template, not raw UUID.
	ctx := &fasthttp.RequestCtx{}
	ctx.Request.Header.SetMethod(fasthttp.MethodGet)
	ctx.Request.SetRequestURI("/api/v1/conversations/abc-123-uuid")
	ctx.Request.Header.Set("X-Client", "web")
	ctx.Request.SetBodyString("req")
	handler(ctx)

	// Unmatched 404 route -> collapsed to route="unmatched".
	ctx404 := &fasthttp.RequestCtx{}
	ctx404.Request.Header.SetMethod(fasthttp.MethodGet)
	ctx404.Request.SetRequestURI("/does/not/exist/99999")
	handler(ctx404)

	body := scrapeMetrics(t, reg)
	assert.Contains(t, body, `libredesk_http_requests_total{client="web",code="200",method="GET",protocol="http",route="/api/v1/conversations/{uuid}"} 1`)
	assert.Contains(t, body, `libredesk_http_request_duration_seconds_count{code="200",method="GET",protocol="http",route="/api/v1/conversations/{uuid}"} 1`)
	assert.NotContains(t, body, "abc-123-uuid")
	assert.Contains(t, body, `libredesk_http_request_size_bytes_total{code="200",method="GET",protocol="http",route="/api/v1/conversations/{uuid}"} 3`)
	assert.Contains(t, body, `libredesk_http_response_size_bytes_total{code="200",method="GET",protocol="http",route="/api/v1/conversations/{uuid}"} 7`)
	assert.Contains(t, body, `libredesk_http_requests_total{client="",code="404",method="GET",protocol="http",route="unmatched"} 1`)
	assert.Contains(t, body, `libredesk_http_requests_in_flight 0`)
}

func TestHTTPMiddlewareSanitizesMethodsAndDetectsProtocols(t *testing.T) {
	cfg := otypes.DefaultPrometheus()
	reg, err := RegisterPrometheus(cfg)
	require.NoError(t, err)

	handler := HTTPMiddleware(func(ctx *fasthttp.RequestCtx) {
		ctx.SetStatusCode(fasthttp.StatusSwitchingProtocols)
	}, reg)

	// WebSocket upgrade request.
	wsCtx := &fasthttp.RequestCtx{}
	wsCtx.Request.Header.SetMethod(fasthttp.MethodGet)
	wsCtx.Request.Header.Set("Connection", "keep-alive, Upgrade")
	wsCtx.Request.Header.Set("Upgrade", "websocket")
	handler(wsCtx)

	// SSE request with non-standard scanner method.
	sseCtx := &fasthttp.RequestCtx{}
	sseCtx.Request.Header.SetMethod("PROPFIND")
	sseCtx.Request.Header.Set("Accept", "text/event-stream")
	handler(sseCtx)

	// Non-UTF8 method.
	badCtx := &fasthttp.RequestCtx{}
	badCtx.Request.Header.SetMethod(string([]byte{0xff, 0xfe}))
	handler(badCtx)

	body := scrapeMetrics(t, reg)
	assert.Contains(t, body, `libredesk_http_requests_total{code="101",method="GET",protocol="websocket",route="unmatched"} 1`)
	assert.Contains(t, body, `libredesk_http_requests_total{code="101",method="EXTENSION_METHOD",protocol="sse",route="unmatched"} 1`)
	assert.Contains(t, body, `libredesk_http_requests_total{code="101",method="NON_UTF8_HTTP_METHOD",protocol="http",route="unmatched"} 1`)
}

func TestHTTPMiddlewareSanitizesNonUTF8HeaderValues(t *testing.T) {
	cfg := otypes.DefaultPrometheus()
	cfg.HeaderLabels = map[string]string{"client": "X-Client"}
	reg, err := RegisterPrometheus(cfg)
	require.NoError(t, err)

	handler := HTTPMiddleware(func(ctx *fasthttp.RequestCtx) {
		ctx.SetStatusCode(fasthttp.StatusOK)
	}, reg)

	ctx := &fasthttp.RequestCtx{}
	ctx.Request.Header.SetMethod(fasthttp.MethodGet)
	ctx.Request.Header.SetBytesV("X-Client", []byte{0xff, 0xfe})

	assert.NotPanics(t, func() { handler(ctx) })

	body := scrapeMetrics(t, reg)
	assert.Contains(t, body, `libredesk_http_requests_total{client="NON_UTF8_HEADER_VALUE",code="200",method="GET",protocol="http",route="unmatched"} 1`)
}

func TestHTTPMiddlewareHandlesPanicAndRestoresInFlight(t *testing.T) {
	cfg := otypes.DefaultPrometheus()
	reg, err := RegisterPrometheus(cfg)
	require.NoError(t, err)

	handler := HTTPMiddleware(func(ctx *fasthttp.RequestCtx) {
		panic("boom")
	}, reg)

	ctx := &fasthttp.RequestCtx{}
	ctx.Request.Header.SetMethod(fasthttp.MethodPost)
	assert.Panics(t, func() { handler(ctx) })

	body := scrapeMetrics(t, reg)
	assert.Contains(t, body, `libredesk_http_requests_in_flight 0`)
	assert.Contains(t, body, `libredesk_http_requests_total{code="500",method="POST",protocol="http",route="unmatched"} 1`)
}

func TestHTTPMiddlewareHandlesPanicPreservesErrorStatus(t *testing.T) {
	cfg := otypes.DefaultPrometheus()
	reg, err := RegisterPrometheus(cfg)
	require.NoError(t, err)

	handler := HTTPMiddleware(func(ctx *fasthttp.RequestCtx) {
		ctx.SetStatusCode(fasthttp.StatusBadGateway)
		panic("downstream failed")
	}, reg)

	ctx := &fasthttp.RequestCtx{}
	ctx.Request.Header.SetMethod(fasthttp.MethodGet)
	assert.Panics(t, func() { handler(ctx) })

	body := scrapeMetrics(t, reg)
	assert.Contains(t, body, `libredesk_http_requests_in_flight 0`)
	assert.Contains(t, body, `libredesk_http_requests_total{code="502",method="GET",protocol="http",route="unmatched"} 1`)
}

func TestHTTPMiddlewareCountsNotFoundRewriteOnce(t *testing.T) {
	cfg := otypes.DefaultPrometheus()
	reg, err := RegisterPrometheus(cfg)
	require.NoError(t, err)

	r := router.New()
	r.SaveMatchedRoutePath = true
	r.GET("/hc/{slug}/{locale}", func(ctx *fasthttp.RequestCtx) {
		ctx.SetStatusCode(fasthttp.StatusOK)
	})
	r.NotFound = func(ctx *fasthttp.RequestCtx) {
		ctx.Request.SetRequestURI("/hc/docs/en")
		r.Handler(ctx)
	}

	handler := HTTPMiddleware(r.Handler, reg)
	ctx := &fasthttp.RequestCtx{}
	ctx.Request.Header.SetMethod(fasthttp.MethodGet)
	ctx.Request.SetRequestURI("/en")
	handler(ctx)

	body := scrapeMetrics(t, reg)
	assert.Contains(t, body, `libredesk_http_requests_total{code="200",method="GET",protocol="http",route="/hc/{slug}/{locale}"} 1`)
}

func TestHTTPMiddlewareRouteLabelsDisabledAndVoidRegistry(t *testing.T) {
	// Void registry returns next untouched.
	called := false
	next := func(ctx *fasthttp.RequestCtx) { called = true }
	h := HTTPMiddleware(next, NewVoidRegistry())
	h(&fasthttp.RequestCtx{})
	assert.True(t, called)

	// AddRouteLabels = false omits route label.
	cfg := otypes.DefaultPrometheus()
	cfg.AddRouteLabels = false
	reg, err := RegisterPrometheus(cfg)
	require.NoError(t, err)

	h2 := HTTPMiddleware(func(ctx *fasthttp.RequestCtx) {
		ctx.SetStatusCode(fasthttp.StatusCreated)
	}, reg)
	ctx := &fasthttp.RequestCtx{}
	ctx.Request.Header.SetMethod(fasthttp.MethodPost)
	h2(ctx)

	body := scrapeMetrics(t, reg)
	assert.Contains(t, body, `libredesk_http_requests_total{code="201",method="POST",protocol="http"} 1`)
}

type trackingReadCloser struct {
	r      io.Reader
	closed bool
}

func (t *trackingReadCloser) Read(p []byte) (int, error) { return t.r.Read(p) }
func (t *trackingReadCloser) Close() error               { t.closed = true; return nil }

func TestHTTPMiddlewareDoesNotBufferOrConsumeStreams(t *testing.T) {
	cfg := otypes.DefaultPrometheus()
	reg, err := RegisterPrometheus(cfg)
	require.NoError(t, err)

	t.Run("known-length response stream (ServeFile pattern)", func(t *testing.T) {
		payload := "streamed-file-contents"
		rc := &trackingReadCloser{r: strings.NewReader(payload)}
		handler := HTTPMiddleware(func(ctx *fasthttp.RequestCtx) {
			ctx.SetStatusCode(fasthttp.StatusOK)
			ctx.Response.SetBodyStream(rc, len(payload))
		}, reg)

		ctx := &fasthttp.RequestCtx{}
		ctx.Request.Header.SetMethod(fasthttp.MethodGet)
		handler(ctx)

		// Stream must remain intact and unclosed (not buffered by Response.Body()).
		assert.True(t, ctx.Response.IsBodyStream())
		assert.False(t, rc.closed)
		got, readErr := io.ReadAll(ctx.Response.BodyStream())
		require.NoError(t, readErr)
		assert.Equal(t, payload, string(got))

		body := scrapeMetrics(t, reg)
		assert.Contains(t, body, `libredesk_http_response_size_bytes_total{code="200",method="GET",protocol="http",route="unmatched"} 22`)
	})

	t.Run("unknown-length non-closer response stream wrapped to count bytes", func(t *testing.T) {
		cfg2 := otypes.DefaultPrometheus()
		reg2, err := RegisterPrometheus(cfg2)
		require.NoError(t, err)

		payload := "chunked-stream-data"
		handler := HTTPMiddleware(func(ctx *fasthttp.RequestCtx) {
			ctx.SetStatusCode(fasthttp.StatusOK)
			ctx.Response.SetBodyStream(bytes.NewReader([]byte(payload)), -1)
		}, reg2)

		ctx := &fasthttp.RequestCtx{}
		ctx.Request.Header.SetMethod(fasthttp.MethodGet)
		handler(ctx)

		assert.True(t, ctx.Response.IsBodyStream())
		got, readErr := io.ReadAll(ctx.Response.BodyStream())
		require.NoError(t, readErr)
		assert.Equal(t, payload, string(got))

		body := scrapeMetrics(t, reg2)
		assert.Contains(t, body, `libredesk_http_response_size_bytes_total{code="200",method="GET",protocol="http",route="unmatched"} 19`)
	})

	t.Run("unknown-length closer response stream is not closed prematurely", func(t *testing.T) {
		cfg3 := otypes.DefaultPrometheus()
		reg3, err := RegisterPrometheus(cfg3)
		require.NoError(t, err)

		payload := "open-closer-stream"
		rc := &trackingReadCloser{r: strings.NewReader(payload)}
		handler := HTTPMiddleware(func(ctx *fasthttp.RequestCtx) {
			ctx.SetStatusCode(fasthttp.StatusOK)
			ctx.Response.SetBodyStream(rc, -1)
		}, reg3)

		ctx := &fasthttp.RequestCtx{}
		ctx.Request.Header.SetMethod(fasthttp.MethodGet)
		handler(ctx)

		assert.True(t, ctx.Response.IsBodyStream())
		assert.False(t, rc.closed)
		got, readErr := io.ReadAll(ctx.Response.BodyStream())
		require.NoError(t, readErr)
		assert.Equal(t, payload, string(got))
	})

	t.Run("known-length and unknown-length request streams and multipart Content-Length", func(t *testing.T) {
		cfg4 := otypes.DefaultPrometheus()
		reg4, err := RegisterPrometheus(cfg4)
		require.NoError(t, err)

		// Unknown-length non-closer request stream counted as handler reads it.
		var readPayload string
		handler := HTTPMiddleware(func(ctx *fasthttp.RequestCtx) {
			data, _ := io.ReadAll(ctx.Request.BodyStream())
			readPayload = string(data)
			ctx.SetStatusCode(fasthttp.StatusAccepted)
		}, reg4)

		ctx := &fasthttp.RequestCtx{}
		ctx.Request.Header.SetMethod(fasthttp.MethodPost)
		ctx.Request.SetBodyStream(bytes.NewReader([]byte("uploaded-stream")), -1)
		handler(ctx)
		assert.Equal(t, "uploaded-stream", readPayload)

		// Multipart request with Content-Length uses header metadata without calling Body().
		mpHandler := HTTPMiddleware(func(ctx *fasthttp.RequestCtx) {
			ctx.SetStatusCode(fasthttp.StatusCreated)
		}, reg4)
		mpCtx := &fasthttp.RequestCtx{}
		mpCtx.Request.Header.SetMethod(fasthttp.MethodPost)
		mpCtx.Request.Header.SetContentType("multipart/form-data; boundary=abc")
		mpCtx.Request.Header.SetContentLength(4096)
		mpHandler(mpCtx)

		// Chunked multipart request (Content-Length == -1, buffered body) uses buffered body length.
		chunkedMPHandler := HTTPMiddleware(func(ctx *fasthttp.RequestCtx) {
			ctx.SetStatusCode(fasthttp.StatusOK)
		}, reg4)
		chunkedBody := "--abc\r\nContent-Disposition: form-data; name=\"k\"\r\n\r\nv\r\n--abc--\r\n"
		chunkedMPCtx := &fasthttp.RequestCtx{}
		chunkedMPCtx.Request.Header.SetMethod(fasthttp.MethodPost)
		chunkedMPCtx.Request.Header.SetContentType("multipart/form-data; boundary=abc")
		chunkedMPCtx.Request.Header.SetContentLength(-1)
		chunkedMPCtx.Request.SetBodyString(chunkedBody)
		chunkedMPHandler(chunkedMPCtx)

		body := scrapeMetrics(t, reg4)
		assert.Contains(t, body, `libredesk_http_request_size_bytes_total{code="202",method="POST",protocol="http",route="unmatched"} 15`)
		assert.Contains(t, body, `libredesk_http_request_size_bytes_total{code="201",method="POST",protocol="http",route="unmatched"} 4096`)
		assert.Contains(t, body, `libredesk_http_request_size_bytes_total{code="200",method="POST",protocol="http",route="unmatched"} 63`)
	})
}
