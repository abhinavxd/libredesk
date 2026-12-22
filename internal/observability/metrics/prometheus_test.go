package metrics

import (
	"database/sql"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	otypes "github.com/abhinavxd/libredesk/internal/observability/types"
	_ "github.com/lib/pq"
	stdprometheus "github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mapHeaderGetter map[string]string

func (m mapHeaderGetter) Get(key string) string { return m[key] }

func TestRegisterPrometheusExportsRuntimeBuildAndHTTPMetrics(t *testing.T) {
	cfg := otypes.DefaultPrometheus()
	cfg.Enabled = true
	cfg.HeaderLabels = map[string]string{"tenant": "X-Tenant"}

	reg, err := RegisterPrometheus(cfg, WithBuildInfo("v1.2.3"))
	require.NoError(t, err)
	assert.True(t, reg.IsHTTPEnabled())
	assert.True(t, reg.IsRouteLabelsEnabled())

	reg.HTTPRequestsInFlightGauge().Add(1)
	reg.HTTPRequestsCounter().With(mapHeaderGetter{"X-Tenant": "acme"}, "code", "200", "method", "GET", "protocol", "http", "route", "/health").Add(1)
	reg.HTTPRequestDurationHistogram().With("code", "200", "method", "GET", "protocol", "http", "route", "/health").Observe(0.042)
	reg.HTTPRequestSizeBytesCounter().With("code", "200", "method", "GET", "protocol", "http", "route", "/health").Add(10)
	reg.HTTPResponseSizeBytesCounter().With("code", "200", "method", "GET", "protocol", "http", "route", "/health").Add(64)

	rec := httptest.NewRecorder()
	PrometheusHandler(reg).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	require.Equal(t, http.StatusOK, rec.Code)

	body := rec.Body.String()
	assert.Contains(t, body, `libredesk_build_info{version="v1.2.3"} 1`)
	assert.Contains(t, body, `libredesk_http_requests_in_flight 1`)
	assert.Contains(t, body, `libredesk_http_requests_total{code="200",method="GET",protocol="http",route="/health",tenant="acme"} 1`)
	assert.Contains(t, body, `libredesk_http_request_duration_seconds_count{code="200",method="GET",protocol="http",route="/health"} 1`)
	assert.Contains(t, body, `libredesk_http_request_size_bytes_total{code="200",method="GET",protocol="http",route="/health"} 10`)
	assert.Contains(t, body, `libredesk_http_response_size_bytes_total{code="200",method="GET",protocol="http",route="/health"} 64`)
	assert.Contains(t, body, "go_goroutines")
	assert.Contains(t, body, "process_cpu_seconds_total")
}

func TestRegisterPrometheusIsolatedRegistries(t *testing.T) {
	cfg := otypes.DefaultPrometheus()
	r1, err := RegisterPrometheus(cfg, WithBuildInfo("v1"))
	require.NoError(t, err)
	r2, err := RegisterPrometheus(cfg, WithBuildInfo("v2"))
	require.NoError(t, err)

	r1.HTTPRequestsInFlightGauge().Set(5)
	rec := httptest.NewRecorder()
	r2.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	assert.Contains(t, rec.Body.String(), `libredesk_http_requests_in_flight 0`)
	assert.Contains(t, rec.Body.String(), `libredesk_build_info{version="v2"} 1`)
}

func TestRegisterPrometheusValidatesHeaderLabels(t *testing.T) {
	cases := []struct {
		name   string
		labels map[string]string
	}{
		{"invalid hyphen", map[string]string{"x-tenant": "X-Tenant"}},
		{"starts with digit", map[string]string{"1tenant": "X-Tenant"}},
		{"reserved prefix", map[string]string{"__tenant": "X-Tenant"}},
		{"collides with code", map[string]string{"code": "X-Code"}},
		{"collides with route", map[string]string{"route": "X-Route"}},
		{"empty header name", map[string]string{"tenant": ""}},
		{"whitespace header name", map[string]string{"tenant": "   "}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := otypes.DefaultPrometheus()
			cfg.HeaderLabels = tc.labels
			_, err := RegisterPrometheus(cfg)
			assert.Error(t, err)
		})
	}
}

func TestRegisterPrometheusRouteLabelsDisabled(t *testing.T) {
	cfg := otypes.DefaultPrometheus()
	cfg.AddRouteLabels = false
	reg, err := RegisterPrometheus(cfg)
	require.NoError(t, err)
	assert.False(t, reg.IsRouteLabelsEnabled())

	reg.HTTPRequestsCounter().With(nil, "code", "200", "method", "GET", "protocol", "http").Add(1)
	rec := httptest.NewRecorder()
	reg.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	assert.Contains(t, rec.Body.String(), `libredesk_http_requests_total{code="200",method="GET",protocol="http"} 1`)
}

