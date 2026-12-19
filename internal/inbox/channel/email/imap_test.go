package email

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"github.com/abhinavxd/libredesk/internal/attachment"
	"github.com/abhinavxd/libredesk/internal/conversation/models"
	imodels "github.com/abhinavxd/libredesk/internal/inbox/models"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
	"github.com/emersion/go-message/mail"
	"github.com/jhillyerd/enmime/v2"
	"github.com/stretchr/testify/require"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/logf"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
)

type fakeMessageStore struct {
	enqueued []models.IncomingMessage
}

type fakeUserStore struct {
	blocked map[string]bool
}

type failingFetchSession struct {
	imapserver.Session
	failEnvelope bool
}

func (f *fakeMessageStore) MessageExists(string) (bool, error) { return false, nil }

func (f *fakeMessageStore) EnqueueIncoming(m models.IncomingMessage) error {
	f.enqueued = append(f.enqueued, m)
	return nil
}

func (fakeUserStore) GetAgent(int, string) (umodels.User, error) { return umodels.User{}, nil }

func (fakeUserStore) GetChannelRecipientContext(context.Context, int, string, string) (string, error) {
	return "", nil
}

func (f fakeUserStore) IsEmailBlocked(email string) (bool, error) { return f.blocked[email], nil }

func (s *failingFetchSession) Fetch(w *imapserver.FetchWriter, numSet imap.NumSet, options *imap.FetchOptions) error {
	if options.Envelope == s.failEnvelope {
		return &imap.Error{Type: imap.StatusResponseTypeNo, Text: "forced fetch failure"}
	}
	return s.Session.Fetch(w, numSet, options)
}

func TestAliasVerificationRetriesAfterFailure(t *testing.T) {
	user := imapmemserver.NewUser("test", "" /* password */)
	require.NoError(t, user.Create("INBOX", nil /* options */))
	server := imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return imapmemserver.NewUserSession(user), &imapserver.GreetingData{PreAuth: true}, nil
		},
		Caps: imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapUIDPlus: {}},
	})
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { server.Close() })
	go server.Serve(listener)
	client, err := imapclient.DialInsecure(listener.Addr().String(), nil /* options */)
	require.NoError(t, err)
	t.Cleanup(func() { client.Close() })
	raw := "From: billing@example.com\r\nTo: support@example.com\r\n" +
		headerAliasVerification + ": test-token\r\n" +
		headerLibredeskLoopPrevention + ": inbox-uuid\r\n\r\nverification"
	appendCmd := client.Append("INBOX", int64(len(raw)), nil /* options */)
	_, err = io.WriteString(appendCmd, raw)
	require.NoError(t, err)
	require.NoError(t, appendCmd.Close())
	_, err = appendCmd.Wait()
	require.NoError(t, err)
	_, err = client.Select("INBOX", nil /* options */).Wait()
	require.NoError(t, err)

	logger := logf.New(logf.Opts{Writer: io.Discard})
	attempts := 0
	e := &Email{
		primary: "support@example.com",
		uuid:    "inbox-uuid",
		lo:      &logger,
		aliasVerificationCallback: func(ctx context.Context, token, from string) error {
			attempts++
			require.Equal(t, "test-token", token)
			require.Equal(t, "billing@example.com", from)
			if attempts == 1 {
				return errors.New("database unavailable")
			}
			return nil
		},
	}
	for _, remaining := range []int{1, 0} {
		results, err := client.Search(&imap.SearchCriteria{NotFlag: []imap.Flag{imap.FlagSeen, imap.FlagDeleted}}, nil /* options */).Wait()
		require.NoError(t, err)
		require.Len(t, results.AllSeqNums(), 1)
		require.NoError(t, e.fetchAndProcessMessages(t.Context(), client, results, e.id))
		results, err = client.Search(&imap.SearchCriteria{}, nil /* options */).Wait()
		require.NoError(t, err)
		require.Len(t, results.AllSeqNums(), remaining)
	}
	require.Equal(t, 2, attempts)
}

func TestMailboxCheckExpiresAliasVerificationsAfterCompletingFoundOnes(t *testing.T) {
	user := imapmemserver.NewUser("test", "secret")
	require.NoError(t, user.Create("INBOX", nil /* options */))
	mem := imapmemserver.New()
	mem.AddUser(user)
	server := imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return mem.NewSession(), nil, nil
		},
		Caps:         imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapUIDPlus: {}},
		InsecureAuth: true,
	})
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { server.Close() })
	go server.Serve(listener)
	client, err := imapclient.DialInsecure(listener.Addr().String(), nil /* options */)
	require.NoError(t, err)
	t.Cleanup(func() { client.Close() })
	require.NoError(t, client.Login("test", "secret").Wait())
	raw := "From: billing@example.com\r\nTo: support@example.com\r\n" +
		headerAliasVerification + ": test-token\r\n" +
		headerLibredeskLoopPrevention + ": inbox-uuid\r\n\r\nverification"
	appendCmd := client.Append("INBOX", int64(len(raw)), nil /* options */)
	_, err = io.WriteString(appendCmd, raw)
	require.NoError(t, err)
	require.NoError(t, appendCmd.Close())
	_, err = appendCmd.Wait()
	require.NoError(t, err)

	logger := logf.New(logf.Opts{Writer: io.Discard})
	var calls []string
	var cutoff time.Time
	e := &Email{
		primary: "support@example.com",
		uuid:    "inbox-uuid",
		lo:      &logger,
		aliasVerificationCallback: func(ctx context.Context, token, from string) error {
			calls = append(calls, "complete")
			return nil
		},
		aliasExpiryCallback: func(ctx context.Context, startedBefore time.Time) error {
			calls = append(calls, "expire")
			cutoff = startedBefore
			return nil
		},
	}
	host, port, err := net.SplitHostPort(listener.Addr().String())
	require.NoError(t, err)
	portNum, err := strconv.Atoi(port)
	require.NoError(t, err)
	cfg := imodels.IMAPConfig{Host: host, Port: portNum, Username: "test", Password: "secret", Mailbox: "INBOX", TLSType: "none"}
	checkStarted := time.Now()
	require.NoError(t, e.processMailbox(t.Context(), time.Hour, cfg))
	require.Equal(t, []string{"complete", "expire"}, calls)
	require.WithinDuration(t, checkStarted.Add(-aliasVerificationTimeout), cutoff, time.Minute)
}

func TestProcessMailboxDecodesNonUTF8Headers(t *testing.T) {
	process := mailboxProcessor(t)
	cases := []struct {
		name, subject, from, wantSubject, wantFirst, wantLast string
	}{
		{
			name:        "Windows1252QuotedPrintable",
			subject:     "=?Windows-1252?Q?Sicherheitsdatenbl=E4tter_im_OS_hinterlegen?=",
			from:        "=?Windows-1252?Q?J=F6rg_M=FCller?=",
			wantSubject: "Sicherheitsdatenblätter im OS hinterlegen", wantFirst: "Jörg", wantLast: "Müller",
		},
		{
			name:    "Windows1252Base64",
			subject: "=?windows-1252?B?UHJlaXMgMTAggA==?=", from: "=?windows-1252?B?SvZyZyBN/GxsZXI=?=",
			wantSubject: "Preis 10 €", wantFirst: "Jörg", wantLast: "Müller",
		},
		{
			name:        "FoldedMixedCharsets",
			subject:     "Re: =?windows-1252?Q?caf=E9?=\r\n\t=?UTF-8?B?5pel5pys6Kqe?=",
			from:        "=?windows-1252?Q?J=F6rg?= =?UTF-8?Q?_M=C3=BCller?=",
			wantSubject: "Re: café日本語", wantFirst: "Jörg", wantLast: "Müller",
		},
		{
			name: "PlainASCII", subject: "Support request", from: "John Smith",
			wantSubject: "Support request", wantFirst: "John", wantLast: "Smith",
		},
		{
			name: "UnknownCharset", subject: "=?x-unknown?Q?hello?=", from: "John Smith",
			wantSubject: "=?x-unknown?Q?hello?=", wantFirst: "John", wantLast: "Smith",
		},
		{
			name: "MalformedBase64", subject: "=?windows-1252?B?%%%?=", from: "John Smith",
			wantSubject: "=?windows-1252?B?%%%?=", wantFirst: "John", wantLast: "Smith",
		},
		{
			name: "MalformedQuotedPrintable", subject: "=?windows-1252?Q?bad=ZZ?=", from: "John Smith",
			wantSubject: "=?windows-1252?Q?bad=ZZ?=", wantFirst: "John", wantLast: "Smith",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			msg := process(t, tc.subject, tc.from)
			require.Equal(t, tc.wantSubject, msg.Subject)
			require.Equal(t, tc.wantFirst, msg.Contact.FirstName)
			require.Equal(t, tc.wantLast, msg.Contact.LastName)
		})
	}
}

func TestProcessMailboxDecodesEncodedSenderEnvelope(t *testing.T) {
	for _, from := range []string{
		"=?windows-1252?Q?J=F6rg_M=FCller?=",
		"=?windows-1252?B?SvZyZyBN/GxsZXI=?=",
	} {
		t.Run(from, func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			require.NoError(t, err)
			t.Cleanup(func() { listener.Close() })
			serverErr := make(chan error, 1)
			go func() { serverErr <- serveEncodedSenderEnvelope(listener, from) }()

			logger := logf.New(logf.Opts{Writer: io.Discard})
			store := &fakeMessageStore{}
			e := &Email{
				primary: "support@example.com", uuid: "inbox-uuid", lo: &logger,
				messageStore: store, userStore: fakeUserStore{},
			}
			host, port, err := net.SplitHostPort(listener.Addr().String())
			require.NoError(t, err)
			portNum, err := strconv.Atoi(port)
			require.NoError(t, err)
			cfg := imodels.IMAPConfig{
				Host: host, Port: portNum, Username: "test", Password: "secret", Mailbox: "INBOX", TLSType: "none",
			}
			require.NoError(t, e.processMailbox(t.Context(), time.Hour, cfg))
			require.NoError(t, <-serverErr)
			require.Len(t, store.enqueued, 1)
			require.Equal(t, "Sender test", store.enqueued[0].Subject)
			require.Equal(t, "Jörg", store.enqueued[0].Contact.FirstName)
			require.Equal(t, "Müller", store.enqueued[0].Contact.LastName)
			require.Equal(t, "jorg@example.com", store.enqueued[0].Contact.Email.String)
			require.Equal(t, "body", store.enqueued[0].Content)
		})
	}
}

func TestIdentifyToIMAPServer(t *testing.T) {
	for _, tc := range []struct {
		name, host, greetingCaps, caps string
		wantCommands                   []string
		wantSelectErr                  string
	}{
		{
			name: "163Advertised", host: "imap.163.com", greetingCaps: "IMAP4rev1 ID", caps: "IMAP4rev1 ID",
			wantCommands: []string{"CAPABILITY", `ID ("name" "libredesk" "vendor" "libredesk")`},
		},
		{
			name: "126AdvertisedAfterLogin", host: "IMAP.126.COM", greetingCaps: "IMAP4rev1", caps: "IMAP4rev1 ID",
			wantCommands: []string{"CAPABILITY", `ID ("name" "libredesk" "vendor" "libredesk")`},
		},
		{
			name: "163NotAdvertised", host: "imap.163.com", greetingCaps: "IMAP4rev1", caps: "IMAP4rev1",
			wantCommands: []string{"CAPABILITY"}, wantSelectErr: "Unsafe Login",
		},
		{name: "Subdomain", host: "imap.163.com.example.net", greetingCaps: "IMAP4rev1 ID", caps: "IMAP4rev1 ID", wantSelectErr: "Unsafe Login"},
		{name: "OtherNetEaseHost", host: "mail.163.com", greetingCaps: "IMAP4rev1 ID", caps: "IMAP4rev1 ID", wantSelectErr: "Unsafe Login"},
		{name: "BareDomain", host: "163.com", greetingCaps: "IMAP4rev1 ID", caps: "IMAP4rev1 ID", wantSelectErr: "Unsafe Login"},
		{name: "LookAlike", host: "imap.1163.com", greetingCaps: "IMAP4rev1 ID", caps: "IMAP4rev1 ID", wantSelectErr: "Unsafe Login"},
		{name: "TrailingDot", host: "imap.126.com.", greetingCaps: "IMAP4rev1 ID", caps: "IMAP4rev1 ID", wantSelectErr: "Unsafe Login"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			require.NoError(t, err)
			t.Cleanup(func() { listener.Close() })
			commands := make(chan []string, 1)
			go func() { commands <- serveIDScript(listener, tc.greetingCaps, tc.caps, "* ID NIL", true) }()

			client, err := imapclient.DialInsecure(listener.Addr().String(), nil)
			require.NoError(t, err)
			require.NoError(t, client.Login("test", "secret").Wait())
			require.NoError(t, identifyToIMAPServer(client, tc.host))
			_, err = client.Select("INBOX", nil).Wait()
			client.Logout().Wait()
			require.Equal(t, tc.wantCommands, <-commands)
			if tc.wantSelectErr != "" {
				require.ErrorContains(t, err, tc.wantSelectErr)
				return
			}
			require.NoError(t, err)
		})
	}
}

// Servers other than NetEase must see the same commands as before ID support, even when they advertise ID
// and would answer it with NIL values, which go-imap fails to parse.
func TestProcessMailboxDoesNotIdentifyToOtherServers(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { listener.Close() })
	commands := make(chan []string, 1)
	go func() {
		commands <- serveIDScript(listener, "IMAP4rev1 ID", "IMAP4rev1 ID", `* ID ("name" "Example" "version" NIL)`, false)
	}()

	logger := logf.New(logf.Opts{Writer: io.Discard})
	e := &Email{primary: "support@example.com", uuid: "inbox-uuid", lo: &logger}
	host, port, err := net.SplitHostPort(listener.Addr().String())
	require.NoError(t, err)
	portNum, err := strconv.Atoi(port)
	require.NoError(t, err)
	cfg := imodels.IMAPConfig{
		Host: host, Port: portNum, Username: "test", Password: "secret", Mailbox: "INBOX", TLSType: "none",
	}
	require.NoError(t, e.processMailbox(t.Context(), time.Hour, cfg))
	require.Empty(t, <-commands)
}

