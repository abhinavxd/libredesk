package metrics

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type recordingHistogram struct {
	observed []float64
	labels   []string
}

func (r *recordingHistogram) With(lvs ...string) Histogram {
	return &recordingHistogram{labels: append(append([]string{}, r.labels...), lvs...)}
}

func (r *recordingHistogram) Observe(v float64) {
	r.observed = append(r.observed, v)
}

func TestNewVoidRegistry(t *testing.T) {
	reg := NewVoidRegistry()
	require.NotNil(t, reg)
	assert.False(t, reg.IsHTTPEnabled())
	assert.False(t, reg.IsRouteLabelsEnabled())

	// All instruments must be safe no-ops without panicking.
	reg.HTTPRequestsCounter().With(nil, "code", "200").Add(1)
	reg.HTTPRequestDurationHistogram().With("code", "200").Observe(0.1)
	reg.HTTPRequestDurationHistogram().With("code", "200").ObserveFromStart(time.Now().Add(-time.Second))
	reg.HTTPRequestsInFlightGauge().With("method", "GET").Add(1)
	reg.HTTPRequestsInFlightGauge().With("method", "GET").Set(0)
	reg.HTTPRequestsInFlightGauge().Add(1)
	reg.HTTPRequestsInFlightGauge().Set(0)
	reg.HTTPRequestSizeBytesCounter().With("code", "200").Add(128)
	reg.HTTPResponseSizeBytesCounter().With("code", "200").Add(256)

	rec := httptest.NewRecorder()
	reg.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

func TestHistogramWithScale(t *testing.T) {
	_, err := NewHistogramWithScale(nil, time.Second)
	assert.Error(t, err)

	_, err = NewHistogramWithScale(&recordingHistogram{}, 0)
	assert.Error(t, err)

	_, err = NewHistogramWithScale(&recordingHistogram{}, -time.Second)
	assert.Error(t, err)

	rec := &recordingHistogram{}
	h, err := NewHistogramWithScale(rec, time.Second)
	require.NoError(t, err)

	h.ObserveFromStart(time.Now().Add(-50 * time.Millisecond))
	require.Len(t, rec.observed, 1)
	assert.GreaterOrEqual(t, rec.observed[0], 0.04)

	// Future start time clamps to 0.
	h.ObserveFromStart(time.Now().Add(time.Hour))
	require.Len(t, rec.observed, 2)
	assert.Equal(t, 0.0, rec.observed[1])

	h.Observe(0.25)
	require.Len(t, rec.observed, 3)
	assert.Equal(t, 0.25, rec.observed[2])

	derived := h.With("code", "200")
	derived.Observe(0.5)
	wrapped, ok := derived.(*HistogramWithScale)
	require.True(t, ok)
	childRec, ok := wrapped.histogram.(*recordingHistogram)
	require.True(t, ok)
	assert.Equal(t, []string{"code", "200"}, childRec.labels)
	assert.Equal(t, []float64{0.5}, childRec.observed)
}
