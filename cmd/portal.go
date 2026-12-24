package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"math"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/abhinavxd/libredesk/internal/attachment"
	authpkg "github.com/abhinavxd/libredesk/internal/auth"
	cmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
	smodels "github.com/abhinavxd/libredesk/internal/conversation/status/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/helpcenter"
	hcmodels "github.com/abhinavxd/libredesk/internal/helpcenter/models"
	"github.com/abhinavxd/libredesk/internal/httputil"
	"github.com/abhinavxd/libredesk/internal/inbox"
	"github.com/abhinavxd/libredesk/internal/inbox/channel/livechat"
	imodels "github.com/abhinavxd/libredesk/internal/inbox/models"
	notifier "github.com/abhinavxd/libredesk/internal/notification"
	oidcmodels "github.com/abhinavxd/libredesk/internal/oidc/models"
	"github.com/abhinavxd/libredesk/internal/portalform"
	pfmodels "github.com/abhinavxd/libredesk/internal/portalform/models"
	"github.com/abhinavxd/libredesk/internal/stringutil"
	tmpl "github.com/abhinavxd/libredesk/internal/template"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/knadh/go-i18n"
	"github.com/microcosm-cc/bluemonday"
	"github.com/redis/go-redis/v9"
	"github.com/valyala/fasthttp"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/fastglue"
	"golang.org/x/oauth2"
)

const (
	portalSessionPrefix         = "portal_session:"
	portalOTPPrefix             = "portal:otp:"
	portalOTPSendsPrefix        = "portal:otp:sends:"
	portalOTPResendPrefix       = "portal:otp:resend:"
	portalOIDCStatePrefix       = "portal-"
	portalOIDCFlowPrefix        = "portal:oidc:"
	portalWidgetSessionPath     = "/portal/widget-session"
	portalViaCode               = "code"
	portalViaOIDC               = "sso"
	portalSessionCookie         = "libredesk_portal_session"
	portalOIDCStateCookie       = "libredesk_portal_oidc_state"
	portalLocaleCookie          = "libredesk_portal_locale"
	portalGuestCookie           = "libredesk_portal_guest"
	portalCreatedDraftCookie    = "libredesk_portal_created_draft"
	portalSessionTTL            = 30 * 24 * time.Hour
	portalGuestTTL              = 2 * time.Hour
	portalLocaleTTL             = 365 * 24 * time.Hour
	portalOTPTTL                = 10 * time.Minute
	portalOTPSendsTTL           = 30 * time.Minute
	portalOTPResendTTL          = 30 * time.Second
	portalOTPMaxAttempts        = 3
	portalOTPMaxSends           = 3
	portalMaxSubjectLength      = 255
	portalMaxFieldLength        = 500
	portalDefaultMaxAttachments = 5
	portalMaxAttachments        = 100
	portalTicketsPageSize       = 20
	portalMessagesPageSize      = 200

	ctxPortalContactID = "portal_contact_id"
	ctxPortalCSRF      = "portal_csrf"
)

// portalQuoteClassRe accepts a class attribute made up only of the email quote marker classes the portal CSS collapses.
var portalQuoteClassRe = regexp.MustCompile(`^\s*(?:(?:gmail_quote_container|gmail_quote|OutlookMessageHeader|yahoo_quoted|protonmail_quote)\s*)+$`)

// Any other class is dropped because message HTML shares the page with the portal's own CSS. The quote marker ids pass through the base policy.
var portalHTMLPolicy = func() *bluemonday.Policy {
	p := bluemonday.UGCPolicy()
	p.AllowAttrs("class").Matching(portalQuoteClassRe).Globally()
	return p
}()

// portalQuoteMarkers mirrors QUOTE_MARKERS in frontend/shared-ui/utils/quotedContent.js.
var portalQuoteMarkers = []string{
	"<blockquote",
	`id="divRplyFwdMsg"`,
	`id="appendonsend"`,
	`id="OLK_SRC_BODY_SECTION"`,
	`class="OutlookMessageHeader"`,
	`class="yahoo_quoted"`,
	"gmail_quote_container",
}

// checkPortalOTPScript matches the pending code, deleting it with its resend reservation on match, corruption or the attempt cap, so the next request sends a new code.
var checkPortalOTPScript = redis.NewScript(`
local raw = redis.call('GET', KEYS[1])
if not raw then
	return 0
end
local ok, p = pcall(cjson.decode, raw)
if not ok or type(p) ~= 'table' or type(p.code) ~= 'string' or p.code == '' then
	redis.call('DEL', KEYS[1], KEYS[2])
	return 0
end
if p.code == ARGV[1] then
	redis.call('DEL', KEYS[1], KEYS[2])
	return 1
end
p.attempts = (p.attempts or 0) + 1
if p.attempts >= tonumber(ARGV[2]) then
	redis.call('DEL', KEYS[1], KEYS[2])
else
	redis.call('SET', KEYS[1], cjson.encode(p), 'KEEPTTL')
end
return 0
`)

// incrPortalOTPSendsScript sets the counter's TTL only on the first increment, so the window does not slide.
var incrPortalOTPSendsScript = redis.NewScript(`
local n = redis.call('INCR', KEYS[1])
if n == 1 then
	redis.call('EXPIRE', KEYS[1], ARGV[1])
end
return n
`)

// releasePortalOTPSendScript restores the budget of a send that did not happen, only while it owns the resend reservation.
var releasePortalOTPSendScript = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
redis.call('DEL', KEYS[1])
if tonumber(redis.call('GET', KEYS[2]) or '0') > 0 then redis.call('DECR', KEYS[2]) end
return 1
`)

// deletePortalOTPIfMatchScript removes a failed delivery's code without deleting a newer code.
var deletePortalOTPIfMatchScript = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
return redis.call('DEL', KEYS[1])
`)

// Cached once: the embedded filesystem never changes at runtime.
var portalLanguagePacks = struct {
	once sync.Once
	list []portalLanguage
}{}

// portalPendingOTP is the JSON stored at portalOTPPrefix while a code awaits entry.
type portalPendingOTP struct {
	Code     string `json:"code"`
	Attempts int    `json:"attempts"`
}

type portalLanguage struct {
	Code string
	Name string
	Path string
}

// portalSession is a stored login. Email is the contact's address at login, so a later change ends the session.
type portalSession struct {
	ContactID int
	Email     string
	CSRF      string
}

// portalFieldView is one portal ticket form field rendered with the answer already submitted for it.
type portalFieldView struct {
	pfmodels.Field
	Value   string
	Checked bool
}

type portalTicketRow struct {
	ReferenceNumber   string
	Subject           string
	StatusLabel       string
	StatusClass       string
	CreatedAt         string
	CreatedAtISO      string
	LastActivityAt    string
	LastActivityAtISO string
	LastActivityDate  string
	ReplyLabel        string
	UnreadCount       int
	UnreadLabel       string
}

type portalMessageView struct {
	AuthorName    string
	IsAgent       bool
	CreatedAt     string
	CreatedAtISO  string
	HTML          template.HTML
	Text          string
	HasQuoted     bool
	GroupWithPrev bool
	GroupWithNext bool
	Attachments   attachment.Attachments
}

// portalPage requires a valid portal session. POSTs must also carry the session's CSRF token.
func portalPage(handler fastglue.FastRequestHandler) fastglue.FastRequestHandler {
	return func(r *fastglue.Request) error {
		app := r.Context.(*App)
		if !app.consts.Load().(*constants).PortalEnabled {
			r.RequestCtx.NotFound()
			return nil
		}

		token := string(r.RequestCtx.Request.Header.Cookie(portalSessionCookie))
		session, err := loadPortalSession(app, token)
		if err != nil {
			return redirectPortalLoginReturn(r)
		}

		u, err := app.user.Get(session.ContactID, "", []string{umodels.UserTypeContact})
		if e, ok := errors.AsType[envelope.Error](err); ok && e.ErrorType != envelope.NotFoundError {
			return renderPortalError(r, fasthttp.StatusInternalServerError)
		}
		if err != nil || !u.Enabled || u.Email.String != session.Email {
			deletePortalSession(app, token)
			clearPortalSessionCookie(r)
			return redirectPortalLoginReturn(r)
		}

		if r.RequestCtx.IsPost() {
			if string(r.RequestCtx.FormValue("csrf")) != session.CSRF {
				return redirectPortalLogin(r)
			}
		} else {
			// The stored session renews on every visit, so the browser's cookie has to renew with it.
			setPortalCookie(r, portalSessionCookie, token, "/", portalSessionTTL)
		}

		r.RequestCtx.SetUserValue(ctxPortalContactID, session.ContactID)
		r.RequestCtx.SetUserValue(ctxPortalCSRF, session.CSRF)
		return handler(r)
	}
}

// portalGuestPage serves the login flow. GETs mint the guest CSRF token, POSTs must carry it back.
func portalGuestPage(handler fastglue.FastRequestHandler) fastglue.FastRequestHandler {
	return func(r *fastglue.Request) error {
		app := r.Context.(*App)
		if !app.consts.Load().(*constants).PortalEnabled {
			r.RequestCtx.NotFound()
			return nil
		}
		token := string(r.RequestCtx.Request.Header.Cookie(portalSessionCookie))
		if token != "" {
			if _, err := loadPortalSession(app, token); err == nil && r.RequestCtx.IsGet() {
				return r.RedirectURI("/portal", fasthttp.StatusFound, nil, "")
			}
		}

		guest := string(r.RequestCtx.Request.Header.Cookie(portalGuestCookie))
		if r.RequestCtx.IsPost() {
			if guest == "" || string(r.RequestCtx.FormValue("csrf")) != guest {
				return redirectPortalLogin(r)
			}
		} else if guest == "" {
			fresh, err := stringutil.RandomAlphanumeric(32)
			if err != nil {
				app.lo.Error("error generating portal guest token", "error", err)
				return renderPortalError(r, fasthttp.StatusInternalServerError)
			}
			guest = fresh
		}
		setPortalCookie(r, portalGuestCookie, guest, "/portal", portalGuestTTL)
		r.RequestCtx.SetUserValue(ctxPortalCSRF, guest)
		return handler(r)
	}
}

