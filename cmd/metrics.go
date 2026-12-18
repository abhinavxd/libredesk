package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/abhinavxd/libredesk/internal/observability/metrics"
	otypes "github.com/abhinavxd/libredesk/internal/observability/types"
	"github.com/go-viper/mapstructure/v2"
	"github.com/knadh/koanf/v2"
	"github.com/zerodha/logf"
)

func loadMetricsConfig(k *koanf.Koanf, lo *logf.Logger) *otypes.Prometheus {
	cfg := otypes.DefaultPrometheus()
	if k != nil && k.Exists("app.metrics") {
		decoderCfg := &mapstructure.DecoderConfig{
			DecodeHook:       stringToFloat64SliceHook(),
			WeaklyTypedInput: true,
			TagName:          "toml",
			Result:           cfg,
		}
		if err := k.UnmarshalWithConf("app.metrics", cfg, koanf.UnmarshalConf{
			Tag:           "toml",
			DecoderConfig: decoderCfg,
		}); err != nil {
			if lo != nil {
				lo.Error("error unmarshalling app.metrics config; disabling metrics", "error", err)
			}
			return otypes.DefaultPrometheus()
		}
	}
	cfg.SetDefaults()
	return cfg
}

// stringToFloat64SliceHook splits comma-separated env-var strings (e.g. "0.05,0.5") into []float64
// while leaving TOML array slices untouched and rejecting non-numeric or empty elements.
func stringToFloat64SliceHook() mapstructure.DecodeHookFuncType {
	floatSliceType := reflect.TypeFor[[]float64]()
	return func(from, to reflect.Type, data any) (any, error) {
		if from.Kind() != reflect.String || to != floatSliceType {
			return data, nil
		}
		raw := strings.TrimSpace(data.(string))
		if raw == "" {
			return []float64(nil), nil
		}
		parts := strings.Split(raw, ",")
		out := make([]float64, 0, len(parts))
		for _, part := range parts {
			trimmed := strings.TrimSpace(part)
			if trimmed == "" {
				return nil, fmt.Errorf("empty float64 element in %q", raw)
			}
			v, err := strconv.ParseFloat(trimmed, 64)
			if err != nil {
				return nil, fmt.Errorf("parsing float64 element %q: %w", trimmed, err)
			}
			out = append(out, v)
		}
		return out, nil
	}
}

func initMetrics(cfg *otypes.Prometheus, app *App, version string, lo *logf.Logger) metrics.Registry {
	if cfg == nil || !cfg.Enabled {
		return metrics.NewVoidRegistry()
	}

	opts := []metrics.Option{
		metrics.WithBuildInfo(version),
	}

	if app != nil {
		if app.db != nil && app.db.DB != nil {
			opts = append(opts, metrics.WithDB(app.db.DB, "libredesk"))
		}
		if app.redis != nil {
			rdb := app.redis
			opts = append(opts, metrics.WithRedis(func() *metrics.RedisPoolStats {
				stats := rdb.PoolStats()
				if stats == nil {
					return nil
				}
				return &metrics.RedisPoolStats{
					Hits:       stats.Hits,
					Misses:     stats.Misses,
					Timeouts:   stats.Timeouts,
					TotalConns: stats.TotalConns,
					IdleConns:  stats.IdleConns,
					StaleConns: stats.StaleConns,
				}
			}))
		}

		providers := metrics.AppHealthProviders{
			Queues: make(map[string]metrics.QueueStatsFunc),
		}
		if app.wsHub != nil {
			providers.AgentWSConnections = app.wsHub.ConnectedClients
		}
		if app.inbox != nil {
			providers.LiveChatWSConnections = app.inbox.LiveChatConnections
		}
		if app.conversation != nil {
			providers.Queues["incoming_messages"] = app.conversation.IncomingQueueStats
			providers.Queues["outgoing_messages"] = app.conversation.OutgoingQueueStats
		}
		if app.webhook != nil {
			providers.Queues["webhooks"] = app.webhook.QueueStats
		}
		if app.automation != nil {
			providers.Queues["automation"] = app.automation.QueueStats
		}
		if app.aiAgent != nil {
			providers.Queues["ai_agent"] = app.aiAgent.QueueStats
			providers.Queues["ai_agent_mining"] = app.aiAgent.MiningQueueStats
		}
		if app.notifier != nil {
			providers.Queues["notifications"] = app.notifier.QueueStats
		}
		opts = append(opts, metrics.WithAppHealth(providers))
	}

	reg, err := metrics.RegisterPrometheus(cfg, opts...)
	if err != nil {
		if lo != nil {
			lo.Error("error initializing prometheus metrics, disabling metrics", "error", err)
		}
		return metrics.NewVoidRegistry()
	}

	return reg
}

func startMetricsServer(cfg *otypes.Prometheus, reg metrics.Registry, lo *logf.Logger) (*http.Server, string) {
	if cfg == nil || !cfg.Enabled || reg == nil || !reg.IsHTTPEnabled() {
		return nil, ""
	}

	path := cfg.NormalizedPath()
	promHandler := metrics.PrometheusHandler(reg)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != path {
			http.NotFound(w, r)
			return
		}
		promHandler.ServeHTTP(w, r)
	})

	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	ln, err := net.Listen("tcp", cfg.Address)
	if err != nil {
		if lo != nil {
			lo.Error("error starting metrics server", "address", cfg.Address, "error", err)
		}
		return nil, ""
	}

	addr := ln.Addr().String()
	if lo != nil {
		lo.Info("metrics server started", "address", addr, "path", path)
	}

	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			if lo != nil {
				lo.Error("metrics server stopped", "error", err)
			}
		}
	}()

	return srv, addr
}

func shutdownMetricsServer(srv *http.Server, lo *logf.Logger) {
	if srv == nil {
		return
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), serverShutdownTimeout)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil && lo != nil {
		lo.Error("error shutting down metrics server", "error", err)
	}
}