func TestRegisterPrometheusOptionsAndEdgeCases(t *testing.T) {
	db, err := sql.Open("postgres", "postgres://localhost/libredesk?sslmode=disable")
	require.NoError(t, err)
	defer db.Close()

	customGauge := stdprometheus.NewGauge(stdprometheus.GaugeOpts{
		Name: "libredesk_custom_test_gauge",
		Help: "Custom test gauge.",
	})
	customGauge.Set(42)

	reg, err := RegisterPrometheus(
		nil,
		WithBuildInfo(""),
		WithDB(db, ""),
		WithDB(nil, "ignored"),
		WithCollector(customGauge),
		WithCollector(nil),
	)
	require.NoError(t, err)
	assert.True(t, reg.IsHTTPEnabled())
	assert.True(t, reg.IsRouteLabelsEnabled())

	rec := httptest.NewRecorder()
	PrometheusHandler(reg).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	require.Equal(t, http.StatusOK, rec.Code)

	body := rec.Body.String()
	assert.NotContains(t, body, "libredesk_build_info")
	assert.Contains(t, body, `go_sql_open_connections{db_name="libredesk"}`)
	assert.Contains(t, body, "libredesk_custom_test_gauge 42")

	// Route label key allowed when AddRouteLabels is false.
	cfg := otypes.DefaultPrometheus()
	cfg.AddRouteLabels = false
	cfg.HeaderLabels = map[string]string{"route": "X-Route"}
	regNoRoute, err := RegisterPrometheus(cfg)
	require.NoError(t, err)
	regNoRoute.HTTPRequestsCounter().With(mapHeaderGetter{"X-Route": "/custom"}, "code", "200", "method", "GET", "protocol", "http").Add(1)

	recNoRoute := httptest.NewRecorder()
	PrometheusHandler(regNoRoute).ServeHTTP(recNoRoute, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	assert.Contains(t, recNoRoute.Body.String(), `libredesk_http_requests_total{code="200",method="GET",protocol="http",route="/custom"} 1`)

	// Nil registry returns 404.
	recNil := httptest.NewRecorder()
	PrometheusHandler(nil).ServeHTTP(recNil, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	assert.Equal(t, http.StatusNotFound, recNil.Code)
}

func TestRegisterPrometheusValidatesBuckets(t *testing.T) {
	cases := []struct {
		name    string
		buckets []float64
	}{
		{"decreasing", []float64{0.5, 0.1}},
		{"duplicate", []float64{0.1, 0.1}},
		{"negative", []float64{-0.1, 0.1}},
		{"zero", []float64{0, 0.1}},
		{"nan", []float64{math.NaN(), 0.1}},
		{"pos inf", []float64{0.1, math.Inf(1)}},
		{"neg inf", []float64{math.Inf(-1), 0.1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := otypes.DefaultPrometheus()
			cfg.Buckets = tc.buckets
			_, err := RegisterPrometheus(cfg)
			assert.Error(t, err)
		})
	}
}

func TestPromCounterWithHeadersOddLabelValuesAlignment(t *testing.T) {
	cfg := otypes.DefaultPrometheus()
	cfg.AddRouteLabels = false
	cfg.HeaderLabels = map[string]string{"tenant": "X-Tenant"}
	reg, err := RegisterPrometheus(cfg)
	require.NoError(t, err)

	reg.HTTPRequestsCounter().With(mapHeaderGetter{"X-Tenant": "acme"}, "code", "200", "method", "GET", "protocol").Add(1)

	rec := httptest.NewRecorder()
	PrometheusHandler(reg).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `libredesk_http_requests_total{code="200",method="GET",protocol="unknown",tenant="acme"} 1`)
}

func TestLabelNamesValuesSanitizesInvalidUTF8(t *testing.T) {
	cfg := otypes.DefaultPrometheus()
	reg, err := RegisterPrometheus(cfg)
	require.NoError(t, err)

	assert.NotPanics(t, func() {
		reg.HTTPResponseSizeBytesCounter().With("code", "200", "method", "GET", "protocol", "http", "route", "a"+string([]byte{0xff, 0xfe})+"b").Add(12)
	})

	rec := httptest.NewRecorder()
	PrometheusHandler(reg).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "libredesk_http_response_size_bytes_total{code=\"200\",method=\"GET\",protocol=\"http\",route=\"a\uFFFDb\"} 12")
}

func TestHeaderLabelValuesBoundedWithOverflow(t *testing.T) {
	cfg := otypes.DefaultPrometheus()
	cfg.AddRouteLabels = false
	cfg.HeaderLabels = map[string]string{"tenant": "X-Tenant"}
	cfg.MaxHeaderLabelValues = 2

	reg, err := RegisterPrometheus(cfg)
	require.NoError(t, err)

	for _, tenant := range []string{"t1", "t2", "t3", "t4", "t1", ""} {
		reg.HTTPRequestsCounter().With(mapHeaderGetter{"X-Tenant": tenant}, "code", "200", "method", "GET", "protocol", "http").Add(1)
	}

	rec := httptest.NewRecorder()
	PrometheusHandler(reg).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()

	assert.Contains(t, body, `libredesk_http_requests_total{code="200",method="GET",protocol="http",tenant="t1"} 2`)
	assert.Contains(t, body, `libredesk_http_requests_total{code="200",method="GET",protocol="http",tenant="t2"} 1`)
	assert.Contains(t, body, `libredesk_http_requests_total{code="200",method="GET",protocol="http",tenant="OTHER"} 2`)
	assert.Contains(t, body, `libredesk_http_requests_total{code="200",method="GET",protocol="http",tenant=""} 1`)
	assert.NotContains(t, body, `tenant="t3"`)
	assert.NotContains(t, body, `tenant="t4"`)
}