func handlePortalTickets(r *fastglue.Request) error {
	var (
		app       = r.Context.(*App)
		contactID = r.RequestCtx.UserValue(ctxPortalContactID).(int)
		lcl       = portalI18n(app, r)
		filter    = string(r.RequestCtx.QueryArgs().Peek("status"))
		query     = strings.TrimSpace(stringutil.SanitizeUTF8(string(r.RequestCtx.QueryArgs().Peek("q"))))
		page, _   = strconv.Atoi(string(r.RequestCtx.QueryArgs().Peek("page")))
	)
	if filter != "open" && filter != "resolved" {
		filter = ""
	}
	if page < 1 {
		page = 1
	}

	conversations, total, err := app.conversation.GetContactPortalConversations(contactID, filter, strings.TrimSpace(strings.TrimPrefix(query, "#")), page, portalTicketsPageSize)
	if err != nil {
		return renderPortalError(r, fasthttp.StatusInternalServerError)
	}

	if page > 1 && len(conversations) == 0 {
		return r.RedirectURI("/portal", fasthttp.StatusSeeOther, map[string]any{"status": filter, "q": query}, "")
	}
	loc := portalTimezone(app)
	rows := make([]portalTicketRow, 0, len(conversations))
	for _, c := range conversations {
		lastActivity := c.CreatedAt
		if c.LastInteractionAt.Valid {
			lastActivity = c.LastInteractionAt.Time
		}
		label, class := portalStatusLabel(lcl, app.consts.Load().(*constants), c.StatusCategory, c.LastInteractionSender.String, c.WaitingSince.Valid)
		rows = append(rows, portalTicketRow{
			ReferenceNumber:   c.ReferenceNumber,
			Subject:           portalSubject(lcl, c.Subject.String),
			StatusLabel:       label,
			StatusClass:       class,
			CreatedAt:         c.CreatedAt.In(loc).Format("Jan 2, 2006"),
			CreatedAtISO:      c.CreatedAt.In(loc).Format(time.RFC3339),
			LastActivityAt:    lastActivity.In(loc).Format("Jan 2, 2006 15:04"),
			LastActivityAtISO: lastActivity.In(loc).Format(time.RFC3339),
			LastActivityDate:  lastActivity.In(loc).Format("Jan 2, 2006"),
			ReplyLabel:        portalReplyLabel(lcl, c.ReplyCount),
			UnreadCount:       c.UnreadMessageCount,
			UnreadLabel:       strings.ReplaceAll(lcl.Tc("globals.messages.unreadCount", c.UnreadMessageCount), "{count}", strconv.Itoa(c.UnreadMessageCount)),
		})
	}

	totalPages := (total + portalTicketsPageSize - 1) / portalTicketsPageSize
	return renderPortalPage(r, "portal-tickets", lcl.Tc("globals.terms.myTicket", 2), map[string]interface{}{
		"Tickets":      rows,
		"StatusFilter": filter,
		"Query":        query,
		"Page":         page,
		"TotalPages":   totalPages,
		"PrevPage":     page - 1,
		"NextPage":     page + 1,
		"CanCreate":    portalTicketInboxReady(app) && !app.consts.Load().(*constants).PortalTicketsFromArticleOnly,
	})
}

func handlePortalTicketView(r *fastglue.Request) error {
	conversation, err := getPortalConversation(r)
	if err != nil {
		return renderPortalError(r, fasthttp.StatusNotFound)
	}
	return renderPortalTicket(r, conversation, "" /** reply **/, "" /** errMsg **/)
}

func renderPortalTicket(r *fastglue.Request, conversation cmodels.Conversation, reply, errMsg string) error {
	app := r.Context.(*App)
	lcl := portalI18n(app, r)

	page, err := strconv.Atoi(string(r.RequestCtx.QueryArgs().Peek("page")))
	if err != nil || page < 1 {
		page = 1
	}
	private := false
	messages, _, err := app.conversation.GetConversationMessages(conversation.UUID, page, portalMessagesPageSize, &private, []string{cmodels.MessageIncoming, cmodels.MessageOutgoing})
	if err != nil {
		return renderPortalError(r, fasthttp.StatusInternalServerError)
	}
	if page > 1 && len(messages) == 0 {
		return renderPortalError(r, fasthttp.StatusNotFound)
	}
	totalPages := 1
	if len(messages) > 0 {
		totalPages = (messages[0].Total + portalMessagesPageSize - 1) / portalMessagesPageSize
	}
	slices.SortFunc(messages, func(a, b cmodels.Message) int { return a.CreatedAt.Compare(b.CreatedAt) })
	app.conversation.RenderMessagesArticleReferences(messages)

	loc := portalTimezone(app)
	views := make([]portalMessageView, 0, len(messages))
	for i, msg := range messages {
		app.conversation.SignAttachmentURLs(msg.Attachments)
		view := portalMessageView{
			AuthorName:    portalAuthorName(lcl, msg, conversation.ContactID),
			IsAgent:       msg.SenderType == cmodels.SenderTypeAgent,
			CreatedAt:     msg.CreatedAt.In(loc).Format("Jan 2, 2006 15:04"),
			CreatedAtISO:  msg.CreatedAt.In(loc).Format(time.RFC3339),
			GroupWithPrev: i > 0 && portalCanGroup(messages[i-1], msg),
			GroupWithNext: i < len(messages)-1 && portalCanGroup(msg, messages[i+1]),
			Attachments:   portalFileAttachments(msg),
		}
		if msg.ContentType == cmodels.ContentTypeHTML {
			resolveQuotedCIDs(app, &msg)
			resolveAttachmentCIDs(&msg, app.consts.Load().(*constants).AppBaseURL)
			sanitized := portalHTMLPolicy.Sanitize(msg.Content)
			view.HTML = template.HTML(sanitized)
			view.HasQuoted = portalContainsQuoteMarkers(sanitized)
		} else {
			view.Text = msg.Content
		}
		views = append(views, view)
	}

	label, class := portalStatusLabel(lcl, app.consts.Load().(*constants), conversation.StatusCategory.String, conversation.LastInteractionSender.String, conversation.WaitingSince.Valid)
	subject := portalSubject(lcl, conversation.Subject.String)
	replyTime := ""
	if class == "open" {
		replyTime = app.consts.Load().(*constants).PortalReplyTimeMessage
	}
	if err := renderPortalPage(r, "portal-ticket", subject, map[string]interface{}{
		"ReferenceNumber": conversation.ReferenceNumber,
		"Subject":         subject,
		"StatusLabel":     label,
		"StatusClass":     class,
		"CreatedAt":       conversation.CreatedAt.In(loc).Format("Jan 2, 2006 15:04"),
		"CreatedAtISO":    conversation.CreatedAt.In(loc).Format(time.RFC3339),
		"CSATWidgetURL":   portalCSATWidgetURL(app, conversation.ID),
		"Messages":        views,
		"Page":            page,
		"TotalPages":      totalPages,
		"PrevPage":        page - 1,
		"NextPage":        page + 1,
		"Error":           errMsg,
		"Message":         reply,
		"ReplyBlocked":    portalReplyBlocked(app, conversation),
		"Resolved":        class == "resolved",
		"ReplyTime":       replyTime,
	}); err != nil {
		return err
	}
	if r.RequestCtx.IsGet() && page == 1 && len(messages) > 0 {
		if err := app.conversation.MarkPortalConversationRead(conversation.UUID, conversation.ContactID, messages[len(messages)-1].CreatedAt); err != nil {
			app.lo.Error("error marking portal ticket read", "conversation_uuid", conversation.UUID, "error", err)
		}
	}
	return nil
}

func handlePortalTicketReply(r *fastglue.Request) error {
	var (
		app       = r.Context.(*App)
		contactID = r.RequestCtx.UserValue(ctxPortalContactID).(int)
		lcl       = portalI18n(app, r)
		message   = portalFormText(r, "message")
	)
	conversation, err := getPortalConversation(r)
	if err != nil {
		return renderPortalError(r, fasthttp.StatusNotFound)
	}
	if portalReplyBlocked(app, conversation) {
		return renderPortalTicket(r, conversation, "" /** reply **/, "" /** errMsg **/)
	}

	attachments, errKey := portalFormAttachments(r)
	if errKey != "" {
		return renderPortalTicket(r, conversation, message, portalAttachmentError(app, lcl, errKey))
	}
	if errKey == "" && message == "" && len(attachments) == 0 {
		errKey = "portal.emptyMessage"
	}
	if errKey == "" && utf8.RuneCountInString(message) > maxChatMessageLength {
		errKey = "portal.messageTooLong"
	}
	if errKey != "" {
		return renderPortalTicket(r, conversation, message, lcl.T(errKey))
	}

	msg := cmodels.Message{
		ConversationUUID: conversation.UUID,
		ConversationID:   conversation.ID,
		SenderID:         contactID,
		Type:             cmodels.MessageIncoming,
		SenderType:       cmodels.SenderTypeContact,
		Status:           cmodels.MessageStatusReceived,
		Content:          message,
		ContentType:      cmodels.ContentTypeText,
		Private:          false,
		Attachments:      attachments,
	}
	if conversation.InboxChannel == inbox.ChannelEmail {
		cc, err := app.conversation.GetPortalReplyCC(conversation.ID)
		if err != nil {
			return renderPortalError(r, fasthttp.StatusInternalServerError)
		}
		msg.Meta, _ = json.Marshal(map[string]any{"cc": cc})
	}
	if _, err := app.conversation.ProcessIncomingPortalMessage(msg, false); err != nil {
		app.lo.Error("error processing portal reply", "conversation_uuid", conversation.UUID, "error", err)
		return renderPortalError(r, fasthttp.StatusInternalServerError)
	}

	return r.RedirectURI("/portal/tickets/"+conversation.ReferenceNumber, fasthttp.StatusSeeOther, nil, "")
}

