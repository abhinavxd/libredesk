package main

import (
	"strings"
	"testing"

	"github.com/abhinavxd/libredesk/internal/ratelimit"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

func TestWidgetCORS(t *testing.T) {
	const (
		origin   = "https://app.example.com:8443"
		settings = "/api/v1/widget/chat/settings"
		headers  = "Authorization, Content-Type, X-Libredesk-Inbox-ID, X-Libredesk-Visitor-Token"
	)
	app := newValidatorTestApp(t)
	app.rateLimit = ratelimit.New(nil /** redisClient **/, app.lo, app.clientIPHeader)
	g := fastglue.NewGlue()
	g.SetContext(app)
	initHandlers(g, nil /** hub **/)

	request := func(method, path, from string, preflight bool) *fasthttp.Response {
		ctx := &fasthttp.RequestCtx{}
		ctx.Request.SetRequestURI(path)
		if preflight {
			ctx.Request.Header.SetMethod("OPTIONS")
			ctx.Request.Header.Set("Access-Control-Request-Method", method)
			ctx.Request.Header.Set("Access-Control-Request-Headers", strings.ToLower(headers))
		} else {
			ctx.Request.Header.SetMethod(method)
		}
		if from != "" {
			ctx.Request.Header.Set("Origin", from)
		}
		g.Handler()(ctx)
		return &ctx.Response
	}

	checkDenied := func(path, from string) {
		t.Helper()
		for _, preflight := range []bool{true, false} {
			resp := request("GET", path, from, preflight)
			if got := resp.Header.Peek("Access-Control-Allow-Origin"); len(got) != 0 {
				t.Errorf("%s from %q allowed origin %q (preflight=%t)", path, from, got, preflight)
			}
		}
	}

	checkDenied(settings, origin)
	app.widgetOrigins = []string{"https://other.example.com", origin}
	for _, from := range []string{"", "null", "https://app.example.com", "http://app.example.com:8443", "https://app.example.com.evil.test:8443"} {
		checkDenied(settings, from)
	}
	for _, path := range []string{"/api/v1/users/me", "/api/v1/widget/unknown", "/api/v1/csat/123/other", "/uploads/123"} {
		resp := request("GET", path, origin, true /** preflight **/)
		if got := resp.Header.Peek("Access-Control-Allow-Origin"); len(got) != 0 {
			t.Errorf("unexpected CORS on %s", path)
		}
	}

	for _, tc := range []struct{ method, path string }{
		{"GET", settings},
		{"GET", "/api/v1/widget/chat/help"},
		{"GET", "/api/v1/widget/chat/help/search"},
		{"GET", "/api/v1/widget/chat/help/articles/example"},
		{"GET", "/api/v1/widget/chat/auth/me"},
		{"GET", "/api/v1/widget/chat/conversations"},
		{"GET", "/api/v1/widget/chat/conversations/123"},
		{"GET", "/api/v1/widget/chat/conversations/123/transcript"},
		{"POST", "/api/v1/widget/chat/auth/exchange"},
		{"POST", "/api/v1/widget/chat/campaigns/next"},
		{"POST", "/api/v1/widget/chat/campaigns/event"},
		{"POST", "/api/v1/widget/chat/conversations/init"},
		{"POST", "/api/v1/widget/chat/conversations/123/message"},
		{"POST", "/api/v1/widget/chat/conversations/123/update-last-seen"},
		{"POST", "/api/v1/widget/chat/conversations/123/handoff-form"},
		{"POST", "/api/v1/widget/media/upload"},
		{"POST", "/api/v1/csat/123/response"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			resp := request(tc.method, tc.path, origin, true /** preflight **/)
			if resp.StatusCode() != fasthttp.StatusNoContent {
				t.Fatalf("preflight status = %d", resp.StatusCode())
			}
			if got := string(resp.Header.Peek("Access-Control-Allow-Methods")); got != tc.method {
				t.Errorf("allowed methods = %q, want %q", got, tc.method)
			}
			if got := string(resp.Header.Peek("Access-Control-Allow-Headers")); got != headers {
				t.Errorf("allowed headers = %q", got)
			}

			// Omit the inbox ID or survey body to test CORS on validation errors.
			actual := request(tc.method, tc.path, origin, false /** preflight **/)
			if actual.StatusCode() != fasthttp.StatusBadRequest {
				t.Fatalf("request status = %d", actual.StatusCode())
			}
			if got := string(actual.Header.Peek("Access-Control-Expose-Headers")); !strings.Contains(got, "Content-Disposition") {
				t.Errorf("transcript filename unavailable with exposed headers %q", got)
			}
			for _, res := range []*fasthttp.Response{resp, actual} {
				if got := string(res.Header.Peek("Access-Control-Allow-Origin")); got != origin {
					t.Errorf("allowed origin = %q, want %q", got, origin)
				}
				if got := string(res.Header.Peek("Vary")); got != "Origin" {
					t.Errorf("Vary = %q", got)
				}
				if len(res.Header.Peek("Access-Control-Allow-Credentials")) != 0 {
					t.Error("widget requests should not allow cookies")
				}
			}
		})
	}
}