// serveIDScript greets with greetingCaps, answers CAPABILITY with caps and ID with idReply.
// With refuseSelectWithoutID it mimics NetEase 163/126, which refuse SELECT until the client sends ID.
// It returns the CAPABILITY and ID commands it received.
func serveIDScript(listener net.Listener, greetingCaps, caps, idReply string, refuseSelectWithoutID bool) []string {
	conn, err := listener.Accept()
	if err != nil {
		return nil
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	io.WriteString(conn, "* OK [CAPABILITY "+greetingCaps+"] ready\r\n")
	var commands []string
	identified := false
	reader := bufio.NewReader(conn)
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return commands
		}
		tag, command, _ := strings.Cut(strings.TrimRight(line, "\r\n"), " ")
		var response string
		switch {
		case strings.HasPrefix(command, "LOGIN "):
			response = tag + " OK [CAPABILITY " + greetingCaps + "] logged in\r\n"
		case command == "CAPABILITY":
			commands = append(commands, command)
			response = "* CAPABILITY " + caps + "\r\n" + tag + " OK capabilities listed\r\n"
		case strings.HasPrefix(command, "ID "):
			commands = append(commands, command)
			identified = true
			response = idReply + "\r\n" + tag + " OK ID completed\r\n"
		case strings.HasPrefix(command, "SELECT ") && refuseSelectWithoutID && !identified:
			response = tag + " NO SELECT Unsafe Login. Please contact kefu@188.com for help\r\n"
		case strings.HasPrefix(command, "SELECT "):
			response = "* 0 EXISTS\r\n* OK [UIDVALIDITY 1] valid\r\n" + tag + " OK [READ-WRITE] selected\r\n"
		case strings.HasPrefix(command, "SEARCH "), strings.HasPrefix(command, "UID SEARCH "):
			response = "* SEARCH\r\n" + tag + " OK searched\r\n"
		case command == "LOGOUT":
			io.WriteString(conn, "* BYE closing\r\n"+tag+" OK logged out\r\n")
			return commands
		default:
			response = tag + " BAD unexpected command\r\n"
		}
		io.WriteString(conn, response)
	}
}

func FuzzProcessMailboxEncodedHeaders(f *testing.F) {
	process := mailboxProcessor(f)
	for charsetIndex := range uint8(7) {
		f.Add([]byte{0, 1, 2, 3, 4, 5}, charsetIndex, false /* base64 */)
		f.Add([]byte{5, 4, 3, 2, 1, 0}, charsetIndex, true /* base64 */)
		f.Add([]byte(strings.Repeat("x", 128)), charsetIndex, true /* base64 */)
	}
	f.Add([]byte{}, uint8(0) /* charsetIndex */, false /* base64 */)
	f.Fuzz(func(t *testing.T, data []byte, charsetIndex uint8, base64 bool) {
		charsets := []struct {
			name, alphabet string
			codec          encoding.Encoding
		}{
			{"windows-1252", "éöüß€AZ09_?=", charmap.Windows1252},
			{"ISO-8859-2", "ŁąćęńóśźżAZ09_?=", charmap.ISO8859_2},
			{"KOI8-R", "ПриветмирAZ09_?=", charmap.KOI8R},
			{"Shift_JIS", "日本語東京AZ09_?=", japanese.ShiftJIS},
			{"GBK", "中文测试AZ09_?=", simplifiedchinese.GBK},
			{"UTF-8", "é日本語🙂AZ09_?=", unicode.UTF8},
			{"ISO-8859-1", "éöüßAZ09_?=", charmap.ISO8859_1},
		}
		cs := charsets[int(charsetIndex)%len(charsets)]
		alphabet := []rune(cs.alphabet)
		text := []rune{alphabet[0]}
		for _, b := range data[:min(len(data), 128)] {
			text = append(text, alphabet[int(b)%len(alphabet)])
		}
		word := string(text)
		encoder := mime.QEncoding
		if base64 {
			encoder = mime.BEncoding
		}
		encode := func(text string) string {
			encoded, err := cs.codec.NewEncoder().String(text)
			require.NoError(t, err)
			return encoder.Encode(cs.name, encoded)
		}
		msg := process(t, "Re: "+encode(word+" request"), encode(word+" Sender"))
		require.Equal(t, "Re: "+word+" request", msg.Subject)
		require.Equal(t, word, msg.Contact.FirstName)
		require.Equal(t, "Sender", msg.Contact.LastName)
	})
}

func FuzzProcessMailboxMalformedHeaders(f *testing.F) {
	process := mailboxProcessor(f)
	for _, header := range []string{
		"=?windows-1252?Q?bad=ZZ?=", "=?windows-1252?B?%%%?=",
		"=?x-unknown?Q?hello?=", "=?Shift_JIS?B?gQ==?=", "=?UTF-8?Q?=FF?=", "",
	} {
		f.Add(header)
	}
	f.Fuzz(func(t *testing.T, header string) {
		var safe strings.Builder
		for _, b := range []byte(header[:min(len(header), 512)]) {
			if b >= 32 && b <= 126 {
				safe.WriteByte(b)
			}
		}
		msg := process(t, safe.String(), "John Smith")
		require.True(t, utf8.ValidString(msg.Subject))
		require.Equal(t, "John", msg.Contact.FirstName)
		require.Equal(t, "Smith", msg.Contact.LastName)
	})
}

func TestEmail_extractUUIDFromReplyAddress(t *testing.T) {
	e := &Email{}

	testCases := []struct {
		name     string
		address  string
		expected string
	}{
		{
			name:     "Valid reply address with UUID",
			address:  "support+550e8400-e29b-41d4-a716-446655440000@example.com",
			expected: "550e8400-e29b-41d4-a716-446655440000",
		},
		{
			name:     "Reply address with angle brackets",
			address:  "<support+123e4567-e89b-42d3-a456-426614174000@example.com>",
			expected: "123e4567-e89b-42d3-a456-426614174000",
		},
		{
			name:     "No plus sign in address",
			address:  "support@example.com",
			expected: "",
		},
		{
			name:     "Plus sign but no UUID",
			address:  "support+test@example.com",
			expected: "",
		},
		{
			name:     "Invalid UUID format",
			address:  "support+550e8400-e29b-41d4-a716-44665544000X@example.com",
			expected: "550e8400-e29b-41d4-a716-44665544000X", // extractUUIDFromReplyAddress uses simple format check
		},
		{
			name:     "Empty address",
			address:  "",
			expected: "",
		},
		{
			name:     "UUID too short",
			address:  "support+550e8400-e29b-41d4-a716-4466554400@example.com",
			expected: "",
		},
		{
			name:     "UUID too long",
			address:  "support+550e8400-e29b-41d4-a716-4466554400000@example.com",
			expected: "",
		},
		{
			name:     "Multiple plus signs",
			address:  "support+test+550e8400-e29b-41d4-a716-446655440000@example.com",
			expected: "", // "test+550e8400-e29b-41d4-a716-446655440000" is not 36 chars, so validation fails
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			result := e.extractUUIDFromReplyAddress(tc.address)
			if result != tc.expected {
				t.Errorf("extractUUIDFromReplyAddress(%q) = %q; expected %q", tc.address, result, tc.expected)
			}
		})
	}
}

