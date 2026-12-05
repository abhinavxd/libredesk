package totp

import (
	"encoding/base32"
	"strings"
	"testing"
	"time"
)

// RFC 6238 appendix B vectors (SHA1, secret "12345678901234567890"), last 6 digits.
func TestRFC6238Vectors(t *testing.T) {
	secret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString([]byte("12345678901234567890"))
	for unix, want := range map[int64]string{
		59:          "287082",
		1111111109:  "081804",
		1111111111:  "050471",
		1234567890:  "005924",
		2000000000:  "279037",
		20000000000: "353130",
	} {
		got, err := CodeAt(secret, Step(time.Unix(unix, 0)))
		if err != nil || got != want {
			t.Errorf("t=%d: got %s, %v; want %s", unix, got, err, want)
		}
	}
}

func TestValidateAcceptsDriftAndRefusesReuse(t *testing.T) {
	secret, err := NewSecret()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_700_000_000, 0)
	prev, _ := CodeAt(secret, Step(now)-1)
	if step, ok := Validate(secret, prev[:3]+" "+prev[3:], now, 0); !ok || step != Step(now)-1 {
		t.Fatal("a code from the previous step was refused")
	}
	if _, ok := Validate(secret, prev, now, Step(now)-1); ok {
		t.Fatal("a code was accepted twice")
	}
	old, _ := CodeAt(secret, Step(now)-3)
	if _, ok := Validate(secret, old, now, 0); ok {
		t.Fatal("a code from 90 seconds ago was accepted")
	}
	if _, ok := Validate(secret, "12345", now, 0); ok {
		t.Fatal("a short code was accepted")
	}
}

func TestURIAndIsCode(t *testing.T) {
	u := URI("Libredesk", "ana@example.com", "ABC")
	if !strings.HasPrefix(u, "otpauth://totp/Libredesk:ana@example.com?") || !strings.Contains(u, "secret=ABC") {
		t.Fatalf("uri = %s", u)
	}
	if !IsCode("123 456") || IsCode("abcd-efgh") || IsCode("1234567") {
		t.Fatal("IsCode")
	}
}
