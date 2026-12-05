package meta

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/abhinavxd/libredesk/internal/attachment"
	"github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/zerodha/logf"
)

type sent struct {
	path, auth, contentType string
	fields                  map[string]string
	json                    map[string]any
	file                    []byte
}

func fakeGraph(t *testing.T, fail func(n int) (int, string)) (*httptest.Server, *[]sent) {
	t.Helper()
	var (
		mu  sync.Mutex
		got []sent
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		s := sent{path: r.URL.Path, auth: r.Header.Get("Authorization"), contentType: r.Header.Get("Content-Type"), fields: map[string]string{}}
		if strings.HasPrefix(s.contentType, "multipart/") {
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				t.Errorf("multipart: %v", err)
			}
			for k, v := range r.MultipartForm.Value {
				s.fields[k] = v[0]
			}
			if f, _, err := r.FormFile("filedata"); err == nil {
				s.file, _ = io.ReadAll(f)
			}
		} else {
			_ = json.NewDecoder(r.Body).Decode(&s.json)
		}
		got = append(got, s)
		if fail != nil {
			if code, body := fail(len(got)); code != 0 {
				w.WriteHeader(code)
				_, _ = w.Write([]byte(body))
				return
			}
		}
		_, _ = w.Write([]byte(`{"recipient_id":"u1","message_id":"m.1"}`))
	}))
	t.Cleanup(srv.Close)
	return srv, &got
}

func newInbox(t *testing.T, channel, apiURL string, auth func(int, bool)) *Inbox {
	t.Helper()
	lo := logf.New(logf.Opts{Level: logf.FatalLevel})
	inb, err := New(Opts{
		ID: 3, Name: "Shop", Channel: channel, Lo: &lo, Client: NewClient(apiURL),
		Config:     Config{PageID: "page1", AccessToken: "tok", AppSecret: "sec"},
		SignedURL:  func(uuid string) string { return "https://desk.example.com/uploads/" + uuid + "?sig=x" },
		AuthStatus: auth,
	})
	if err != nil {
		t.Fatal(err)
	}
	return inb
}

func TestMessengerSendsTextAndUploadsFiles(t *testing.T) {
	srv, got := fakeGraph(t, nil)
	msg := models.OutboundMessage{
		To: []string{"u1"}, ContentType: models.ContentTypeHTML, Content: "<p>Hola <strong>Ana</strong></p>",
		Attachments: attachment.Attachments{{Name: "factura.pdf", ContentType: "application/pdf", Content: []byte("%PDF"), UUID: "a1"}},
	}
	if err := newInbox(t, ChannelMessenger, srv.URL, nil).Send(msg); err != nil {
		t.Fatal(err)
	}
	if len(*got) != 2 {
		t.Fatalf("%d calls", len(*got))
	}
	text, file := (*got)[0], (*got)[1]
	if text.path != "/"+APIVersion+"/page1/messages" || text.auth != "Bearer tok" {
		t.Fatalf("text call %+v", text)
	}
	if text.json["messaging_type"] != "RESPONSE" || text.json["message"].(map[string]any)["text"] != "Hola *Ana*" {
		t.Fatalf("text body %v", text.json)
	}
	if !strings.Contains(file.fields["message"], `"type":"file"`) || string(file.file) != "%PDF" || !strings.Contains(file.fields["recipient"], `"u1"`) {
		t.Fatalf("file call %+v", file)
	}
}

func TestInstagramSendsFilesByURLAndSplitsLongText(t *testing.T) {
	srv, got := fakeGraph(t, nil)
	inb := newInbox(t, ChannelInstagram, srv.URL, nil)
	inb.cfg.HumanAgentTag = true
	long := strings.Repeat("palabra ", 200) // 1600 bytes
	msg := models.OutboundMessage{To: []string{"ig1"}, TextContent: long, Content: long,
		Attachments: attachment.Attachments{{Name: "a.png", ContentType: "image/png", Content: []byte("png"), UUID: "u-9"}}}
	if err := inb.Send(msg); err != nil {
		t.Fatal(err)
	}
	if len(*got) != 3 {
		t.Fatalf("%d calls", len(*got))
	}
	for _, c := range (*got)[:2] {
		text := c.json["message"].(map[string]any)["text"].(string)
		if len(text) > maxInstagramText || c.json["tag"] != "HUMAN_AGENT" || c.json["messaging_type"] != "MESSAGE_TAG" {
			t.Fatalf("chunk %d bytes %v", len(text), c.json)
		}
	}
	att := (*got)[2].json["message"].(map[string]any)["attachment"].(map[string]any)
	if att["type"] != "image" || att["payload"].(map[string]any)["url"] != "https://desk.example.com/uploads/u-9?sig=x" {
		t.Fatalf("attachment %v", att)
	}
}

