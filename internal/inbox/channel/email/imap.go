package email

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/mail"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/abhinavxd/libredesk/internal/attachment"
	"github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/inbox"
	imodels "github.com/abhinavxd/libredesk/internal/inbox/models"
	"github.com/abhinavxd/libredesk/internal/stringutil"
	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-message/charset"
	"github.com/jhillyerd/enmime/v2"
	"github.com/jhillyerd/enmime/v2/mediatype"
	"github.com/volatiletech/null/v9"
)

const (
	defaultReadInterval      = time.Duration(5 * time.Minute)
	defaultScanInboxSince    = time.Duration(48 * time.Hour)
	imapIOTimeout            = 10 * time.Minute
	imapDialTimeout          = 30 * time.Second
	maxIMAPGreetingBytes     = 8192
	maxMIMEParts             = 10000
	maxMIMEBoundaries        = 500
	aliasVerificationTimeout = 10 * time.Minute
)

// Direct recipient headers come first, then the headers MTAs add when forwarding.
var recipientHeaders = []string{"To", "Cc", "Bcc", "X-Original-To", "Original-Recipient", "Envelope-To", "X-Envelope-To", "Delivered-To"}

// Charset autodetection is disabled: it overrides the declared charset and misreads mostly-ASCII UTF-8 bodies as ISO-8859-1.
var mimeParserOptions = []enmime.Option{enmime.DisableCharacterDetection(true), enmime.DisableTextConversion(true)}

var mimeParser = enmime.NewParser(mimeParserOptions...)

var errTooManyMIMEParts = errors.New("email has too many MIME parts")

// NetEase 163/126 reject SELECT with "Unsafe Login" until the client identifies itself with ID (RFC 2971).
var imapHostsRequiringID = []string{"imap.163.com", "imap.126.com"}

// imapConn renews network deadlines on each transfer, including reads after go-imap clears its deadline.
type imapConn struct {
	net.Conn
	timeout time.Duration
	cancel  context.CancelCauseFunc
}

type imapGreetingConn struct {
	net.Conn
	reader io.Reader
}

func (c *imapGreetingConn) Read(p []byte) (int, error) {
	return c.reader.Read(p)
}

func (c *imapConn) Read(p []byte) (int, error) {
	if err := c.Conn.SetReadDeadline(time.Now().Add(c.timeout)); err != nil {
		return 0, err
	}
	n, err := c.Conn.Read(p)
	if netErr, ok := errors.AsType[net.Error](err); ok && netErr.Timeout() {
		c.cancel(err)
	}
	return n, err
}

func (c *imapConn) Write(p []byte) (int, error) {
	if err := c.Conn.SetWriteDeadline(time.Now().Add(c.timeout)); err != nil {
		return 0, err
	}
	n, err := c.Conn.Write(p)
	if netErr, ok := errors.AsType[net.Error](err); ok && netErr.Timeout() {
		c.cancel(err)
	}
	return n, err
}

// ReadIncomingMessages reads and processes incoming messages from an IMAP server based on the provided configuration.
func (e *Email) ReadIncomingMessages(ctx context.Context, cfg imodels.IMAPConfig) error {
	readInterval, err := time.ParseDuration(cfg.ReadInterval)
	if err != nil {
		e.lo.Warn("could not parse IMAP read interval, using the default read interval of 5 minutes", "interval", cfg.ReadInterval, "inbox_id", e.Identifier(), "error", err)
		readInterval = defaultReadInterval
	}

	scanInboxSince, err := time.ParseDuration(cfg.ScanInboxSince)
	if err != nil {
		e.lo.Warn("could not parse IMAP scan inbox since duration, using the default value of 48 hours", "interval", cfg.ScanInboxSince, "inbox_id", e.Identifier(), "error", err)
		scanInboxSince = defaultScanInboxSince
	}

	// Scan once right away so a freshly configured inbox picks up mail (or surfaces connection errors)
	// without waiting a full read interval.
	if ctx.Err() != nil {
		return nil
	}
	e.readMailbox(ctx, scanInboxSince, cfg)

	readTicker := time.NewTicker(readInterval)
	defer readTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-readTicker.C:
			// If the ticker interval is too short, it may trigger while the previous `processMailbox` call is still running,
			// leading to overlapping executions or delays in handling context cancellation, check if the context is already done.
			if ctx.Err() != nil {
				return nil
			}
			e.readMailbox(ctx, scanInboxSince, cfg)
		}
	}
}

// readMailbox runs a single scan of the mailbox and logs the outcome.
func (e *Email) readMailbox(ctx context.Context, scanInboxSince time.Duration, cfg imodels.IMAPConfig) {
	if err := e.processMailbox(ctx, scanInboxSince, cfg); err != nil {
		if !errors.Is(err, context.Canceled) {
			e.lo.Error("error searching emails", "mailbox", cfg.Mailbox, "inbox_id", e.Identifier(), "error", err)
		}
		return
	}
	e.lo.Debug("email search complete", "mailbox", cfg.Mailbox, "inbox_id", e.Identifier())
}