// handlePortalTicketResolve lets the contact mark their own ticket resolved. A later reply reopens it.
func handlePortalTicketResolve(r *fastglue.Request) error {
	var (
		app       = r.Context.(*App)
		contactID = r.RequestCtx.UserValue(ctxPortalContactID).(int)
	)
	conversation, err := getPortalConversation(r)
	if err != nil {
		return renderPortalError(r, fasthttp.StatusNotFound)
	}
	if conversation.StatusCategory.String != smodels.CategoryResolved {
		contact, err := app.user.Get(contactID, "", []string{umodels.UserTypeContact})
		if err != nil {
			return renderPortalError(r, fasthttp.StatusInternalServerError)
		}
		if err := app.conversation.UpdateConversationStatus(conversation.UUID, 0 /** statusID **/, cmodels.StatusResolved, "" /** snoozeDur **/, contact); err != nil {
			return renderPortalError(r, fasthttp.StatusInternalServerError)
		}
	}
	return r.RedirectURI("/portal/tickets/"+conversation.ReferenceNumber, fasthttp.StatusSeeOther, nil, "")
}

// handlePortalNewTicket renders the new-ticket form, seeding the subject from the article the contact came from.
func handlePortalNewTicket(r *fastglue.Request) error {
	var (
		app           = r.Context.(*App)
		lcl           = portalI18n(app, r)
		articleSlug   = strings.TrimSpace(string(r.RequestCtx.QueryArgs().Peek("article")))
		articleLocale = strings.TrimSpace(string(r.RequestCtx.QueryArgs().Peek("article_locale")))
		article       = portalArticle(app, articleSlug, articleLocale)
	)
	if !portalTicketInboxReady(app) {
		return renderPortalError(r, fasthttp.StatusNotFound)
	}
	subject := article.Title
	if app.consts.Load().(*constants).PortalTicketsFromArticleOnly && article.ID == 0 {
		return renderPortalError(r, fasthttp.StatusNotFound)
	}
	form, err := portalTicketForm(app, article)
	if err != nil {
		return renderPortalError(r, fasthttp.StatusInternalServerError)
	}
	return renderPortalPage(r, "portal-new-ticket", lcl.T("globals.messages.newTicket"), map[string]interface{}{
		"Subject":       subject,
		"Article":       articleSlug,
		"ArticleLocale": article.Locale,
		"AskSubject":    form.AskSubject,
		"FormFields":    portalFieldViews(r, form, false),
		"FormName":      form.Name,
		"ReplyTime":     app.consts.Load().(*constants).PortalReplyTimeMessage,
	})
}

func handlePortalCreateTicket(r *fastglue.Request) error {
	var (
		app           = r.Context.(*App)
		contactID     = r.RequestCtx.UserValue(ctxPortalContactID).(int)
		lcl           = portalI18n(app, r)
		subject       = strings.TrimSpace(string(r.RequestCtx.FormValue("subject")))
		message       = portalFormText(r, "message")
		articleSlug   = strings.TrimSpace(string(r.RequestCtx.FormValue("article")))
		articleLocale = strings.TrimSpace(string(r.RequestCtx.FormValue("article_locale")))
		article       = portalArticle(app, articleSlug, articleLocale)
	)
	if app.consts.Load().(*constants).PortalTicketsFromArticleOnly && article.ID == 0 {
		return renderPortalError(r, fasthttp.StatusNotFound)
	}
	form, err := portalTicketForm(app, article)
	if err != nil {
		return renderPortalError(r, fasthttp.StatusInternalServerError)
	}
	if !form.AskSubject {
		subject = article.Title
		if subject == "" {
			subject = form.Name
		}
	}
	retry := func(errMsg string) error {
		return renderPortalPage(r, "portal-new-ticket", lcl.T("globals.messages.newTicket"), map[string]interface{}{
			"Error":         errMsg,
			"Subject":       subject,
			"Message":       message,
			"Article":       articleSlug,
			"ArticleLocale": article.Locale,
			"AskSubject":    form.AskSubject,
			"FormFields":    portalFieldViews(r, form, true),
			"FormName":      form.Name,
			"ReplyTime":     app.consts.Load().(*constants).PortalReplyTimeMessage,
		})
	}

	inboxID := portalInboxID(r)
	if inboxID <= 0 {
		return renderPortalError(r, fasthttp.StatusNotFound)
	}
	inboxRecord, err := app.inbox.GetDBRecord(inboxID)
	if err != nil || !inboxRecord.Enabled || inboxRecord.Channel != inbox.ChannelEmail {
		app.lo.Error("portal inbox is missing, disabled or not an email inbox", "inbox_id", inboxID)
		return renderPortalError(r, fasthttp.StatusInternalServerError)
	}

	attachments, errKey := portalFormAttachments(r)
	if errKey != "" {
		return retry(portalAttachmentError(app, lcl, errKey))
	}
	switch {
	case subject == "":
		errKey = "portal.emptySubject"
	case utf8.RuneCountInString(subject) > portalMaxSubjectLength:
		errKey = "portal.subjectTooLong"
	case message == "":
		errKey = "portal.emptyMessage"
	case utf8.RuneCountInString(message) > maxChatMessageLength:
		errKey = "portal.messageTooLong"
	}
	if errKey != "" {
		return retry(lcl.T(errKey))
	}

	attrs, headerLines, errKey, fieldLabel := portalFormAnswers(r, form)
	if errKey != "" {
		return retry(lcl.Ts(errKey, "name", fieldLabel))
	}
	if articleTitle := article.Title; articleTitle != "" {
		headerLines = append(headerLines, [2]string{lcl.Tc("globals.terms.article", 1), articleTitle})
	}
	if via := portalSessionVia(app, r, lcl); via != "" {
		headerLines = append(headerLines, [2]string{lcl.T("globals.messages.signedInVia"), via})
	}
	if block := portalform.RenderHeaderBlock(headerLines); block != "" {
		message = block + "\n" + message
	}

	meta := map[string]any{
		"ip":         httputil.ClientIP(r.RequestCtx, app.clientIPHeader),
		"user_agent": string(r.RequestCtx.Request.Header.Peek("User-Agent")),
	}
	msg := cmodels.Message{
		InboxID:     inboxID,
		SenderID:    contactID,
		Type:        cmodels.MessageIncoming,
		SenderType:  cmodels.SenderTypeContact,
		Status:      cmodels.MessageStatusReceived,
		Content:     message,
		ContentType: cmodels.ContentTypeText,
		Private:     false,
		Attachments: attachments,
	}
	created, err := app.conversation.CreatePortalTicket(msg, subject, meta, attrs, maxChatConversationsPerContact, chatConversationRateLimitWindow)
	if err != nil {
		app.lo.Error("error creating portal ticket", "contact_id", contactID, "inbox_id", inboxID, "error", err)
		if e, ok := errors.AsType[envelope.Error](err); ok && e.ErrorType == envelope.RateLimitError {
			return retry(lcl.T("globals.messages.tooManyRequests"))
		}
		return renderPortalError(r, fasthttp.StatusInternalServerError)
	}
	conversationUUID := created.ConversationUUID

	draftKey := fmt.Sprintf("pt-contact-draft-%d-%s-%s", contactID, article.Locale, cmp.Or(articleSlug, "default"))
	setPortalCookie(r, portalCreatedDraftCookie, draftKey, "/portal", portalOTPTTL)
	conversation, err := app.conversation.GetConversation(0, conversationUUID, "")
	if err != nil {
		return r.RedirectURI("/portal", fasthttp.StatusSeeOther, nil, "")
	}
	return r.RedirectURI("/portal/tickets/"+conversation.ReferenceNumber, fasthttp.StatusSeeOther, nil, "")
}

func handlePortalLoginPage(r *fastglue.Request) error {
	var (
		app    = r.Context.(*App)
		lcl    = portalI18n(app, r)
		errMsg = ""
	)
	switch string(r.RequestCtx.QueryArgs().Peek("error")) {
	case "oidc":
		errMsg = lcl.T("portal.oidcFailed")
	case "oidc_email_unverified":
		errMsg = lcl.T("portal.oidcEmailUnverified")
	case "agent_email":
		errMsg = lcl.T("portal.agentEmail")
	case "disabled":
		errMsg = lcl.T("portal.accountDisabled")
	}
	return renderPortalPage(r, "portal-login", lcl.T("auth.signInButton"), map[string]interface{}{
		"Providers": portalOIDCProviders(app),
		"Error":     errMsg,
		"Return":    portalReturnPath(r, string(r.RequestCtx.QueryArgs().Peek("return"))),
	})
}

