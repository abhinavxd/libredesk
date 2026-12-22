package types

import (
	"slices"
	"strings"
)

const (
	DefaultAddress              = "127.0.0.1:9090"
	DefaultPath                 = "/metrics"
	DefaultMaxHeaderLabelValues = 100
	DefaultMaxHTTPRequestSeries = 10000
)

// DefaultBuckets defines the default Prometheus histogram bucket boundaries in seconds.
var DefaultBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1.0, 2.5, 5.0, 10.0}

// Metrics holds observability metrics configuration.
type Metrics struct {
	Prometheus *Prometheus `toml:"prometheus" json:"prometheus,omitempty"`
}

// Prometheus configures the Prometheus metrics endpoint and HTTP instrumentation.
type Prometheus struct {
	Enabled        bool      `toml:"enabled" json:"enabled"`
	Address        string    `toml:"address" json:"address"`
	Path           string    `toml:"path" json:"path"`
	Buckets        []float64 `toml:"buckets" json:"buckets,omitempty"`
	AddRouteLabels bool      `toml:"add_route_labels" json:"add_route_labels"`
	// HeaderLabels maps Prometheus label names to HTTP request header names.
	// Only map headers overwritten by a trusted reverse proxy or ingress;
	// client-controlled headers can spoof attribution and exhaust first-seen label budgets.
	HeaderLabels         map[string]string `toml:"header_labels" json:"header_labels,omitempty"`
	MaxHeaderLabelValues int               `toml:"max_header_label_values" json:"max_header_label_values,omitempty"`
	MaxHTTPRequestSeries int               `toml:"max_http_request_series" json:"max_http_request_series,omitempty"`
}

// DefaultPrometheus returns a Prometheus configuration populated with defaults.
func DefaultPrometheus() *Prometheus {
	return &Prometheus{
		Enabled:              false,
		Address:              DefaultAddress,
		Path:                 DefaultPath,
		Buckets:              slices.Clone(DefaultBuckets),
		AddRouteLabels:       true,
		MaxHeaderLabelValues: DefaultMaxHeaderLabelValues,
		MaxHTTPRequestSeries: DefaultMaxHTTPRequestSeries,
	}
}

// SetDefaults fills empty fields on Prometheus with default values without overriding AddRouteLabels.
func (p *Prometheus) SetDefaults() {
	if p == nil {
		return
	}
	if strings.TrimSpace(p.Address) == "" {
		p.Address = DefaultAddress
	}
	if strings.TrimSpace(p.Path) == "" {
		p.Path = DefaultPath
	}
	if len(p.Buckets) == 0 {
		p.Buckets = slices.Clone(DefaultBuckets)
	}
	if p.MaxHeaderLabelValues <= 0 {
		p.MaxHeaderLabelValues = DefaultMaxHeaderLabelValues
	}
	if p.MaxHTTPRequestSeries <= 0 {
		p.MaxHTTPRequestSeries = DefaultMaxHTTPRequestSeries
	}
}

// NormalizedPath returns the metrics endpoint path trimmed and prefixed with a leading slash.
func (p *Prometheus) NormalizedPath() string {
	if p == nil {
		return DefaultPath
	}
	path := strings.TrimSpace(p.Path)
	if path == "" {
		return DefaultPath
	}
	if !strings.HasPrefix(path, "/") {
		return "/" + path
	}
	return path
}
