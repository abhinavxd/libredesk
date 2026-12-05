// Package metrics is a small, dependency-free registry of counters, gauges and histograms
// rendered in the Prometheus text exposition format.
package metrics

import (
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Registry holds metric families in registration order.
type Registry struct {
	mu       sync.RWMutex
	families []family
	names    map[string]bool
}

type family interface {
	name() string
	write(w io.Writer)
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{names: map[string]bool{}}
}

// Default is the registry the application exposes on /metrics.
var Default = NewRegistry()

func (r *Registry) register(f family) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.names[f.name()] {
		panic("metrics: duplicate metric " + f.name())
	}
	r.names[f.name()] = true
	r.families = append(r.families, f)
}

// Write renders every family in the Prometheus text format.
func (r *Registry) Write(w io.Writer) {
	r.mu.RLock()
	fams := append([]family(nil), r.families...)
	r.mu.RUnlock()
	for _, f := range fams {
		f.write(w)
	}
}

// labelKey joins label values with a separator that cannot appear in valid UTF-8 text.
func labelKey(values []string) string {
	return strings.Join(values, "\xff")
}

func formatLabels(names, values []string, extra ...string) string {
	if len(names) == 0 && len(extra) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteByte('{')
	n := 0
	write := func(k, v string) {
		if n > 0 {
			b.WriteByte(',')
		}
		b.WriteString(k)
		b.WriteString(`="`)
		b.WriteString(escapeLabel(v))
		b.WriteByte('"')
		n++
	}
	for i, k := range names {
		v := ""
		if i < len(values) {
			v = values[i]
		}
		write(k, v)
	}
	for i := 0; i+1 < len(extra); i += 2 {
		write(extra[i], extra[i+1])
	}
	b.WriteByte('}')
	return b.String()
}

func escapeLabel(v string) string {
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = strings.ReplaceAll(v, "\n", `\n`)
	return strings.ReplaceAll(v, `"`, `\"`)
}

func formatFloat(v float64) string {
	switch {
	case math.IsInf(v, 1):
		return "+Inf"
	case math.IsInf(v, -1):
		return "-Inf"
	case math.IsNaN(v):
		return "NaN"
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
}

func writeHeader(w io.Writer, name, help, typ string) {
	fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s %s\n", name, strings.ReplaceAll(help, "\n", " "), name, typ)
}

// series is a labelled float value.
type series struct {
	values []string
	v      float64
}

// vec is the shared storage of counters and gauges.
type vec struct {
	n, help, typ string
	labels       []string
	mu           sync.Mutex
	series       map[string]*series
}

func newVec(name, help, typ string, labels []string) *vec {
	return &vec{n: name, help: help, typ: typ, labels: labels, series: map[string]*series{}}
}

func (v *vec) name() string { return v.n }

func (v *vec) get(values []string) *series {
	if len(values) != len(v.labels) {
		panic(fmt.Sprintf("metrics: %s wants %d label values, got %d", v.n, len(v.labels), len(values)))
	}
	k := labelKey(values)
	s, ok := v.series[k]
	if !ok {
		s = &series{values: append([]string(nil), values...)}
		v.series[k] = s
	}
	return s
}

func (v *vec) write(w io.Writer) {
	v.mu.Lock()
	rows := make([]series, 0, len(v.series))
	for _, s := range v.series {
		rows = append(rows, *s)
	}
	v.mu.Unlock()
	sort.Slice(rows, func(i, j int) bool { return labelKey(rows[i].values) < labelKey(rows[j].values) })
	writeHeader(w, v.n, v.help, v.typ)
	if len(rows) == 0 && len(v.labels) == 0 {
		fmt.Fprintf(w, "%s 0\n", v.n)
	}
	for _, s := range rows {
		fmt.Fprintf(w, "%s%s %s\n", v.n, formatLabels(v.labels, s.values), formatFloat(s.v))
	}
}

// Counter is a monotonically increasing value per label set.
type Counter struct{ v *vec }

// NewCounter registers a counter in r.
func (r *Registry) NewCounter(name, help string, labels ...string) *Counter {
	c := &Counter{v: newVec(name, help, "counter", labels)}
	r.register(c.v)
	return c
}

// Inc adds one to the series with the given label values.
func (c *Counter) Inc(labelValues ...string) { c.Add(1, labelValues...) }

// Add adds delta (ignored when negative) to the series with the given label values.
func (c *Counter) Add(delta float64, labelValues ...string) {
	if delta < 0 {
		return
	}
	c.v.mu.Lock()
	c.v.get(labelValues).v += delta
	c.v.mu.Unlock()
}

// Value returns the current value of a series, for tests.
func (c *Counter) Value(labelValues ...string) float64 {
	c.v.mu.Lock()
	defer c.v.mu.Unlock()
	if s, ok := c.v.series[labelKey(labelValues)]; ok {
		return s.v
	}
	return 0
}

// Gauge is a value that goes up and down per label set.
type Gauge struct{ v *vec }

// NewGauge registers a gauge in r.
func (r *Registry) NewGauge(name, help string, labels ...string) *Gauge {
	g := &Gauge{v: newVec(name, help, "gauge", labels)}
	r.register(g.v)
	return g
}

// Set sets the series with the given label values.
func (g *Gauge) Set(val float64, labelValues ...string) {
	g.v.mu.Lock()
	g.v.get(labelValues).v = val
	g.v.mu.Unlock()
}

// Add adds delta to the series with the given label values.
func (g *Gauge) Add(delta float64, labelValues ...string) {
	g.v.mu.Lock()
	g.v.get(labelValues).v += delta
	g.v.mu.Unlock()
}

// Value returns the current value of a series, for tests.
func (g *Gauge) Value(labelValues ...string) float64 {
	g.v.mu.Lock()
	defer g.v.mu.Unlock()
	if s, ok := g.v.series[labelKey(labelValues)]; ok {
		return s.v
	}
	return 0
}

// gaugeFunc computes its series when scraped.
type gaugeFunc struct {
	n, help string
	labels  []string
	fn      func() []Sample
}

// Sample is one labelled value returned by a gauge function.
type Sample struct {
	LabelValues []string
	Value       float64
}

func (g *gaugeFunc) name() string { return g.n }

func (g *gaugeFunc) write(w io.Writer) {
	samples := g.fn()
	writeHeader(w, g.n, g.help, "gauge")
	for _, s := range samples {
		fmt.Fprintf(w, "%s%s %s\n", g.n, formatLabels(g.labels, s.LabelValues), formatFloat(s.Value))
	}
}

// NewGaugeFunc registers a gauge whose value is read from fn on every scrape. fn must be cheap and safe for concurrent use.
func (r *Registry) NewGaugeFunc(name, help string, fn func() float64) {
	r.register(&gaugeFunc{n: name, help: help, fn: func() []Sample { return []Sample{{Value: fn()}} }})
}

// NewGaugeVecFunc registers a labelled gauge whose samples are read from fn on every scrape.
func (r *Registry) NewGaugeVecFunc(name, help string, labels []string, fn func() []Sample) {
	r.register(&gaugeFunc{n: name, help: help, labels: labels, fn: fn})
}

// DefaultBuckets suit latencies in seconds from 5ms to 60s.
var DefaultBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60}

