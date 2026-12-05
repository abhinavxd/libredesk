package metrics

import (
	"runtime"
	"time"
)

// Application metrics shared by the internal packages. Gauges that read live state
// (queue depths, connected clients) are registered at start up with NewGaugeFunc.
var (
	WebhookDeliveries = Default.NewCounter("libredesk_webhook_deliveries_total",
		"Webhook delivery attempts by result (delivered, retry, failed, cancelled).", "result")

	OutgoingMessages = Default.NewCounter("libredesk_outgoing_messages_total",
		"Outgoing message send attempts by channel and result (sent, retry, failed).", "channel", "result")

	OutgoingSendSeconds = Default.NewHistogram("libredesk_outgoing_message_send_seconds",
		"Time spent handing an outgoing message to its channel.", nil, "channel")

	IncomingMessages = Default.NewCounter("libredesk_incoming_messages_total",
		"Incoming messages stored, by channel.", "channel")

	HTTPRequests = Default.NewCounter("libredesk_http_requests_total",
		"HTTP requests served, by method and status class (2xx, 4xx, 5xx).", "method", "status")

	HTTPRequestSeconds = Default.NewHistogram("libredesk_http_request_seconds",
		"HTTP request handling time.", nil)

	LoginFailures = Default.NewCounter("libredesk_login_failures_total",
		"Failed sign-in attempts, by step (password, two_factor), and attempts refused because the account was locked (locked).", "step")

	ScheduledJobRuns = Default.NewCounter("libredesk_scheduled_job_runs_total",
		"Runs of periodic background jobs, by job and result (ran, skipped, failed).", "job", "result")
)

var startedAt = time.Now()

func init() {
	Default.NewGaugeFunc("libredesk_uptime_seconds", "Seconds since the process started.", func() float64 {
		return time.Since(startedAt).Seconds()
	})
	Default.NewGaugeFunc("libredesk_go_goroutines", "Number of goroutines.", func() float64 {
		return float64(runtime.NumGoroutine())
	})
	Default.NewGaugeVecFunc("libredesk_go_memory_bytes", "Go runtime memory statistics.", []string{"kind"}, func() []Sample {
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		return []Sample{
			{LabelValues: []string{"heap_alloc"}, Value: float64(ms.HeapAlloc)},
			{LabelValues: []string{"heap_inuse"}, Value: float64(ms.HeapInuse)},
			{LabelValues: []string{"sys"}, Value: float64(ms.Sys)},
		}
	})
}

// StatusClass maps an HTTP status code to its class label, such as "2xx".
func StatusClass(code int) string {
	switch {
	case code >= 500:
		return "5xx"
	case code >= 400:
		return "4xx"
	case code >= 300:
		return "3xx"
	case code >= 200:
		return "2xx"
	}
	return "1xx"
}
