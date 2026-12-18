package main

import (
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	notifier "github.com/abhinavxd/libredesk/internal/notification"
	"github.com/abhinavxd/libredesk/internal/observability/metrics"
	otypes "github.com/abhinavxd/libredesk/internal/observability/types"
	"github.com/abhinavxd/libredesk/internal/ws"
	"github.com/alicebob/miniredis/v2"
	"github.com/knadh/koanf/parsers/toml"
	"github.com/knadh/koanf/providers/rawbytes"
	"github.com/knadh/koanf/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
	"github.com/zerodha/logf"
)

func TestLoadMetricsConfigDefaultsAndOverrides(t *testing.T) {
	lo := logf.New(logf.Opts{Level: logf.FatalLevel})
	k := koanf.New(".")
	cfg := loadMetricsConfig(k, &lo)
	assert.False(t, cfg.Enabled)
	assert.Equal(t, otypes.DefaultAddress, cfg.Address)
	assert.Equal(t, otypes.DefaultPath, cfg.Path)
	assert.True(t, cfg.AddRouteLabels)

	raw := []byte(`
[app.metrics]
enabled = true
address = "127.0.0.1:0"
path = "/prom"
add_route_labels = false
buckets = [0.05, 0.5]
[app.metrics.header_labels]
tenant = "X-Tenant"
`)
	require.NoError(t, k.Load(rawbytes.Provider(raw), toml.Parser()))
	cfg = loadMetricsConfig(k, &lo)
	assert.True(t, cfg.Enabled)
	assert.Equal(t, "127.0.0.1:0", cfg.Address)
	assert.Equal(t, "/prom", cfg.NormalizedPath())
	assert.False(t, cfg.AddRouteLabels)
	assert.Equal(t, []float64{0.05, 0.5}, cfg.Buckets)
	assert.Equal(t, map[string]string{"tenant": "X-Tenant"}, cfg.HeaderLabels)

	// Verify string values (as loaded by koanf's env.Provider, including comma-separated buckets) unmarshal cleanly.
	kEnv := koanf.New(".")
	require.NoError(t, kEnv.Set("app.metrics.enabled", "true"))
	require.NoError(t, kEnv.Set("app.metrics.add_route_labels", "false"))
	require.NoError(t, kEnv.Set("app.metrics.address", "127.0.0.1:9091"))
	require.NoError(t, kEnv.Set("app.metrics.buckets", "0.05, 0.5, 2.5"))
	cfgEnv := loadMetricsConfig(kEnv, &lo)
	assert.True(t, cfgEnv.Enabled)
	assert.False(t, cfgEnv.AddRouteLabels)
	assert.Equal(t, "127.0.0.1:9091", cfgEnv.Address)
	assert.Equal(t, []float64{0.05, 0.5, 2.5}, cfgEnv.Buckets)

	// Verify initConfig loads comma-separated LIBREDESK_APP__METRICS__BUCKETS without disabling metrics.
	t.Setenv("LIBREDESK_APP__METRICS__ENABLED", "true")
	t.Setenv("LIBREDESK_APP__METRICS__BUCKETS", "0.05,0.5")
	kInit := koanf.New(".")
	initConfig(kInit)
	cfgInit := loadMetricsConfig(kInit, &lo)
	assert.True(t, cfgInit.Enabled)
	assert.Equal(t, []float64{0.05, 0.5}, cfgInit.Buckets)

	// Invalid comma-separated env buckets must still be rejected and disable metrics.
	kEnvBad := koanf.New(".")
	require.NoError(t, kEnvBad.Set("app.metrics.enabled", "true"))
	require.NoError(t, kEnvBad.Set("app.metrics.buckets", "0.05,not-a-number"))
	cfgEnvBad := loadMetricsConfig(kEnvBad, &lo)
	assert.False(t, cfgEnvBad.Enabled)
	assert.Equal(t, otypes.DefaultBuckets, cfgEnvBad.Buckets)

	// Trailing comma (empty element) must also be rejected.
	kEnvEmptyElem := koanf.New(".")
	require.NoError(t, kEnvEmptyElem.Set("app.metrics.enabled", "true"))
	require.NoError(t, kEnvEmptyElem.Set("app.metrics.buckets", "0.05,"))
	cfgEnvEmptyElem := loadMetricsConfig(kEnvEmptyElem, &lo)
	assert.False(t, cfgEnvEmptyElem.Enabled)

	// Malformed config returns disabled defaults rather than partially mutated values.
	kBad := koanf.New(".")
	badRaw := []byte(`
[app.metrics]
enabled = true
address = "0.0.0.0:9999"
buckets = ["not-a-number"]
`)
	require.NoError(t, kBad.Load(rawbytes.Provider(badRaw), toml.Parser()))
	cfgBad := loadMetricsConfig(kBad, &lo)
	assert.False(t, cfgBad.Enabled)
	assert.Equal(t, otypes.DefaultAddress, cfgBad.Address)
	assert.Equal(t, otypes.DefaultPath, cfgBad.Path)
	assert.Equal(t, otypes.DefaultBuckets, cfgBad.Buckets)
}

