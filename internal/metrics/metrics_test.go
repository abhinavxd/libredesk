package metrics

import (
	"strings"
	"testing"
)

func render(r *Registry) string {
	var b strings.Builder
	r.Write(&b)
	return b.String()
}

func TestCounterRendersEachLabelSet(t *testing.T) {
	r := NewRegistry()
	c := r.NewCounter("test_total", "A test counter.", "channel", "result")
	c.Inc("email", "sent")
	c.Add(2, "email", "sent")
	c.Inc("telegram", "failed")
	c.Add(-5, "telegram", "failed")

	out := render(r)
	for _, want := range []string{
		"# HELP test_total A test counter.",
		"# TYPE test_total counter",
		`test_total{channel="email",result="sent"} 3`,
		`test_total{channel="telegram",result="failed"} 1`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestUnlabelledCounterStartsAtZero(t *testing.T) {
	r := NewRegistry()
	r.NewCounter("idle_total", "Never incremented.")
	if out := render(r); !strings.Contains(out, "idle_total 0\n") {
		t.Fatalf("unlabelled counter is not rendered as 0:\n%s", out)
	}
}

func TestLabelValuesAreEscaped(t *testing.T) {
	r := NewRegistry()
	g := r.NewGauge("g", "Gauge.", "name")
	g.Set(1.5, "a\"b\\c\nd")
	if out := render(r); !strings.Contains(out, `g{name="a\"b\\c\nd"} 1.5`) {
		t.Fatalf("label is not escaped:\n%s", out)
	}
}

func TestHistogramBucketsAreCumulative(t *testing.T) {
	r := NewRegistry()
	h := r.NewHistogram("lat_seconds", "Latency.", []float64{1, 0.1}, "op")
	h.Observe(0.05, "send")
	h.Observe(0.5, "send")
	h.Observe(5, "send")

	out := render(r)
	for _, want := range []string{
		`lat_seconds_bucket{op="send",le="0.1"} 1`,
		`lat_seconds_bucket{op="send",le="1"} 2`,
		`lat_seconds_bucket{op="send",le="+Inf"} 3`,
		`lat_seconds_sum{op="send"} 5.55`,
		`lat_seconds_count{op="send"} 3`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestGaugeFuncIsReadOnScrape(t *testing.T) {
	r := NewRegistry()
	n := 1.0
	r.NewGaugeFunc("depth", "Queue depth.", func() float64 { return n })
	n = 7
	if out := render(r); !strings.Contains(out, "depth 7\n") {
		t.Fatalf("gauge func not evaluated at scrape time:\n%s", out)
	}
}

func TestDuplicateRegistrationPanics(t *testing.T) {
	r := NewRegistry()
	r.NewCounter("dup_total", "x")
	defer func() {
		if recover() == nil {
			t.Fatal("registering a duplicate name did not panic")
		}
	}()
	r.NewGauge("dup_total", "y")
}

func TestStatusClass(t *testing.T) {
	for code, want := range map[int]string{200: "2xx", 204: "2xx", 302: "3xx", 404: "4xx", 503: "5xx"} {
		if got := StatusClass(code); got != want {
			t.Errorf("StatusClass(%d) = %s, want %s", code, got, want)
		}
	}
}