// processMailbox processes emails in the specified mailbox.
func (e *Email) processMailbox(ctx context.Context, scanInboxSince time.Duration, cfg imodels.IMAPConfig) (err error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil /* cause */)
	defer func() {
		if ctx.Err() != nil {
			err = context.Cause(ctx)
		}
	}()

	switch cfg.TLSType {
	case "none", "starttls", "tls":
	default:
		return fmt.Errorf("unknown IMAP TLS type: %q", cfg.TLSType)
	}

	// JoinHostPort adds its own brackets around IPv6 addresses.
	host := strings.Trim(cfg.Host, "[]")
	address := net.JoinHostPort(host, strconv.Itoa(cfg.Port))
	dialer := net.Dialer{Timeout: imapDialTimeout}
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return fmt.Errorf("failed to connect to IMAP server: %w", err)
	}
	defer conn.Close()
	// IMAP waits do not accept a context, so cancellation must close the connection.
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	stream := &imapConn{Conn: conn, timeout: imapIOTimeout, cancel: cancel}
	imapOptions := &imapclient.Options{
		TLSConfig: &tls.Config{
			ServerName:         host,
			InsecureSkipVerify: cfg.TLSSkipVerify,
		},
		// The default decoder only knows UTF-8, ISO-8859-1 and US-ASCII, leaving other charsets in subjects and sender names undecoded.
		WordDecoder: &mime.WordDecoder{CharsetReader: charset.Reader},
	}
	var client *imapclient.Client
	switch cfg.TLSType {
	case "none":
		client = imapclient.New(stream, imapOptions)
	case "starttls":
		stream.Conn, err = readStartTLSGreeting(conn)
		if err != nil {
			return err
		}
		client, err = imapclient.NewStartTLS(stream, imapOptions)
	case "tls":
		imapOptions.TLSConfig.NextProtos = []string{"imap"}
		tlsConn := tls.Client(stream, imapOptions.TLSConfig)
		handshakeCtx, cancelHandshake := context.WithTimeout(ctx, imapDialTimeout)
		err = tlsConn.HandshakeContext(handshakeCtx)
		cancelHandshake()
		if err == nil {
			client = imapclient.New(tlsConn, imapOptions)
		}
	}
	if err != nil {
		return fmt.Errorf("failed to connect to IMAP server: %w", err)
	}

	if err := client.WaitGreeting(); err != nil {
		client.Close()
		return fmt.Errorf("error waiting for IMAP greeting: %w", err)
	}
	defer func() {
		if ctx.Err() == nil {
			// Waiting for the reply would let a silent server delay the next scan.
			client.Logout()
		}
		client.Close()
	}()

	// Only a PREAUTH greeting skips login, so a connection lost after the greeting cannot clear the auth error.
	if client.State() != imap.ConnStateAuthenticated {
		if e.usesXOAUTH2() {
			// Refresh OAuth token if needed
			oauthConfig, _, err := e.refreshOAuthIfNeeded()
			if err != nil {
				return err
			}

			// Use XOAUTH2 authentication
			saslClient := &xoauth2IMAPClient{
				username: cfg.Username,
				token:    oauthConfig.AccessToken,
			}
			if err := client.Authenticate(saslClient); err != nil {
				if ctx.Err() == nil {
					e.discardAppOnlyToken(oauthConfig.AccessToken)
					e.flagAuthError()
				}
				return fmt.Errorf("error authenticating with OAuth to IMAP server: %w", err)
			}
		} else {
			if err := client.Login(cfg.Username, cfg.Password).Wait(); err != nil {
				if ctx.Err() == nil {
					e.flagAuthError()
				}
				return fmt.Errorf("error logging in to the IMAP server: %w", err)
			}
		}
	}
	e.clearAuthError()

	if err := identifyToIMAPServer(client, cfg.Host); err != nil {
		return err
	}

	if _, err := client.Select(cfg.Mailbox, &imap.SelectOptions{ReadOnly: false}).Wait(); err != nil {
		return fmt.Errorf("error selecting mailbox: %w", err)
	}

	// Scan emails since the specified duration.
	scanStarted := time.Now()
	since := scanStarted.Add(-scanInboxSince)

	e.lo.Debug("searching emails", "since", since, "mailbox", cfg.Mailbox, "inbox_id", e.Identifier())

	// Search for messages in the mailbox.
	searchResults, err := e.searchMessages(client, since)
	if err != nil {
		return fmt.Errorf("error searching messages: %w", err)
	}

	if err := e.fetchAndProcessMessages(ctx, client, searchResults, e.Identifier()); err != nil {
		return err
	}
	return e.expireAliasVerifications(ctx, scanStarted.Add(-aliasVerificationTimeout))
}

// searchMessages searches for messages in the specified time range.
// Uses ESEARCH if supported by the server, otherwise falls back to standard SEARCH.
func (e *Email) searchMessages(client *imapclient.Client, since time.Time) (*imap.SearchData, error) {
	criteria := &imap.SearchCriteria{
		Since:   since,
		NotFlag: []imap.Flag{imap.FlagDeleted},
	}

	// Attempt ESEARCH if server supports it
	if client.Caps().Has(imap.CapESearch) {
		opts := &imap.SearchOptions{
			ReturnMin:   true,
			ReturnMax:   true,
			ReturnAll:   true,
			ReturnCount: true,
		}

		result, err := client.Search(criteria, opts).Wait()
		if err == nil {
			return result, nil
		}

		e.lo.Warn("ESEARCH failed, falling back to standard SEARCH", "error", err, "inbox_id", e.Identifier())
	}

	return client.Search(criteria, nil).Wait()
}