func TestMetricsServerEndToEndScrapeAndShutdown(t *testing.T) {
	lo := logf.New(logf.Opts{Level: logf.FatalLevel})
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { rdb.Close() })

	hub := ws.NewHub(&lo, nil)
	svc := notifier.NewService(nil, 1, 64, &lo)
	app := &App{
		lo:       &lo,
		redis:    rdb,
		wsHub:    hub,
		notifier: svc,
	}

	cfg := otypes.DefaultPrometheus()
	cfg.Enabled = true
	cfg.Address = "127.0.0.1:0"

	reg := initMetrics(cfg, app, "v9.9.9-test", &lo)
	require.True(t, reg.IsHTTPEnabled())

	// Wire fastglue with SaveMatchedRoutePath set BEFORE route registration.
	g := fastglue.NewGlue()
	g.SetContext(app)
	g.Router.SaveMatchedRoutePath = true
	g.GET("/api/v1/items/{id}", func(r *fastglue.Request) error {
		return r.SendEnvelope("ok")
	})
	wrapped := metrics.HTTPMiddleware(g.Handler(), reg)

	reqCtx := &fasthttp.RequestCtx{}
	reqCtx.Request.Header.SetMethod(fasthttp.MethodGet)
	reqCtx.Request.SetRequestURI("/api/v1/items/42")
	wrapped(reqCtx)
	assert.Equal(t, fasthttp.StatusOK, reqCtx.Response.StatusCode())

	srv, addr := startMetricsServer(cfg, reg, &lo)
	require.NotNil(t, srv)
	assert.Greater(t, srv.ReadTimeout, time.Duration(0))
	assert.Greater(t, srv.ReadHeaderTimeout, time.Duration(0))
	assert.Greater(t, srv.WriteTimeout, time.Duration(0))
	t.Cleanup(func() { shutdownMetricsServer(srv, &lo) })

	resp, err := http.Get("http://" + addr + "/metrics")
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	bodyBytes, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	body := string(bodyBytes)

	assert.Contains(t, body, `libredesk_build_info{version="v9.9.9-test"} 1`)
	assert.Contains(t, body, `libredesk_http_requests_total{code="200",method="GET",protocol="http",route="/api/v1/items/{id}"} 1`)
	assert.Contains(t, body, `libredesk_redis_pool_hits_total`)
	assert.Contains(t, body, `libredesk_websocket_connections{type="agent"} 0`)
	assert.Contains(t, body, `libredesk_queue_capacity{queue="notifications"} 64`)
	assert.Contains(t, body, `go_goroutines`)
}

func TestInitMetricsDisabledReturnsVoidRegistry(t *testing.T) {
	lo := logf.New(logf.Opts{Level: logf.FatalLevel})
	cfg := otypes.DefaultPrometheus()
	reg := initMetrics(cfg, &App{lo: &lo}, "v1.0.0", &lo)
	assert.False(t, reg.IsHTTPEnabled())

	srv, addr := startMetricsServer(cfg, reg, &lo)
	assert.Nil(t, srv)
	assert.Empty(t, addr)
}

func TestInitMetricsInvalidConfigFallsBackToVoidRegistry(t *testing.T) {
	lo := logf.New(logf.Opts{Level: logf.FatalLevel})
	cfg := otypes.DefaultPrometheus()
	cfg.Enabled = true
	cfg.HeaderLabels = map[string]string{"invalid-label": "X-Invalid"}

	reg := initMetrics(cfg, &App{lo: &lo}, "v1.0.0", &lo)
	assert.False(t, reg.IsHTTPEnabled())
}

func TestStartMetricsServerExactPathAndPortConflictAndShutdown(t *testing.T) {
	lo := logf.New(logf.Opts{Level: logf.FatalLevel})

	// Path containing Go 1.22+ ServeMux pattern syntax must not panic and must match exact path only.
	cfg := otypes.DefaultPrometheus()
	cfg.Enabled = true
	cfg.Address = "127.0.0.1:0"
	cfg.Path = "/metrics/{bad"

	reg := initMetrics(cfg, &App{lo: &lo}, "v1.0.0", &lo)
	require.True(t, reg.IsHTTPEnabled())

	var srv *http.Server
	var addr string
	require.NotPanics(t, func() {
		srv, addr = startMetricsServer(cfg, reg, &lo)
	})
	require.NotNil(t, srv)
	require.NotEmpty(t, addr)

	respMatch, err := http.Get("http://" + addr + "/metrics/%7Bbad")
	require.NoError(t, err)
	respMatch.Body.Close()
	assert.Equal(t, http.StatusOK, respMatch.StatusCode)

	respOther, err := http.Get("http://" + addr + "/other")
	require.NoError(t, err)
	respOther.Body.Close()
	assert.Equal(t, http.StatusNotFound, respOther.StatusCode)

	respRoot, err := http.Get("http://" + addr + "/metrics")
	require.NoError(t, err)
	respRoot.Body.Close()
	assert.Equal(t, http.StatusNotFound, respRoot.StatusCode)

	// After shutdown, requests must fail.
	shutdownMetricsServer(srv, &lo)
	_, err = http.Get("http://" + addr + "/metrics/%7Bbad")
	assert.Error(t, err)

	// Port bind failure returns nil server and empty addr.
	occupiedLn, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer occupiedLn.Close()

	conflictCfg := otypes.DefaultPrometheus()
	conflictCfg.Enabled = true
	conflictCfg.Address = occupiedLn.Addr().String()
	conflictSrv, conflictAddr := startMetricsServer(conflictCfg, reg, &lo)
	assert.Nil(t, conflictSrv)
	assert.Empty(t, conflictAddr)
}
