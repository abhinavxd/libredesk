package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/abhinavxd/libredesk/internal/metrics"
	"github.com/getsentry/sentry-go"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/logf"
)

func metricValue(t *testing.T, line string) bool {
	t.Helper()
	var b bytes.Buffer
	metrics.Default.Write(&b)
	return strings.Contains(b.String(), line)
}

func withMockSentry(t *testing.T) *sentry.MockTransport {
	t.Helper()
	transport := &sentry.MockTransport{}
	if err := sentry.Init(sentry.ClientOptions{Dsn: "https://key@sentry.example.com/1", Transport: transport}); err != nil {
		t.Fatal(err)
	}
	errorTracking = true
	t.Cleanup(func() {
		errorTracking = false
		_ = sentry.Init(sentry.ClientOptions{})
	})
	return transport
}

func TestErrorLogsAreCountedAndReported(t *testing.T) {
	transport := withMockSentry(t)
	var out bytes.Buffer
	lo := newLogger(logf.Opts{Writer: &out, Level: logf.DebugLevel, EnableColor: true, DefaultFields: []any{"sc", "errtrack_test"}}, "errtrack_test")
	lo.Info("all good")
	lo.Error("error sending message", "conversation_id", 42, "error", "timeout")
	lo.Error("error sending message", "conversation_id", 43, "error", "timeout")

	if !strings.Contains(out.String(), "all good") {
		t.Fatal("log lines were not passed through")
	}
	if !metricValue(t, `libredesk_error_logs_total{component="errtrack_test"} 2`) {
		t.Fatal("error lines were not counted")
	}
	events := transport.Events()
	if len(events) != 2 {
		t.Fatalf("%d events", len(events))
	}
	ev := events[0]
	if ev.Message != "error sending message" || ev.Tags["component"] != "errtrack_test" {
		t.Fatalf("event %q %v", ev.Message, ev.Tags)
	}
	if ev.Contexts["log"]["conversation_id"] != "42" {
		t.Fatalf("log fields missing: %v", ev.Contexts["log"])
	}
	// The same error logged twice is one issue.
	if strings.Join(events[0].Fingerprint, "|") != strings.Join(events[1].Fingerprint, "|") {
		t.Fatalf("fingerprints differ: %v %v", events[0].Fingerprint, events[1].Fingerprint)
	}
}

func TestRecoverPanicAnswers500(t *testing.T) {
	transport := withMockSentry(t)
	var out bytes.Buffer
	lo := newLogger(logf.Opts{Writer: &out}, "http_test")
	h := recoverPanic(&lo, func(ctx *fasthttp.RequestCtx) {
		panic("boom")
	})
	var ctx fasthttp.RequestCtx
	ctx.Request.SetRequestURI("/api/v1/conversations/7f8c5a2e-1d2b-4c3d-9e8f-0a1b2c3d4e5f/messages/12")
	h(&ctx)
	if ctx.Response.StatusCode() != fasthttp.StatusInternalServerError {
		t.Fatalf("HTTP %d", ctx.Response.StatusCode())
	}
	if !strings.Contains(out.String(), "panic serving request") {
		t.Fatal("panic was not logged")
	}
	if !metricValue(t, `libredesk_panics_total{source="http"}`) {
		t.Fatal("panic was not counted")
	}
	var found bool
	for _, ev := range transport.Events() {
		if ev.Tags["path"] == "/api/v1/conversations/{uuid}/messages/{id}" && (len(ev.Exception) > 0 || strings.Contains(ev.Message, "boom")) {
			found = true
		}
	}
	if !found {
		t.Fatal("panic was not reported with its route")
	}
}

func TestRouteName(t *testing.T) {
	for in, want := range map[string]string{
		"/api/v1/inboxes/12/reconnect": "/api/v1/inboxes/{id}/reconnect",
		"/api/v1/teams/3/4":            "/api/v1/teams/{id}/{id}",
		"/api/v1/reports/overview":     "/api/v1/reports/overview",
	} {
		if got := routeName(in); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
}