// fetchAndProcessMessages fetches and processes messages based on the search results.
func (e *Email) fetchAndProcessMessages(ctx context.Context, client *imapclient.Client, searchResults *imap.SearchData, inboxID int) (resultErr error) {
	seqSet := imap.SeqSet{}
	if seqNums := searchResults.AllSeqNums(); len(seqNums) > 0 {
		e.lo.Debug("using SEARCH results", "count", len(seqNums), "inbox_id", inboxID)
		seqSet.AddNum(seqNums...)
	} else {
		// No results found
		e.lo.Debug("no messages found in search results", "inbox_id", inboxID)
		return nil
	}

	// Fetch envelope and headers needed for automatic mail filtering.
	fetchOptions := &imap.FetchOptions{
		Envelope: true,
		UID:      true,
		BodySection: []*imap.FetchItemBodySection{
			{
				Specifier: imap.PartSpecifierHeader,
				HeaderFields: []string{
					headerAutoSubmitted,
					headerAutoreply,
					headerLibredeskLoopPrevention,
					headerAliasVerification,
					headerMessageID,
				},
				Peek: true,
			},
		},
	}

	// Collect messages to process later.
	type msgData struct {
		env                *imap.Envelope
		seqNum             uint32
		skipAutomatic      bool
		isLoop             bool
		verificationToken  string
		ownVerification    bool
		uid                imap.UID
		extractedMessageID string
	}
	var messages []msgData

	fetchCmd := client.Fetch(seqSet, fetchOptions)
	defer func() {
		// Drain buffered FETCH data so the decoder can exit after the connection closes.
		if err := fetchCmd.Close(); err != nil {
			resultErr = errors.Join(resultErr, fmt.Errorf("fetching mailbox messages: %w", err))
		}
	}()

	if e.PrimaryAddress() == "" {
		e.lo.Error("inbox email address is empty, cannot process messages", "inbox_id", e.Identifier())
		return fmt.Errorf("inbox (%d) email address is empty, cannot process messages", e.Identifier())
	}
	for {
		// Check for context cancellation before fetching the next message.
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		// Fetch the next message.
		msg := fetchCmd.Next()
		if msg == nil {
			// No more messages to process.
			break
		}

		var (
			env                *imap.Envelope
			skipAutomatic      bool
			isLoop             bool
			verificationToken  string
			ownVerification    bool
			uid                imap.UID
			extractedMessageID string
		)
		// Process all fetch items for the current message.
		for {
			// Check for context cancellation before processing the next item.
			select {
			case <-ctx.Done():
				return ctx.Err()
			default:
			}

			// Fetch the next item in the message.
			item := msg.Next()
			if item == nil {
				// No message items left to process.
				break
			}

			// Body section.
			if bs, ok := item.(imapclient.FetchItemDataBodySection); ok && bs.Literal != nil {
				envelope, err := readIMAPEnvelope(client, bs.Literal)
				if err != nil {
					e.lo.Error("error reading envelope", "error", err)
					continue
				}
				if shouldSkipAutomaticMail(envelope, e.allowAutoGenerated) {
					skipAutomatic = true
				}
				if e.isLoopMessage(envelope) {
					isLoop = true
				}
				verificationToken = strings.TrimSpace(envelope.GetHeader(headerAliasVerification))
				ownVerification = strings.EqualFold(strings.TrimSpace(envelope.GetHeader(headerLibredeskLoopPrevention)), e.uuid)

				// Extract Message-Id from raw headers as fallback for problematic Message IDs
				extractedMessageID = extractMessageIDFromHeaders(envelope)
			}

			// Envelope.
			if ed, ok := item.(imapclient.FetchItemDataEnvelope); ok {
				env = ed.Envelope
			}
			if uidData, ok := item.(imapclient.FetchItemDataUID); ok {
				uid = uidData.UID
			}
		}

		// Skip if we couldn't get the envelope.
		if env == nil {
			e.lo.Warn("skipping message without envelope", "seq_num", msg.SeqNum, "inbox_id", e.Identifier())
			continue
		}

		messages = append(messages, msgData{env: env, seqNum: msg.SeqNum, uid: uid, skipAutomatic: skipAutomatic, isLoop: isLoop, verificationToken: verificationToken, ownVerification: ownVerification, extractedMessageID: extractedMessageID})
	}

	// Now process each collected message.
	var verificationUIDs []imap.UID
	for _, msgData := range messages {
		// Check for context cancellation before processing each message.
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		// Verification mail carries its sender inbox's loop header. Other inboxes polling the same mailbox leave it for that inbox.
		if msgData.verificationToken != "" {
			if !msgData.ownVerification {
				continue
			}
			if err := e.processAliasVerification(ctx, msgData.env, msgData.verificationToken); err != nil {
				e.lo.Error("error processing alias verification", "error", err, "inbox_id", inboxID)
				continue
			}
			verificationUIDs = append(verificationUIDs, msgData.uid)
			continue
		}

		if msgData.skipAutomatic {
			e.lo.Debug("skipping automatic message", "subject", msgData.env.Subject, "message_id", msgData.env.MessageID)
			continue
		}

		// Skip if this message is a loop prevention message.
		if msgData.isLoop {
			e.lo.Debug("skipping message with loop prevention header", "subject", msgData.env.Subject, "message_id", msgData.env.MessageID)
			continue
		}
		// Process the envelope.
		if err := e.processEnvelope(ctx, client, msgData.env, msgData.seqNum, inboxID, msgData.extractedMessageID); err != nil && !errors.Is(err, context.Canceled) {
			e.lo.Error("error processing envelope", "inbox_id", inboxID, "message_id", msgData.env.MessageID, "error", err)
		}
	}
	if len(verificationUIDs) > 0 {
		uidSet := imap.UIDSet{}
		uidSet.AddNum(verificationUIDs...)
		if err := client.Store(uidSet, &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{imap.FlagDeleted}}, nil).Close(); err != nil {
			e.lo.Error("error deleting alias verification messages", "error", err, "inbox_id", inboxID)
		} else if client.Caps().Has(imap.CapUIDPlus) {
			if err := client.UIDExpunge(uidSet).Close(); err != nil {
				e.lo.Error("error expunging alias verification messages", "error", err, "inbox_id", inboxID)
			}
		}
	}

	return nil
}

