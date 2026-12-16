package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"

	"github.com/abhinavxd/libredesk/internal/observability/metrics"
	otypes "github.com/abhinavxd/libredesk/internal/observability/types"
	"github.com/knadh/koanf/v2"
	"github.com/zerodha/logf"
)

func loadMetricsConfig(k *koanf.Koanf, lo *logf.Logger) *otypes.Prometheus {
	cfg := otypes.DefaultPrometheus()
	if k != nil && k.Exists("app.metrics") {
		if err := k.UnmarshalWithConf("app.metrics", cfg, koanf.UnmarshalConf{Tag: "toml"}); err != nil {
			if lo != nil {
				lo.Error("error unmarshalling app.metrics config; disabling metrics", "error", err)
			}
			return otypes.DefaultPrometheus()
		}
	}
	cfg.SetDefaults()
	return cfg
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