func handlePortalSendCode(r *fastglue.Request) error {
	var (
		app       = r.Context.(*App)
		lcl       = portalI18n(app, r)
		email     = normalizePortalEmail(string(r.RequestCtx.FormValue("email")))
		returnTo  = portalReturnPath(r, string(r.RequestCtx.FormValue("return")))
		ctx       = context.Background()
		loginPage = func(errKey string) error {
			return renderPortalPage(r, "portal-login", lcl.T("auth.signInButton"), map[string]interface{}{
				"Providers": portalOIDCProviders(app),
				"Error":     lcl.T(errKey),
				"Return":    returnTo,
			})
		}
	)
	if !stringutil.ValidEmail(email) {
		return loginPage("portal.invalidEmail")
	}

	// Resend throttle and send cap, both per address.
	reservation, err := stringutil.RandomAlphanumeric(32)
	if err != nil {
		return renderPortalError(r, fasthttp.StatusInternalServerError)
	}
	ok, err := app.redis.SetNX(ctx, portalOTPResendPrefix+email, reservation, portalOTPResendTTL).Result()
	if err != nil {
		app.lo.Error("error throttling portal otp sends", "error", err)
		return renderPortalError(r, fasthttp.StatusInternalServerError)
	}
	if ok {
		release := func() {
			if err := releasePortalOTPSendScript.Run(ctx, app.redis, []string{portalOTPResendPrefix + email, portalOTPSendsPrefix + email}, reservation).Err(); err != nil {
				app.lo.Error("error releasing portal code reservation", "error", err)
			}
		}
		sends, err := incrPortalOTPSendsScript.Run(ctx, app.redis, []string{portalOTPSendsPrefix + email}, int(portalOTPSendsTTL.Seconds())).Int()
		if err != nil {
			app.lo.Error("error counting portal otp sends", "error", err)
			return renderPortalError(r, fasthttp.StatusInternalServerError)
		}
		if sends > portalOTPMaxSends {
			// A kept reservation would make the next attempt claim that a code was sent.
			release()
			return loginPage("portal.tooManyCodeRequests")
		}
		if err := sendPortalLoginCode(app, email); err != nil {
			release()
			app.lo.Error("error sending portal login code", "error", err)
			return renderPortalError(r, fasthttp.StatusInternalServerError)
		}
	}

	// The response never reveals whether the address is known.
	return renderPortalPage(r, "portal-verify", lcl.T("globals.messages.enterCode"), map[string]interface{}{
		"Email":  email,
		"Return": returnTo,
	})
}

// The verify page's state arrives with the login POST, so a direct GET has nothing to render.
func handlePortalVerifyPage(r *fastglue.Request) error {
	return r.RedirectURI("/portal/login", fasthttp.StatusFound, nil, "")
}

func handlePortalVerifyCode(r *fastglue.Request) error {
	var (
		app      = r.Context.(*App)
		lcl      = portalI18n(app, r)
		email    = normalizePortalEmail(string(r.RequestCtx.FormValue("email")))
		code     = strings.TrimSpace(string(r.RequestCtx.FormValue("code")))
		returnTo = portalReturnPath(r, string(r.RequestCtx.FormValue("return")))
		ctx      = context.Background()
	)
	if !stringutil.ValidEmail(email) {
		return redirectPortalLogin(r)
	}

	res, err := checkPortalOTPScript.Run(ctx, app.redis, []string{portalOTPPrefix + email, portalOTPResendPrefix + email}, code, portalOTPMaxAttempts).Int()
	if err != nil {
		app.lo.Error("error checking portal otp", "error", err)
		return renderPortalError(r, fasthttp.StatusInternalServerError)
	}
	if res != 1 {
		return renderPortalPage(r, "portal-verify", lcl.T("globals.messages.enterCode"), map[string]interface{}{
			"Email":  email,
			"Error":  lcl.T("portal.invalidCode"),
			"Return": returnTo,
		})
	}

	return startPortalSession(r, email, portalViaCode, returnTo)
}

// handlePortalLogout also drops the widget session minted alongside the portal one.
func handlePortalLogout(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		token = string(r.RequestCtx.Request.Header.Cookie(portalSessionCookie))
	)
	if err := deletePortalSession(app, token); err != nil {
		app.lo.Error("error deleting portal session", "error", err)
		return renderPortalError(r, fasthttp.StatusInternalServerError)
	}
	clearPortalSessionCookie(r)
	return r.RedirectURI("/portal/login", fasthttp.StatusSeeOther, nil, "")
}

func handlePortalSetLocale(r *fastglue.Request) error {
	var (
		app  = r.Context.(*App)
		lang = string(r.RequestCtx.QueryArgs().Peek("lang"))
	)
	if !app.consts.Load().(*constants).PortalEnabled {
		r.RequestCtx.NotFound()
		return nil
	}
	if slices.Contains(portalLocales(app), lang) {
		setPortalCookie(r, portalLocaleCookie, lang, "/portal", portalLocaleTTL)
	}
	redirectPath(r.RequestCtx, portalReturnPath(r, string(r.RequestCtx.QueryArgs().Peek("return"))), fasthttp.StatusSeeOther)
	return nil
}

func handlePortalWidgetSession(r *fastglue.Request) error {
	app := r.Context.(*App)
	r.RequestCtx.Response.Header.Set("Cache-Control", "private, no-store")
	if !app.consts.Load().(*constants).PortalEnabled {
		r.RequestCtx.NotFound()
		return nil
	}
	token := string(r.RequestCtx.Request.Header.Cookie(portalSessionCookie))
	return r.SendEnvelope(map[string]any{"session_token": portalWidgetSessionToken(app, token)})
}

func handlePortalOIDCLogin(r *fastglue.Request) error {
	var (
		app             = r.Context.(*App)
		providerID, err = strconv.Atoi(r.RequestCtx.UserValue("id").(string))
	)
	if !app.consts.Load().(*constants).PortalEnabled {
		r.RequestCtx.NotFound()
		return nil
	}
	if err != nil {
		return redirectPortalLoginError(r, "oidc")
	}

	provider, err := app.oidc.Get(providerID)
	if err != nil || !provider.Enabled || !provider.EnabledForPortal {
		app.lo.Warn("portal oidc login attempted for a provider that is not enabled for the portal", "provider_id", providerID)
		return redirectPortalLoginError(r, "oidc")
	}

	callback, err := url.Parse(provider.RedirectURI)
	if err != nil || callback.Host == "" || (callback.Scheme != "http" && callback.Scheme != "https") {
		return redirectPortalLoginError(r, "oidc")
	}
	// Compared without ports because cookies ignore them and a proxy may drop the port from the Host header.
	if !strings.EqualFold(hostWithoutPort(string(r.RequestCtx.Host())), callback.Hostname()) {
		target := callback.Scheme + "://" + callback.Host + "/portal/oidc/" + strconv.Itoa(providerID) + "/login"
		return r.Redirect(target, fasthttp.StatusSeeOther, map[string]any{
			"return": portalReturnPath(r, string(r.RequestCtx.QueryArgs().Peek("return"))),
		}, "")
	}

	nonce, err := stringutil.RandomAlphanumeric(32)
	if err != nil {
		app.lo.Error("error generating portal oidc state", "error", err)
		return redirectPortalLoginError(r, "oidc")
	}
	idNonce, err := stringutil.RandomAlphanumeric(32)
	if err != nil {
		app.lo.Error("error generating portal oidc nonce", "error", err)
		return redirectPortalLoginError(r, "oidc")
	}
	state := portalOIDCStatePrefix + nonce
	codeVerifier := oauth2.GenerateVerifier()

	ctx := context.Background()
	pipe := app.redis.TxPipeline()
	pipe.HSet(ctx, portalOIDCFlowPrefix+state, map[string]any{
		"nonce":         idNonce,
		"code_verifier": codeVerifier,
		"provider_id":   providerID,
		"return_to":     portalReturnPath(r, string(r.RequestCtx.QueryArgs().Peek("return"))),
	})
	pipe.Expire(ctx, portalOIDCFlowPrefix+state, portalOTPTTL)
	if _, err := pipe.Exec(ctx); err != nil {
		app.lo.Error("error saving portal oidc flow", "error", err)
		return redirectPortalLoginError(r, "oidc")
	}

	authURL, err := app.auth.LoginURL(providerID, state, idNonce, codeVerifier)
	if err != nil {
		app.lo.Error("error getting oidc login url for portal", "provider_id", providerID, "error", err)
		return redirectPortalLoginError(r, "oidc")
	}

	// The callback URL is outside /portal, so the state cookie spans the whole site.
	setPortalCookie(r, portalOIDCStateCookie, state, "/", portalOTPTTL)
	return r.Redirect(authURL, fasthttp.StatusFound, nil, "")
}