func TestResolveInboxAddress(t *testing.T) {
	e := &Email{
		from:    "Support <support@example.com>",
		primary: "support@example.com",
		uuid:    "inbox-uuid",
		receiveAddresses: map[string]struct{}{
			"support@example.com":    {},
			"billing@example.com":    {},
			"sales@example.com":      {},
			"billing+eu@example.com": {},
		},
	}
	tests := []struct {
		name    string
		headers string
		want    string
	}{
		{"owned To beats Cc", "To: customer@example.net, billing@example.com\r\nCc: sales@example.com\r\n", "billing@example.com"},
		{"first owned To wins", "To: sales@example.com, billing@example.com\r\n", "sales@example.com"},
		{"Cc when To unowned", "To: customer@example.net\r\nCc: BILLING@example.com\r\n", "billing@example.com"},
		{"Bcc when available", "To: customer@example.net\r\nBcc: sales@example.com\r\n", "sales@example.com"},
		{"original before delivered", "X-Original-To: billing@example.com\r\nDelivered-To: sales@example.com\r\n", "billing@example.com"},
		{"ignore unowned delivery", "X-Original-To: other@example.com\r\nDelivered-To: billing@example.com\r\n", "billing@example.com"},
		{"fallback primary", "To: customer@example.net\r\n", "support@example.com"},
		{"quoted comma in display name", "To: \"Billing, Team\" <billing@example.com>\r\n", "billing@example.com"},
		{"quoted semicolon in display name", "To: \"Billing; Team\" <billing@example.com>\r\n", "billing@example.com"},
		{"address group", "To: Support: billing@example.com, sales@example.com;\r\n", "billing@example.com"},
		{"empty group then owned recipient", "To: Undisclosed:;, sales@example.com\r\n", "sales@example.com"},
		{"original recipient type prefix", "Original-Recipient: rfc822; billing@example.com\r\n", "billing@example.com"},
		{"encoded display name", "To: =?UTF-8?Q?Billing=3B_Team?= <billing@example.com>\r\n", "billing@example.com"},
		{"plus addressed alias", "To: billing+conv-550e8400-e29b-41d4-a716-446655440000@example.com\r\n", "billing@example.com"},
		{"plus addressed alias before bare Cc", "To: BILLING+CONV-550e8400-e29b-41d4-a716-446655440000@example.com\r\nCc: sales@example.com\r\n", "billing@example.com"},
		{"plus addressed delivery header", "Delivered-To: sales+conv-550e8400-e29b-41d4-a716-446655440000@example.com\r\n", "sales@example.com"},
		{"alias with existing plus tag", "To: billing+eu+conv-550e8400-e29b-41d4-a716-446655440000@example.com\r\n", "billing+eu@example.com"},
		{"unowned plus address", "To: other+conv-550e8400-e29b-41d4-a716-446655440000@example.com\r\nCc: sales@example.com\r\n", "sales@example.com"},
		{"ordinary plus tag preserved", "To: billing+eu@example.com\r\n", "billing+eu@example.com"},
		{"unknown plus tag ignored", "To: billing+unknown@example.com\r\n", "support@example.com"},
		{"invalid conversation tag ignored", "To: billing+conv-invalid@example.com\r\n", "support@example.com"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw := tt.headers + "From: customer@example.net\r\nSubject: test\r\n\r\nbody"
			envelope, err := enmime.ReadEnvelope(strings.NewReader(raw))
			if err != nil {
				t.Fatal(err)
			}
			if got := e.resolveInboxAddress(envelope); got != tt.want {
				t.Fatalf("resolveInboxAddress() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLoopMessageIdentity(t *testing.T) {
	e := &Email{uuid: "550e8400-e29b-41d4-a716-446655440000", receiveAddresses: map[string]struct{}{"support@example.com": {}, "billing@example.com": {}}}
	for _, identity := range []string{e.uuid, "support@example.com", "BILLING@example.com"} {
		raw := headerLibredeskLoopPrevention + ": " + identity + "\r\n\r\nbody"
		envelope, err := enmime.ReadEnvelope(strings.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		if !e.isLoopMessage(envelope) {
			t.Fatalf("expected %q to identify loop", identity)
		}
	}
}

func TestEmailReceivesAliases(t *testing.T) {
	e := &Email{receiveAddresses: map[string]struct{}{
		"support@example.com": {}, "billing@example.com": {}, "support@otherbrand.example": {},
	}}
	for _, address := range []string{"support@example.com", "BILLING@EXAMPLE.COM", "support@otherbrand.example"} {
		require.True(t, e.ReceivesAddress(address))
	}
	for _, address := range []string{"", "invalid", "other@example.com"} {
		require.False(t, e.ReceivesAddress(address))
	}
}

// TestGoIMAPMessageIDParsing shows how go-imap fails to parse malformed Message-IDs
// and demonstrates the fallback solution.
// go-imap uses mail.Header.MessageID() which strictly follows RFC 5322 and returns
// empty strings for Message-IDs with multiple @ symbols.
//
// This caused emails to be dropped since we require Message-IDs for deduplication.
// References:
// - https://community.mailcow.email/d/701-multiple-at-in-message-id/5
// - https://github.com/emersion/go-message/issues/154#issuecomment-1425634946
func TestGoIMAPMessageIDParsing(t *testing.T) {
	testCases := []struct {
		input            string
		expectedIMAP     string
		expectedFallback string
		name             string
	}{
		{"<normal@example.com>", "normal@example.com", "normal@example.com", "normal message ID"},
		{"<malformed@@example.com>", "", "malformed@@example.com", "double @ - IMAP fails, fallback works"},
		{"<001c01d710db$a8137a50$f83a6ef0$@jones.smith@example.com>", "", "001c01d710db$a8137a50$f83a6ef0$@jones.smith@example.com", "mailcow-style - IMAP fails, fallback works"},
		{"<test@@@domain.com>", "", "test@@@domain.com", "triple @ - IMAP fails, fallback works"},
		{"  <abc123@example.com>  ", "abc123@example.com", "abc123@example.com", "with whitespace - both handle correctly"},
		{"abc123@example.com", "", "abc123@example.com", "no angle brackets - IMAP fails, fallback works"},
		{"", "", "", "empty input"},
		{"<>", "", "", "empty brackets"},
		{"<CAFnQjQFhY8z@mail.example.com@gateway.company.com>", "", "CAFnQjQFhY8z@mail.example.com@gateway.company.com", "gateway-style - IMAP fails, fallback works"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			// Test go-imap parsing behavior
			var h mail.Header
			h.Set("Message-Id", tc.input)
			imapResult, _ := h.MessageID()

			if imapResult != tc.expectedIMAP {
				t.Errorf("IMAP parsing of %q: expected %q, got %q", tc.input, tc.expectedIMAP, imapResult)
			}

			// Test fallback solution
			if tc.input != "" {
				rawEmail := "From: test@example.com\nMessage-ID: " + tc.input + "\n\nBody"
				envelope, err := enmime.ReadEnvelope(strings.NewReader(rawEmail))
				if err != nil {
					t.Fatal(err)
				}

				fallbackResult := extractMessageIDFromHeaders(envelope)
				if fallbackResult != tc.expectedFallback {
					t.Errorf("Fallback extraction of %q: expected %q, got %q", tc.input, tc.expectedFallback, fallbackResult)
				}

				// Critical check: ensure fallback works when IMAP fails
				if imapResult == "" && tc.expectedFallback != "" && fallbackResult == "" {
					t.Errorf("CRITICAL: Both IMAP and fallback failed for %q - would drop email!", tc.input)
				}
			}
		})
	}
}

// TestCollectAttachments_OutlookInlineImages covers Outlook inline images with a Content-ID but no Content-Disposition, which enmime routes to OtherParts.
func TestCollectAttachments_OutlookInlineImages(t *testing.T) {
	const wantCID = "report-chart@example.com"

	f, err := os.Open(filepath.Join("testdata", "outlook-inline-images.eml"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	envelope, err := enmime.ReadEnvelope(f)
	if err != nil {
		t.Fatal(err)
	}

	// The fixture must exercise the OtherParts path, not Inlines/Attachments.
	if len(envelope.OtherParts) != 1 {
		t.Fatalf("expected 1 other part, got %d", len(envelope.OtherParts))
	}

	got := collectAttachments(envelope)

	// The cid referenced in the HTML must resolve to a collected, non-empty inline attachment.
	var att *attachment.Attachment
	for i := range got {
		if got[i].ContentID == wantCID {
			att = &got[i]
			break
		}
	}
	if att == nil {
		t.Fatalf("cid:%s referenced in HTML but not collected as an attachment (got %d attachments)", wantCID, len(got))
	}
	if att.Disposition != attachment.DispositionInline {
		t.Errorf("expected inline disposition, got %q", att.Disposition)
	}
	if att.ContentType != "image/png" {
		t.Errorf("expected content type image/png, got %q", att.ContentType)
	}
	if att.Size == 0 || len(att.Content) == 0 {
		t.Errorf("expected non-empty attachment content, got size=%d len=%d", att.Size, len(att.Content))
	}
}

// TestCollectAttachments_Fixtures runs real EMLs end-to-end through enmime and collectAttachments.
func TestCollectAttachments_Fixtures(t *testing.T) {
	type want struct {
		name        string
		contentID   string
		contentType string
		disposition string
	}
	tests := []struct {
		fixture string
		want    []want
	}{
		{
			// DSN parts (message/delivery-status, text/rfc822-headers) are transport noise.
			fixture: "bounce-dsn.eml",
			want:    nil,
		},
		{
			// The signature blob has no filename and no cid.
			fixture: "pgp-signed.eml",
			want:    nil,
		},
		{
			// The text/calendar alternative body is dropped; the named .ics attachment is kept.
			fixture: "calendar-invite.eml",
			want: []want{
				{name: "invite.ics", contentType: "application/ics", disposition: attachment.DispositionAttachment},
			},
		},
		{
			// Inline image with a cid but no name= param gets a made-up filename.
			fixture: "nameless-inline-image.eml",
			want: []want{
				{name: "attachment.png", contentID: "screenshot@example.com", contentType: "image/png", disposition: attachment.DispositionInline},
			},
		},
		{
			// Explicit filename="" (Gmail) still gets a name based on the content type.
			fixture: "empty-filename-attachments.eml",
			want: []want{
				{name: "attachment.png", contentID: "shot-1@example.com", contentType: "image/png", disposition: attachment.DispositionAttachment},
				{name: "attachment.gif", contentID: "shot-2@example.com", contentType: "image/gif", disposition: attachment.DispositionAttachment},
			},
		},
		{
			// Apple Mail inline disposition without a cid (and no text body) is a plain attachment.
			fixture: "apple-inline-no-cid.eml",
			want: []want{
				{name: "photo.png", contentType: "image/png", disposition: attachment.DispositionAttachment},
				{name: "document.pdf", contentType: "application/pdf", disposition: attachment.DispositionAttachment},
			},
		},
		{
			// Explicit attachment disposition wins over the cid.
			fixture: "attachment-with-cid.eml",
			want: []want{
				{name: "photo.png", contentID: "photo-cid@example.com", contentType: "image/png", disposition: attachment.DispositionAttachment},
			},
		},
		{
			fixture: "mixed-attachments.eml",
			want: []want{
				{name: "logo.png", contentID: "logo@example.com", contentType: "image/png", disposition: attachment.DispositionInline},
				{name: "invoice.pdf", contentType: "application/pdf", disposition: attachment.DispositionAttachment},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.fixture, func(t *testing.T) {
			f, err := os.Open(filepath.Join("testdata", tt.fixture))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()

			envelope, err := enmime.ReadEnvelope(f)
			if err != nil {
				t.Fatal(err)
			}

			got := collectAttachments(envelope)
			if len(got) != len(tt.want) {
				t.Fatalf("expected %d attachments, got %d: %+v", len(tt.want), len(got), got)
			}

			byName := map[string]attachment.Attachment{}
			for _, a := range got {
				byName[a.Name] = a
			}
			for _, w := range tt.want {
				a, ok := byName[w.name]
				if !ok {
					t.Errorf("attachment %q not collected", w.name)
					continue
				}
				if a.ContentID != w.contentID {
					t.Errorf("%s: expected cid %q, got %q", w.name, w.contentID, a.ContentID)
				}
				if a.ContentType != w.contentType {
					t.Errorf("%s: expected content type %q, got %q", w.name, w.contentType, a.ContentType)
				}
				if a.Disposition != w.disposition {
					t.Errorf("%s: expected disposition %q, got %q", w.name, w.disposition, a.Disposition)
				}
				if a.Size == 0 || len(a.Content) == 0 {
					t.Errorf("%s: expected non-empty content, got size=%d len=%d", w.name, a.Size, len(a.Content))
				}
			}
		})
	}
}

// TestCollectAttachments_Dispositions verifies disposition and filtering across the three enmime buckets.
func TestCollectAttachments_Dispositions(t *testing.T) {
	env := &enmime.Envelope{
		Attachments: []*enmime.Part{
			{FileName: "doc.pdf", ContentType: "application/pdf", ContentID: "", Content: []byte("x")},
		},
		Inlines: []*enmime.Part{
			{FileName: "logo.png", ContentType: "image/png", ContentID: "logo@id", Content: []byte("x")},
		},
		OtherParts: []*enmime.Part{
			{FileName: "inline.png", ContentType: "image/png", ContentID: "inline@id", Content: []byte("x")},
			{FileName: "noid.png", ContentType: "image/png", ContentID: "", Content: []byte("x")},
			{FileName: "", ContentType: "image/png", ContentID: "nameless@id", Content: []byte("x")},
			{FileName: "", ContentType: "message/delivery-status", ContentID: "", Content: []byte("x")},
		},
	}

	got := collectAttachments(env)
	if len(got) != 5 {
		t.Fatalf("expected 5 attachments, got %d", len(got))
	}

	byCID := map[string]attachment.Attachment{}
	byName := map[string]attachment.Attachment{}
	for _, a := range got {
		byName[a.Name] = a
		byCID[a.ContentID] = a
	}

	cases := map[string]string{
		"doc.pdf":    attachment.DispositionAttachment, // real attachment
		"logo.png":   attachment.DispositionInline,     // inline w/ cid
		"inline.png": attachment.DispositionInline,     // other part w/ cid -> inline
		"noid.png":   attachment.DispositionAttachment, // other part w/o cid but named -> attachment
	}
	for name, want := range cases {
		if got := byName[name].Disposition; got != want {
			t.Errorf("%s: expected disposition %q, got %q", name, want, got)
		}
	}

	// A nameless part with a cid gets a made-up filename; a nameless cid-less part is dropped.
	nameless, ok := byCID["nameless@id"]
	if !ok {
		t.Fatal("nameless part with cid was not collected")
	}
	if nameless.Name == "" || nameless.Disposition != attachment.DispositionInline {
		t.Errorf("nameless cid part: expected synthesized name and inline disposition, got name=%q disposition=%q", nameless.Name, nameless.Disposition)
	}
	for _, a := range got {
		if a.ContentType == "message/delivery-status" {
			t.Errorf("delivery-status part should have been dropped, got %+v", a)
		}
	}
}

// TestEdgeCasesMessageID tests additional edge cases for Message-ID extraction.
func TestEdgeCasesMessageID(t *testing.T) {
	tests := []struct {
		name     string
		email    string
		expected string
	}{
		{
			name: "no Message-ID header",
			email: `From: test@example.com
To: inbox@test.com
Subject: Test

Body`,
			expected: "",
		},
		{
			name: "malformed header syntax",
			email: `From: test@example.com
Message-ID: malformed-no-brackets@@domain.com
To: inbox@test.com

Body`,
			expected: "malformed-no-brackets@@domain.com",
		},
		{
			name: "multiple Message-ID headers (first wins)",
			email: `From: test@example.com
Message-ID: <first@example.com>
Message-ID: <second@@example.com>
To: inbox@test.com

Body`,
			expected: "first@example.com",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			envelope, err := enmime.ReadEnvelope(strings.NewReader(tt.email))
			if err != nil {
				t.Fatal(err)
			}

			result := extractMessageIDFromHeaders(envelope)
			if result != tt.expected {
				t.Errorf("Expected %q, got %q", tt.expected, result)
			}
		})
	}
}

// TestMimeParser_Charsets asserts that the declared charset is honoured across transfer encodings.
func TestMimeParser_Charsets(t *testing.T) {
	const headers = "From: a@example.com\r\nTo: b@example.com\r\nSubject: test\r\n"

	tests := []struct {
		name        string
		raw         string
		wantText    string
		wantHTML    string
		wantSubject string
	}{
		{
			name: "quoted printable utf8 long mostly ascii body",
			raw: headers + "Content-Type: text/plain; charset=\"UTF-8\"\r\n" +
				"Content-Transfer-Encoding: quoted-printable\r\n\r\n" +
				"Bom dia. Segue em anexo o documento solicitado ontem pela manha. Qualquer duvida, estou a disposicao para ajudar. Obrigado e a=C3=AD?\r\n",
			wantText: "Bom dia. Segue em anexo o documento solicitado ontem pela manha. Qualquer duvida, estou a disposicao para ajudar. Obrigado e aí?\r\n",
		},
		{
			name: "quoted printable utf8 short body",
			raw: headers + "Content-Type: text/plain; charset=\"UTF-8\"\r\n" +
				"Content-Transfer-Encoding: quoted-printable\r\n\r\nSim, pra mim deu certo, e a=C3=AD?\r\n",
			wantText: "Sim, pra mim deu certo, e aí?\r\n",
		},
		{
			name: "quoted printable soft line break",
			raw: headers + "Content-Type: text/plain; charset=\"UTF-8\"\r\n" +
				"Content-Transfer-Encoding: quoted-printable\r\n\r\nn=C3=A3o quero mais=\r\n problemas\r\n",
			wantText: "não quero mais problemas\r\n",
		},
		{
			name: "base64 utf8",
			raw: headers + "Content-Type: text/plain; charset=\"UTF-8\"\r\n" +
				"Content-Transfer-Encoding: base64\r\n\r\nT2zDoSwgdHVkbyBiZW0/IFNlZ3VlIG8gcmVsYXTDs3JpbyBlbSBhbmV4by4=\r\n",
			wantText: "Olá, tudo bem? Segue o relatório em anexo.",
		},
		{
			name: "8bit utf8",
			raw: headers + "Content-Type: text/plain; charset=\"UTF-8\"\r\n" +
				"Content-Transfer-Encoding: 8bit\r\n\r\nOlá, tudo bem?\r\n",
			wantText: "Olá, tudo bem?\r\n",
		},
		{
			name: "7bit ascii",
			raw: headers + "Content-Type: text/plain; charset=\"US-ASCII\"\r\n" +
				"Content-Transfer-Encoding: 7bit\r\n\r\nPlease find the invoice attached.\r\n",
			wantText: "Please find the invoice attached.\r\n",
		},
		{
			name:     "no content type declared",
			raw:      headers + "\r\nPlain body with no content type header at all.\r\n",
			wantText: "Plain body with no content type header at all.\r\n",
		},
		{
			name: "declared iso-8859-1",
			raw: headers + "Content-Type: text/plain; charset=\"ISO-8859-1\"\r\n" +
				"Content-Transfer-Encoding: quoted-printable\r\n\r\ne a=ED?\r\n",
			wantText: "e aí?\r\n",
		},
		{
			name: "declared windows-1252",
			raw: headers + "Content-Type: text/plain; charset=\"windows-1252\"\r\n" +
				"Content-Transfer-Encoding: quoted-printable\r\n\r\n=93quoted=94 and =80\r\n",
			wantText: "“quoted” and €\r\n",
		},
		{
			name: "multipart alternative utf8",
			raw: headers + "Content-Type: multipart/alternative; boundary=\"bnd\"\r\n\r\n" +
				"--bnd\r\nContent-Type: text/plain; charset=\"UTF-8\"\r\n" +
				"Content-Transfer-Encoding: quoted-printable\r\n\r\nSim, e a=C3=AD?\r\n" +
				"--bnd\r\nContent-Type: text/html; charset=\"UTF-8\"\r\n" +
				"Content-Transfer-Encoding: quoted-printable\r\n\r\n<div dir=3D\"ltr\">Sim, e a=C3=AD?</div>\r\n" +
				"--bnd--\r\n",
			wantText: "Sim, e aí?",
			wantHTML: "<div dir=\"ltr\">Sim, e aí?</div>",
		},
		{
			name: "encoded word subject base64",
			raw: "From: a@example.com\r\nTo: b@example.com\r\n" +
				"Subject: =?UTF-8?B?UmVsYXTDs3JpbyBtZW5zYWw=?=\r\n" +
				"Content-Type: text/plain; charset=\"UTF-8\"\r\n\r\nbody\r\n",
			wantText:    "body\r\n",
			wantSubject: "Relatório mensal",
		},
		{
			name: "french quoted printable utf8",
			raw: headers + "Content-Type: text/plain; charset=\"UTF-8\"\r\n" +
				"Content-Transfer-Encoding: quoted-printable\r\n\r\n" +
				"Bonjour, veuillez trouver ci-joint le re=C3=A7u. =C3=80 bient=C3=B4t, merci=\r\n beaucoup pour votre fid=C3=A9lit=C3=A9 !\r\n",
			wantText: "Bonjour, veuillez trouver ci-joint le reçu. À bientôt, merci beaucoup pour votre fidélité !\r\n",
		},
		{
			name: "german quoted printable utf8",
			raw: headers + "Content-Type: text/plain; charset=\"UTF-8\"\r\n" +
				"Content-Transfer-Encoding: quoted-printable\r\n\r\n" +
				"Gr=C3=BC=C3=9Fe aus M=C3=BCnchen, die =C3=84nderung wurde durchgef=C3=BChrt=\r\n. Vielen Dank f=C3=BCr Ihre Geduld!\r\n",
			wantText: "Grüße aus München, die Änderung wurde durchgeführt. Vielen Dank für Ihre Geduld!\r\n",
		},
		{
			name: "spanish quoted printable utf8",
			raw: headers + "Content-Type: text/plain; charset=\"UTF-8\"\r\n" +
				"Content-Transfer-Encoding: quoted-printable\r\n\r\n" +
				"=C2=BFC=C3=B3mo est=C3=A1s? El a=C3=B1o pasado compr=C3=A9 el se=C3=B1uelo =\r\ny funcion=C3=B3 de maravilla.\r\n",
			wantText: "¿Cómo estás? El año pasado compré el señuelo y funcionó de maravilla.\r\n",
		},
		{
			name: "russian quoted printable utf8",
			raw: headers + "Content-Type: text/plain; charset=\"UTF-8\"\r\n" +
				"Content-Transfer-Encoding: quoted-printable\r\n\r\n" +
				"=D0=97=D0=B4=D1=80=D0=B0=D0=B2=D1=81=D1=82=D0=B2=D1=83=D0=B9=D1=82=D0=B5! =\r\n=D0=9F=D0=BE=D0=B4=D1=81=D0=BA=D0=B0=D0=B6=D0=B8=D1=82=D0=B5, =D0=BF=D0=BE=\r\n=D0=B6=D0=B0=D0=BB=D1=83=D0=B9=D1=81=D1=82=D0=B0, =D0=BA=D0=B0=D0=BA =D0=BD=\r\n=D0=B0=D1=81=D1=82=D1=80=D0=BE=D0=B8=D1=82=D1=8C =D0=BF=D0=BE=D1=87=D1=82=\r\n=D0=BE=D0=B2=D1=8B=D0=B9 =D1=8F=D1=89=D0=B8=D0=BA?\r\n",
			wantText: "Здравствуйте! Подскажите, пожалуйста, как настроить почтовый ящик?\r\n",
		},
		{
			name: "japanese base64 utf8",
			raw: headers + "Content-Type: text/plain; charset=\"UTF-8\"\r\n" +
				"Content-Transfer-Encoding: base64\r\n\r\n" +
				"44GK5LiW6Kmx44Gr44Gq44Gj44Gm44GK44KK44G+44GZ44CC5re75LuY44OV44Kh44Kk44Or44KS44GU56K66KqN44GP44Gg44GV44GE44CC\r\n",
			wantText: "お世話になっております。添付ファイルをご確認ください。",
		},
		{
			name: "chinese base64 utf8",
			raw: headers + "Content-Type: text/plain; charset=\"UTF-8\"\r\n" +
				"Content-Transfer-Encoding: base64\r\n\r\n" +
				"5oKo5aW977yM6K+35p+l5pS26ZmE5Lu25Lit55qE5Y+R56Wo77yM6LCi6LCi77yB\r\n",
			wantText: "您好，请查收附件中的发票，谢谢！",
		},
		{
			name: "korean base64 utf8",
			raw: headers + "Content-Type: text/plain; charset=\"UTF-8\"\r\n" +
				"Content-Transfer-Encoding: base64\r\n\r\n" +
				"7JWI64WV7ZWY7IS47JqULiDssqjrtoAg7YyM7J287J2EIO2ZleyduO2VtCDso7zshLjsmpQu\r\n",
			wantText: "안녕하세요. 첨부 파일을 확인해 주세요.",
		},
		{
			name: "emoji quoted printable utf8",
			raw: headers + "Content-Type: text/plain; charset=\"UTF-8\"\r\n" +
				"Content-Transfer-Encoding: quoted-printable\r\n\r\n" +
				"Thanks a lot! =F0=9F=8E=89=F0=9F=91=8D Works great now =F0=9F=9A=80\r\n",
			wantText: "Thanks a lot! 🎉👍 Works great now 🚀\r\n",
		},
		{
			name: "lowercase charset name",
			raw: headers + "Content-Type: text/plain; charset=utf-8\r\n" +
				"Content-Transfer-Encoding: quoted-printable\r\n\r\ne a=C3=AD?\r\n",
			wantText: "e aí?\r\n",
		},
		{
			name: "declared shift_jis base64",
			raw: headers + "Content-Type: text/plain; charset=\"Shift_JIS\"\r\n" +
				"Content-Transfer-Encoding: base64\r\n\r\ngqiQophigsmCyILBgsSCqILogtyCt4FC\r\n",
			wantText: "お世話になっております。",
		},
		{
			name: "declared iso-2022-jp base64",
			raw: headers + "Content-Type: text/plain; charset=\"ISO-2022-JP\"\r\n" +
				"Content-Transfer-Encoding: base64\r\n\r\nGyRCJCpAJE9DJEskSiRDJEYkKiRqJF4kOSEjGyhC\r\n",
			wantText: "お世話になっております。",
		},
		{
			name: "declared euc-kr base64",
			raw: headers + "Content-Type: text/plain; charset=\"EUC-KR\"\r\n" +
				"Content-Transfer-Encoding: base64\r\n\r\nvsiz58fPvLy/5C4gyK7AziC6zsW5teW4s7TPtNku\r\n",
			wantText: "안녕하세요. 확인 부탁드립니다.",
		},
		{
			name: "declared gb2312 base64",
			raw: headers + "Content-Type: text/plain; charset=\"GB2312\"\r\n" +
				"Content-Transfer-Encoding: base64\r\n\r\nxPq6w6Osx+uy6crVuL28/qGj\r\n",
			wantText: "您好，请查收附件。",
		},
		{
			name: "declared koi8-r base64",
			raw: headers + "Content-Type: text/plain; charset=\"KOI8-R\"\r\n" +
				"Content-Transfer-Encoding: base64\r\n\r\n+sTSwdfT1NfVytTFLCDQ0s/XxdLY1MUg18zP1sXOycUu\r\n",
			wantText: "Здравствуйте, проверьте вложение.",
		},
		{
			name: "declared windows-1251 base64",
			raw: headers + "Content-Type: text/plain; charset=\"windows-1251\"\r\n" +
				"Content-Transfer-Encoding: base64\r\n\r\nx+Tw4OLx8uLz6fLlLCDv8O7i5fD88uUg4uvu5uXt6OUu\r\n",
			wantText: "Здравствуйте, проверьте вложение.",
		},
		{
			name: "declared iso-8859-7 greek base64",
			raw: headers + "Content-Type: text/plain; charset=\"ISO-8859-7\"\r\n" +
				"Content-Transfer-Encoding: base64\r\n\r\nyuHr5+zd8eEsIOX19+Hx6fP0/iDw7+v9Lg==\r\n",
			wantText: "Καλημέρα, ευχαριστώ πολύ.",
		},
		{
			name: "declared iso-8859-9 turkish base64",
			raw: headers + "Content-Type: text/plain; charset=\"ISO-8859-9\"\r\n" +
				"Content-Transfer-Encoding: base64\r\n\r\nTWVyaGFiYSwgaWxnaWxpIGRvc3lhIGVrdGVkaXIuIFRl/mVra/xybGVyLCBpeWkg52Fs/f5tYWxhci4=\r\n",
			wantText: "Merhaba, ilgili dosya ektedir. Teşekkürler, iyi çalışmalar.",
		},
		{
			name: "unknown charset passes utf8 through",
			raw: headers + "Content-Type: text/plain; charset=\"x-nonsense\"\r\n" +
				"Content-Transfer-Encoding: quoted-printable\r\n\r\ne a=C3=AD?\r\n",
			wantText: "e aí?\r\n",
		},
		{
			name: "malformed doubled charset param salvaged",
			raw: headers + "Content-Type: text/plain; charset=\"charset=UTF-8\"\r\n" +
				"Content-Transfer-Encoding: quoted-printable\r\n\r\ne a=C3=AD?\r\n",
			wantText: "e aí?\r\n",
		},
		{
			name: "chinese quoted printable utf8",
			raw: headers + "Content-Type: text/plain; charset=\"UTF-8\"\r\n" +
				"Content-Transfer-Encoding: quoted-printable\r\n\r\n" +
				"=E6=82=A8=E5=A5=BD=EF=BC=8C=E6=84=9F=E8=B0=A2=E6=82=A8=E7=9A=84=E6=9D=A5=E4=\r\n=BF=A1=EF=BC=8C=E6=88=91=E4=BB=AC=E4=BC=9A=E5=B0=BD=E5=BF=AB=E5=9B=9E=E5=A4=\r\n=8D=E3=80=82\r\n",
			wantText: "您好，感谢您的来信，我们会尽快回复。\r\n",
		},
		{
			name: "declared big5 traditional chinese base64",
			raw: headers + "Content-Type: text/plain; charset=\"Big5\"\r\n" +
				"Content-Transfer-Encoding: base64\r\n\r\nsXqmbqFBvdCsZKasqv6l86FBwcLBwqFJ\r\n",
			wantText: "您好，請查收附件，謝謝！",
		},
		{
			name: "declared gbk base64",
			raw: headers + "Content-Type: text/plain; charset=\"GBK\"\r\n" +
				"Content-Transfer-Encoding: base64\r\n\r\nxPq6w6Osx+uy6crVuL28/sDvtcSxqLzbtaWjrNC70LujoQ==\r\n",
			wantText: "您好，请查收附件里的报价单，谢谢！",
		},
		{
			name: "declared euc-jp base64",
			raw: headers + "Content-Type: text/plain; charset=\"EUC-JP\"\r\n" +
				"Content-Transfer-Encoding: base64\r\n\r\npKrApM/DpMukyqTDpMakqqTqpN6kuaGj\r\n",
			wantText: "お世話になっております。",
		},
		{
			name: "hindi base64 utf8",
			raw: headers + "Content-Type: text/plain; charset=\"UTF-8\"\r\n" +
				"Content-Transfer-Encoding: base64\r\n\r\n" +
				"4KSo4KSu4KS44KWN4KSk4KWHLCDgpJXgpYPgpKrgpK/gpL4g4KS44KSC4KSy4KSX4KWN4KSoIOCkq+CkvOCkvuCkh+CksiDgpKbgpYfgpJbgpYfgpILgpaQg4KSn4KSo4KWN4KSv4KS14KS+4KSmIQ==\r\n",
			wantText: "नमस्ते, कृपया संलग्न फ़ाइल देखें। धन्यवाद!",
		},
		{
			name: "arabic base64 utf8",
			raw: headers + "Content-Type: text/plain; charset=\"UTF-8\"\r\n" +
				"Content-Transfer-Encoding: base64\r\n\r\n" +
				"2YXYsdit2KjYp9mL2Iwg2YrYsdis2Ykg2KfZhNin2LfZhNin2Lkg2LnZhNmJINin2YTZhdix2YHZgi4g2LTZg9ix2KfZiyDYrNiy2YrZhNin2Ysh\r\n",
			wantText: "مرحباً، يرجى الاطلاع على المرفق. شكراً جزيلاً!",
		},
		{
			name: "declared windows-1256 arabic base64",
			raw: headers + "Content-Type: text/plain; charset=\"windows-1256\"\r\n" +
				"Content-Transfer-Encoding: base64\r\n\r\n49HNyMehINTf0ccgzNLt4ccu\r\n",
			wantText: "مرحبا، شكرا جزيلا.",
		},
		{
			name: "hebrew base64 utf8",
			raw: headers + "Content-Type: text/plain; charset=\"UTF-8\"\r\n" +
				"Content-Transfer-Encoding: base64\r\n\r\n" +
				"16nXnNeV150sINeQ16DXkCDXqNeQ15Qg15DXqiDXlNen15XXkdelINeU157XpteV16jXoy4g16rXldeT15Qg16jXkdeUIQ==\r\n",
			wantText: "שלום, אנא ראה את הקובץ המצורף. תודה רבה!",
		},
		{
			name: "declared iso-8859-8 hebrew base64",
			raw: headers + "Content-Type: text/plain; charset=\"ISO-8859-8\"\r\n" +
				"Content-Transfer-Encoding: base64\r\n\r\n+ezl7Swg+uXj5CD44eQu\r\n",
			wantText: "שלום, תודה רבה.",
		},
		{
			name: "thai base64 utf8",
			raw: headers + "Content-Type: text/plain; charset=\"UTF-8\"\r\n" +
				"Content-Transfer-Encoding: base64\r\n\r\n" +
				"4Liq4Lin4Lix4Liq4LiU4Li14LiE4Lij4Lix4LiaIOC4geC4o+C4uOC4k+C4suC4leC4o+C4p+C4iOC4quC4reC4muC5hOC4n+C4peC5jOC5geC4meC4miDguILguK3guJrguITguLjguJPguITguKPguLHguJo=\r\n",
			wantText: "สวัสดีครับ กรุณาตรวจสอบไฟล์แนบ ขอบคุณครับ",
		},
		{
			name: "declared windows-874 thai base64",
			raw: headers + "Content-Type: text/plain; charset=\"windows-874\"\r\n" +
				"Content-Transfer-Encoding: base64\r\n\r\nysfRyrTVpMPRuiCizbqk2LOkw9G6\r\n",
			wantText: "สวัสดีครับ ขอบคุณครับ",
		},
		{
			name: "vietnamese quoted printable utf8",
			raw: headers + "Content-Type: text/plain; charset=\"UTF-8\"\r\n" +
				"Content-Transfer-Encoding: quoted-printable\r\n\r\n" +
				"Xin ch=C3=A0o, vui l=C3=B2ng ki=E1=BB=83m tra t=E1=BB=87p =C4=91=C3=ADnh k=\r\n=C3=A8m. C=E1=BA=A3m =C6=A1n nhi=E1=BB=81u!\r\n",
			wantText: "Xin chào, vui lòng kiểm tra tệp đính kèm. Cảm ơn nhiều!\r\n",
		},
		{
			name: "declared iso-8859-2 polish base64",
			raw: headers + "Content-Type: text/plain; charset=\"ISO-8859-2\"\r\n" +
				"Content-Transfer-Encoding: base64\r\n\r\nRHppZfEgZG9icnksIHcgemGzsWN6bmlrdSBwcnplc3mzYW0gZmFrdHVy6i4gUG96ZHJhd2lhbSE=\r\n",
			wantText: "Dzień dobry, w załączniku przesyłam fakturę. Pozdrawiam!",
		},
		{
			name: "czech quoted printable utf8",
			raw: headers + "Content-Type: text/plain; charset=\"UTF-8\"\r\n" +
				"Content-Transfer-Encoding: quoted-printable\r\n\r\n" +
				"Dobr=C3=BD den, v p=C5=99=C3=ADloze zas=C3=ADl=C3=A1m po=C5=BEadovan=C3=A9 =\r\ndokumenty. D=C4=9Bkuji!\r\n",
			wantText: "Dobrý den, v příloze zasílám požadované dokumenty. Děkuji!\r\n",
		},
		{
			name: "declared koi8-u ukrainian base64",
			raw: headers + "Content-Type: text/plain; charset=\"KOI8-U\"\r\n" +
				"Content-Transfer-Encoding: base64\r\n\r\n5M/C0s/HzyDEztEsIMTRy9XAINrBINemxNDP16bE2C4=\r\n",
			wantText: "Доброго дня, дякую за відповідь.",
		},
		{
			name: "greek quoted printable utf8",
			raw: headers + "Content-Type: text/plain; charset=\"UTF-8\"\r\n" +
				"Content-Transfer-Encoding: quoted-printable\r\n\r\n" +
				"=CE=9A=CE=B1=CE=BB=CE=B7=CE=BC=CE=AD=CF=81=CE=B1 =CF=83=CE=B1=CF=82, =CE=B5=\r\n=CF=80=CE=B9=CF=83=CF=85=CE=BD=CE=AC=CF=80=CF=84=CF=89 =CF=84=CE=BF =CE=B1=\r\n=CF=81=CF=87=CE=B5=CE=AF=CE=BF. =CE=95=CF=85=CF=87=CE=B1=CF=81=CE=B9=CF=83=\r\n=CF=84=CF=8E =CF=80=CE=BF=CE=BB=CF=8D!\r\n",
			wantText: "Καλημέρα σας, επισυνάπτω το αρχείο. Ευχαριστώ πολύ!\r\n",
		},
		{
			name: "mixed cjk and latin quoted printable utf8",
			raw: headers + "Content-Type: text/plain; charset=\"UTF-8\"\r\n" +
				"Content-Transfer-Encoding: quoted-printable\r\n\r\n" +
				"Hello =E4=BD=A0=E5=A5=BD =E3=81=93=E3=82=93=E3=81=AB=E3=81=A1=E3=81=AF =EC=\r\n=95=88=EB=85=95=ED=95=98=EC=84=B8=EC=9A=94 =C3=87a va? Gr=C3=BC=C3=9Fe!\r\n",
			wantText: "Hello 你好 こんにちは 안녕하세요 Ça va? Grüße!\r\n",
		},
		{
			name: "declared gb18030 base64",
			raw: headers + "Content-Type: text/plain; charset=\"GB18030\"\r\n" +
				"Content-Transfer-Encoding: base64\r\n\r\nxOO6w6Os1eLKx0dCMTgwMzCx4MLrtcSy4srUz/vPoqGj\r\n",
			wantText: "你好，这是GB18030编码的测试消息。",
		},
		{
			name: "declared windows-1250 czech base64",
			raw: headers + "Content-Type: text/plain; charset=\"windows-1250\"\r\n" +
				"Content-Transfer-Encoding: base64\r\n\r\nRG9icv0gZGVuLCBk7Gt1amkgemEgb2Rwb3bs7y4=\r\n",
			wantText: "Dobrý den, děkuji za odpověď.",
		},
		{
			name: "declared iso-8859-15 euro sign base64",
			raw: headers + "Content-Type: text/plain; charset=\"ISO-8859-15\"\r\n" +
				"Content-Transfer-Encoding: base64\r\n\r\nUHJpeCA6IDQyIKQgc2V1bGVtZW50Lg==\r\n",
			wantText: "Prix : 42 € seulement.",
		},
		{
			name: "farsi base64 utf8",
			raw: headers + "Content-Type: text/plain; charset=\"UTF-8\"\r\n" +
				"Content-Transfer-Encoding: base64\r\n\r\n" +
				"2LPZhNin2YXYjCDZhNi32YHYp9mLINmB2KfbjNmEINm+24zZiNiz2Kog2LHYpyDYqNix2LHYs9uMINqp2YbbjNivLiDZhdiq2LTaqdix2YUh\r\n",
			wantText: "سلام، لطفاً فایل پیوست را بررسی کنید. متشکرم!",
		},
		{
			name: "tamil base64 utf8",
			raw: headers + "Content-Type: text/plain; charset=\"UTF-8\"\r\n" +
				"Content-Transfer-Encoding: base64\r\n\r\n" +
				"4K614K6j4K6V4K+N4K6V4K6u4K+NLCDgrofgrqPgr4jgrqrgr43grqrgr4jgrprgr40g4K6a4K6w4K6/4K6q4K6+4K6w4K+N4K6V4K+N4K6V4K614K+B4K6u4K+NLiDgrqjgrqngr43grrHgrr8h\r\n",
			wantText: "வணக்கம், இணைப்பைச் சரிபார்க்கவும். நன்றி!",
		},
		{
			name: "bengali base64 utf8",
			raw: headers + "Content-Type: text/plain; charset=\"UTF-8\"\r\n" +
				"Content-Transfer-Encoding: base64\r\n\r\n" +
				"4Kao4Kau4Ka44KeN4KaV4Ka+4KawLCDgprjgpoLgpq/gp4HgppXgp43gpqTgpr/gpp/gpr8g4Kam4KeH4KaW4KeB4Kao4KWkIOCmp+CmqOCnjeCmr+CmrOCmvuCmpiE=\r\n",
			wantText: "নমস্কার, সংযুক্তিটি দেখুন। ধন্যবাদ!",
		},
		{
			name: "georgian base64 utf8",
			raw: headers + "Content-Type: text/plain; charset=\"UTF-8\"\r\n" +
				"Content-Transfer-Encoding: base64\r\n\r\n" +
				"4YOS4YOQ4YOb4YOQ4YOg4YOv4YOd4YOR4YOQLCDhg5Lhg5vhg5Dhg5Phg5rhg53hg5Hhg5cg4YOe4YOQ4YOh4YOj4YOu4YOY4YOh4YOX4YOV4YOY4YOhIQ==\r\n",
			wantText: "გამარჯობა, გმადლობთ პასუხისთვის!",
		},
		{
			name: "declared utf-16 with le bom base64",
			raw: headers + "Content-Type: text/plain; charset=\"UTF-16\"\r\n" +
				"Content-Transfer-Encoding: base64\r\n\r\n//5PAGwA4QAsACAAdABlAHMAdABlACAAVQBUAEYALQAxADYALgA=\r\n",
			wantText: "\ufeffOlá, teste UTF-16.",
		},
		{
			name: "utf8 bom preserved in body",
			raw: headers + "Content-Type: text/plain; charset=\"UTF-8\"\r\n" +
				"Content-Transfer-Encoding: base64\r\n\r\n77u/T2zDoSBjb20gQk9N\r\n",
			wantText: "\ufeffOlá com BOM",
		},
		{
			name: "empty charset param",
			raw: headers + "Content-Type: text/plain; charset=\"\"\r\n" +
				"Content-Transfer-Encoding: quoted-printable\r\n\r\ne a=C3=AD?\r\n",
			wantText: "e aí?\r\n",
		},
		{
			name: "charset alias utf8 without hyphen",
			raw: headers + "Content-Type: text/plain; charset=utf8\r\n" +
				"Content-Transfer-Encoding: quoted-printable\r\n\r\ne a=C3=AD?\r\n",
			wantText: "e aí?\r\n",
		},
		{
			name: "charset alias latin1",
			raw: headers + "Content-Type: text/plain; charset=latin1\r\n" +
				"Content-Transfer-Encoding: quoted-printable\r\n\r\ne a=ED?\r\n",
			wantText: "e aí?\r\n",
		},
		{
			name:     "charset alias ansi_x3.4-1968",
			raw:      headers + "Content-Type: text/plain; charset=\"ansi_x3.4-1968\"\r\n\r\nplain ascii here\r\n",
			wantText: "plain ascii here\r\n",
		},
		{
			name: "uppercase transfer encoding",
			raw: headers + "Content-Type: text/plain; charset=\"UTF-8\"\r\n" +
				"Content-Transfer-Encoding: QUOTED-PRINTABLE\r\n\r\ne a=C3=AD?\r\n",
			wantText: "e aí?\r\n",
		},
		{
			name: "base64 with whitespace and missing padding",
			raw: headers + "Content-Type: text/plain; charset=\"UTF-8\"\r\n" +
				"Content-Transfer-Encoding: base64\r\n\r\nT2zDoSwg  dHVkbyBiZW0/IFNl\r\nZ3VlIG8gcmVsYXTDs3JpbyBlbSBhbmV4by4\r\n",
			wantText: "Olá, tudo bem? Segue o relatório em anexo.",
		},
		{
			name: "quoted printable lowercase hex",
			raw: headers + "Content-Type: text/plain; charset=\"UTF-8\"\r\n" +
				"Content-Transfer-Encoding: quoted-printable\r\n\r\ne a=c3=ad?\r\n",
			wantText: "e aí?\r\n",
		},
		{
			name: "quoted printable invalid escape and trailing equals",
			raw: headers + "Content-Type: text/plain; charset=\"UTF-8\"\r\n" +
				"Content-Transfer-Encoding: quoted-printable\r\n\r\n100=G1% sure=\r\n",
			wantText: "100=G1% sure",
		},
		{
			name: "quoted printable multibyte split across soft break",
			raw: headers + "Content-Type: text/plain; charset=\"UTF-8\"\r\n" +
				"Content-Transfer-Encoding: quoted-printable\r\n\r\ne a=C3=\r\n=AD?\r\n",
			wantText: "e aí?\r\n",
		},
		{
			name: "format flowed params after charset",
			raw: headers + "Content-Type: text/plain; charset=UTF-8; format=flowed; delsp=yes\r\n" +
				"Content-Transfer-Encoding: quoted-printable\r\n\r\ne a=C3=AD?\r\n",
			wantText: "e aí?\r\n",
		},
		{
			name: "subparts with different charsets latin1 plain utf8 html",
			raw: headers + "Content-Type: multipart/alternative; boundary=\"b\"\r\n\r\n" +
				"--b\r\nContent-Type: text/plain; charset=\"ISO-8859-1\"\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\ne a=ED?\r\n" +
				"--b\r\nContent-Type: text/html; charset=\"UTF-8\"\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n<div>e a=C3=AD?</div>\r\n--b--\r\n",
			wantText: "e aí?",
			wantHTML: "<div>e aí?</div>",
		},
		{
			name: "subparts with different charsets utf8 plain shift_jis html",
			raw: headers + "Content-Type: multipart/alternative; boundary=\"b\"\r\n\r\n" +
				"--b\r\nContent-Type: text/plain; charset=\"UTF-8\"\r\nContent-Transfer-Encoding: base64\r\n\r\n44GK5LiW6Kmx44Gr44Gq44Gj44Gm44GK44KK44G+44GZ44CC\r\n" +
				"--b\r\nContent-Type: text/html; charset=\"Shift_JIS\"\r\nContent-Transfer-Encoding: base64\r\n\r\nPGh0bWw+PGJvZHk+gqiMqZDPguCC6IKgguiCqoLGgqSCsoK0gqKC3IK3gUI8L2JvZHk+PC9odG1sPg==\r\n--b--\r\n",
			wantText: "お世話になっております。",
			wantHTML: "<html><body>お見積もりありがとうございます。</body></html>",
		},
		{
			name: "html meta-only charset shift_jis detected",
			raw: headers + "Content-Type: text/html\r\nContent-Transfer-Encoding: base64\r\n\r\n" +
				"PGh0bWw+PGhlYWQ+PG1ldGEgY2hhcnNldD0ic2hpZnRfamlzIj48L2hlYWQ+PGJvZHk+gqiMqZDPguCC6IKgguiCqoLGgqSCsoK0gqKC3IK3gUI8L2JvZHk+PC9odG1sPg==\r\n",
			wantText: "お見積もりありがとうございます。",
			wantHTML: "<html><head><meta charset=\"shift_jis\"></head><body>お見積もりありがとうございます。</body></html>",
		},
		{
			name: "subject encoded word gb2312",
			raw: "From: a@example.com\r\nTo: b@example.com\r\nSubject: =?GB2312?B?sai827Wl?=\r\n" +
				"Content-Type: text/plain\r\n\r\nbody\r\n",
			wantText:    "body\r\n",
			wantSubject: "报价单",
		},
		{
			name: "subject encoded word koi8-r",
			raw: "From: a@example.com\r\nTo: b@example.com\r\nSubject: =?KOI8-R?B?896j1A==?=\r\n" +
				"Content-Type: text/plain\r\n\r\nbody\r\n",
			wantText:    "body\r\n",
			wantSubject: "Счёт",
		},
		{
			name: "subject folded adjacent encoded words",
			raw: "From: a@example.com\r\nTo: b@example.com\r\nSubject: =?UTF-8?Q?Relat=C3=B3rio_?=\r\n =?UTF-8?Q?mensal_de_agosto?=\r\n" +
				"Content-Type: text/plain\r\n\r\nbody\r\n",
			wantText:    "body\r\n",
			wantSubject: "Relatório mensal de agosto",
		},
		{
			name: "encoded word subject quoted printable",
			raw: "From: a@example.com\r\nTo: b@example.com\r\n" +
				"Subject: =?UTF-8?Q?Relat=C3=B3rio_mensal?=\r\n" +
				"Content-Type: text/plain; charset=\"UTF-8\"\r\n\r\nbody\r\n",
			wantText:    "body\r\n",
			wantSubject: "Relatório mensal",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			envelope, err := mimeParser.ReadEnvelope(strings.NewReader(tt.raw))
			if err != nil {
				t.Fatalf("reading envelope: %v", err)
			}
			if envelope.Text != tt.wantText {
				t.Errorf("text: got %q, want %q", envelope.Text, tt.wantText)
			}
			if envelope.HTML != tt.wantHTML {
				t.Errorf("html: got %q, want %q", envelope.HTML, tt.wantHTML)
			}
			if tt.wantSubject != "" && envelope.GetHeader("Subject") != tt.wantSubject {
				t.Errorf("subject: got %q, want %q", envelope.GetHeader("Subject"), tt.wantSubject)
			}
		})
	}
}

func TestSearchMessagesExcludesDeletedAndOldMessages(t *testing.T) {
	for _, extended := range []bool{false, true} {
		name := "SEARCH"
		if extended {
			name = "ESEARCH"
		}
		t.Run(name, func(t *testing.T) {
			user := imapmemserver.NewUser("test", "" /* password */)
			require.NoError(t, user.Create("INBOX", nil /* options */))
			caps := imap.CapSet{imap.CapIMAP4rev1: {}}
			if extended {
				caps[imap.CapESearch] = struct{}{}
			}
			server := imapserver.New(&imapserver.Options{
				NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
					return imapmemserver.NewUserSession(user), &imapserver.GreetingData{PreAuth: true}, nil
				},
				Caps: caps,
			})
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			require.NoError(t, err)
			t.Cleanup(func() { server.Close() })
			go server.Serve(listener)
			client, err := imapclient.DialInsecure(listener.Addr().String(), nil /* options */)
			require.NoError(t, err)
			t.Cleanup(func() { client.Close() })

			for _, message := range []struct {
				token string
				flags []imap.Flag
				date  time.Time
			}{
				{token: "first", date: time.Now()},
				{token: "deleted", flags: []imap.Flag{imap.FlagDeleted}, date: time.Now()},
				{token: "seen", flags: []imap.Flag{imap.FlagSeen}, date: time.Now()},
				{token: "old", date: time.Now().Add(-72 * time.Hour)},
			} {
				raw := "From: billing@example.com\r\nTo: support@example.com\r\n" +
					headerAliasVerification + ": " + message.token + "\r\n" +
					headerLibredeskLoopPrevention + ": inbox-uuid\r\n\r\nverification"
				cmd := client.Append("INBOX", int64(len(raw)), &imap.AppendOptions{Flags: message.flags, Time: message.date})
				_, err := io.WriteString(cmd, raw)
				require.NoError(t, err)
				require.NoError(t, cmd.Close())
				_, err = cmd.Wait()
				require.NoError(t, err)
			}
			_, err = client.Select("INBOX", nil /* options */).Wait()
			require.NoError(t, err)

			logger := logf.New(logf.Opts{Writer: io.Discard})
			var processed []string
			e := &Email{
				primary: "support@example.com",
				uuid:    "inbox-uuid",
				lo:      &logger,
				aliasVerificationCallback: func(ctx context.Context, token, from string) error {
					processed = append(processed, token)
					return nil
				},
			}
			since := time.Now().Add(-24 * time.Hour)
			results, err := e.searchMessages(client, since)
			require.NoError(t, err)
			require.Equal(t, []uint32{1, 3}, results.AllSeqNums())
			if extended {
				require.Equal(t, uint32(1), results.Min)
				require.Equal(t, uint32(3), results.Max)
			}
			require.NoError(t, e.fetchAndProcessMessages(t.Context(), client, results, e.id))
			require.Equal(t, []string{"first", "seen"}, processed)
			results, err = e.searchMessages(client, since)
			require.NoError(t, err)
			require.Empty(t, results.AllSeqNums())
		})
	}
}

func TestFetchCompletionFailureIsReturned(t *testing.T) {
	for _, envelope := range []bool{true, false} {
		name := "body"
		if envelope {
			name = "headers"
		}
		t.Run(name, func(t *testing.T) {
			user := imapmemserver.NewUser("test", "" /** password **/)
			require.NoError(t, user.Create("INBOX", nil /** options **/))
			server := imapserver.New(&imapserver.Options{
				NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
					return &failingFetchSession{Session: imapmemserver.NewUserSession(user), failEnvelope: envelope}, &imapserver.GreetingData{PreAuth: true}, nil
				},
				Caps: imap.CapSet{imap.CapIMAP4rev1: {}},
			})
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			require.NoError(t, err)
			t.Cleanup(func() { server.Close() })
			go server.Serve(listener)
			client, err := imapclient.DialInsecure(listener.Addr().String(), nil /** options **/)
			require.NoError(t, err)
			t.Cleanup(func() { client.Close() })
			raw := "From: customer@example.com\r\nTo: support@example.com\r\nMessage-ID: <fetch-test@example.com>\r\n\r\nHello"
			appendCmd := client.Append("INBOX", int64(len(raw)), nil /** options **/)
			_, err = io.WriteString(appendCmd, raw)
			require.NoError(t, err)
			require.NoError(t, appendCmd.Close())
			_, err = appendCmd.Wait()
			require.NoError(t, err)
			_, err = client.Select("INBOX", nil /** options **/).Wait()
			require.NoError(t, err)
			results, err := client.Search(&imap.SearchCriteria{}, nil /** options **/).Wait()
			require.NoError(t, err)
			var logs bytes.Buffer
			logger := logf.New(logf.Opts{Writer: &logs})
			e := &Email{primary: "support@example.com", lo: &logger, messageStore: &fakeMessageStore{}, userStore: fakeUserStore{}}
			err = e.fetchAndProcessMessages(t.Context(), client, results, 1 /** inboxID **/)
			if envelope {
				require.ErrorContains(t, err, "forced fetch failure")
			} else {
				require.NoError(t, err)
				require.Contains(t, logs.String(), "forced fetch failure")
				require.Contains(t, logs.String(), "level=error")
			}
		})
	}
}

func TestIMAPConnTimeout(t *testing.T) {
	for _, operation := range []string{"read", "write"} {
		for _, transfers := range []int{0, 4} {
			t.Run(fmt.Sprintf("%s/transfers=%d", operation, transfers), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					ctx, cancel := context.WithCancelCause(t.Context())
					defer cancel(nil /* cause */)
					local, peer := net.Pipe()
					defer local.Close()
					defer peer.Close()
					conn := &imapConn{Conn: local, timeout: imapIOTimeout, cancel: cancel}
					go func() {
						for range transfers {
							time.Sleep(imapIOTimeout / 2)
							if operation == "read" {
								_, err := peer.Write([]byte("x"))
								require.NoError(t, err)
							} else {
								_, err := peer.Read(make([]byte, 1))
								require.NoError(t, err)
							}
						}
					}()
					transfer := func() error {
						require.NoError(t, conn.SetDeadline(time.Time{}))
						if operation == "read" {
							_, err := conn.Read(make([]byte, 1))
							return err
						}
						_, err := conn.Write([]byte("x"))
						return err
					}
					started := time.Now()
					for range transfers {
						require.NoError(t, transfer())
						require.NoError(t, ctx.Err())
					}
					if transfers > 0 {
						require.Greater(t, time.Since(started), imapIOTimeout)
					}
					started = time.Now()
					require.ErrorIs(t, transfer(), os.ErrDeadlineExceeded)
					require.Equal(t, imapIOTimeout, time.Since(started))
					require.ErrorIs(t, context.Cause(ctx), os.ErrDeadlineExceeded)
				})
			})
		}
	}
}