// processEnvelope processes a single email envelope.
func (e *Email) processEnvelope(ctx context.Context, client *imapclient.Client, env *imap.Envelope, seqNum uint32, inboxID int, extractedMessageID string) (resultErr error) {
	if len(env.From) == 0 {
		e.lo.Warn("no sender received for email", "message_id", env.MessageID)
		return nil
	}
	var fromAddress = strings.ToLower(env.From[0].Addr())

	// Determine final Message ID - prefer IMAP-parsed, fallback to raw header extraction
	messageID := env.MessageID
	if messageID == "" {
		messageID = extractedMessageID
		if messageID != "" {
			e.lo.Debug("using raw header Message-ID as fallback for malformed ID", "message_id", messageID, "subject", env.Subject, "from", fromAddress)
		}
	}

	// Drop message if we still don't have a valid Message ID
	if messageID == "" {
		e.lo.Error("dropping message: no valid Message-ID found in IMAP parsing or raw headers", "subject", env.Subject, "from", fromAddress)
		return nil
	}

	// Check if the message already exists in the database; if it does, ignore it.
	exists, err := e.messageStore.MessageExists(messageID)
	if err != nil {
		e.lo.Error("error checking if message exists", "message_id", messageID)
		return fmt.Errorf("checking if message exists in DB: %w", err)
	}
	if exists {
		return nil
	}

	// Check if any contact with this email is blocked, if so, ignore the message.
	if blocked, err := e.userStore.IsEmailBlocked(fromAddress); err != nil {
		e.lo.Error("error checking if email is blocked", "email", fromAddress, "error", err)
		return fmt.Errorf("checking if email is blocked: %w", err)
	} else if blocked {
		e.lo.Info("contact email is blocked dropping incoming email", "email", fromAddress)
		return nil
	}

	e.lo.Debug("processing new incoming message", "message_id", messageID, "subject", env.Subject, "from", fromAddress, "inbox_id", inboxID)

	// Make contact.
	firstName, lastName := getContactName(env.From[0])
	contact := models.IncomingContact{
		FirstName: firstName,
		LastName:  lastName,
		Email:     null.StringFrom(fromAddress),
	}

	// Lowercase and set the `to`, `cc`, `from` and `bcc` addresses in message meta.
	var ccAddr = make([]string, 0, len(env.Cc))
	var toAddr = make([]string, 0, len(env.To))
	var bccAddr = make([]string, 0, len(env.Bcc))
	var fromAddr = make([]string, 0, len(env.From))
	for _, cc := range env.Cc {
		if cc.Addr() != "" {
			ccAddr = append(ccAddr, strings.ToLower(cc.Addr()))
		}
	}
	for _, to := range env.To {
		if to.Addr() != "" {
			toAddr = append(toAddr, strings.ToLower(to.Addr()))
		}
	}
	for _, bcc := range env.Bcc {
		if bcc.Addr() != "" {
			bccAddr = append(bccAddr, strings.ToLower(bcc.Addr()))
		}
	}
	for _, from := range env.From {
		if from.Addr() != "" {
			fromAddr = append(fromAddr, strings.ToLower(from.Addr()))
		}
	}

	meta, err := json.Marshal(map[string]any{
		"from":    fromAddr,
		"cc":      ccAddr,
		"bcc":     bccAddr,
		"to":      toAddr,
		"subject": stringutil.SanitizeUTF8(env.Subject),
	})
	if err != nil {
		e.lo.Error("error marshalling meta", "error", err)
		return fmt.Errorf("marshalling meta: %w", err)
	}
	incomingMsg := models.IncomingMessage{
		Channel:  ChannelEmail,
		InboxID:  inboxID,
		Contact:  contact,
		Subject:  env.Subject,
		SourceID: null.StringFrom(messageID),
		Meta:     meta,
	}

	// Fetch full message body.
	fetchOptions := &imap.FetchOptions{
		BodySection: []*imap.FetchItemBodySection{{Peek: true}},
	}
	seqSet := imap.SeqSet{}
	seqSet.AddNum(seqNum)

	fullFetchCmd := client.Fetch(seqSet, fetchOptions)
	defer func() {
		// Drain unread body data so the decoder can exit after the connection closes.
		if err := fullFetchCmd.Close(); err != nil {
			resultErr = errors.Join(resultErr, fmt.Errorf("fetching mailbox messages: %w", err))
		}
	}()
	fullMsg := fullFetchCmd.Next()
	if fullMsg == nil {
		return nil
	}

	// Fetch full message.
	for {
		// Check for context cancellation before processing the next item.
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		fullFetchItem := fullMsg.Next()
		if fullFetchItem == nil {
			return nil
		}

		if fullItem, ok := fullFetchItem.(imapclient.FetchItemDataBodySection); ok {
			e.lo.Debug("fetching full message body", "message_id", messageID)
			return e.processFullMessage(client, fullItem, incomingMsg)
		}
	}
}

