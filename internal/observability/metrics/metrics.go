package metrics

import (
	"errors"
	"net/http"
	"time"
)

// HeaderGetter retrieves HTTP header values by key.
type HeaderGetter interface {
	Get(key string) string
}

// Counter represents a monotonically increasing metric instrument.
type Counter interface {
	With(labelValues ...string) Counter
	Add(delta float64)
}

// CounterWithHeaders represents a counter that can extract additional labels from HTTP headers.
type CounterWithHeaders interface {
	With(headers HeaderGetter, labelValues ...string) CounterWithHeaders
	Add(delta float64)
}

// Gauge represents a metric instrument that can arbitrarily go up and down.
type Gauge interface {
	With(labelValues ...string) Gauge
	Set(value float64)
	Add(delta float64)
}

// Histogram represents a metric instrument that samples observations into buckets.
type Histogram interface {
	With(labelValues ...string) Histogram
	Observe(v float64)
}

// ScalableHistogram extends Histogram with elapsed-duration observation scaled to a time unit.
type ScalableHistogram interface {
	With(labelValues ...string) ScalableHistogram
	Observe(v float64)
	ObserveFromStart(start time.Time)
}

// HistogramWithScale wraps a Histogram and scales elapsed durations from a start time by a fixed unit.
type HistogramWithScale struct {
	histogram Histogram
	unit      time.Duration
}

// NewHistogramWithScale creates a ScalableHistogram that converts time.Since(start) into multiples of unit.
func NewHistogramWithScale(h Histogram, unit time.Duration) (ScalableHistogram, error) {
	if h == nil {
		return nil, errors.New("histogram must not be nil")
	}
	if unit <= 0 {
		return nil, errors.New("unit must be positive")
	}
	return &HistogramWithScale{
		histogram: h,
		unit:      unit,
	}, nil
}

// With returns a derived ScalableHistogram scoped to the provided label values.
func (h *HistogramWithScale) With(labelValues ...string) ScalableHistogram {
	return &HistogramWithScale{
		histogram: h.histogram.With(labelValues...),
		unit:      h.unit,
	}
}

// Observe records a pre-scaled measurement value on the underlying histogram.
func (h *HistogramWithScale) Observe(v float64) {
	h.histogram.Observe(v)
}

// ObserveFromStart records the elapsed time since start scaled by unit, clamping negative durations to zero.
func (h *HistogramWithScale) ObserveFromStart(start time.Time) {
	d := time.Since(start)
	if d < 0 {
		d = 0
	}
	h.histogram.Observe(float64(d) / float64(h.unit))
}

// Registry provides access to HTTP metrics instruments and the scrape handler.
type Registry interface {
	IsHTTPEnabled() bool
	IsRouteLabelsEnabled() bool
	HTTPRequestsCounter() CounterWithHeaders
	HTTPRequestDurationHistogram() ScalableHistogram
	HTTPRequestsInFlightGauge() Gauge
	HTTPRequestSizeBytesCounter() Counter
	HTTPResponseSizeBytesCounter() Counter
	Handler() http.Handler
}

// NewVoidRegistry returns a no-op Registry with all metrics disabled.
func NewVoidRegistry() Registry {
	return &voidRegistry{}
}

type voidRegistry struct{}

func (v *voidRegistry) IsHTTPEnabled() bool        { return false }
func (v *voidRegistry) IsRouteLabelsEnabled() bool { return false }

func (v *voidRegistry) HTTPRequestsCounter() CounterWithHeaders {
	return voidCounterWithHeaders{}
}

func (v *voidRegistry) HTTPRequestDurationHistogram() ScalableHistogram {
	return voidHistogram{}
}

func (v *voidRegistry) HTTPRequestsInFlightGauge() Gauge {
	return voidGauge{}
}

func (v *voidRegistry) HTTPRequestSizeBytesCounter() Counter {
	return voidCounter{}
}

func (v *voidRegistry) HTTPResponseSizeBytesCounter() Counter {
	return voidCounter{}
}

func (v *voidRegistry) Handler() http.Handler {
	return http.NotFoundHandler()
}

type voidCounter struct{}

func (c voidCounter) With(...string) Counter { return c }
func (voidCounter) Add(float64)              {}

type voidCounterWithHeaders struct{}

func (c voidCounterWithHeaders) With(HeaderGetter, ...string) CounterWithHeaders { return c }
func (voidCounterWithHeaders) Add(float64)                                       {}

type voidGauge struct{}

func (g voidGauge) With(...string) Gauge { return g }
func (voidGauge) Set(float64)            {}
func (voidGauge) Add(float64)            {}

type voidHistogram struct{}

func (h voidHistogram) With(...string) ScalableHistogram { return h }
func (voidHistogram) Observe(float64)                    {}
func (voidHistogram) ObserveFromStart(time.Time)         {}