func TestSendErrorsAreClassified(t *testing.T) {
	for _, tc := range []struct {
		code      int
		body      string
		transient bool
		auth      bool
	}{
		{500, `{"error":{"message":"boom","code":2}}`, true, false},
		{400, `{"error":{"message":"rate","code":613}}`, true, false},
		{400, `{"error":{"message":"later","code":100,"is_transient":true}}`, true, false},
		{400, `{"error":{"message":"window","code":10,"error_subcode":2018278}}`, false, false},
		{401, `{"error":{"message":"expired","code":190}}`, false, true},
		{502, `bad gateway`, true, false},
	} {
		srv, _ := fakeGraph(t, func(int) (int, string) { return tc.code, tc.body })
		var authOK *bool
		inb := newInbox(t, ChannelMessenger, srv.URL, func(_ int, ok bool) { authOK = &ok })
		err := inb.Send(models.OutboundMessage{To: []string{"u1"}, TextContent: "hi"})
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Transient() != tc.transient {
			t.Errorf("%s: err %v", tc.body, err)
		}
		if tc.auth && (authOK == nil || *authOK) {
			t.Errorf("%s: token not reported as rejected", tc.body)
		}
	}
	if err := newInbox(t, ChannelMessenger, "http://127.0.0.1:1", nil).Send(models.OutboundMessage{TextContent: "x"}); err == nil {
		t.Error("a reply without recipient was sent")
	}
}

func TestSplitTextKeepsRunesWhole(t *testing.T) {
	s := strings.Repeat("ñ", 700) // 1400 bytes
	parts := splitText(s, maxInstagramText)
	if len(parts) != 2 || strings.Join(parts, "") != s {
		t.Fatalf("got %d parts", len(parts))
	}
	for _, p := range parts {
		if len(p) > maxInstagramText || !strings.HasPrefix(p, "ñ") {
			t.Fatalf("bad part of %d bytes", len(p))
		}
	}
	if got := splitText("uno\ndos", 5); len(got) != 2 || got[0] != "uno" || got[1] != "dos" {
		t.Fatalf("got %q", got)
	}
	if splitText("", 10) != nil {
		t.Fatal("empty text gave parts")
	}
}

func TestVerifySignature(t *testing.T) {
	body := []byte(`{"object":"page"}`)
	mac := hmac.New(sha256.New, []byte("sec"))
	mac.Write(body)
	sig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if !VerifySignature(body, sig, "sec") {
		t.Fatal("valid signature rejected")
	}
	for _, bad := range []struct{ sig, secret string }{{sig, "other"}, {"sha256=zz", "sec"}, {"", "sec"}, {sig, ""}} {
		if VerifySignature(body, bad.sig, bad.secret) {
			t.Errorf("accepted %q with %q", bad.sig, bad.secret)
		}
	}
}

func TestNewNeedsAPageAndToken(t *testing.T) {
	if _, err := New(Opts{Channel: ChannelMessenger}); err == nil {
		t.Error("an inbox without credentials was created")
	}
	if _, err := New(Opts{Channel: "sms", Config: Config{PageID: "p", AccessToken: "t"}}); err == nil {
		t.Error("an unknown channel was accepted")
	}
	if ChannelForObject("instagram") != ChannelInstagram || ChannelForObject("page") != ChannelMessenger || ChannelForObject("user") != "" {
		t.Error("objects mapped wrong")
	}
}

func TestAttachmentDownloadOnlyFromMetaCDN(t *testing.T) {
	c := NewClient("")
	for host, want := range map[string]bool{
		"lookaside.fbsbx.com":              true,
		"scontent.xx.fbcdn.net":            true,
		"scontent-mad1-1.cdninstagram.com": true,
		"fbsbx.com.evil.example":           false,
		"evilfbcdn.net":                    false,
		"169.254.169.254":                  false,
		"localhost":                        false,
		"":                                 false,
	} {
		if got := c.isAttachmentHost(host); got != want {
			t.Errorf("%q: got %v, want %v", host, got, want)
		}
	}
	if _, _, err := c.Download(context.Background(), "http://169.254.169.254/latest/meta-data/", 1024); err == nil {
		t.Fatal("a non-Meta host must be refused")
	}

	// A test server standing in for Meta serves the attachments itself.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Write([]byte("png"))
	}))
	defer srv.Close()
	body, ct, err := NewClient(srv.URL).Download(context.Background(), srv.URL+"/file.png", 1024)
	if err != nil || string(body) != "png" || ct != "image/png" {
		t.Fatalf("test server download: %q %q %v", body, ct, err)
	}
}