// processFullMessage processes the full message and enqueues it for inserting into the database.
func (e *Email) processFullMessage(client *imapclient.Client, item imapclient.FetchItemDataBodySection, incomingMsg models.IncomingMessage) error {
	envelope, err := readIMAPEnvelope(client, item.Literal)
	if err != nil {
		e.lo.Error("error parsing email envelope", "error", err, "message_id", incomingMsg.SourceID.String)
		return fmt.Errorf("parsing email envelope: %w", err)
	}

	// Log any envelope errors.
	for _, err := range envelope.Errors {
		e.lo.Warn("error parsing email envelope", "error", err.Error(), "message_id", incomingMsg.SourceID.String)
	}

	if err := e.applyOriginalSender(envelope, &incomingMsg); err != nil {
		return err
	}
	// The From check ran earlier, so a contact taken from a header gets its own blocklist check.
	if incomingMsg.ContactFromHeader {
		blocked, err := e.userStore.IsEmailBlocked(incomingMsg.Contact.Email.String)
		if err != nil {
			return fmt.Errorf("checking original sender block status: %w", err)
		}
		if blocked {
			return nil
		}
	}

	// Extract all HTML content by traversing the tree
	var allHTML strings.Builder
	if envelope.Root != nil {
		htmlParts := extractAllHTMLParts(envelope.Root)
		if len(htmlParts) > 0 {
			allHTML.WriteString("<div>")
			for _, part := range htmlParts {
				allHTML.WriteString(part)
			}
			allHTML.WriteString("</div>")
		}
	}

	// Set message content - prioritize combined HTML
	if allHTML.Len() > 0 {
		incomingMsg.Content = allHTML.String()
		incomingMsg.ContentType = models.ContentTypeHTML
		e.lo.Debug("extracted HTML content from parts", "message_id", incomingMsg.SourceID.String, "content", incomingMsg.Content)
	} else if len(envelope.HTML) > 0 {
		incomingMsg.Content = envelope.HTML
		incomingMsg.ContentType = models.ContentTypeHTML
	} else if len(envelope.Text) > 0 {
		incomingMsg.Content = envelope.Text
		incomingMsg.ContentType = models.ContentTypeText
	}

	e.lo.Debug("envelope HTML content", "message_id", incomingMsg.SourceID.String, "content", incomingMsg.Content)
	e.lo.Debug("envelope text content", "message_id", incomingMsg.SourceID.String, "content", envelope.Text)

	// Clean headers
	inReplyTo := strings.ReplaceAll(strings.ReplaceAll(envelope.GetHeader("In-Reply-To"), "<", ""), ">", "")
	references := strings.Fields(envelope.GetHeader("References"))
	for i, ref := range references {
		references[i] = strings.Trim(strings.TrimSpace(ref), " <>")
	}

	incomingMsg.InReplyTo = inReplyTo
	incomingMsg.References = references
	if err := setInboxAddressMeta(&incomingMsg, e.resolveInboxAddress(envelope)); err != nil {
		return err
	}

	// Extract conversation UUID from plus-addressed recipient (e.g., inbox+conv-{uuid}@domain)
	incomingMsg.ConversationUUIDFromReplyTo = extractConversationUUIDFromRecipient(envelope)
	if incomingMsg.ConversationUUIDFromReplyTo != "" {
		e.lo.Debug("extracted conversation UUID from plus-addressed recipient",
			"conversation_uuid", incomingMsg.ConversationUUIDFromReplyTo,
			"message_id", incomingMsg.SourceID.String)
	}

	incomingMsg.Attachments = collectAttachments(envelope)

	incomingMsg.Content = stringutil.SanitizeUTF8(incomingMsg.Content)
	incomingMsg.Subject = stringutil.SanitizeUTF8(incomingMsg.Subject)
	incomingMsg.Contact.FirstName = stringutil.SanitizeUTF8(incomingMsg.Contact.FirstName)
	incomingMsg.Contact.LastName = stringutil.SanitizeUTF8(incomingMsg.Contact.LastName)

	e.lo.Debug("enqueuing incoming email message", "message_id", incomingMsg.SourceID.String,
		"collected_attachments", len(incomingMsg.Attachments),
		"attachments", len(envelope.Attachments), "inline_attachments", len(envelope.Inlines),
		"other_parts", len(envelope.OtherParts))

	return e.messageStore.EnqueueIncoming(incomingMsg)
}

