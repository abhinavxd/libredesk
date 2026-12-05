package apichannel

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/abhinavxd/libredesk/internal/attachment"
	"github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/zerodha/logf"
)

func newTestInbox(url string) *API {
	lo := logf.New(logf.Opts{Level: logf.FatalLevel})
	return New(Opts{ID: 7, Name: "Shop", Config: Config{WebhookURL: url, WebhookSecret: "s3cret"}, Lo: &lo})
}

func TestSendDeliversASignedReply(t *testing.T) {
	var got Payload
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Header.Get("X-Libredesk-Signature") != Sign(body, "s3cret") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.Unmarshal(body, &got)
	}))
	defer srv.Close()

	err := newTestInbox(srv.URL).Send(models.OutboundMessage{
		UUID: "m-1", ConversationUUID: "c-1", Content: "<p>Hi</p>", TextContent: "Hi",
		To:          []string{IdentityPrefix(7) + "cust:42"},
		Attachments: attachment.Attachments{{Name: "a.txt", ContentType: "text/plain", Content: []byte("hello")}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Event != EventMessageCreated || got.InboxID != 7 || got.Contact.Identifier != "cust:42" || got.Conversation.UUID != "c-1" {
		t.Fatalf("payload %+v", got)
	}
	if got.Message.TextContent != "Hi" || len(got.Message.Attachments) != 1 {
		t.Fatalf("message %+v", got.Message)
	}
	if data, _ := base64.StdEncoding.DecodeString(got.Message.Attachments[0].Data); string(data) != "hello" {
		t.Fatalf("attachment %q", data)
	}
}

func TestSendFailsSoTheReplyIsRetried(t *testing.T) {
	status := http.StatusServiceUnavailable
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(status)
	}))
	defer srv.Close()
	msg := models.OutboundMessage{UUID: "m", To: []string{"7:x"}}
	for _, tc := range []struct {
		status    int
		transient bool
	}{{503, true}, {500, true}, {429, true}, {408, true}, {400, false}, {404, false}, {302, false}} {
		status = tc.status
		err := newTestInbox(srv.URL).Send(msg)
		var we *WebhookError
		if !errors.As(err, &we) {
			t.Fatalf("HTTP %d: got %v", tc.status, err)
		}
		if we.Transient() != tc.transient || we.RetryAfterDuration() != 30*time.Second {
			t.Errorf("HTTP %d: transient %v retry after %s", tc.status, we.Transient(), we.RetryAfterDuration())
		}
	}
	if err := newTestInbox(srv.URL).Send(models.OutboundMessage{UUID: "m"}); err == nil {
		t.Fatal("a reply without a contact identifier was sent")
	}
	// Without a webhook, replies are only stored.
	if err := newTestInbox("").Send(msg); err != nil {
		t.Fatal(err)
	}
}

func TestValidateWebhookURL(t *testing.T) {
	for u, ok := range map[string]bool{"": true, "https://x.example/hook": true, "http://10.0.0.1:8080/a": true, "ftp://x": false, "https://": false, "nope": false} {
		if ValidateWebhookURL(u) != ok {
			t.Errorf("%q: want %v", u, ok)
		}
	}
}
