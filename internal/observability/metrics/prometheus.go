package metrics

import (
	"database/sql"
	"fmt"
	"maps"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	otypes "github.com/abhinavxd/libredesk/internal/observability/types"
	stdprometheus "github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

const (
	// MetricNamePrefix is the common prefix for all Libredesk Prometheus metrics.
	MetricNamePrefix = "libredesk_"

	BuildInfoName             = MetricNamePrefix + "build_info"
	HTTPRequestsTotalName     = MetricNamePrefix + "http_requests_total"
	HTTPRequestDurationName   = MetricNamePrefix + "http_request_duration_seconds"
	HTTPRequestsInFlightName  = MetricNamePrefix + "http_requests_in_flight"
	HTTPRequestSizeBytesName  = MetricNamePrefix + "http_request_size_bytes_total"
	HTTPResponseSizeBytesName = MetricNamePrefix + "http_response_size_bytes_total"

	// HeaderLabelOverflowValue is used when distinct values for a header label exceed MaxHeaderLabelValues.
	HeaderLabelOverflowValue = "OTHER"
)

var promLabelNameRegex = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

type dbCollectorConfig struct {
	db     *sql.DB
	dbName string
}

type prometheusOptions struct {
	buildVersion string
	dbs          []dbCollectorConfig
	collectors   []stdprometheus.Collector
}

// Option configures optional collectors registered on a Prometheus Registry.
type Option func(*prometheusOptions)

// WithBuildInfo registers a libredesk_build_info gauge with the given version label when non-empty.
func WithBuildInfo(version string) Option {
	return func(o *prometheusOptions) {
		o.buildVersion = version
	}
}

// WithDB registers a Go sql.DB stats collector for the provided database handle.
func WithDB(db *sql.DB, dbName string) Option {
	return func(o *prometheusOptions) {
		if db == nil {
			return
		}
		if strings.TrimSpace(dbName) == "" {
			dbName = "libredesk"
		}
		o.dbs = append(o.dbs, dbCollectorConfig{db: db, dbName: dbName})
	}
}

// WithCollector registers an additional custom Prometheus collector.
func WithCollector(c stdprometheus.Collector) Option {
	return func(o *prometheusOptions) {
		if c != nil {
			o.collectors = append(o.collectors, c)
		}
	}
}

// WithRedis registers a pull-based Redis connection pool collector when statsFn is non-nil.
func WithRedis(statsFn func() *RedisPoolStats) Option {
	if statsFn == nil {
		return func(*prometheusOptions) {}
	}
	return WithCollector(NewRedisCollector(statsFn))
}

// WithAppHealth registers a pull-based application health collector for WebSocket and queue metrics.
func WithAppHealth(providers AppHealthProviders) Option {
	return WithCollector(NewAppHealthCollector(providers))
}

// RegisterPrometheus creates an isolated Prometheus registry, registers runtime, optional,
// and HTTP RED metric collectors, and returns a Registry backed by it.
func RegisterPrometheus(cfg *otypes.Prometheus, opts ...Option) (Registry, error) {
	resolvedCfg := clonePrometheusConfig(cfg)
	resolvedCfg.SetDefaults()

	if err := validateBuckets(resolvedCfg.Buckets); err != nil {
		return nil, err
	}

	headerKeys, err := validateHeaderLabels(resolvedCfg.HeaderLabels, resolvedCfg.AddRouteLabels)
	if err != nil {
		return nil, err
	}

	var options prometheusOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&options)
		}
	}

	promReg := stdprometheus.NewRegistry()

	if err := promReg.Register(collectors.NewProcessCollector(collectors.ProcessCollectorOpts{})); err != nil {
		return nil, fmt.Errorf("register process collector: %w", err)
	}
	if err := promReg.Register(collectors.NewGoCollector()); err != nil {
		return nil, fmt.Errorf("register go collector: %w", err)
	}

	if options.buildVersion != "" {
		buildInfo := stdprometheus.NewGauge(stdprometheus.GaugeOpts{
			Name:        BuildInfoName,
			Help:        "Libredesk build information.",
			ConstLabels: stdprometheus.Labels{"version": options.buildVersion},
		})
		buildInfo.Set(1)
		if err := promReg.Register(buildInfo); err != nil {
			return nil, fmt.Errorf("register build info metric: %w", err)
		}
	}

	for _, dbCfg := range options.dbs {
		if err := promReg.Register(collectors.NewDBStatsCollector(dbCfg.db, dbCfg.dbName)); err != nil {
			return nil, fmt.Errorf("register db stats collector %q: %w", dbCfg.dbName, err)
		}
	}

	for _, c := range options.collectors {
		if err := promReg.Register(c); err != nil {
			return nil, fmt.Errorf("register custom collector: %w", err)
		}
	}

	baseLabels := []string{"code", "method", "protocol"}
	if resolvedCfg.AddRouteLabels {
		baseLabels = append(baseLabels, "route")
	}

	httpRequests := newPromCounterWithHeadersFrom(stdprometheus.CounterOpts{
		Name: HTTPRequestsTotalName,
		Help: "Total number of HTTP requests processed, partitioned by status code, method, protocol, and optional route and header labels.",
	}, resolvedCfg.HeaderLabels, headerKeys, slices.Clone(baseLabels), resolvedCfg.MaxHeaderLabelValues, resolvedCfg.MaxHTTPRequestSeries)

	httpDuration := newPromHistogramFrom(stdprometheus.HistogramOpts{
		Name:    HTTPRequestDurationName,
		Help:    "Duration of HTTP requests in seconds.",
		Buckets: resolvedCfg.Buckets,
	}, slices.Clone(baseLabels))

	httpInFlight := newPromGaugeFrom(stdprometheus.GaugeOpts{
		Name: HTTPRequestsInFlightName,
		Help: "Number of HTTP requests currently being served.",
	}, []string{})

	httpRequestSize := newPromCounterFrom(stdprometheus.CounterOpts{
		Name: HTTPRequestSizeBytesName,
		Help: "Total size of HTTP request bodies in bytes.",
	}, slices.Clone(baseLabels))

	httpResponseSize := newPromCounterFrom(stdprometheus.CounterOpts{
		Name: HTTPResponseSizeBytesName,
		Help: "Total size of HTTP response bodies in bytes.",
	}, slices.Clone(baseLabels))

	for _, c := range []stdprometheus.Collector{
		httpRequests.cv,
		httpDuration.hv,
		httpInFlight.gv,
		httpRequestSize.cv,
		httpResponseSize.cv,
	} {
		if err := promReg.Register(c); err != nil {
			return nil, fmt.Errorf("register HTTP metric collector: %w", err)
		}
	}

	durationHistogram, err := NewHistogramWithScale(httpDuration, time.Second)
	if err != nil {
		return nil, fmt.Errorf("wrap HTTP duration histogram: %w", err)
	}

	return &promRegistry{
		routeLabelsEnabled: resolvedCfg.AddRouteLabels,
		httpRequests:       httpRequests,
		httpDuration:       durationHistogram,
		httpInFlight:       httpInFlight,
		httpRequestSize:    httpRequestSize,
		httpResponseSize:   httpResponseSize,
		handler:            promhttp.HandlerFor(promReg, promhttp.HandlerOpts{}),
	}, nil
}