func handlePortalOIDCCallback(r *fastglue.Request) error {
	var (
		app             = r.Context.(*App)
		code            = string(r.RequestCtx.QueryArgs().Peek("code"))
		state           = string(r.RequestCtx.QueryArgs().Peek("state"))
		providerID, err = strconv.Atoi(r.RequestCtx.UserValue("id").(string))
	)
	if !app.consts.Load().(*constants).PortalEnabled {
		r.RequestCtx.NotFound()
		return nil
	}
	if err != nil {
		return redirectPortalLoginError(r, "oidc")
	}

	cookieState := string(r.RequestCtx.Request.Header.Cookie(portalOIDCStateCookie))
	if cookieState == "" || state != cookieState {
		app.lo.Error("portal oidc state mismatch", "provider_id", providerID)
		return redirectPortalLoginError(r, "oidc")
	}

	clearPortalCookie(r, portalOIDCStateCookie, "/")
	provider, err := app.oidc.Get(providerID)
	if err != nil || !provider.Enabled || !provider.EnabledForPortal {
		app.lo.Warn("portal oidc callback for a provider that is not enabled for the portal", "provider_id", providerID)
		return redirectPortalLoginError(r, "oidc")
	}

	ctx := context.Background()
	flow, err := app.redis.HGetAll(ctx, portalOIDCFlowPrefix+state).Result()
	app.redis.Del(ctx, portalOIDCFlowPrefix+state)
	if err != nil || flow["nonce"] == "" || flow["provider_id"] != strconv.Itoa(providerID) {
		app.lo.Error("portal oidc flow expired or does not match the callback", "provider_id", providerID, "error", err)
		return redirectPortalLoginError(r, "oidc")
	}

	if oauthErr := string(r.RequestCtx.QueryArgs().Peek("error")); oauthErr != "" {
		app.lo.Warn("portal oidc provider returned an error", "provider_id", providerID, "oauth_error", oauthErr)
		return redirectPortalLoginError(r, "oidc")
	}

	_, claims, err := app.auth.ExchangePortalOIDCToken(r.RequestCtx, providerID, code, flow["code_verifier"], flow["nonce"])
	if err != nil {
		app.lo.Error("error exchanging portal oidc token", "provider_id", providerID, "error", err)
		if errors.Is(err, authpkg.ErrOIDCEmailNotVerified) {
			return redirectPortalLoginError(r, "oidc_email_unverified")
		}
		return redirectPortalLoginError(r, "oidc")
	}

	if claims.EmailVerified == nil || !*claims.EmailVerified {
		app.lo.Warn("portal oidc email is not verified", "provider_id", providerID)
		return redirectPortalLoginError(r, "oidc_email_unverified")
	}

	email := normalizePortalEmail(claims.Email)
	if !stringutil.ValidEmail(email) {
		app.lo.Warn("portal oidc claims carry no usable email", "provider_id", providerID)
		return redirectPortalLoginError(r, "oidc")
	}

	returnTo := flow["return_to"]
	if returnTo == "" {
		returnTo = "/portal"
	}
	return startPortalSession(r, email, portalViaOIDC, returnTo)
}

func startPortalSession(r *fastglue.Request, email, via, returnTo string) error {
	app := r.Context.(*App)

	// Agent emails never get a portal session.
	if agent, err := app.user.GetAgent(0, email); err == nil && agent.ID > 0 {
		return redirectPortalLoginError(r, "agent_email")
	}

	user := umodels.User{Email: null.StringFrom(email), FirstName: portalContactFirstName(email)}
	if err := app.user.ResolveContact(&user, umodels.ContactReuse); err != nil {
		app.lo.Error("error resolving portal contact", "error", err)
		return renderPortalError(r, fasthttp.StatusInternalServerError)
	}

	u, err := app.user.Get(user.ID, "", []string{umodels.UserTypeContact})
	if err != nil || !u.Enabled {
		app.lo.Warn("portal login rejected for disabled or missing contact", "contact_id", user.ID)
		return redirectPortalLoginError(r, "disabled")
	}

	return finishPortalLogin(r, u, returnTo, via)
}

func finishPortalLogin(r *fastglue.Request, contact umodels.User, returnTo, via string) error {
	app := r.Context.(*App)
	token, err := createPortalSession(app, contact.ID, contact.Email.String, via)
	if err != nil {
		app.lo.Error("error creating portal session", "error", err)
		return renderPortalError(r, fasthttp.StatusInternalServerError)
	}
	// A same-name cookie left at /portal is more specific than the one below and would win the lookup.
	clearPortalCookie(r, portalSessionCookie, "/portal")
	setPortalCookie(r, portalSessionCookie, token, "/", portalSessionTTL)
	app.lo.Info("portal login successful", "contact_id", contact.ID)
	return r.Redirect(returnTo, fasthttp.StatusSeeOther, nil, "")
}

func sendPortalLoginCode(app *App, email string) error {
	code, err := stringutil.RandomNumeric(6)
	if err != nil {
		return err
	}
	b, err := json.Marshal(portalPendingOTP{Code: code})
	if err != nil {
		return err
	}
	lcl := localeI18n(app, portalDefaultLocale(app))
	content, err := app.tmpl.RenderInMemoryTemplate(tmpl.TmplPortalLoginCode, map[string]string{
		"Code":    code,
		"Heading": lcl.T("portal.loginCodeEmailSubject"),
		"Body":    lcl.T("portal.loginCodeEmailBody"),
		"Ignore":  lcl.T("portal.loginCodeEmailIgnore"),
	})
	if err != nil {
		return err
	}
	ctx := context.Background()
	if err := app.redis.Set(ctx, portalOTPPrefix+email, b, portalOTPTTL).Err(); err != nil {
		return err
	}
	err = app.notifier.SendSync(notifier.Message{
		RecipientEmails: []string{email},
		Subject:         lcl.T("portal.loginCodeEmailSubject"),
		Content:         content,
		Provider:        notifier.ProviderEmail,
	})
	if err != nil {
		if cleanupErr := deletePortalOTPIfMatchScript.Run(ctx, app.redis, []string{portalOTPPrefix + email}, string(b)).Err(); cleanupErr != nil {
			app.lo.Error("error removing undelivered portal code", "error", cleanupErr)
		}
	}
	return err
}

// getPortalConversation rejects a conversation that does not belong to the session contact.
func getPortalConversation(r *fastglue.Request) (cmodels.Conversation, error) {
	var (
		app       = r.Context.(*App)
		contactID = r.RequestCtx.UserValue(ctxPortalContactID).(int)
		refNum, _ = r.RequestCtx.UserValue("number").(string)
	)
	conversation, err := app.conversation.GetConversation(0, "", refNum)
	if err != nil {
		return cmodels.Conversation{}, err
	}
	if conversation.ContactID != contactID {
		app.lo.Warn("portal access denied to conversation", "reference_number", refNum, "contact_id", contactID, "conversation_contact_id", conversation.ContactID)
		return cmodels.Conversation{}, fmt.Errorf("conversation does not belong to contact")
	}
	return conversation, nil
}

// portalAttachmentLimits caps portal file sizes at the application upload limit.
func portalAttachmentLimits(consts *constants) (int, int) {
	maxFiles := consts.PortalMaxAttachments
	if maxFiles <= 0 {
		maxFiles = portalDefaultMaxAttachments
	}
	maxSizeMB := consts.MaxFileUploadSizeMB
	if consts.PortalMaxAttachmentSizeMB > 0 {
		maxSizeMB = min(maxSizeMB, consts.PortalMaxAttachmentSizeMB)
	}
	return maxFiles, maxSizeMB
}

func portalAttachmentError(app *App, lcl *i18n.I18n, key string) string {
	maxFiles, maxSizeMB := portalAttachmentLimits(app.consts.Load().(*constants))
	return strings.NewReplacer("{count}", strconv.Itoa(maxFiles), "{size}", strconv.Itoa(maxSizeMB)).Replace(lcl.T(key))
}

// portalFormAttachments returns a non-empty i18n key when a file is rejected.
func portalFormAttachments(r *fastglue.Request) (attachment.Attachments, string) {
	app := r.Context.(*App)
	form, err := r.RequestCtx.MultipartForm()
	if err != nil {
		return nil, ""
	}
	files := form.File["files"]
	if len(files) == 0 {
		return nil, ""
	}
	consts := app.consts.Load().(*constants)
	maxFiles, maxSizeMB := portalAttachmentLimits(consts)
	if len(files) > maxFiles {
		return nil, "portal.tooManyAttachments"
	}
	attachments := make(attachment.Attachments, 0, len(files))
	for _, fileHeader := range files {
		if fileHeader.Size <= 0 {
			continue
		}
		if fileHeader.Size > int64(maxSizeMB)*1024*1024 {
			return nil, "portal.attachmentTooLarge"
		}
		name := stringutil.SanitizeFilename(fileHeader.Filename)
		ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")
		if !slices.Contains(consts.AllowedUploadFileExtensions, "*") && !slices.Contains(consts.AllowedUploadFileExtensions, ext) {
			return nil, "portal.attachmentTypeNotAllowed"
		}
		file, err := fileHeader.Open()
		if err != nil {
			return nil, "portal.attachmentReadFailed"
		}
		content := make([]byte, fileHeader.Size)
		if _, err := io.ReadFull(file, content); err != nil {
			file.Close()
			return nil, "portal.attachmentReadFailed"
		}
		file.Close()
		attachments = append(attachments, attachment.Attachment{
			Name:        name,
			ContentType: fileHeader.Header.Get("Content-Type"),
			Size:        int(fileHeader.Size),
			Content:     content,
			Disposition: attachment.DispositionAttachment,
		})
	}
	return attachments, ""
}

func renderPortalPage(r *fastglue.Request, page, title string, data map[string]interface{}) error {
	app := r.Context.(*App)
	locale := portalLocale(app, r)
	lcl := localeI18n(app, locale)

	data["CreatedDraftKey"] = string(r.RequestCtx.Request.Header.Cookie(portalCreatedDraftCookie))
	if data["CreatedDraftKey"] != "" {
		clearPortalCookie(r, portalCreatedDraftCookie, "/portal")
	}
	data["Title"] = title
	data["Locale"] = locale
	data["LocaleLinks"] = portalLocaleLinks(app, r)
	data["Dir"] = localeDir(locale)
	data["CSRF"], _ = r.RequestCtx.UserValue(ctxPortalCSRF).(string)
	contactID, loggedIn := r.RequestCtx.UserValue(ctxPortalContactID).(int)
	data["ContactID"] = contactID
	data["LoggedIn"] = loggedIn
	data["Brand"] = portalBrand(app, r)
	data["MaxMessageLength"] = maxChatMessageLength
	data["AcceptAttachments"] = portalAcceptAttachments(app)
	maxFiles, maxSizeMB := portalAttachmentLimits(app.consts.Load().(*constants))
	data["AttachmentLimitLabel"] = strings.NewReplacer("{count}", strconv.Itoa(maxFiles), "{size}", strconv.Itoa(maxSizeMB)).Replace(lcl.Tc("globals.messages.attachmentLimit", maxFiles))
	data["LivechatInboxUUID"] = portalLivechatInboxUUID(app)
	data["LivechatSessionPath"] = portalWidgetSessionPath

	err := app.tmpl.RenderWebPage(r.RequestCtx, page, map[string]interface{}{
		"L":    lcl,
		"Data": data,
	})
	if err != nil {
		app.lo.Error("error rendering portal page", "page", page, "error", err)
		return err
	}
	r.RequestCtx.Response.Header.Set("Cache-Control", "private, no-store")
	r.RequestCtx.Response.Header.Set("X-Robots-Tag", noIndexHeader)
	r.RequestCtx.Response.Header.Set("X-Content-Type-Options", "nosniff")
	r.RequestCtx.Response.Header.Set("X-Frame-Options", "SAMEORIGIN")
	r.RequestCtx.Response.Header.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	return nil
}