func TestHeaderLabelValuesBoundedConcurrently(t *testing.T) {
	cfg := otypes.DefaultPrometheus()
	cfg.AddRouteLabels = false
	cfg.HeaderLabels = map[string]string{"tenant": "X-Tenant"}
	cfg.MaxHeaderLabelValues = 5

	reg, err := RegisterPrometheus(cfg)
	require.NoError(t, err)

	var wg sync.WaitGroup
	for i := range 50 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			val := fmt.Sprintf("tenant-%d", id)
			reg.HTTPRequestsCounter().With(mapHeaderGetter{"X-Tenant": val}, "code", "200", "method", "GET", "protocol", "http").Add(1)
		}(i)
	}
	wg.Wait()

	rec := httptest.NewRecorder()
	PrometheusHandler(reg).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()

	// Exactly 5 distinct tenant-* values should be kept; the remaining 45 collapse into OTHER.
	assert.Contains(t, body, `libredesk_http_requests_total{code="200",method="GET",protocol="http",tenant="OTHER"} 45`)
}

func TestHTTPRequestSeriesBudgetBoundsCartesianProduct(t *testing.T) {
	cfg := otypes.DefaultPrometheus()
	cfg.AddRouteLabels = false
	cfg.HeaderLabels = map[string]string{
		"tenant": "X-Tenant",
		"region": "X-Region",
	}
	cfg.MaxHeaderLabelValues = 10
	cfg.MaxHTTPRequestSeries = 3

	reg, err := RegisterPrometheus(cfg)
	require.NoError(t, err)

	requests := []mapHeaderGetter{
		{"X-Tenant": "t1", "X-Region": "us"},
		{"X-Tenant": "t1", "X-Region": "eu"},
		{"X-Tenant": "t2", "X-Region": "us"},
		// Admitted again after budget is full: must keep its original series.
		{"X-Tenant": "t1", "X-Region": "us"},
		// New combinations within per-header caps but exceeding overall series budget: must collapse to OTHER.
		{"X-Tenant": "t2", "X-Region": "eu"},
		{"X-Tenant": "t3", "X-Region": "ap"},
	}
	for _, hdrs := range requests {
		reg.HTTPRequestsCounter().With(hdrs, "code", "200", "method", "GET", "protocol", "http").Add(1)
	}

	rec := httptest.NewRecorder()
	PrometheusHandler(reg).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()

	assert.Contains(t, body, `libredesk_http_requests_total{code="200",method="GET",protocol="http",region="us",tenant="t1"} 2`)
	assert.Contains(t, body, `libredesk_http_requests_total{code="200",method="GET",protocol="http",region="eu",tenant="t1"} 1`)
	assert.Contains(t, body, `libredesk_http_requests_total{code="200",method="GET",protocol="http",region="us",tenant="t2"} 1`)
	assert.Contains(t, body, `libredesk_http_requests_total{code="200",method="GET",protocol="http",region="OTHER",tenant="OTHER"} 2`)
	assert.NotContains(t, body, `region="eu",tenant="t2"`)
	assert.NotContains(t, body, `region="ap",tenant="t3"`)
}

func TestHTTPRequestSeriesBudgetBoundedConcurrently(t *testing.T) {
	cfg := otypes.DefaultPrometheus()
	cfg.AddRouteLabels = false
	cfg.HeaderLabels = map[string]string{
		"tenant": "X-Tenant",
		"region": "X-Region",
	}
	cfg.MaxHeaderLabelValues = 50
	cfg.MaxHTTPRequestSeries = 10

	reg, err := RegisterPrometheus(cfg)
	require.NoError(t, err)

	var wg sync.WaitGroup
	for i := range 50 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			hdrs := mapHeaderGetter{
				"X-Tenant": fmt.Sprintf("t-%d", id%10),
				"X-Region": fmt.Sprintf("r-%d", id/10),
			}
			reg.HTTPRequestsCounter().With(hdrs, "code", "200", "method", "GET", "protocol", "http").Add(1)
		}(i)
	}
	wg.Wait()

	rec := httptest.NewRecorder()
	PrometheusHandler(reg).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()

	// Exactly 10 distinct combinations should be admitted; the remaining 40 collapse into OTHER/OTHER.
	assert.Contains(t, body, `libredesk_http_requests_total{code="200",method="GET",protocol="http",region="OTHER",tenant="OTHER"} 40`)
}
