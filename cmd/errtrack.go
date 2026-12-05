package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"regexp"
	"runtime/debug"
	"strings"
	"time"

	"github.com/abhinavxd/libredesk/internal/metrics"
	"github.com/getsentry/sentry-go"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/logf"
)

var (
	errorLogs = metrics.Default.NewCounter("libredesk_error_logs_total",
		"Log lines at error level or above, by component.", "component")
	panics = metrics.Default.NewCounter("libredesk_panics_total",
		"Panics recovered, by source.", "source")

	// errorTracking is true when errors are sent to Sentry (or a compatible service such as GlitchTip).
	errorTracking bool
)

// initErrorTracking sets up Sentry when app.error_tracking.dsn is set. Error logs and recovered
// panics are then reported, and with traces_sample_rate > 0 a share of HTTP requests too.
func initErrorTracking() {
	dsn := ko.String("app.error_tracking.dsn")
	if dsn == "" {
		return
	}
	env := ko.String("app.error_tracking.environment")
	if env == "" {
		env = ko.String("app.env")
	}
	err := sentry.Init(sentry.ClientOptions{
		Dsn:              dsn,
		Environment:      env,
		Release:          "libredesk@" + versionString,
		SampleRate:       1,
		EnableTracing:    ko.Float64("app.error_tracking.traces_sample_rate") > 0,
		TracesSampleRate: ko.Float64("app.error_tracking.traces_sample_rate"),
		// Request bodies, cookies and headers can hold personal data and secrets: the SDK does not
		// collect personal data by default, and BeforeSend drops the request details anyway.
		BeforeSend: func(event *sentry.Event, _ *sentry.EventHint) *sentry.Event {
			if event.Request != nil {
				event.Request.Cookies = ""
				event.Request.Headers = nil
				event.Request.Data = ""
			}
			return event
		},
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "error initializing error tracking: %v\n", err)
		return
	}
	errorTracking = true
}

// flushErrorTracking sends what is still buffered before the process exits.
func flushErrorTracking() {
	if errorTracking {
		sentry.Flush(3 * time.Second)
	}
}

// errorLogWriter passes log lines through to w and counts those at error level, reporting them
// to Sentry when it is on.
type errorLogWriter struct {
	w         io.Writer
	component string
}

var (
	ansiEscape   = regexp.MustCompile(`\x1b\[[0-9;]*m`)
	logfmtField  = regexp.MustCompile(`(\w+)=("(?:[^"\\]|\\.)*"|\S+)`)
	errorLevelRe = regexp.MustCompile(`level=(error|fatal)\b`)
)

func (e errorLogWriter) Write(p []byte) (int, error) {
	n, err := e.w.Write(p)
	line := p
	if bytes.IndexByte(line, 0x1b) >= 0 {
		line = ansiEscape.ReplaceAll(line, nil)
	}
	if errorLevelRe.Match(line) {
		errorLogs.Inc(e.component)
		if errorTracking {
			reportErrorLog(e.component, string(line))
		}
	}
	return n, err
}

// reportErrorLog sends one error log line. Events are grouped by component, caller and message,
// so the same error logged many times is one issue.
func reportErrorLog(component, line string) {
	fields := map[string]string{}
	for _, m := range logfmtField.FindAllStringSubmatch(line, -1) {
		fields[m[1]] = strings.Trim(m[2], `"`)
	}
	msg := fields["message"]
	if msg == "" {
		msg = strings.TrimSpace(line)
	}
	sentry.WithScope(func(scope *sentry.Scope) {
		scope.SetLevel(sentry.LevelError)
		scope.SetTag("component", component)
		scope.SetFingerprint([]string{component, fields["caller"], msg})
		extra := map[string]any{}
		for k, v := range fields {
			switch k {
			case "message", "timestamp", "level":
			default:
				extra[k] = v
			}
		}
		scope.SetContext("log", extra)
		sentry.CaptureMessage(msg)
	})
}

// newLogger is logf.New writing through errorLogWriter.
func newLogger(opts logf.Opts, component string) logf.Logger {
	if opts.Writer == nil {
		opts.Writer = os.Stderr
	}
	opts.Writer = errorLogWriter{w: opts.Writer, component: component}
	return logf.New(opts)
}

// recoverPanic keeps a panicking handler from taking the whole process down: the request gets a
// 500, the panic is logged with its stack, counted and reported. With tracing on, it also records
// the request as a transaction.
func recoverPanic(lo *logf.Logger, next fasthttp.RequestHandler) fasthttp.RequestHandler {
	return func(ctx *fasthttp.RequestCtx) {
		var tx *sentry.Span
		if errorTracking && sentry.CurrentHub().Client().Options().EnableTracing {
			tx = sentry.StartTransaction(ctx, string(ctx.Method())+" "+routeName(string(ctx.Path())),
				sentry.WithOpName("http.server"), sentry.WithTransactionSource(sentry.SourceRoute),
				sentry.ContinueFromHeaders(string(ctx.Request.Header.Peek(sentry.SentryTraceHeader)), string(ctx.Request.Header.Peek(sentry.SentryBaggageHeader))))
		}
		defer func() {
			if rec := recover(); rec != nil {
				panics.Inc("http")
				stack := debug.Stack()
				lo.Error("panic serving request", "method", string(ctx.Method()), "path", string(ctx.Path()), "panic", fmt.Sprint(rec), "stack", string(stack))
				if errorTracking {
					hub := sentry.CurrentHub().Clone()
					hub.Scope().SetTag("path", routeName(string(ctx.Path())))
					hub.Recover(rec)
				}
				ctx.ResetBody()
				ctx.Response.Header.SetContentType("application/json")
				ctx.SetStatusCode(fasthttp.StatusInternalServerError)
				ctx.SetBodyString(`{"status":"error","message":"Internal server error"}`)
			}
			if tx != nil {
				tx.Status = sentry.HTTPtoSpanStatus(ctx.Response.StatusCode())
				tx.Finish()
			}
		}()
		next(ctx)
	}
}

var (
	routeUUID = regexp.MustCompile(`[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`)
	routeNum  = regexp.MustCompile(`/\d+(/|$)`)
)

// routeName replaces ids in a path so transactions of the same route group together.
func routeName(path string) string {
	path = routeUUID.ReplaceAllString(path, "{uuid}")
	for routeNum.MatchString(path) {
		path = routeNum.ReplaceAllString(path, "/{id}$1")
	}
	return path
}