func renderPortalError(r *fastglue.Request, status int) error {
	app := r.Context.(*App)
	lcl := portalI18n(app, r)
	headingKey := "globals.messages.pageNotFound"
	if status == fasthttp.StatusInternalServerError {
		headingKey = "globals.messages.somethingWentWrong"
	}
	err := renderPortalPage(r, "portal-error", lcl.T(headingKey), map[string]interface{}{
		"ErrorCode": strconv.Itoa(status),
	})
	r.RequestCtx.SetStatusCode(status)
	return err
}

// portalBrand themes the portal from the linked help center, falling back to the app defaults.
func portalBrand(app *App, r *fastglue.Request) map[string]interface{} {
	consts := app.consts.Load().(*constants)
	brand := map[string]interface{}{
		"Name":              consts.SiteName,
		"LogoURL":           consts.LogoURL,
		"LogoURLDark":       consts.LogoURL,
		"Template":          hcmodels.TemplateClassic,
		"Color":             hcmodels.DefaultTheme().Color,
		"ColorDark":         hcmodels.DefaultTheme().Color,
		"ThemeCSS":          template.CSS(""),
		"ThemeCSSDark":      template.CSS(""),
		"Dark":              false,
		"FollowSystemTheme": false,
		"CustomCSS":         template.CSS(""),
		"CustomJS":          template.JS(""),
		"NavLinks":          []hcmodels.NavLink{},
		"FooterLinks":       []hcmodels.NavLink{},
		"SocialLinks":       []hcmodels.SocialLink{},
		"FooterTaglineHTML": template.HTML(""),
		"HelpCenterURL":     "",
		"HelpCenterSlug":    "",
		"ArticleBasePath":   "",
		"ArticleLocale":     "",
		"AnnouncementHTML":  template.HTML(""),
		"AnnouncementKey":   "",
		"AnnouncementLink":  "",
		"AnnouncementText":  "",
		"Favicon":           "",
	}
	if consts.PortalHelpCenterID <= 0 {
		return brand
	}
	hc, err := app.helpcenter.GetHelpCenterByID(consts.PortalHelpCenterID)
	if err != nil || !hc.IsActive {
		return brand
	}
	theme := helpCenterTheme(hc)
	brand["Name"] = hc.Name
	if hc.Template != "" {
		brand["Template"] = hc.Template
	}
	if theme.LogoURL != "" {
		brand["LogoURL"] = publicAssetPaths(app, theme.LogoURL)
	}
	brand["LogoURLDark"] = cmp.Or(publicAssetPaths(app, theme.LogoURLDark), brand["LogoURL"].(string))
	scheme := resolveColorScheme(theme.ColorScheme, "" /** requested **/, false /** embed **/)
	brand["Dark"] = scheme.dark
	brand["FollowSystemTheme"] = scheme.followSystem
	brand["ColorDark"] = cmp.Or(theme.ColorDark, theme.Color)
	brand["ThemeCSSDark"] = buildDarkThemeCSSVars(theme)
	brand["NavLinks"] = theme.NavLinks
	brand["FooterLinks"] = theme.FooterLinks
	brand["SocialLinks"] = theme.SocialLinks
	brand["FooterTaglineHTML"] = template.HTML(helpcenter.RenderInlineMarkdown(theme.Footer.Tagline))
	brand["Color"] = theme.Color
	brand["Favicon"] = publicAssetPaths(app, theme.Favicon)
	theme.Header.BackgroundImage = publicAssetPaths(app, theme.Header.BackgroundImage)
	brand["ThemeCSS"] = buildThemeCSSVars(theme)
	if helpCenterCustomCodeAllowed(app, r, hc) {
		brand["CustomCSS"] = template.CSS(hc.CustomCSS)
		brand["CustomJS"] = template.JS(hc.CustomJS)
	}
	brand["HelpCenterURL"] = helpCenterBaseURL(app, hc) + helpCenterHomePath(hc, hc.DefaultLocale)
	brand["HelpCenterSlug"] = hc.Slug
	brand["ArticleBasePath"] = helpCenterBaseURL(app, hc) + helpCenterHomePath(hc, hc.DefaultLocale) + "/articles/"
	brand["ArticleLocale"] = hc.DefaultLocale
	brand["AnnouncementHTML"] = template.HTML(helpcenter.RenderInlineMarkdown(theme.Announcement.Text))
	brand["AnnouncementKey"] = announcementKey(hc.Slug, theme.Announcement)
	brand["AnnouncementLink"] = theme.Announcement.LinkURL
	brand["AnnouncementText"] = theme.Announcement.LinkLabel
	return brand
}

// portalAcceptAttachments is empty when every extension is allowed.
func portalAcceptAttachments(app *App) string {
	exts := app.consts.Load().(*constants).AllowedUploadFileExtensions
	if len(exts) == 0 || slices.Contains(exts, "*") {
		return ""
	}
	out := make([]string, 0, len(exts))
	for _, e := range exts {
		out = append(out, "."+strings.TrimPrefix(strings.ToLower(strings.TrimSpace(e)), "."))
	}
	return strings.Join(out, ",")
}

func portalOIDCProviders(app *App) []oidcmodels.OIDC {
	all, err := app.oidc.GetAll()
	if err != nil {
		return nil
	}
	providers := make([]oidcmodels.OIDC, 0, len(all))
	for _, p := range all {
		if !p.Enabled || !p.EnabledForPortal {
			continue
		}
		p.ClientID, p.ClientSecret = "", ""
		p.SetProviderLogo()
		providers = append(providers, p)
	}
	return providers
}

func portalI18n(app *App, r *fastglue.Request) *i18n.I18n {
	return localeI18n(app, portalLocale(app, r))
}

// portalLocale resolves the visitor's locale from the switcher cookie, then Accept-Language, then the default.
func portalLocale(app *App, r *fastglue.Request) string {
	def := portalDefaultLocale(app)
	allowed := portalLocales(app)
	if len(allowed) < 2 {
		return def
	}
	if c := string(r.RequestCtx.Request.Header.Cookie(portalLocaleCookie)); slices.Contains(allowed, c) {
		return c
	}
	if loc, ok := matchAcceptLanguage(string(r.RequestCtx.Request.Header.Peek("Accept-Language")), allowed); ok {
		return loc
	}
	return def
}

func portalDefaultLocale(app *App) string {
	return app.consts.Load().(*constants).Lang
}

func portalLocales(app *App) []string {
	packs := portalLanguages(app)
	codes := make([]string, 0, len(packs))
	for _, p := range packs {
		codes = append(codes, p.Code)
	}
	return codes
}

func portalLanguages(app *App) []portalLanguage {
	portalLanguagePacks.once.Do(func() {
		files, err := app.fs.Glob("/i18n/*.json")
		if err != nil {
			return
		}
		for _, f := range files {
			code := strings.TrimSuffix(filepath.Base(f), ".json")
			name := code
			if b, err := app.fs.Read(f); err == nil {
				var meta map[string]string
				if json.Unmarshal(b, &meta) == nil && meta["_.name"] != "" {
					name = meta["_.name"]
				}
			}
			portalLanguagePacks.list = append(portalLanguagePacks.list, portalLanguage{Code: code, Name: name})
		}
		sort.Slice(portalLanguagePacks.list, func(i, j int) bool {
			return portalLanguagePacks.list[i].Name < portalLanguagePacks.list[j].Name
		})
	})
	return portalLanguagePacks.list
}

func portalLocaleLinks(app *App, r *fastglue.Request) []localeLink {
	packs := portalLanguages(app)
	if len(packs) < 2 {
		return nil
	}
	returnTo := portalLocaleReturn(r)
	links := make([]localeLink, 0, len(packs))
	for _, p := range packs {
		links = append(links, localeLink{
			Locale: p.Code,
			Path:   "/portal/locale?lang=" + url.QueryEscape(p.Code) + "&return=" + url.QueryEscape(returnTo),
		})
	}
	return links
}

// portalLocaleReturn maps a rejected form post to the page showing that form, since the post URLs have no GET route.
func portalLocaleReturn(r *fastglue.Request) string {
	if !r.RequestCtx.IsPost() {
		return string(r.RequestCtx.URI().RequestURI())
	}
	switch path := string(r.RequestCtx.Path()); path {
	case "/portal/logout":
		return "/portal"
	case "/portal/tickets":
		article := string(r.RequestCtx.FormValue("article"))
		if article == "" {
			return "/portal/tickets/new"
		}
		return "/portal/tickets/new?" + url.Values{"article": {article}, "article_locale": {string(r.RequestCtx.FormValue("article_locale"))}}.Encode()
	default:
		return strings.TrimSuffix(strings.TrimSuffix(path, "/reply"), "/resolve")
	}
}

