package metrics

import stdprometheus "github.com/prometheus/client_golang/prometheus"

// RedisPoolStats holds a point-in-time snapshot of Redis connection pool statistics.
type RedisPoolStats struct {
	Hits       uint32
	Misses     uint32
	Timeouts   uint32
	TotalConns uint32
	IdleConns  uint32
	StaleConns uint32
}

type redisMetricSpec struct {
	desc      *stdprometheus.Desc
	valueType stdprometheus.ValueType
	extract   func(*RedisPoolStats) uint32
}

type redisCollector struct {
	statsFn func() *RedisPoolStats
	specs   []redisMetricSpec
}

// NewRedisCollector creates a pull-based Prometheus collector for Redis connection pool metrics.
func NewRedisCollector(statsFn func() *RedisPoolStats) stdprometheus.Collector {
	return &redisCollector{
		statsFn: statsFn,
		specs: []redisMetricSpec{
			{
				desc: stdprometheus.NewDesc(
					MetricNamePrefix+"redis_pool_hits_total",
					"Total number of times a free connection was found in the Redis pool.",
					nil, nil,
				),
				valueType: stdprometheus.CounterValue,
				extract:   func(s *RedisPoolStats) uint32 { return s.Hits },
			},
			{
				desc: stdprometheus.NewDesc(
					MetricNamePrefix+"redis_pool_misses_total",
					"Total number of times a free connection was not found in the Redis pool.",
					nil, nil,
				),
				valueType: stdprometheus.CounterValue,
				extract:   func(s *RedisPoolStats) uint32 { return s.Misses },
			},
			{
				desc: stdprometheus.NewDesc(
					MetricNamePrefix+"redis_pool_timeouts_total",
					"Total number of times a wait timeout occurred in the Redis pool.",
					nil, nil,
				),
				valueType: stdprometheus.CounterValue,
				extract:   func(s *RedisPoolStats) uint32 { return s.Timeouts },
			},
			{
				desc: stdprometheus.NewDesc(
					MetricNamePrefix+"redis_pool_total_connections",
					"Current total number of connections in the Redis pool.",
					nil, nil,
				),
				valueType: stdprometheus.GaugeValue,
				extract:   func(s *RedisPoolStats) uint32 { return s.TotalConns },
			},
			{
				desc: stdprometheus.NewDesc(
					MetricNamePrefix+"redis_pool_idle_connections",
					"Current number of idle connections in the Redis pool.",
					nil, nil,
				),
				valueType: stdprometheus.GaugeValue,
				extract:   func(s *RedisPoolStats) uint32 { return s.IdleConns },
			},
			{
				desc: stdprometheus.NewDesc(
					MetricNamePrefix+"redis_pool_stale_connections_total",
					"Total number of stale connections removed from the Redis pool.",
					nil, nil,
				),
				valueType: stdprometheus.CounterValue,
				extract:   func(s *RedisPoolStats) uint32 { return s.StaleConns },
			},
		},
	}
}

func (c *redisCollector) Describe(ch chan<- *stdprometheus.Desc) {
	for _, spec := range c.specs {
		ch <- spec.desc
	}
}

func (c *redisCollector) Collect(ch chan<- stdprometheus.Metric) {
	if c.statsFn == nil {
		return
	}
	stats := c.statsFn()
	if stats == nil {
		return
	}
	for _, spec := range c.specs {
		ch <- stdprometheus.MustNewConstMetric(spec.desc, spec.valueType, float64(spec.extract(stats)))
	}
}
