package meta

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/abhinavxd/libredesk/internal/ssrf"
)

const (
	// DefaultAPIURL is Meta's Graph API.
	DefaultAPIURL = "https://graph.facebook.com"
	// APIVersion is the Graph API version used for every call.
	APIVersion = "v21.0"
	// MaxDownloadBytes caps a customer's attachment download.
	MaxDownloadBytes = 25 * 1024 * 1024
)

// ErrTooLarge is returned when an attachment exceeds the download cap.
var ErrTooLarge = errors.New("meta attachment too large")

// APIError is an error reply from the Graph API.
type APIError struct {
	StatusCode  int
	Code        int    `json:"code"`
	Subcode     int    `json:"error_subcode"`
	Message     string `json:"message"`
	Type        string `json:"type"`
	IsTransient bool   `json:"is_transient"`
	RetryAfter  time.Duration
}

func (e *APIError) Error() string {
	if e.Subcode != 0 {
		return fmt.Sprintf("meta api error %d/%d: %s", e.Code, e.Subcode, e.Message)
	}
	return fmt.Sprintf("meta api error %d: %s", e.Code, e.Message)
}

// Transient reports whether Meta may accept the same call later: server errors, temporary
// failures and rate limits.
func (e *APIError) Transient() bool {
	if e.IsTransient || e.StatusCode == http.StatusTooManyRequests || e.StatusCode >= http.StatusInternalServerError {
		return true
	}
	switch e.Code {
	case 1, 2, 4, 17, 32, 341, 613:
		return true
	}
	return false
}

// RetryAfterDuration is the wait Meta asked for, or zero.
func (e *APIError) RetryAfterDuration() time.Duration { return e.RetryAfter }

// IsAuthError reports whether the page token was rejected (expired, revoked or wrong).
func (e *APIError) IsAuthError() bool { return e.Code == 190 || e.Code == 102 }

// IsOutsideWindow reports whether the reply came too late for Meta's messaging window.
func (e *APIError) IsOutsideWindow() bool { return e.Code == 10 && e.Subcode == 2018278 }

// metaCDNSuffixes are the hosts Meta serves customers' attachments from. Webhooks are signed,
// but a leaked app secret must not let anyone make Libredesk fetch arbitrary URLs.
var metaCDNSuffixes = []string{".fbsbx.com", ".fbcdn.net", ".facebook.com", ".cdninstagram.com", ".instagram.com"}

// Client calls the Graph API.
type Client struct {
	baseURL string
	http    *http.Client
	// download fetches attachments: never private or reserved addresses.
	download *http.Client
	// testHost is the host of an overridden API URL, whose attachments are also accepted.
	testHost string
}

// NewClient returns a Graph API client. apiURL may be empty for Meta's API.
func NewClient(apiURL string) *Client {
	c := &Client{
		// Per-request deadlines come from contexts; this only guards stuck connections.
		http: &http.Client{Timeout: 3 * time.Minute},
	}
	if apiURL == "" || apiURL == DefaultAPIURL {
		apiURL = DefaultAPIURL
		c.download = &http.Client{
			Timeout:   3 * time.Minute,
			Transport: ssrf.NewTransport(ssrf.NewControl(true, nil, nil), 10*time.Second),
		}
	} else if u, err := url.Parse(apiURL); err == nil {
		// A test server stands in for Meta and serves the attachments itself.
		c.testHost = u.Hostname()
		c.download = c.http
	}
	c.baseURL = strings.TrimRight(apiURL, "/") + "/" + APIVersion
	if c.download == nil {
		c.download = c.http
	}
	return c
}

// call sends a request with the page token in the Authorization header, so it never ends up in
// logged URLs, and decodes the reply into out.
func (c *Client) call(ctx context.Context, method, path, token string, query url.Values, body io.Reader, contentType string, out any) error {
	u := c.baseURL + "/" + strings.TrimLeft(path, "/")
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var envelope struct {
			Error *APIError `json:"error"`
		}
		apiErr := &APIError{}
		if json.Unmarshal(raw, &envelope) == nil && envelope.Error != nil {
			apiErr = envelope.Error
		} else {
			apiErr.Message = strings.TrimSpace(string(raw))
			if len(apiErr.Message) > 200 {
				apiErr.Message = apiErr.Message[:200]
			}
		}
		apiErr.StatusCode = resp.StatusCode
		if n, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && n > 0 {
			apiErr.RetryAfter = min(time.Duration(n)*time.Second, time.Hour)
		}
		return apiErr
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(raw, out)
}

// Page is a Facebook page and the Instagram account linked to it.
type Page struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Instagram *struct {
		ID       string `json:"id"`
		Username string `json:"username"`
	} `json:"instagram_business_account"`
}

// Page fetches a page with its token, which also checks the token.
func (c *Client) Page(ctx context.Context, token, pageID string) (Page, error) {
	var p Page
	q := url.Values{"fields": {"id,name,instagram_business_account{id,username}"}}
	err := c.call(ctx, http.MethodGet, url.PathEscape(pageID), token, q, nil, "", &p)
	return p, err
}