// applyOriginalSender selects the first usable configured header while preserving the actual From in message metadata.
func (e *Email) applyOriginalSender(envelope *enmime.Envelope, message *models.IncomingMessage) error {
	// Headers are tried in the configured order. A missing or unparsable header moves on to the next one.
	for _, header := range e.originalSenderHeaders {
		addresses, err := rawHeaderAddresses(envelope, header)
		if err != nil {
			continue
		}
		// A header can list several addresses. The first one outside the inbox becomes the contact.
		for _, candidate := range addresses {
			address, err := inbox.NormalizeEmailAddress(candidate.Address)
			if err != nil || e.ownsAddress(address) {
				continue
			}
			// The header names the From sender, so the contact stays as it is.
			if strings.EqualFold(address, message.Contact.Email.String) {
				return nil
			}
			first, last := stringutil.SplitName(candidate.Name)
			// Without a display name, "jane.doe@x.com" gives the first name "Jane.doe".
			if first == "" {
				mailbox, _, _ := strings.Cut(address, "@")
				first = stringutil.CapitalizeFirst(mailbox)
			}
			message.Contact = models.IncomingContact{
				FirstName: first,
				LastName:  last,
				Email:     null.StringFrom(address),
			}
			message.ContactFromHeader = true
			// meta.from keeps the actual sender. These two keys record which address and header replaced it.
			var meta map[string]any
			if err := json.Unmarshal(message.Meta, &meta); err != nil {
				return fmt.Errorf("reading original sender metadata: %w", err)
			}
			meta["contact_address"] = address
			meta["contact_header"] = header
			message.Meta, err = json.Marshal(meta)
			return err
		}
	}
	return nil
}

// ownsAddress reports whether an address is one of the inbox's own, including its reply address and +conv-<uuid> reply addresses.
func (e *Email) ownsAddress(address string) bool {
	// support+conv-<uuid>@x.com is compared as support@x.com.
	address = stringutil.RemoveConvPlusAddress(address)
	// Covers the inbox address and its aliases.
	if e.ReceivesAddress(address) {
		return true
	}
	replyTo, err := inbox.NormalizeEmailAddress(e.replyTo)
	return err == nil && strings.EqualFold(replyTo, address)
}

// collectAttachments builds the attachment list from an envelope's attachment, inline, and unclassified parts.
func collectAttachments(envelope *enmime.Envelope) []attachment.Attachment {
	attachments := make([]attachment.Attachment, 0, len(envelope.Attachments)+len(envelope.Inlines)+len(envelope.OtherParts))

	for _, att := range envelope.Attachments {
		attachments = append(attachments, partToAttachment(att, attachment.DispositionAttachment))
	}

	for _, part := range envelope.Inlines {
		if isInlineBodyPart(part) {
			continue
		}
		attachments = append(attachments, partToAttachment(part, dispositionForPart(part)))
	}

	// OtherParts with neither a ContentID nor a filename are transport noise (DSN reports, signature blobs).
	for _, part := range envelope.OtherParts {
		if part.ContentID == "" && part.FileName == "" {
			continue
		}
		attachments = append(attachments, partToAttachment(part, dispositionForPart(part)))
	}

	return attachments
}

// isInlineBodyPart reports whether an inline part is a text or HTML body part (some clients, e.g. Spark, mark body parts
// inline) rather than an attachment. HTML parts are always in the body; a text part only if it is the text version of
// the HTML body, so a separate text section (e.g. a mailing list footer) is still kept as an attachment.
func isInlineBodyPart(part *enmime.Part) bool {
	if part.FileName != "" || part.ContentID != "" {
		return false
	}
	switch part.ContentType {
	case "text/html":
		return true
	case "text/plain":
		return part.Parent != nil && part.Parent.ContentType == "multipart/alternative"
	}
	return false
}

// dispositionForPart returns inline for parts that have a ContentID, attachment otherwise.
func dispositionForPart(part *enmime.Part) string {
	if part.ContentID == "" {
		return attachment.DispositionAttachment
	}
	return attachment.DispositionInline
}

// partToAttachment converts an enmime part and makes up a filename if the part has none.
func partToAttachment(part *enmime.Part, disposition string) attachment.Attachment {
	name := part.FileName
	if name == "" {
		name = "attachment"
		if exts, _ := mime.ExtensionsByType(part.ContentType); len(exts) > 0 {
			name += exts[0]
		}
	}
	return attachment.Attachment{
		Name:        name,
		Content:     part.Content,
		ContentType: part.ContentType,
		ContentID:   part.ContentID,
		Size:        len(part.Content),
		Disposition: disposition,
	}
}

// getContactName extracts the contact's first and last name from the IMAP address.
func getContactName(imapAddr imap.Address) (string, string) {
	first, last := stringutil.SplitName(imapAddr.Name)
	if first == "" {
		return stringutil.CapitalizeFirst(imapAddr.Mailbox), ""
	}
	return first, last
}