func TestIMAPConnNonTimeoutErrors(t *testing.T) {
	for _, operation := range []string{"read", "write"} {
		for _, failure := range []string{"closed_connection", "peer_disconnect"} {
			t.Run(operation+"/"+failure, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					ctx, cancel := context.WithCancelCause(t.Context())
					defer cancel(nil /* cause */)
					local, peer := net.Pipe()
					defer local.Close()
					defer peer.Close()
					conn := &imapConn{Conn: local, timeout: imapIOTimeout, cancel: cancel}
					want := io.ErrClosedPipe
					if failure == "closed_connection" {
						require.NoError(t, local.Close())
					} else {
						go func() {
							synctest.Wait()
							peer.Close()
						}()
						if operation == "read" {
							want = io.EOF
						}
					}
					started := time.Now()
					var n int
					var err error
					if operation == "read" {
						n, err = conn.Read(make([]byte, 1))
					} else {
						n, err = conn.Write([]byte("x"))
					}
					require.Zero(t, n)
					require.ErrorIs(t, err, want)
					require.NoError(t, context.Cause(ctx))
					require.Less(t, time.Since(started), imapIOTimeout)
				})
			})
		}
	}
}

func TestIMAPFetchContinuesWhileDataArrives(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancelCause(t.Context())
		defer cancel(nil /* cause */)
		local, peer := net.Pipe()
		defer local.Close()
		defer peer.Close()
		conn := &imapConn{Conn: local, timeout: imapIOTimeout, cancel: cancel}
		serverDone := make(chan error, 1)
		go func() {
			if _, err := io.WriteString(peer, "* PREAUTH [CAPABILITY IMAP4rev1] ready\r\n"); err != nil {
				serverDone <- err
				return
			}
			line, err := bufio.NewReader(peer).ReadString('\n')
			if err != nil {
				serverDone <- err
				return
			}
			tag, _, _ := strings.Cut(line, " ")
			response := "* 1 FETCH (BODY[] {8}\r\nmessage!)\r\n" + tag + " OK fetched\r\n"
			for i := range len(response) {
				time.Sleep(time.Minute)
				if _, err := io.WriteString(peer, response[i:i+1]); err != nil {
					serverDone <- err
					return
				}
			}
			serverDone <- nil
		}()
		client := imapclient.New(conn, nil /* options */)
		defer client.Close()
		started := time.Now()
		messages, err := client.Fetch(imap.SeqSetNum(1), &imap.FetchOptions{BodySection: []*imap.FetchItemBodySection{{}}}).Collect()
		require.NoError(t, err)
		require.Len(t, messages, 1)
		require.Equal(t, "message!", string(messages[0].FindBodySection(&imap.FetchItemBodySection{})))
		require.Greater(t, time.Since(started), imapIOTimeout)
		require.NoError(t, ctx.Err())
		require.NoError(t, <-serverDone)
	})
}