// Subscribe subscribes the app to the page's messaging events.
func (c *Client) Subscribe(ctx context.Context, token, pageID string) error {
	q := url.Values{"subscribed_fields": {"messages,messaging_postbacks"}}
	return c.call(ctx, http.MethodPost, url.PathEscape(pageID)+"/subscribed_apps", token, q, nil, "", nil)
}

// Profile is what Meta shares about the person writing to the page.
type Profile struct {
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Name      string `json:"name"`
	Username  string `json:"username"`
}

// Profile fetches the name of a Messenger or Instagram user by their page-scoped id.
func (c *Client) Profile(ctx context.Context, channel, token, userID string) (Profile, error) {
	fields := "first_name,last_name"
	if channel == ChannelInstagram {
		fields = "name,username"
	}
	var p Profile
	err := c.call(ctx, http.MethodGet, url.PathEscape(userID), token, url.Values{"fields": {fields}}, nil, "", &p)
	return p, err
}

type sendResult struct {
	MessageID string `json:"message_id"`
}

// sendParams are the fields every Send API call carries.
func sendParams(recipient string, humanAgent bool) map[string]any {
	p := map[string]any{"recipient": map[string]string{"id": recipient}, "messaging_type": "RESPONSE"}
	if humanAgent {
		p["messaging_type"] = "MESSAGE_TAG"
		p["tag"] = "HUMAN_AGENT"
	}
	return p
}

// SendText sends a text message from the page.
func (c *Client) SendText(ctx context.Context, token, pageID, recipient, text string, humanAgent bool) (string, error) {
	p := sendParams(recipient, humanAgent)
	p["message"] = map[string]string{"text": text}
	return c.send(ctx, token, pageID, p)
}

// SendAttachmentURL sends a file Meta downloads from a public URL.
func (c *Client) SendAttachmentURL(ctx context.Context, token, pageID, recipient, kind, fileURL string, humanAgent bool) (string, error) {
	p := sendParams(recipient, humanAgent)
	p["message"] = map[string]any{"attachment": map[string]any{"type": kind, "payload": map[string]any{"url": fileURL}}}
	return c.send(ctx, token, pageID, p)
}

func (c *Client) send(ctx context.Context, token, pageID string, p map[string]any) (string, error) {
	body, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	var res sendResult
	err = c.call(ctx, http.MethodPost, url.PathEscape(pageID)+"/messages", token, nil, bytes.NewReader(body), "application/json", &res)
	return res.MessageID, err
}

// SendAttachment uploads a file with the message (Messenger only).
func (c *Client) SendAttachment(ctx context.Context, token, pageID, recipient, kind, name, contentType string, data []byte, humanAgent bool) (string, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for k, v := range sendParams(recipient, humanAgent) {
		s, ok := v.(string)
		if !ok {
			b, err := json.Marshal(v)
			if err != nil {
				return "", err
			}
			s = string(b)
		}
		if err := w.WriteField(k, s); err != nil {
			return "", err
		}
	}
	msg, _ := json.Marshal(map[string]any{"attachment": map[string]any{"type": kind, "payload": map[string]any{"is_reusable": false}}})
	if err := w.WriteField("message", string(msg)); err != nil {
		return "", err
	}
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="filedata"; filename="%s"`, sanitizeFilename(name)))
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	h.Set("Content-Type", contentType)
	part, err := w.CreatePart(h)
	if err != nil {
		return "", err
	}
	if _, err := part.Write(data); err != nil {
		return "", err
	}
	if err := w.Close(); err != nil {
		return "", err
	}
	var res sendResult
	err = c.call(ctx, http.MethodPost, url.PathEscape(pageID)+"/messages", token, nil, &buf, w.FormDataContentType(), &res)
	return res.MessageID, err
}

// Download fetches a customer's attachment from Meta's CDN, up to limit bytes.
func (c *Client) Download(ctx context.Context, fileURL string, limit int64) ([]byte, string, error) {
	u, err := url.Parse(fileURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, "", fmt.Errorf("invalid attachment url")
	}
	if !c.isAttachmentHost(u.Hostname()) {
		return nil, "", fmt.Errorf("attachment host %q is not a Meta CDN", u.Hostname())
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, "", err
	}
	resp, err := c.download.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("downloading attachment: HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(body)) > limit {
		return nil, "", ErrTooLarge
	}
	return body, resp.Header.Get("Content-Type"), nil
}

// isAttachmentHost reports whether host is one of Meta's CDNs (or the test server standing in for Meta).
func (c *Client) isAttachmentHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "" {
		return false
	}
	if c.testHost != "" && host == c.testHost {
		return true
	}
	for _, suffix := range metaCDNSuffixes {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}

func sanitizeFilename(name string) string {
	name = strings.Map(func(r rune) rune {
		if r == '"' || r == '\\' || r == '\r' || r == '\n' {
			return '_'
		}
		return r
	}, name)
	if name == "" {
		return "file"
	}
	return name
}