// PrometheusHandler returns the HTTP handler for scraping metrics from reg.
func PrometheusHandler(reg Registry) http.Handler {
	if reg == nil {
		return http.NotFoundHandler()
	}
	return reg.Handler()
}

func clonePrometheusConfig(cfg *otypes.Prometheus) *otypes.Prometheus {
	if cfg == nil {
		return otypes.DefaultPrometheus()
	}
	cp := *cfg
	cp.Buckets = slices.Clone(cfg.Buckets)
	cp.HeaderLabels = maps.Clone(cfg.HeaderLabels)
	return &cp
}

func validateBuckets(buckets []float64) error {
	for i, b := range buckets {
		if math.IsNaN(b) || math.IsInf(b, 0) {
			return fmt.Errorf("invalid histogram bucket at index %d: must be finite", i)
		}
		if b <= 0 {
			return fmt.Errorf("invalid histogram bucket %v at index %d: must be positive", b, i)
		}
		if i > 0 && b <= buckets[i-1] {
			return fmt.Errorf("invalid histogram buckets: %v at index %d must be greater than %v", b, i, buckets[i-1])
		}
	}
	return nil
}

func validateHeaderLabels(headerLabels map[string]string, addRouteLabels bool) ([]string, error) {
	if len(headerLabels) == 0 {
		return nil, nil
	}

	reserved := map[string]struct{}{
		"code":     {},
		"method":   {},
		"protocol": {},
	}
	if addRouteLabels {
		reserved["route"] = struct{}{}
	}

	keys := make([]string, 0, len(headerLabels))
	for k, headerName := range headerLabels {
		if strings.TrimSpace(headerName) == "" {
			return nil, fmt.Errorf("invalid header label %q: header name must not be empty", k)
		}
		if strings.HasPrefix(k, "__") {
			return nil, fmt.Errorf("invalid header label %q: must not start with \"__\"", k)
		}
		if !promLabelNameRegex.MatchString(k) {
			return nil, fmt.Errorf("invalid header label %q: must match %s", k, promLabelNameRegex.String())
		}
		if _, collides := reserved[k]; collides {
			return nil, fmt.Errorf("invalid header label %q: collides with reserved base label", k)
		}
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys, nil
}

type promRegistry struct {
	routeLabelsEnabled bool
	httpRequests       CounterWithHeaders
	httpDuration       ScalableHistogram
	httpInFlight       Gauge
	httpRequestSize    Counter
	httpResponseSize   Counter
	handler            http.Handler
}

func (r *promRegistry) IsHTTPEnabled() bool        { return true }
func (r *promRegistry) IsRouteLabelsEnabled() bool { return r.routeLabelsEnabled }

func (r *promRegistry) HTTPRequestsCounter() CounterWithHeaders {
	return r.httpRequests
}

func (r *promRegistry) HTTPRequestDurationHistogram() ScalableHistogram {
	return r.httpDuration
}

func (r *promRegistry) HTTPRequestsInFlightGauge() Gauge {
	return r.httpInFlight
}

func (r *promRegistry) HTTPRequestSizeBytesCounter() Counter {
	return r.httpRequestSize
}

func (r *promRegistry) HTTPResponseSizeBytesCounter() Counter {
	return r.httpResponseSize
}

func (r *promRegistry) Handler() http.Handler {
	return r.handler
}

type headerValueLimiter struct {
	maxValues int
	mu        sync.RWMutex
	seen      map[string]map[string]struct{}
}

func newHeaderValueLimiter(headerKeys []string, maxValues int) *headerValueLimiter {
	if maxValues <= 0 {
		maxValues = otypes.DefaultMaxHeaderLabelValues
	}
	seen := make(map[string]map[string]struct{}, len(headerKeys))
	for _, k := range headerKeys {
		seen[k] = make(map[string]struct{})
	}
	return &headerValueLimiter{
		maxValues: maxValues,
		seen:      seen,
	}
}

func (l *headerValueLimiter) bound(headerLabel, val string) string {
	if val == "" || val == HeaderLabelOverflowValue {
		return val
	}
	if !utf8.ValidString(val) {
		return "NON_UTF8_HEADER_VALUE"
	}

	l.mu.RLock()
	values := l.seen[headerLabel]
	_, exists := values[val]
	l.mu.RUnlock()
	if exists {
		return val
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	values = l.seen[headerLabel]
	if values == nil {
		values = make(map[string]struct{})
		l.seen[headerLabel] = values
	}
	if _, exists = values[val]; exists {
		return val
	}
	if len(values) >= l.maxValues {
		return HeaderLabelOverflowValue
	}
	values[val] = struct{}{}
	return val
}

type seriesBudgetLimiter struct {
	maxSeries int
	mu        sync.RWMutex
	admitted  map[string]struct{}
}

func newSeriesBudgetLimiter(maxSeries int) *seriesBudgetLimiter {
	if maxSeries <= 0 {
		maxSeries = otypes.DefaultMaxHTTPRequestSeries
	}
	return &seriesBudgetLimiter{
		maxSeries: maxSeries,
		admitted:  make(map[string]struct{}),
	}
}

func (l *seriesBudgetLimiter) admit(key string) bool {
	l.mu.RLock()
	_, exists := l.admitted[key]
	l.mu.RUnlock()
	if exists {
		return true
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	if _, exists = l.admitted[key]; exists {
		return true
	}
	if len(l.admitted) >= l.maxSeries {
		return false
	}
	l.admitted[key] = struct{}{}
	return true
}

func seriesKey(labelNames []string, labels stdprometheus.Labels) string {
	var b strings.Builder
	for _, name := range labelNames {
		v := labels[name]
		b.WriteString(strconv.Itoa(len(v)))
		b.WriteByte(':')
		b.WriteString(v)
		b.WriteByte(';')
	}
	return b.String()
}

func newPromCounterWithHeadersFrom(opts stdprometheus.CounterOpts, headers map[string]string, headerKeys []string, labelNames []string, maxHeaderValues, maxSeries int) *promCounterWithHeaders {
	allLabels := make([]string, 0, len(labelNames)+len(headerKeys))
	allLabels = append(allLabels, labelNames...)
	allLabels = append(allLabels, headerKeys...)

	cv := stdprometheus.NewCounterVec(opts, allLabels)
	var limiter *headerValueLimiter
	var seriesLimiter *seriesBudgetLimiter
	if len(headerKeys) > 0 {
		limiter = newHeaderValueLimiter(headerKeys, maxHeaderValues)
		seriesLimiter = newSeriesBudgetLimiter(maxSeries)
	}
	c := &promCounterWithHeaders{
		cv:            cv,
		allLabels:     allLabels,
		headers:       headers,
		headerKeys:    headerKeys,
		limiter:       limiter,
		seriesLimiter: seriesLimiter,
	}
	if len(allLabels) == 0 {
		c.collector = cv.WithLabelValues()
		c.Add(0)
	}
	return c
}

type promCounterWithHeaders struct {
	cv               *stdprometheus.CounterVec
	allLabels        []string
	labelNamesValues labelNamesValues
	headers          map[string]string
	headerKeys       []string
	limiter          *headerValueLimiter
	seriesLimiter    *seriesBudgetLimiter
	collector        stdprometheus.Counter
}

func (c *promCounterWithHeaders) With(headers HeaderGetter, labelValues ...string) CounterWithHeaders {
	lnv := c.labelNamesValues.With(labelValues...)
	if len(c.headerKeys) > 0 {
		headerPairs := make([]string, 0, 2*len(c.headerKeys))
		for _, headerLabel := range c.headerKeys {
			val := ""
			if headers != nil {
				val = headers.Get(c.headers[headerLabel])
				if c.limiter != nil {
					val = c.limiter.bound(headerLabel, val)
				} else if !utf8.ValidString(val) {
					val = "NON_UTF8_HEADER_VALUE"
				}
			}
			headerPairs = append(headerPairs, headerLabel, val)
		}
		lnv = lnv.With(headerPairs...)
	}

	labels := lnv.ToLabels()
	if c.seriesLimiter != nil && len(c.headerKeys) > 0 {
		allOverflow := true
		for _, headerLabel := range c.headerKeys {
			if labels[headerLabel] != HeaderLabelOverflowValue {
				allOverflow = false
				break
			}
		}
		if !allOverflow && !c.seriesLimiter.admit(seriesKey(c.allLabels, labels)) {
			for _, headerLabel := range c.headerKeys {
				labels[headerLabel] = HeaderLabelOverflowValue
			}
		}
	}

	return &promCounterWithHeaders{
		cv:               c.cv,
		allLabels:        c.allLabels,
		labelNamesValues: lnv,
		headers:          c.headers,
		headerKeys:       c.headerKeys,
		limiter:          c.limiter,
		seriesLimiter:    c.seriesLimiter,
		collector:        c.cv.With(labels),
	}
}

func (c *promCounterWithHeaders) Add(delta float64) {
	if c.collector == nil {
		return
	}
	c.collector.Add(delta)
}

func newPromCounterFrom(opts stdprometheus.CounterOpts, labelNames []string) *promCounter {
	cv := stdprometheus.NewCounterVec(opts, labelNames)
	c := &promCounter{
		cv: cv,
	}
	if len(labelNames) == 0 {
		c.collector = cv.WithLabelValues()
		c.Add(0)
	}
	return c
}

type promCounter struct {
	cv               *stdprometheus.CounterVec
	labelNamesValues labelNamesValues
	collector        stdprometheus.Counter
}

func (c *promCounter) With(labelValues ...string) Counter {
	lnv := c.labelNamesValues.With(labelValues...)
	return &promCounter{
		cv:               c.cv,
		labelNamesValues: lnv,
		collector:        c.cv.With(lnv.ToLabels()),
	}
}

func (c *promCounter) Add(delta float64) {
	if c.collector == nil {
		return
	}
	c.collector.Add(delta)
}

func newPromGaugeFrom(opts stdprometheus.GaugeOpts, labelNames []string) *promGauge {
	gv := stdprometheus.NewGaugeVec(opts, labelNames)
	g := &promGauge{
		gv: gv,
	}
	if len(labelNames) == 0 {
		g.collector = gv.WithLabelValues()
		g.Set(0)
	}
	return g
}

type promGauge struct {
	gv               *stdprometheus.GaugeVec
	labelNamesValues labelNamesValues
	collector        stdprometheus.Gauge
}

func (g *promGauge) With(labelValues ...string) Gauge {
	lnv := g.labelNamesValues.With(labelValues...)
	return &promGauge{
		gv:               g.gv,
		labelNamesValues: lnv,
		collector:        g.gv.With(lnv.ToLabels()),
	}
}

func (g *promGauge) Set(value float64) {
	if g.collector == nil {
		return
	}
	g.collector.Set(value)
}

func (g *promGauge) Add(delta float64) {
	if g.collector == nil {
		return
	}
	g.collector.Add(delta)
}

func newPromHistogramFrom(opts stdprometheus.HistogramOpts, labelNames []string) *promHistogram {
	hv := stdprometheus.NewHistogramVec(opts, labelNames)
	return &promHistogram{
		hv: hv,
	}
}

type promHistogram struct {
	hv               *stdprometheus.HistogramVec
	labelNamesValues labelNamesValues
	collector        stdprometheus.Observer
}

func (h *promHistogram) With(labelValues ...string) Histogram {
	lnv := h.labelNamesValues.With(labelValues...)
	return &promHistogram{
		hv:               h.hv,
		labelNamesValues: lnv,
		collector:        h.hv.With(lnv.ToLabels()),
	}
}

func (h *promHistogram) Observe(v float64) {
	if h.collector == nil {
		return
	}
	h.collector.Observe(v)
}

type labelNamesValues []string

func (lvs labelNamesValues) With(labelValues ...string) labelNamesValues {
	if len(labelValues)%2 != 0 {
		labelValues = append(labelValues, "unknown")
	}

	labels := make([]string, len(lvs)+len(labelValues))
	n := copy(labels, lvs)
	copy(labels[n:], labelValues)

	return labels
}

func (lvs labelNamesValues) ToLabels() stdprometheus.Labels {
	labels := make(stdprometheus.Labels, len(lvs)/2)
	for i := 0; i < len(lvs); i += 2 {
		val := lvs[i+1]
		if !utf8.ValidString(val) {
			val = strings.ToValidUTF8(val, "\uFFFD")
		}
		labels[lvs[i]] = val
	}
	return labels
}