// shouldSkipAutomaticMail keeps automatic replies filtered when an inbox opts into generated mail.
func shouldSkipAutomaticMail(envelope *enmime.Envelope, allowAutoGenerated bool) bool {
	if strings.TrimSpace(envelope.GetHeader(headerAutoreply)) != "" {
		return true
	}

	submitted := strings.TrimSpace(envelope.GetHeader(headerAutoSubmitted))
	if submitted == "" || strings.EqualFold(submitted, "no") {
		return false
	}

	if !allowAutoGenerated {
		return true
	}

	// Multiple Auto-Submitted headers can disagree about whether this is a reply.
	if len(envelope.GetHeaderValues(headerAutoSubmitted)) != 1 {
		return true
	}

	keyword, _, _ := strings.Cut(submitted, ";")
	return !strings.EqualFold(strings.TrimSpace(keyword), "auto-generated")
}

// isLoopMessage accepts the UUID identity and legacy owned-address identities during upgrades.
func (e *Email) isLoopMessage(envelope *enmime.Envelope) bool {
	loopHeader := strings.TrimSpace(envelope.GetHeader(headerLibredeskLoopPrevention))
	if loopHeader == "" {
		return false
	}
	return strings.EqualFold(loopHeader, e.uuid) || e.ReceivesAddress(loopHeader)
}

func (e *Email) resolveInboxAddress(envelope *enmime.Envelope) string {
	for _, header := range recipientHeaders {
		for _, address := range parseHeaderAddresses(envelope, header) {
			address = stringutil.RemoveConvPlusAddress(address)
			if e.ReceivesAddress(address) {
				normalized, _ := inbox.NormalizeEmailAddress(address)
				return normalized
			}
		}
	}
	return e.PrimaryAddress()
}

func (e *Email) processAliasVerification(ctx context.Context, env *imap.Envelope, token string) error {
	if e.aliasVerificationCallback == nil {
		return nil
	}
	from := ""
	if len(env.From) > 0 {
		from = env.From[0].Addr()
	}
	return e.aliasVerificationCallback(ctx, token, from)
}

func (e *Email) expireAliasVerifications(ctx context.Context, startedBefore time.Time) error {
	if e.aliasExpiryCallback == nil {
		return nil
	}
	if err := e.aliasExpiryCallback(ctx, startedBefore); err != nil {
		return fmt.Errorf("expiring alias verifications: %w", err)
	}
	return nil
}

func parseHeaderAddresses(envelope *enmime.Envelope, header string) []string {
	parsed, err := envelope.AddressList(header)
	if !enmime.AddressHeaders[strings.ToLower(header)] {
		value := strings.TrimSpace(envelope.GetHeader(header))
		if prefix, address, ok := strings.Cut(value, ";"); ok && strings.EqualFold(strings.TrimSpace(prefix), "rfc822") {
			value = strings.TrimSpace(address)
		}
		parsed, err = enmime.ParseAddressList(value)
	}
	if err != nil {
		return nil
	}
	addresses := make([]string, 0, len(parsed))
	for _, address := range parsed {
		addresses = append(addresses, address.Address)
	}
	return addresses
}

func setInboxAddressMeta(message *models.IncomingMessage, address string) error {
	meta := make(map[string]any)
	if len(message.Meta) > 0 {
		if err := json.Unmarshal(message.Meta, &meta); err != nil {
			return fmt.Errorf("unmarshalling incoming message meta: %w", err)
		}
	}
	meta["inbox_address"] = address
	encoded, err := json.Marshal(meta)
	if err != nil {
		return fmt.Errorf("marshalling incoming message meta: %w", err)
	}
	message.Meta = encoded
	return nil
}

// extractAllHTMLParts extracts all HTML parts from the given enmime part by traversing the tree.
func extractAllHTMLParts(part *enmime.Part) []string {
	var htmlParts []string

	// Check current part
	if strings.HasPrefix(part.ContentType, "text/html") && len(part.Content) > 0 {
		htmlParts = append(htmlParts, string(part.Content))
	}

	// Process children recursively
	for child := part.FirstChild; child != nil; child = child.NextSibling {
		childParts := extractAllHTMLParts(child)
		htmlParts = append(htmlParts, childParts...)
	}

	return htmlParts
}

// extractUUIDFromReplyAddress extracts a UUID from the reply address if present.
// The UUID is expected to be in the format "username+<UUID>@domain" within the email address.
// Returns an empty string if the UUID is not found or invalid.
func (e *Email) extractUUIDFromReplyAddress(address string) string {
	// Remove angle brackets if present
	address = strings.Trim(address, "<>")

	// Check if it contains +
	if !strings.Contains(address, "+") {
		return ""
	}

	// Extract the part between + and @
	parts := strings.Split(address, "@")
	if len(parts) != 2 {
		return ""
	}

	// Get the UUID
	uuid := strings.SplitN(parts[0], "+", 2)[1]
	if uuid == "" {
		return ""
	}

	// Validate UUID format (36 chars with hyphens at specific positions)
	if len(uuid) == 36 &&
		uuid[8] == '-' &&
		uuid[13] == '-' &&
		uuid[18] == '-' &&
		uuid[23] == '-' {
		return uuid
	}

	return ""
}

// extractMessageIDFromHeaders extracts and cleans the Message-ID from email headers.
// This function handles problematic Message IDs by extracting them from raw headers
// and cleaning them of angle brackets and whitespace.
func extractMessageIDFromHeaders(envelope *enmime.Envelope) string {
	if rawMessageID := envelope.GetHeader(headerMessageID); rawMessageID != "" {
		return strings.TrimSpace(strings.Trim(rawMessageID, "<>"))
	}
	return ""
}