// matchAcceptLanguage falls back to a base-language match when no allowed tag matches the region.
func matchAcceptLanguage(header string, allowed []string) (string, bool) {
	type pref struct {
		tag string
		q   float64
	}
	prefs := []pref{}
	for _, part := range strings.Split(header, ",") {
		tag, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		tag = strings.TrimSpace(tag)
		if tag == "" || tag == "*" {
			continue
		}
		q := 1.0
		if _, raw, ok := strings.Cut(params, "q="); ok {
			if v, err := strconv.ParseFloat(strings.TrimSpace(raw), 64); err == nil {
				q = v
			}
		}
		if q > 0 {
			prefs = append(prefs, pref{tag: tag, q: q})
		}
	}
	sort.SliceStable(prefs, func(i, j int) bool { return prefs[i].q > prefs[j].q })

	for _, p := range prefs {
		for _, loc := range allowed {
			if strings.EqualFold(loc, p.tag) {
				return loc, true
			}
		}
		base, _, _ := strings.Cut(p.tag, "-")
		for _, loc := range allowed {
			locBase, _, _ := strings.Cut(loc, "-")
			if strings.EqualFold(locBase, base) {
				return loc, true
			}
		}
	}
	return "", false
}

// portalTimezone falls back to UTC when the configured zone is unset or unloadable.
func portalTimezone(app *App) *time.Location {
	if tz := app.setting.GetAppTimezone(); tz != "" {
		if loc, err := time.LoadLocation(tz); err == nil {
			return loc
		}
	}
	return time.UTC
}

// portalStatusLabel maps internal status categories onto the three customer-facing labels and a CSS class. An automated reply leaves the contact still waiting on the team.
func portalStatusLabel(lcl *i18n.I18n, consts *constants, category, lastInteractionSender string, waitingOnTeam bool) (string, string) {
	if category == smodels.CategoryResolved {
		return cmp.Or(consts.PortalStatusResolved, lcl.T("globals.terms.resolved")), "resolved"
	}
	if lastInteractionSender == cmodels.SenderTypeAgent && !waitingOnTeam {
		return cmp.Or(consts.PortalStatusAwaitingReply, lcl.T("globals.messages.awaitingYourReply")), "waiting"
	}
	return cmp.Or(consts.PortalStatusInProgress, lcl.T("globals.terms.inProgress")), "open"
}

// portalTicketForm resolves the article's form override, else the portal default, else an empty subject-asking form.
func portalTicketForm(app *App, article hcmodels.Article) (pfmodels.Form, error) {
	fallback := pfmodels.Form{AskSubject: true}
	consts := app.consts.Load().(*constants)

	formID := consts.PortalFormID
	if article.PortalFormID.Valid {
		formID = article.PortalFormID.Int
	}
	if formID <= 0 {
		return fallback, nil
	}
	form, err := app.portalForm.GetForCustomer(formID)
	if err != nil {
		if e, ok := errors.AsType[envelope.Error](err); ok && e.ErrorType == envelope.NotFoundError {
			return fallback, nil
		}
		return pfmodels.Form{}, err
	}
	return form, nil
}

// portalFormText counts a line break as one character, the way the browser's maxlength does before it submits CRLF.
func portalFormText(r *fastglue.Request, name string) string {
	return strings.TrimSpace(strings.ReplaceAll(string(r.RequestCtx.FormValue(name)), "\r\n", "\n"))
}

// portalFieldViews carries the submitted answers back into a re-rendered form.
func portalFieldViews(r *fastglue.Request, form pfmodels.Form, submitted bool) []portalFieldView {
	views := make([]portalFieldView, 0, len(form.Fields))
	for _, f := range form.Fields {
		view := portalFieldView{Field: f}
		if submitted {
			raw := portalFormText(r, "field_"+f.Key)
			if f.Type == pfmodels.FieldTypeCheckbox {
				view.Checked = raw != ""
			} else {
				view.Value = raw
			}
		}
		views = append(views, view)
	}
	return views
}

// portalFormAnswers returns the i18n key and label of the first answer it rejects.
func portalFormAnswers(r *fastglue.Request, form pfmodels.Form) (map[string]any, [][2]string, string, string) {
	var (
		attrs = map[string]any{}
		lines = [][2]string{}
	)
	for _, f := range form.Fields {
		raw := portalFormText(r, "field_"+f.Key)
		if f.Type == pfmodels.FieldTypeCheckbox {
			if raw == "" {
				continue
			}
			if f.Target == pfmodels.TargetAttribute {
				attrs[f.AttributeKey] = true
			} else {
				lines = append(lines, [2]string{f.Label, "yes"})
			}
			continue
		}
		if raw == "" {
			if f.Required {
				return nil, nil, "globals.messages.required", f.Label
			}
			continue
		}
		if utf8.RuneCountInString(raw) > portalMaxFieldLength || f.Type == pfmodels.FieldTypeSelect && !slices.Contains(f.Options, raw) {
			return nil, nil, "portal.invalidField", f.Label
		}
		var number float64
		if f.Type == pfmodels.FieldTypeNumber {
			var err error
			number, err = strconv.ParseFloat(raw, 64)
			if err != nil || math.IsNaN(number) || math.IsInf(number, 0 /** sign **/) {
				return nil, nil, "portal.invalidField", f.Label
			}
		}
		if f.Target != pfmodels.TargetAttribute {
			lines = append(lines, [2]string{f.Label, raw})
			continue
		}
		if f.Type == pfmodels.FieldTypeNumber {
			attrs[f.AttributeKey] = number
			continue
		}
		attrs[f.AttributeKey] = raw
	}
	if len(attrs) == 0 {
		attrs = nil
	}
	return attrs, lines, "", ""
}

// portalSessionVia labels how the current session signed in.
func portalSessionVia(app *App, r *fastglue.Request, lcl *i18n.I18n) string {
	token := string(r.RequestCtx.Request.Header.Cookie(portalSessionCookie))
	if token == "" {
		return ""
	}
	via, _ := app.redis.HGet(context.Background(), portalSessionPrefix+token, "via").Result()
	switch via {
	case portalViaCode:
		return lcl.T("globals.terms.emailCode")
	case portalViaOIDC:
		return lcl.T("globals.terms.sso")
	}
	return ""
}

func portalArticle(app *App, articleSlug, locale string) hcmodels.Article {
	consts := app.consts.Load().(*constants)
	if articleSlug == "" || consts.PortalHelpCenterID <= 0 {
		return hcmodels.Article{}
	}
	hc, err := app.helpcenter.GetHelpCenterByID(consts.PortalHelpCenterID)
	if err != nil || !hc.IsActive {
		return hcmodels.Article{}
	}
	if locale == "" {
		locale = hc.DefaultLocale
	}
	if !slices.Contains(helpCenterLocales(hc), locale) {
		return hcmodels.Article{}
	}
	article, err := app.helpcenter.GetPublishedArticle(hc.Slug, articleSlug, locale)
	if err != nil {
		return hcmodels.Article{}
	}
	return article
}

// portalCSATWidgetURL is empty when no survey was sent for the conversation.
func portalCSATWidgetURL(app *App, conversationID int) string {
	csat, err := app.csat.GetByConversationID(conversationID)
	if err != nil {
		return ""
	}
	return app.csat.MakePublicURL(app.consts.Load().(*constants).AppBaseURL, csat.UUID) + "/widget"
}

// portalReplyLabel counts the replies after the contact's opening message.
func portalReplyLabel(lcl *i18n.I18n, count int) string {
	if count <= 0 {
		return lcl.T("globals.messages.noReplies")
	}
	// Tc picks the plural form but does not substitute, Ts substitutes but always picks the singular.
	return strings.ReplaceAll(lcl.Tc("globals.messages.replyCount", count), "{count}", strconv.Itoa(count))
}

// portalSubject falls back to a placeholder for subjectless (livechat) conversations.
func portalSubject(lcl *i18n.I18n, subject string) string {
	if strings.TrimSpace(subject) == "" {
		return lcl.T("globals.messages.noSubject")
	}
	return subject
}

// portalCanGroup mirrors the agent app's message grouping: same sender within the same 60-second bucket.
func portalCanGroup(a, b cmodels.Message) bool {
	if a.SenderType != b.SenderType || a.SenderID == 0 || a.SenderID != b.SenderID {
		return false
	}
	return a.CreatedAt.Unix()/60 == b.CreatedAt.Unix()/60
}

func portalContainsQuoteMarkers(html string) bool {
	for _, marker := range portalQuoteMarkers {
		if strings.Contains(html, marker) {
			return true
		}
	}
	return false
}

// portalAuthorName hides agent identity down to their name and labels only the ticket contact's messages as their own.
func portalAuthorName(lcl *i18n.I18n, msg cmodels.Message, contactID int) string {
	name := strings.TrimSpace(msg.Author.FirstName + " " + msg.Author.LastName)
	if msg.SenderType == cmodels.SenderTypeContact {
		if msg.SenderID == contactID {
			return lcl.T("globals.terms.you")
		}
		return cmp.Or(name, msg.Author.Email.String)
	}
	return cmp.Or(msg.ProactiveSender(), name, lcl.T("globals.terms.support"))
}

// portalFileAttachments leaves out files the message body already shows through a cid reference.
func portalFileAttachments(msg cmodels.Message) attachment.Attachments {
	files := make(attachment.Attachments, 0, len(msg.Attachments))
	for _, a := range msg.Attachments {
		if a.ContentID == "" || !strings.Contains(msg.Content, "cid:"+a.ContentID) {
			files = append(files, a)
		}
	}
	return files
}

