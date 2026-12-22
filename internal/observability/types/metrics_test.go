package types

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDefaultPrometheus(t *testing.T) {
	cfg := DefaultPrometheus()
	require.NotNil(t, cfg)
	assert.False(t, cfg.Enabled)
	assert.Equal(t, DefaultAddress, cfg.Address)
	assert.Equal(t, DefaultPath, cfg.Path)
	assert.Equal(t, DefaultBuckets, cfg.Buckets)
	assert.Equal(t, DefaultMaxHeaderLabelValues, cfg.MaxHeaderLabelValues)
	assert.Equal(t, DefaultMaxHTTPRequestSeries, cfg.MaxHTTPRequestSeries)
	assert.True(t, cfg.AddRouteLabels)
	assert.Nil(t, cfg.HeaderLabels)

	// Mutating DefaultPrometheus().Buckets must not affect DefaultBuckets or future calls.
	cfg.Buckets[0] = 999
	assert.Equal(t, 0.005, DefaultBuckets[0])
	assert.Equal(t, 0.005, DefaultPrometheus().Buckets[0])
}

func TestPrometheusSetDefaultsPreservesExplicitValues(t *testing.T) {
	cfg := &Prometheus{
		Enabled:              true,
		Address:              "0.0.0.0:9100",
		Path:                 "custom/metrics",
		Buckets:              []float64{0.1, 1.0},
		AddRouteLabels:       false,
		MaxHeaderLabelValues: 25,
		MaxHTTPRequestSeries: 500,
	}
	cfg.SetDefaults()

	assert.True(t, cfg.Enabled)
	assert.Equal(t, "0.0.0.0:9100", cfg.Address)
	assert.Equal(t, "/custom/metrics", cfg.NormalizedPath())
	assert.Equal(t, []float64{0.1, 1.0}, cfg.Buckets)
	assert.False(t, cfg.AddRouteLabels)
	assert.Equal(t, 25, cfg.MaxHeaderLabelValues)
	assert.Equal(t, 500, cfg.MaxHTTPRequestSeries)
}

func TestPrometheusSetDefaultsFillsEmptyFields(t *testing.T) {
	cfg := &Prometheus{}
	cfg.SetDefaults()

	assert.Equal(t, DefaultAddress, cfg.Address)
	assert.Equal(t, DefaultPath, cfg.Path)
	assert.Equal(t, DefaultBuckets, cfg.Buckets)
	assert.Equal(t, DefaultMaxHeaderLabelValues, cfg.MaxHeaderLabelValues)
	assert.Equal(t, DefaultMaxHTTPRequestSeries, cfg.MaxHTTPRequestSeries)
	// Mutating cfg.Buckets must not mutate DefaultBuckets.
	cfg.Buckets[0] = 999
	assert.Equal(t, 0.005, DefaultBuckets[0])
}

func TestNormalizedPath(t *testing.T) {
	assert.Equal(t, "/metrics", (&Prometheus{}).NormalizedPath())
	assert.Equal(t, "/metrics", (&Prometheus{Path: "   "}).NormalizedPath())
	assert.Equal(t, "/prom", (&Prometheus{Path: "prom"}).NormalizedPath())
	assert.Equal(t, "/prom", (&Prometheus{Path: "/prom"}).NormalizedPath())

	var nilCfg *Prometheus
	nilCfg.SetDefaults()
	assert.Equal(t, DefaultPath, nilCfg.NormalizedPath())
}