// extractConversationUUIDFromRecipient extracts conversation UUID from plus-addressed recipient.
// Checks Delivered-To, X-Original-To, and To headers for plus-addressing pattern.
// e.g., support+conv-abc123-def456@company.com → abc123-def456
func extractConversationUUIDFromRecipient(envelope *enmime.Envelope) string {
	headers := []string{"Delivered-To", "X-Original-To", "To"}
	for _, h := range headers {
		addr := envelope.GetHeader(h)
		if uuid := stringutil.ExtractConvUUID(addr); uuid != "" {
			return uuid
		}
	}
	return ""
}

// NewStartTLS writes immediately, so wait for an OK greeting and replay it for the IMAP decoder.
func readStartTLSGreeting(conn net.Conn) (net.Conn, error) {
	if err := conn.SetReadDeadline(time.Now().Add(imapDialTimeout)); err != nil {
		return nil, err
	}
	reader := bufio.NewReaderSize(conn, maxIMAPGreetingBytes)
	line, err := reader.ReadSlice('\n')
	if err != nil {
		return nil, fmt.Errorf("error reading IMAP greeting: %w", err)
	}
	fields := bytes.Fields(line)
	if len(fields) < 2 || string(fields[0]) != "*" || !bytes.EqualFold(fields[1], []byte("OK")) {
		return nil, fmt.Errorf("unexpected IMAP greeting before STARTTLS: %s", bytes.TrimSpace(line))
	}
	return &imapGreetingConn{Conn: conn, reader: io.MultiReader(bytes.NewReader(line), reader)}, nil
}

// Finish the download before MIME parsing can retry reads after a network error.
func readIMAPEnvelope(client *imapclient.Client, literal imap.LiteralReader) (*enmime.Envelope, error) {
	if literal == nil {
		return nil, errors.New("IMAP server returned an empty message body")
	}
	data, err := io.ReadAll(literal)
	// go-imap reports a connection closed partway through a message as a normal end of data.
	if err == nil && int64(len(data)) != literal.Size() {
		err = fmt.Errorf("message ended after %d of %d bytes: %w", len(data), literal.Size(), io.ErrUnexpectedEOF)
	}
	if err != nil {
		client.Close()
		return nil, err
	}
	return parseEnvelope(data)
}

// parseEnvelope refuses an email with more than maxMIMEParts parts, because enmime can take hours to read one.
func parseEnvelope(data []byte) (*enmime.Envelope, error) {
	// Every part needs its own "--", so nearly all mail passes here.
	if bytes.Count(data, []byte("--")) <= maxMIMEParts {
		return mimeParser.ReadEnvelope(bytes.NewReader(data))
	}

	var (
		parts      int
		boundaries = make(map[string]struct{})
	)
	// enmime calls this with each Content-Type before it splits that content. Only declared boundaries count, so a long SQL file is still read.
	countParts := func(value string) (string, map[string]string, []string, error) {
		mediaType, params, invalidParams, err := mediatype.Parse(value)
		boundary, declared := params["boundary"]
		// Without a boundary, enmime splits a multipart email at every "--".
		if declared || strings.HasPrefix(mediaType, "multipart/") {
			if _, counted := boundaries[boundary]; !counted {
				boundaries[boundary] = struct{}{}
				// enmime also accepts a boundary with text before it on the same line.
				parts += bytes.Count(data, []byte("--"+boundary))
			}
		}
		if parts > maxMIMEParts || len(boundaries) > maxMIMEBoundaries {
			return "", nil, nil, errTooManyMIMEParts
		}
		return mediaType, params, invalidParams, err
	}
	parser := enmime.NewParser(append(slices.Clone(mimeParserOptions), enmime.SetCustomParseMediaType(countParts))...)
	return parser.ReadEnvelope(bytes.NewReader(data))
}

// identifyToIMAPServer sends ID to the hosts in imapHostsRequiringID and leaves other servers untouched.
func identifyToIMAPServer(client *imapclient.Client, host string) error {
	if !slices.ContainsFunc(imapHostsRequiringID, func(h string) bool { return strings.EqualFold(h, host) }) {
		return nil
	}
	// Ask for the capabilities again: logging in can change them, and Caps() may still return the pre-login set.
	caps, err := client.Capability().Wait()
	if err != nil {
		return fmt.Errorf("error reading IMAP capabilities: %w", err)
	}
	if !caps.Has(imap.CapID) {
		return nil
	}
	if _, err := client.ID(&imap.IDData{Name: "libredesk", Vendor: "libredesk"}).Wait(); err != nil {
		return fmt.Errorf("error sending IMAP ID: %w", err)
	}
	return nil
}

// rawHeaderAddresses parses a header's raw value so an encoded display name such as "Müller, Hans" cannot split the address list.
func rawHeaderAddresses(envelope *enmime.Envelope, header string) ([]*mail.Address, error) {
	// enmime already parses standard address headers such as Reply-To and Sender from their raw value.
	if enmime.AddressHeaders[strings.ToLower(header)] {
		return envelope.AddressList(header)
	}
	if envelope.Root == nil {
		return nil, mail.ErrHeaderNotPresent
	}
	return enmime.ParseAddressList(envelope.Root.Header.Get(header))
}