func TestIMAPClientStopsOnNetworkTimeout(t *testing.T) {
	for _, stage := range []string{"greeting", "LOGIN", "SELECT", "SEARCH", "headers", "header_literal", "body", "literal", "LOGOUT", "STARTTLS", "tls_handshake"} {
		t.Run(stage, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancelCause(t.Context())
				defer cancel(nil /* cause */)
				local, peer := net.Pipe()
				defer local.Close()
				defer peer.Close()
				conn := &imapConn{Conn: local, timeout: time.Second, cancel: cancel}
				stop := context.AfterFunc(ctx, func() { conn.Close() })
				defer stop()
				serverDone := make(chan error, 1)
				go func() { serverDone <- serveStalledMailbox(peer, stage, make(chan struct{})) }()
				options := &imapclient.Options{TLSConfig: &tls.Config{ServerName: "localhost"}}
				var client *imapclient.Client
				var err error
				switch stage {
				case "STARTTLS":
					client, err = imapclient.NewStartTLS(conn, options)
				case "tls_handshake":
					err = tls.Client(conn, options.TLSConfig).HandshakeContext(ctx)
				default:
					client = imapclient.New(conn, options)
					err = client.Login("test", "secret").Wait()
					if err == nil {
						_, err = client.Select("INBOX", nil /* options */).Wait()
					}
					var searchResults *imap.SearchData
					if err == nil {
						searchResults, err = client.Search(&imap.SearchCriteria{}, nil /* options */).Wait()
					}
					if err == nil {
						logger := logf.New(logf.Opts{Writer: io.Discard})
						e := &Email{
							primary: "support@example.com", lo: &logger,
							messageStore: &fakeMessageStore{}, userStore: fakeUserStore{},
						}
						err = e.fetchAndProcessMessages(ctx, client, searchResults, e.Identifier())
					}
					if err == nil {
						err = client.Logout().Wait()
					}
				}
				require.Error(t, err)
				require.ErrorIs(t, context.Cause(ctx), os.ErrDeadlineExceeded)
				if client != nil {
					client.Close()
				}
				require.NoError(t, <-serverDone)
			})
		})
	}
}

