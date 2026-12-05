package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/abhinavxd/libredesk/internal/metrics"
	"github.com/valyala/fasthttp"
)

func TestMetricsEndpointRequiresTheTokenWhenSet(t *testing.T) {
	h := metricsHandler("s3cret")

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("no token: status %d, want 401", rec.Code)
	}

	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	req.Header.Set("Authorization", "Bearer s3cret")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("right token: status %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "libredesk_uptime_seconds") {
		t.Fatalf("metrics body lacks the uptime gauge:\n%s", rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain; version=0.0.4") {
		t.Fatalf("content type = %q", ct)
	}
}

func TestInstrumentHTTPCountsByMethodAndStatusClass(t *testing.T) {
	h := instrumentHTTP(func(ctx *fasthttp.RequestCtx) { ctx.SetStatusCode(fasthttp.StatusNotFound) })
	before := metrics.HTTPRequests.Value("GET", "4xx")

	ctx := &fasthttp.RequestCtx{}
	ctx.Request.Header.SetMethod("GET")
	h(ctx)
	ctx.Request.Header.SetMethod("BREW")
	h(ctx)

	if got := metrics.HTTPRequests.Value("GET", "4xx") - before; got != 1 {
		t.Fatalf("GET 4xx counted %v times, want 1", got)
	}
	if metrics.HTTPRequests.Value("OTHER", "4xx") < 1 {
		t.Fatal("an unknown method was not folded into OTHER")
	}
}
