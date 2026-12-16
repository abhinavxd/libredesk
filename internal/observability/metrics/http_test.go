package metrics

import (
	"net/http"
	"net/http/httptest"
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