func TestProcessMailboxStopsOnCancellation(t *testing.T) {
	for _, stage := range []string{"greeting", "starttls_greeting", "LOGIN", "SELECT", "SEARCH", "headers", "header_literal", "body", "literal", "STARTTLS", "tls_handshake"} {
		for _, cancellation := range []string{"cancel", "deadline", "network_timeout"} {
			t.Run(stage+"/"+cancellation, func(t *testing.T) {
				t.Parallel()
				listener, err := net.Listen("tcp", "127.0.0.1:0")
				require.NoError(t, err)
				t.Cleanup(func() { listener.Close() })
				stalled := make(chan struct{})
				serverDone := make(chan error, 1)
				go func() {
					conn, err := listener.Accept()
					if err != nil {
						serverDone <- err
						return
					}
					defer conn.Close()
					serverDone <- serveStalledMailbox(conn, stage, stalled)
				}()

				ctx, cancel := context.WithCancelCause(t.Context())
				defer cancel(nil /* cause */)
				if cancellation == "deadline" {
					var cancelDeadline context.CancelFunc
					ctx, cancelDeadline = context.WithTimeout(ctx, 500*time.Millisecond)
					defer cancelDeadline()
				}
				logger := logf.New(logf.Opts{Writer: io.Discard})
				authFailed := false
				e := &Email{
					primary: "support@example.com", lo: &logger,
					messageStore: &fakeMessageStore{}, userStore: fakeUserStore{},
					authStatusCallback: func(_ int, ok bool) { authFailed = !ok },
				}
				cfg := imodels.IMAPConfig{
					Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port,
					Username: "test", Password: "secret", Mailbox: "INBOX", TLSType: "none",
				}
				switch stage {
				case "STARTTLS", "starttls_greeting":
					cfg.TLSType = "starttls"
				case "tls_handshake":
					cfg.TLSType = "tls"
				}
				done := make(chan error, 1)
				go func() { done <- e.processMailbox(ctx, time.Hour, cfg) }()
				select {
				case <-stalled:
				case err := <-serverDone:
					t.Fatalf("server stopped before %s: %v", stage, err)
				case <-time.After(3 * time.Second):
					t.Fatal("scan did not reach the stalled operation")
				}
				want := context.DeadlineExceeded
				switch cancellation {
				case "cancel":
					cancel(nil /* cause */)
					want = context.Canceled
				case "network_timeout":
					cancel(os.ErrDeadlineExceeded)
					want = os.ErrDeadlineExceeded
				}
				select {
				case err := <-done:
					require.ErrorIs(t, err, want)
				case <-time.After(3 * time.Second):
					t.Fatal("cancellation did not release the stalled scan")
				}
				require.False(t, authFailed, "cancellation must not mark credentials invalid")
				require.Empty(t, e.messageStore.(*fakeMessageStore).enqueued)
				require.NoError(t, <-serverDone)
			})
		}
	}
}

