package main

import (
	"context"
	"crypto/subtle"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/abhinavxd/libredesk/internal/metrics"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/logf"
)

// instrumentHTTP counts every request by method and status class and records its duration.
func instrumentHTTP(next fasthttp.RequestHandler) fasthttp.RequestHandler {
	return func(ctx *fasthttp.RequestCtx) {
		start := time.Now()
		next(ctx)
		metrics.HTTPRequestSeconds.Observe(time.Since(start).Seconds())
		metrics.HTTPRequests.Inc(metricsMethod(ctx), metrics.StatusClass(ctx.Response.StatusCode()))
	}
}

// metricsMethod keeps the method label to a fixed set so clients cannot grow it.
func metricsMethod(ctx *fasthttp.RequestCtx) string {
	switch m := string(ctx.Method()); m {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions:
		return m
	}
	return "OTHER"
}

// registerAppGauges registers gauges that read live application state on every scrape.
func registerAppGauges(app *App) {
	metrics.Default.NewGaugeVecFunc("libredesk_message_queue_depth", "Messages waiting in the in-memory queues.", []string{"queue"}, func() []metrics.Sample {
		in, out := app.conversation.QueueDepths()
		return []metrics.Sample{
			{LabelValues: []string{"incoming"}, Value: float64(in)},
			{LabelValues: []string{"outgoing"}, Value: float64(out)},
		}
	})
	metrics.Default.NewGaugeFunc("libredesk_websocket_clients", "Connected agent websocket clients on this instance.", func() float64 {
		return float64(app.wsHub.ClientCount())
	})
	metrics.Default.NewGaugeVecFunc("libredesk_webhook_deliveries", "Webhook deliveries waiting to be sent (pending) and those that failed in the last day (failed_24h).", []string{"status"}, func() []metrics.Sample {
		counts, err := app.webhook.DeliveryCounts()
		if err != nil {
			return nil
		}
		return []metrics.Sample{
			{LabelValues: []string{"pending"}, Value: float64(counts["pending"])},
			{LabelValues: []string{"failed_24h"}, Value: float64(counts["failed"])},
		}
	})
	metrics.Default.NewGaugeVecFunc("libredesk_stream_entries", "Entries in the Redis work streams: waiting to be processed (or being processed), and dead-lettered after too many failures.", []string{"stream", "state"}, func() []metrics.Sample {
		if app.redis == nil {
			return nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		var out []metrics.Sample
		for _, st := range []struct{ label, key string }{{"whatsapp", whatsAppStream}, {"inbound", inboundStream}} {
			for _, state := range []struct{ label, suffix string }{{"waiting", ""}, {"dead", ":dead"}} {
				n, err := app.redis.XLen(ctx, st.key+state.suffix).Result()
				if err != nil {
					continue
				}
				out = append(out, metrics.Sample{LabelValues: []string{st.label, state.label}, Value: float64(n)})
			}
		}
		return out
	})
	metrics.Default.NewGaugeVecFunc("libredesk_db_connections", "Database pool connections by state.", []string{"state"}, func() []metrics.Sample {
		s := app.db.Stats()
		return []metrics.Sample{
			{LabelValues: []string{"open"}, Value: float64(s.OpenConnections)},
			{LabelValues: []string{"in_use"}, Value: float64(s.InUse)},
			{LabelValues: []string{"idle"}, Value: float64(s.Idle)},
		}
	})
}

// metricsHandler serves the registry in the Prometheus text format, behind an optional bearer token.
func metricsHandler(token string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if token != "" {
			got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			if subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
				w.Header().Set("WWW-Authenticate", `Bearer realm="metrics"`)
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		metrics.Default.Write(w)
	})
}

// startMetricsServer serves /metrics on its own address when enabled, so it is not exposed with the app.
func startMetricsServer(ctx context.Context, app *App, logger *logf.Logger) {
	if !ko.Bool("app.metrics.enabled") {
		return
	}
	registerAppGauges(app)

	addr := ko.String("app.metrics.address")
	if addr == "" {
		addr = "127.0.0.1:9100"
	}
	mux := http.NewServeMux()
	mux.Handle("/metrics", metricsHandler(ko.String("app.metrics.token")))
	// Liveness for instances that do not serve the web app (app.cluster.mode = "worker").
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		if err := app.db.PingContext(r.Context()); err != nil {
			http.Error(w, "database unreachable", http.StatusServiceUnavailable)
			return
		}
		if app.redis != nil {
			if err := app.redis.Ping(r.Context()).Err(); err != nil {
				http.Error(w, "redis unreachable", http.StatusServiceUnavailable)
				return
			}
		}
		_, _ = w.Write([]byte("ok"))
	})

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		logger.Error("error starting metrics server", "error", err)
		return
	}
	logger.Info("metrics server started", "address", addr)

	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			logger.Error("metrics server stopped", "error", err)
		}
	}()
}