// portalReplyBlocked applies the live chat inbox's rule against replying to closed conversations.
func portalReplyBlocked(app *App, conversation cmodels.Conversation) bool {
	if conversation.InboxChannel != inbox.ChannelLiveChat || conversation.Status.String != cmodels.StatusClosed {
		return false
	}
	inboxRecord, err := app.inbox.GetDBRecord(conversation.InboxID)
	if err != nil {
		return false
	}
	var config livechat.Config
	if err := json.Unmarshal(inboxRecord.Config, &config); err != nil {
		app.lo.Error("error parsing livechat inbox config", "inbox_id", inboxRecord.ID, "error", err)
		return false
	}
	return config.Users.PreventReplyToClosedConversation
}

func portalContactFirstName(email string) string {
	local, _, _ := strings.Cut(email, "@")
	if local == "" {
		return email
	}
	return local
}

func portalInboxID(r *fastglue.Request) int {
	return r.Context.(*App).consts.Load().(*constants).PortalInboxID
}

// portalTicketInboxReady requires an enabled email inbox for new tickets.
func portalTicketInboxReady(app *App) bool {
	id := app.consts.Load().(*constants).PortalInboxID
	if id <= 0 {
		return false
	}
	i, err := app.inbox.GetDBRecord(id)
	return err == nil && i.Enabled && i.Channel == inbox.ChannelEmail
}

// portalLivechatInbox is the linked help center's chat widget inbox. It reports false when no help center is linked or its inbox is unset, disabled or not live chat.
func portalLivechatInbox(app *App) (imodels.Inbox, bool) {
	hcID := app.consts.Load().(*constants).PortalHelpCenterID
	if hcID <= 0 {
		return imodels.Inbox{}, false
	}
	hc, err := app.helpcenter.GetHelpCenterByID(hcID)
	if err != nil || !hc.LivechatInboxID.Valid {
		return imodels.Inbox{}, false
	}
	inboxRecord, err := app.inbox.GetDBRecord(hc.LivechatInboxID.Int)
	if err != nil || !inboxRecord.Enabled || inboxRecord.Channel != inbox.ChannelLiveChat {
		return imodels.Inbox{}, false
	}
	return inboxRecord, true
}

// portalLivechatInboxUUID is empty when the inbox is unset, disabled or not a livechat channel.
func portalLivechatInboxUUID(app *App) string {
	inboxRecord, ok := portalLivechatInbox(app)
	if !ok {
		return ""
	}
	return inboxRecord.UUID
}

// portalWidgetSessionToken issues credentials owned by this portal session and linked inbox.
func portalWidgetSessionToken(app *App, portalToken string) string {
	app.portalSessionsMu.Lock()
	defer app.portalSessionsMu.Unlock()
	session, err := loadPortalSession(app, portalToken)
	if err != nil {
		return ""
	}
	u, err := app.user.Get(session.ContactID, "", []string{umodels.UserTypeContact})
	if err != nil || !u.Enabled || u.Email.String != session.Email {
		return ""
	}
	inboxRecord, ok := portalLivechatInbox(app)
	if !ok {
		return ""
	}
	var config livechat.Config
	if err := json.Unmarshal(inboxRecord.Config, &config); err != nil {
		app.lo.Error("error parsing linked livechat inbox config", "inbox_id", inboxRecord.ID, "error", err)
		return ""
	}
	ctx := context.Background()
	key := portalSessionPrefix + portalToken
	field := "widget_" + strconv.Itoa(inboxRecord.ID)
	existing, err := app.redis.HGet(ctx, key, field).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		app.lo.Error("error reading portal widget credential", "error", err)
		return ""
	}
	if existing != "" {
		if _, err := loadSession(app, existing, inboxRecord.ID, config); err == nil {
			return existing
		} else if !errors.Is(err, errWidgetSessionInvalid) {
			return ""
		}
		deleteSessionToken(app, existing)
	}
	token, err := generateSessionToken(app, u.ID, inboxRecord.ID, u.ExternalUserID.String, getSessionDuration(config))
	if err != nil {
		app.lo.Error("error creating portal widget session", "contact_id", u.ID, "error", err)
		return ""
	}
	pipe := app.redis.Pipeline()
	// The chat session names its portal login, so loadSession can end it with that login.
	pipe.HSet(ctx, widgetSessionPrefix+token, widgetSessionPortalField, portalToken)
	pipe.HSet(ctx, key, field, token)
	if _, err := pipe.Exec(ctx); err != nil {
		deleteSessionToken(app, token)
		app.lo.Error("error indexing portal widget session", "error", err)
		return ""
	}
	return token
}

// portalReturnTo keeps a redirect target only while it resolves to a page inside the portal.
func portalReturnTo(baseURL, raw string) string {
	raw = strings.TrimSpace(raw)
	if base := strings.TrimSuffix(baseURL, "/"); base != "" {
		raw = strings.TrimPrefix(raw, base)
	}
	if strings.ContainsAny(raw, "\\\r\n\t") {
		return "/portal"
	}
	if raw != "/portal" && !strings.HasPrefix(raw, "/portal/") && !strings.HasPrefix(raw, "/portal?") {
		return "/portal"
	}
	return raw
}

func portalReturnPath(r *fastglue.Request, raw string) string {
	return portalReturnTo(r.Context.(*App).consts.Load().(*constants).AppBaseURL, raw)
}

func normalizePortalEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func redirectPortalLogin(r *fastglue.Request) error {
	return r.RedirectURI("/portal/login", fasthttp.StatusSeeOther, nil, "")
}

// redirectPortalLoginReturn tags the login redirect with the page the visitor was aiming for.
func redirectPortalLoginReturn(r *fastglue.Request) error {
	target := portalReturnPath(r, string(r.RequestCtx.URI().RequestURI()))
	if !r.RequestCtx.IsGet() || target == "/portal" {
		return redirectPortalLogin(r)
	}
	return r.RedirectURI("/portal/login", fasthttp.StatusSeeOther, map[string]any{"return": target}, "")
}

func redirectPortalLoginError(r *fastglue.Request, code string) error {
	return r.RedirectURI("/portal/login", fasthttp.StatusSeeOther, map[string]any{"error": code}, "")
}

// createPortalSession stores a new session token in Redis and returns it.
func createPortalSession(app *App, userID int, email, via string) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generating portal session token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(b)

	csrf, err := stringutil.RandomAlphanumeric(32)
	if err != nil {
		return "", fmt.Errorf("generating portal csrf token: %w", err)
	}

	ctx := context.Background()
	pipe := app.redis.Pipeline()
	pipe.HSet(ctx, portalSessionPrefix+token, map[string]any{"user_id": strconv.Itoa(userID), "email": email, "csrf": csrf, "via": via})
	pipe.Expire(ctx, portalSessionPrefix+token, portalSessionTTL)
	if _, err := pipe.Exec(ctx); err != nil {
		return "", fmt.Errorf("storing portal session: %w", err)
	}
	return token, nil
}

// loadPortalSession returns the stored session, sliding the TTL.
func loadPortalSession(app *App, token string) (portalSession, error) {
	if token == "" {
		return portalSession{}, fmt.Errorf("no portal session token")
	}
	ctx := context.Background()
	data, err := app.redis.HGetAll(ctx, portalSessionPrefix+token).Result()
	if err != nil {
		return portalSession{}, fmt.Errorf("looking up portal session: %w", err)
	}
	userID, _ := strconv.Atoi(data["user_id"])
	if userID <= 0 {
		return portalSession{}, fmt.Errorf("portal session not found or expired")
	}
	app.redis.Expire(ctx, portalSessionPrefix+token, portalSessionTTL)
	return portalSession{ContactID: userID, Email: data["email"], CSRF: data["csrf"]}, nil
}

// deletePortalSession revokes the portal and every widget credential issued by that session.
func deletePortalSession(app *App, token string) error {
	if token == "" {
		return nil
	}
	app.portalSessionsMu.Lock()
	defer app.portalSessionsMu.Unlock()
	ctx := context.Background()
	key := portalSessionPrefix + token
	fields, err := app.redis.HGetAll(ctx, key).Result()
	if err != nil {
		return err
	}
	keys := []string{key}
	for field, widgetToken := range fields {
		if strings.HasPrefix(field, "widget_") && widgetToken != "" {
			keys = append(keys, widgetSessionPrefix+widgetToken)
		}
	}
	return app.redis.Del(ctx, keys...).Err()
}

// setPortalCookie sets an HttpOnly, SameSite=Lax cookie scoped to path.
func setPortalCookie(r *fastglue.Request, name, value, path string, maxAge time.Duration) {
	c := fasthttp.AcquireCookie()
	defer fasthttp.ReleaseCookie(c)
	c.SetKey(name)
	c.SetValue(value)
	c.SetPath(path)
	c.SetHTTPOnly(true)
	c.SetSecure(!r.Context.(*App).consts.Load().(*constants).DisableSecureCookies)
	c.SetSameSite(fasthttp.CookieSameSiteLaxMode)
	c.SetMaxAge(int(maxAge.Seconds()))
	r.RequestCtx.Response.Header.Add("Set-Cookie", c.String())
}

func clearPortalSessionCookie(r *fastglue.Request) {
	clearPortalCookie(r, portalSessionCookie, "/")
	clearPortalCookie(r, portalSessionCookie, "/portal")
}

func clearPortalCookie(r *fastglue.Request, name, path string) {
	c := fasthttp.AcquireCookie()
	defer fasthttp.ReleaseCookie(c)
	c.SetKey(name)
	c.SetValue("")
	c.SetPath(path)
	c.SetHTTPOnly(true)
	c.SetSameSite(fasthttp.CookieSameSiteLaxMode)
	c.SetMaxAge(-1)
	r.RequestCtx.Response.Header.Add("Set-Cookie", c.String())
}