func TestReadMailboxLogsDeadlineAndAllowsNextScan(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { listener.Close() })
	serverDone := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			serverDone <- err
			return
		}
		defer conn.Close()
		serverDone <- serveStalledMailbox(conn, "SELECT", make(chan struct{}))
	}()
	var logs bytes.Buffer
	logger := logf.New(logf.Opts{Writer: &logs})
	e := &Email{
		id: 803, primary: "support@example.com", lo: &logger,
		messageStore: &fakeMessageStore{}, userStore: fakeUserStore{},
	}
	cfg := imodels.IMAPConfig{
		Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port,
		Username: "test", Password: "secret", Mailbox: "INBOX", TLSType: "none",
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	e.readMailbox(ctx, time.Hour, cfg)
	require.NoError(t, <-serverDone)
	require.Contains(t, logs.String(), "context deadline exceeded")
	require.Contains(t, logs.String(), "inbox_id=803")

	go func() { serverDone <- serveEncodedSenderEnvelope(listener, "Customer") }()
	require.NoError(t, e.processMailbox(t.Context(), time.Hour, cfg))
	require.NoError(t, <-serverDone)
	require.Len(t, e.messageStore.(*fakeMessageStore).enqueued, 1)
}

func TestProcessMailboxRejectsTruncatedMessage(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer listener.Close()
	serverDone := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			serverDone <- err
			return
		}
		defer conn.Close()
		serverDone <- serveStalledMailbox(conn, "truncated_body", nil /* stalled */)
	}()
	var logs bytes.Buffer
	logger := logf.New(logf.Opts{Writer: &logs})
	store := &fakeMessageStore{}
	e := &Email{primary: "support@example.com", lo: &logger, messageStore: store, userStore: fakeUserStore{}}
	cfg := imodels.IMAPConfig{
		Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port,
		Username: "test", Password: "secret", Mailbox: "INBOX", TLSType: "none",
	}
	require.NoError(t, e.processMailbox(t.Context(), time.Hour, cfg))
	require.NoError(t, <-serverDone)
	require.Empty(t, store.enqueued)
	require.Contains(t, logs.String(), "unexpected EOF")
}

func TestProcessMailboxIgnoresUnansweredLogout(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer listener.Close()
	serverDone := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			serverDone <- err
			return
		}
		defer conn.Close()
		serverDone <- serveStalledMailbox(conn, "LOGOUT", make(chan struct{}))
	}()
	logger := logf.New(logf.Opts{Writer: io.Discard})
	store := &fakeMessageStore{}
	e := &Email{primary: "support@example.com", lo: &logger, messageStore: store, userStore: fakeUserStore{}}
	cfg := imodels.IMAPConfig{
		Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port,
		Username: "test", Password: "secret", Mailbox: "INBOX", TLSType: "none",
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	require.NoError(t, e.processMailbox(ctx, time.Hour, cfg))
	require.NoError(t, <-serverDone)
	require.Len(t, store.enqueued, 1)
}

func TestProcessMailboxIPv6Host(t *testing.T) {
	listener, err := net.Listen("tcp", "[::1]:0")
	if err != nil {
		t.Skipf("IPv6 loopback unavailable: %v", err)
	}
	defer listener.Close()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			io.WriteString(conn, "* BYE reached server\r\n")
			conn.Close()
		}
	}()
	logger := logf.New(logf.Opts{Writer: io.Discard})
	e := &Email{lo: &logger}
	for _, host := range []string{"::1", "[::1]"} {
		cfg := imodels.IMAPConfig{Host: host, Port: listener.Addr().(*net.TCPAddr).Port, TLSType: "none"}
		require.ErrorContains(t, e.processMailbox(t.Context(), time.Hour, cfg), "reached server")
	}
}

func TestProcessMailboxGreeting(t *testing.T) {
	certServer := httptest.NewTLSServer(nil /* handler */)
	t.Cleanup(certServer.Close)
	tlsConfig := certServer.TLS.Clone()
	tlsConfig.NextProtos = []string{"imap"}

	for _, tc := range []struct {
		mode, greeting, firstCommand string
		oauth                        bool
	}{
		{mode: "none", greeting: "OK", firstCommand: "LOGIN"},
		{mode: "tls", greeting: "OK", firstCommand: "LOGIN"},
		{mode: "tls", greeting: "OK", firstCommand: "AUTHENTICATE", oauth: true},
		{mode: "starttls", greeting: "OK", firstCommand: "STARTTLS"},
		{mode: "none", greeting: "PREAUTH", firstCommand: "SELECT"},
		{mode: "tls", greeting: "PREAUTH", firstCommand: "SELECT", oauth: true},
		{mode: "starttls", greeting: "PREAUTH"},
		{mode: "none", greeting: "BYE"},
		{mode: "tls", greeting: "BYE"},
		{mode: "starttls", greeting: "BYE"},
	} {
		t.Run(tc.mode+"/"+tc.greeting+"/"+tc.firstCommand, func(t *testing.T) {
			t.Parallel()
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			require.NoError(t, err)
			defer listener.Close()
			if tc.mode == "tls" {
				listener = tls.NewListener(listener, tlsConfig)
			}

			logger := logf.New(logf.Opts{Writer: io.Discard})
			authChanged := false
			e := &Email{
				lo:                 &logger,
				authStatusCallback: func(int, bool) { authChanged = true },
			}
			if tc.oauth {
				e.authType = imodels.AuthTypeOAuth2
				e.xoauth2 = true
				e.oauth = &imodels.OAuthConfig{AccessToken: "test", ExpiresAt: time.Now().Add(time.Hour)}
			}
			cfg := imodels.IMAPConfig{
				Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port,
				Username: "test", Password: "secret", Mailbox: "INBOX",
				TLSType: tc.mode, TLSSkipVerify: true,
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- e.processMailbox(ctx, time.Hour, cfg) }()

			conn, err := listener.Accept()
			require.NoError(t, err)
			defer conn.Close()
			require.NoError(t, conn.SetDeadline(time.Now().Add(3*time.Second)))
			// Hold back the line ending to catch commands sent before the full greeting arrives.
			_, err = fmt.Fprintf(conn, "* %s [CAPABILITY IMAP4rev1 STARTTLS AUTH=XOAUTH2] server", tc.greeting)
			require.NoError(t, err)
			require.NoError(t, conn.SetReadDeadline(time.Now().Add(100*time.Millisecond)))
			_, err = conn.Read(make([]byte, 1))
			require.ErrorIs(t, err, os.ErrDeadlineExceeded)
			require.NoError(t, conn.SetReadDeadline(time.Now().Add(3*time.Second)))
			_, err = io.WriteString(conn, "\r\n")
			require.NoError(t, err)

			line, err := bufio.NewReader(conn).ReadString('\n')
			if tc.firstCommand == "" {
				require.Empty(t, line)
				require.ErrorIs(t, err, io.EOF)
				require.ErrorContains(t, <-done, "greeting")
				require.False(t, authChanged)
				return
			}
			require.NoError(t, err)
			fields := strings.Fields(line)
			require.GreaterOrEqual(t, len(fields), 2)
			require.Equal(t, tc.firstCommand, fields[1])
			cancel()
			require.ErrorIs(t, <-done, context.Canceled)
		})
	}
}

func TestProcessMailboxKeepsAuthErrorWhenConnectionDropsAfterGreeting(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer listener.Close()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			io.WriteString(conn, "* OK ready\r\n")
			conn.Close()
		}
	}()
	logger := logf.New(logf.Opts{Writer: io.Discard})
	cleared := false
	e := &Email{
		lo: &logger,
		authStatusCallback: func(_ int, ok bool) {
			if ok {
				cleared = true
			}
		},
	}
	cfg := imodels.IMAPConfig{
		Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port,
		Username: "test", Password: "secret", Mailbox: "INBOX", TLSType: "none",
	}
	// The client reads the connection state while the server is closing it, so one attempt can pass by chance.
	for range 50 {
		require.Error(t, e.processMailbox(t.Context(), time.Hour, cfg))
	}
	require.False(t, cleared, "a dropped connection must not report the credentials as accepted")
}

func TestProcessMailboxTLS(t *testing.T) {
	certServer := httptest.NewTLSServer(nil /* handler */)
	t.Cleanup(certServer.Close)
	for _, tlsType := range []string{"tls", "starttls"} {
		t.Run(tlsType, func(t *testing.T) {
			user := imapmemserver.NewUser("test", "secret")
			require.NoError(t, user.Create("INBOX", nil /* options */))
			mem := imapmemserver.New()
			mem.AddUser(user)
			tlsConfig := certServer.TLS.Clone()
			tlsConfig.NextProtos = []string{"imap"}
			server := imapserver.New(&imapserver.Options{
				NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
					return mem.NewSession(), nil, nil
				},
				Caps: imap.CapSet{imap.CapIMAP4rev1: {}}, TLSConfig: tlsConfig,
			})
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			require.NoError(t, err)
			t.Cleanup(func() { server.Close() })
			if tlsType == "tls" {
				listener = tls.NewListener(listener, tlsConfig)
			}
			go server.Serve(listener)
			logger := logf.New(logf.Opts{Writer: io.Discard})
			expired := false
			e := &Email{
				primary: "support@example.com", lo: &logger,
				aliasExpiryCallback: func(ctx context.Context, _ time.Time) error {
					_, ok := ctx.Deadline()
					require.False(t, ok)
					expired = true
					return nil
				},
			}
			cfg := imodels.IMAPConfig{
				Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port,
				Username: "test", Password: "secret", Mailbox: "INBOX",
				TLSType: tlsType, TLSSkipVerify: true,
			}
			require.NoError(t, e.processMailbox(t.Context(), time.Hour, cfg))
			require.True(t, expired)
		})
	}
}