type histSeries struct {
	values []string
	counts []uint64
	sum    float64
	count  uint64
}

// Histogram counts observations into cumulative buckets per label set.
type Histogram struct {
	n, help string
	labels  []string
	buckets []float64
	mu      sync.Mutex
	series  map[string]*histSeries
}

// NewHistogram registers a histogram in r. Nil buckets use DefaultBuckets.
func (r *Registry) NewHistogram(name, help string, buckets []float64, labels ...string) *Histogram {
	if buckets == nil {
		buckets = DefaultBuckets
	}
	b := append([]float64(nil), buckets...)
	sort.Float64s(b)
	h := &Histogram{n: name, help: help, labels: labels, buckets: b, series: map[string]*histSeries{}}
	r.register(h)
	return h
}

func (h *Histogram) name() string { return h.n }

// Observe records one value for the series with the given label values.
func (h *Histogram) Observe(val float64, labelValues ...string) {
	if len(labelValues) != len(h.labels) {
		panic(fmt.Sprintf("metrics: %s wants %d label values, got %d", h.n, len(h.labels), len(labelValues)))
	}
	k := labelKey(labelValues)
	h.mu.Lock()
	defer h.mu.Unlock()
	s, ok := h.series[k]
	if !ok {
		s = &histSeries{values: append([]string(nil), labelValues...), counts: make([]uint64, len(h.buckets))}
		h.series[k] = s
	}
	for i, ub := range h.buckets {
		if val <= ub {
			s.counts[i]++
		}
	}
	s.sum += val
	s.count++
}

// Count returns the number of observations of a series, for tests.
func (h *Histogram) Count(labelValues ...string) uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	if s, ok := h.series[labelKey(labelValues)]; ok {
		return s.count
	}
	return 0
}

func (h *Histogram) write(w io.Writer) {
	h.mu.Lock()
	rows := make([]histSeries, 0, len(h.series))
	for _, s := range h.series {
		rows = append(rows, histSeries{values: s.values, counts: append([]uint64(nil), s.counts...), sum: s.sum, count: s.count})
	}
	h.mu.Unlock()
	sort.Slice(rows, func(i, j int) bool { return labelKey(rows[i].values) < labelKey(rows[j].values) })
	writeHeader(w, h.n, h.help, "histogram")
	for _, s := range rows {
		for i, ub := range h.buckets {
			fmt.Fprintf(w, "%s_bucket%s %d\n", h.n, formatLabels(h.labels, s.values, "le", formatFloat(ub)), s.counts[i])
		}
		fmt.Fprintf(w, "%s_bucket%s %d\n", h.n, formatLabels(h.labels, s.values, "le", "+Inf"), s.count)
		fmt.Fprintf(w, "%s_sum%s %s\n", h.n, formatLabels(h.labels, s.values), formatFloat(s.sum))
		fmt.Fprintf(w, "%s_count%s %d\n", h.n, formatLabels(h.labels, s.values), s.count)
	}
}
