package metrics

import (
	"maps"
	"slices"

	stdprometheus "github.com/prometheus/client_golang/prometheus"
)

// QueueStatsFunc returns the current depth and total capacity of an internal queue.
type QueueStatsFunc func() (depth, capacity int)

// AppHealthProviders supplies pull-based callbacks for WebSocket and internal queue health metrics.
type AppHealthProviders struct {
	AgentWSConnections    func() int
	LiveChatWSConnections func() int
	Queues                map[string]QueueStatsFunc
}

type appHealthCollector struct {
	agentWSFn    func() int
	liveChatWSFn func() int
	queues       map[string]QueueStatsFunc
	queueNames   []string

	wsDesc            *stdprometheus.Desc
	queueDepthDesc    *stdprometheus.Desc
	queueCapacityDesc *stdprometheus.Desc
}

// NewAppHealthCollector creates a pull-based Prometheus collector for WebSocket and queue health metrics.
func NewAppHealthCollector(providers AppHealthProviders) stdprometheus.Collector {
	clonedQueues := maps.Clone(providers.Queues)
	queueNames := make([]string, 0, len(clonedQueues))
	for name := range clonedQueues {
		queueNames = append(queueNames, name)
	}
	slices.Sort(queueNames)

	return &appHealthCollector{
		agentWSFn:    providers.AgentWSConnections,
		liveChatWSFn: providers.LiveChatWSConnections,
		queues:       clonedQueues,
		queueNames:   queueNames,
		wsDesc: stdprometheus.NewDesc(
			MetricNamePrefix+"websocket_connections",
			"Current number of active WebSocket connections.",
			[]string{"type"}, nil,
		),
		queueDepthDesc: stdprometheus.NewDesc(
			MetricNamePrefix+"queue_depth",
			"Current number of items waiting in an internal queue.",
			[]string{"queue"}, nil,
		),
		queueCapacityDesc: stdprometheus.NewDesc(
			MetricNamePrefix+"queue_capacity",
			"Configured capacity of an internal queue.",
			[]string{"queue"}, nil,
		),
	}
}

func (c *appHealthCollector) Describe(ch chan<- *stdprometheus.Desc) {
	ch <- c.wsDesc
	ch <- c.queueDepthDesc
	ch <- c.queueCapacityDesc
}

func (c *appHealthCollector) Collect(ch chan<- stdprometheus.Metric) {
	if c.agentWSFn != nil {
		ch <- stdprometheus.MustNewConstMetric(c.wsDesc, stdprometheus.GaugeValue, float64(c.agentWSFn()), "agent")
	}
	if c.liveChatWSFn != nil {
		ch <- stdprometheus.MustNewConstMetric(c.wsDesc, stdprometheus.GaugeValue, float64(c.liveChatWSFn()), "livechat")
	}
	for _, name := range c.queueNames {
		fn := c.queues[name]
		if fn == nil {
			continue
		}
		depth, capacity := fn()
		ch <- stdprometheus.MustNewConstMetric(c.queueDepthDesc, stdprometheus.GaugeValue, float64(depth), name)
		ch <- stdprometheus.MustNewConstMetric(c.queueCapacityDesc, stdprometheus.GaugeValue, float64(capacity), name)
	}
}