func mailboxProcessor(t testing.TB) func(*testing.T, string, string) models.IncomingMessage {
	t.Helper()
	user := imapmemserver.NewUser("test", "secret")
	require.NoError(t, user.Create("INBOX", nil /* options */))
	mem := imapmemserver.New()
	mem.AddUser(user)
	server := imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return mem.NewSession(), nil, nil
		},
		Caps:         imap.CapSet{imap.CapIMAP4rev1: {}},
		InsecureAuth: true,
	})
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { server.Close() })
	go server.Serve(listener)
	client, err := imapclient.DialInsecure(listener.Addr().String(), nil /* options */)
	require.NoError(t, err)
	t.Cleanup(func() { client.Close() })
	require.NoError(t, client.Login("test", "secret").Wait())

	logger := logf.New(logf.Opts{Writer: io.Discard})
	store := &fakeMessageStore{}
	e := &Email{
		primary:      "support@example.com",
		uuid:         "inbox-uuid",
		lo:           &logger,
		messageStore: store,
		userStore:    fakeUserStore{},
	}
	host, port, err := net.SplitHostPort(listener.Addr().String())
	require.NoError(t, err)
	portNum, err := strconv.Atoi(port)
	require.NoError(t, err)
	cfg := imodels.IMAPConfig{Host: host, Port: portNum, Username: "test", Password: "secret", Mailbox: "INBOX", TLSType: "none"}
	_, err = client.Select("INBOX", nil /* options */).Wait()
	require.NoError(t, err)
	return func(t *testing.T, subject, from string) models.IncomingMessage {
		t.Helper()
		store.enqueued = nil
		raw := "From: " + from + " <jorg@example.com>\r\nTo: support@example.com\r\n" +
			"Subject: " + subject + "\r\n" +
			"Message-ID: <decode-test@example.com>\r\n\r\nbody"
		appendCmd := client.Append("INBOX", int64(len(raw)), nil /* options */)
		_, err = io.WriteString(appendCmd, raw)
		require.NoError(t, err)
		require.NoError(t, appendCmd.Close())
		_, err = appendCmd.Wait()
		require.NoError(t, err)

		require.NoError(t, e.processMailbox(t.Context(), time.Hour, cfg))
		require.Len(t, store.enqueued, 1)
		require.Equal(t, "body", store.enqueued[0].Content)
		require.Equal(t, "jorg@example.com", store.enqueued[0].Contact.Email.String)
		require.NoError(t, client.Store(imap.SeqSetNum(1), &imap.StoreFlags{
			Op: imap.StoreFlagsAdd, Flags: []imap.Flag{imap.FlagDeleted},
		}, nil /* options */).Close())
		require.NoError(t, client.Expunge().Close())
		return store.enqueued[0]
	}
}

// Raw responses preserve the sender charset that imapmemserver converts before delivery.
func serveEncodedSenderEnvelope(listener net.Listener, from string) error {
	conn, err := listener.Accept()
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return err
	}
	if _, err := io.WriteString(conn, "* OK [CAPABILITY IMAP4rev1] ready\r\n"); err != nil {
		return err
	}
	headers := "Message-ID: <sender-test@example.com>\r\n\r\n"
	raw := "From: Plain Sender <jorg@example.com>\r\nTo: support@example.com\r\n" +
		"Subject: Sender test\r\n" + headers + "body"
	envelope := fmt.Sprintf("(NIL \"Sender test\" ((%s NIL \"jorg\" \"example.com\")) NIL NIL NIL NIL NIL NIL \"<sender-test@example.com>\")", strconv.Quote(from))
	replies := []struct {
		command, response string
	}{
		{"LOGIN ", "{tag} OK [CAPABILITY IMAP4rev1] logged in\r\n"},
		{"SELECT ", "* 1 EXISTS\r\n* OK [UIDVALIDITY 1] valid\r\n{tag} OK [READ-WRITE] selected\r\n"},
		{"SEARCH ", "* SEARCH 1\r\n{tag} OK searched\r\n"},
		{"FETCH ", fmt.Sprintf("* 1 FETCH (UID 1 ENVELOPE %s BODY[HEADER.FIELDS (MESSAGE-ID)] {%d}\r\n%s)\r\n{tag} OK fetched\r\n", envelope, len(headers), headers)},
		{"FETCH ", fmt.Sprintf("* 1 FETCH (BODY[] {%d}\r\n%s)\r\n{tag} OK fetched\r\n", len(raw), raw)},
		{"LOGOUT", "* BYE closing\r\n{tag} OK logged out\r\n"},
	}
	reader := bufio.NewReader(conn)
	for _, reply := range replies {
		line, err := reader.ReadString('\n')
		if err != nil {
			return err
		}
		tag, command, ok := strings.Cut(line, " ")
		if !ok || !strings.HasPrefix(command, reply.command) {
			return fmt.Errorf("expected %s, got %q", reply.command, line)
		}
		if _, err := io.WriteString(conn, strings.ReplaceAll(reply.response, "{tag}", tag)); err != nil {
			return err
		}
	}
	return nil
}

func TestOriginalSenderHeaders(t *testing.T) {
	for _, tt := range []struct {
		name       string
		headers    []string
		raw        string
		want       string
		wantHeader string
		blocked    bool
		fromOwned  bool
		from       string
	}{
		{name: "disabled", raw: "Reply-To: customer@example.com\r\n", want: "forms@example.com"},
		{name: "missing", headers: []string{"Reply-To"}, want: "forms@example.com"},
		{name: "empty", headers: []string{"Reply-To"}, raw: "Reply-To: \r\n", want: "forms@example.com"},
		{name: "reply address", headers: []string{"Reply-To"}, raw: "Reply-To: Customer Name <CUSTOMER@example.com>\r\n", want: "customer@example.com", wantHeader: "Reply-To"},
		{name: "priority", headers: []string{"Reply-To", "X-Original-Sender"}, raw: "Reply-To: customer@example.com\r\nX-Original-Sender: other@example.com\r\n", want: "customer@example.com", wantHeader: "Reply-To"},
		{name: "reversed priority", headers: []string{"X-Original-Sender", "Reply-To"}, raw: "Reply-To: customer@example.com\r\nX-Original-Sender: other@example.com\r\n", want: "other@example.com", wantHeader: "X-Original-Sender"},
		{name: "invalid fallback", headers: []string{"Reply-To", "X-Original-Sender"}, raw: "Reply-To: invalid\r\nX-Original-Sender: customer@example.com\r\n", want: "customer@example.com", wantHeader: "X-Original-Sender"},
		{name: "custom header", headers: []string{"X-Form-Customer"}, raw: "X-Form-Customer: customer@example.com\r\n", want: "customer@example.com", wantHeader: "X-Form-Customer"},
		{name: "case insensitive", headers: []string{"reply-to"}, raw: "Reply-To: customer@example.com\r\n", want: "customer@example.com", wantHeader: "reply-to"},
		{name: "same address", headers: []string{"Reply-To"}, raw: "Reply-To: FORMS@example.com\r\n", want: "forms@example.com"},
		{name: "owned address skipped", headers: []string{"Reply-To"}, raw: "Reply-To: support@example.com, customer@example.com\r\n", want: "customer@example.com", wantHeader: "Reply-To"},
		{name: "from before reply address", headers: []string{"From", "Reply-To"}, raw: "Reply-To: customer@example.com\r\n", want: "forms@example.com"},
		{name: "from after reply address", headers: []string{"Reply-To", "From"}, raw: "Reply-To: customer@example.com\r\n", want: "customer@example.com", wantHeader: "Reply-To"},
		{name: "case insensitive from", headers: []string{"fRoM", "Reply-To"}, raw: "Reply-To: customer@example.com\r\n", want: "forms@example.com"},
		{name: "repeated from", headers: []string{"From", "From", "Reply-To"}, raw: "Reply-To: customer@example.com\r\n", want: "forms@example.com"},
		{name: "owned from skipped", headers: []string{"From", "Reply-To"}, raw: "Reply-To: customer@example.com\r\n", want: "customer@example.com", wantHeader: "Reply-To", fromOwned: true},
		{name: "owned from ignores reply address without config", raw: "Reply-To: customer@example.com\r\n", want: "forms@example.com", fromOwned: true},
		{name: "owned from without reply address", fromOwned: true, want: "forms@example.com"},
		{name: "owned from with owned reply address", raw: "Reply-To: support@example.com\r\n", fromOwned: true, want: "forms@example.com"},
		{name: "owned from keeps configured priority", headers: []string{"X-Original-Sender"}, raw: "X-Original-Sender: other@example.com\r\nReply-To: customer@example.com\r\n", want: "other@example.com", wantHeader: "X-Original-Sender", fromOwned: true},
		{name: "encoded name with comma", headers: []string{"Reply-To"}, raw: "Reply-To: =?UTF-8?Q?M=C3=BCller=2C_Hans?= <hans@example.com>\r\n", want: "hans@example.com", wantHeader: "Reply-To"},
		{name: "encoded name in custom header", headers: []string{"X-Form-Customer"}, raw: "X-Form-Customer: =?UTF-8?Q?M=C3=BCller=2C_Hans?= <hans@example.com>\r\n", want: "hans@example.com", wantHeader: "X-Form-Customer"},
		{name: "from inbox reply address ignores reply address without config", raw: "Reply-To: customer@example.com\r\n", from: "help@example.com", want: "help@example.com"},
		{name: "inbox reply address skipped", headers: []string{"Reply-To"}, raw: "Reply-To: Help <help@example.com>, customer@example.com\r\n", want: "customer@example.com", wantHeader: "Reply-To"},
		{name: "conversation reply address skipped", headers: []string{"Reply-To"}, raw: "Reply-To: support+conv-13216cf7-6626-4b0d-a938-46ce65a20701@example.com\r\n", want: "forms@example.com"},
		{name: "custom header before from", headers: []string{"X-Original-Sender", "From", "Reply-To"}, raw: "X-Original-Sender: other@example.com\r\nReply-To: customer@example.com\r\n", want: "other@example.com", wantHeader: "X-Original-Sender"},
		{name: "blocked contact", headers: []string{"Reply-To"}, raw: "Reply-To: customer@example.com\r\n", blocked: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			logger := logf.New(logf.Opts{Writer: io.Discard})
			store := &fakeMessageStore{}
			e := &Email{
				originalSenderHeaders: tt.headers,
				receiveAddresses:      map[string]struct{}{"support@example.com": {}},
				replyTo:               "Help <help@example.com>",
				lo:                    &logger,
				messageStore:          store,
				userStore:             fakeUserStore{blocked: map[string]bool{"customer@example.com": tt.blocked}},
			}
			from := cmp.Or(tt.from, "forms@example.com")
			if tt.fromOwned {
				e.receiveAddresses[from] = struct{}{}
			}
			message := models.IncomingMessage{
				Contact: models.IncomingContact{FirstName: "Forms", Email: null.StringFrom(from)},
				Meta:    json.RawMessage(`{"from":["` + from + `"],"to":["support@example.com"]}`),
			}
			raw := "From: Forms <" + from + ">\r\nTo: support@example.com\r\n" + tt.raw + "\r\nHello"
			err := e.processFullMessage(nil /** client **/, imapclient.FetchItemDataBodySection{Literal: strings.NewReader(raw)}, message)
			require.NoError(t, err)
			if tt.blocked {
				require.Empty(t, store.enqueued)
				return
			}
			require.Len(t, store.enqueued, 1)
			got := store.enqueued[0]
			require.Equal(t, tt.want, got.Contact.Email.String)
			require.Equal(t, tt.wantHeader != "", got.ContactFromHeader)
			var meta map[string]any
			require.NoError(t, json.Unmarshal(got.Meta, &meta))
			require.Equal(t, []any{from}, meta["from"])
			if tt.wantHeader != "" {
				require.Equal(t, tt.wantHeader, meta["contact_header"])
				require.Equal(t, tt.want, meta["contact_address"])
			} else {
				require.NotContains(t, meta, "contact_header")
			}
		})
	}
}

func serveStalledMailbox(conn net.Conn, stage string, stalled chan<- struct{}) error {
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return err
	}
	waitForClose := func() error {
		close(stalled)
		_, err := io.Copy(io.Discard, conn)
		if errors.Is(err, syscall.ECONNRESET) {
			return nil
		}
		return err
	}
	if stage == "greeting" || stage == "starttls_greeting" || stage == "tls_handshake" {
		return waitForClose()
	}
	if _, err := io.WriteString(conn, "* OK [CAPABILITY IMAP4rev1 STARTTLS] ready\r\n"); err != nil {
		return err
	}
	reader := bufio.NewReader(conn)
	headers := "Message-ID: <stall-test@example.com>\r\n\r\n"
	raw := "From: customer@example.com\r\nTo: support@example.com\r\n" + headers + "body"
	envelope := "(NIL \"test\" ((NIL NIL \"customer\" \"example.com\")) NIL NIL NIL NIL NIL NIL \"<stall-test@example.com>\")"
	fetches := 0
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return err
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return fmt.Errorf("invalid command: %q", line)
		}
		tag, command := fields[0], fields[1]
		if command == stage {
			return waitForClose()
		}
		var response string
		switch command {
		case "LOGIN":
			response = tag + " OK [CAPABILITY IMAP4rev1] logged in\r\n"
		case "SELECT":
			response = "* 1 EXISTS\r\n* OK [UIDVALIDITY 1] valid\r\n" + tag + " OK selected\r\n"
		case "SEARCH":
			response = "* SEARCH 1\r\n" + tag + " OK searched\r\n"
		case "FETCH":
			fetches++
			if fetches == 1 {
				if stage == "headers" {
					return waitForClose()
				}
				if stage == "header_literal" {
					if _, err := fmt.Fprintf(conn, "* 1 FETCH (UID 1 ENVELOPE %s BODY[HEADER.FIELDS (MESSAGE-ID)] {1024}\r\npartial header", envelope); err != nil {
						return err
					}
					return waitForClose()
				}
				response = fmt.Sprintf("* 1 FETCH (UID 1 ENVELOPE %s BODY[HEADER.FIELDS (MESSAGE-ID)] {%d}\r\n%s)\r\n%s OK fetched\r\n", envelope, len(headers), headers, tag)
			} else {
				if stage == "body" {
					return waitForClose()
				}
				if stage == "truncated_body" {
					_, err := fmt.Fprintf(conn, "* 1 FETCH (BODY[] {%d}\r\n%s", len(raw)+1, raw)
					return err
				}
				if stage == "literal" {
					if _, err := io.WriteString(conn, "* 1 FETCH (BODY[] {1024}\r\npartial body"); err != nil {
						return err
					}
					return waitForClose()
				}
				response = fmt.Sprintf("* 1 FETCH (BODY[] {%d}\r\n%s)\r\n%s OK fetched\r\n", len(raw), raw, tag)
			}
		default:
			return fmt.Errorf("unexpected command: %q", line)
		}
		if _, err := io.WriteString(conn, response); err != nil {
			return err
		}
	}
}
