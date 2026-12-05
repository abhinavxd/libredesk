package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/abhinavxd/libredesk/internal/audience"
	amodels "github.com/abhinavxd/libredesk/internal/audience/models"
	authmodels "github.com/abhinavxd/libredesk/internal/auth/models"
	cmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	smodels "github.com/abhinavxd/libredesk/internal/setting/models"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/valyala/fasthttp"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/fastglue"
)

// contactImportNamespace names the contact import job.
const contactImportNamespace = "contacts"

// keywordSettingsFromConfig reads the marketing keyword settings loaded from the DB.
func keywordSettingsFromConfig() amodels.KeywordSettings {
	return amodels.KeywordSettings{
		OptOutKeywords: ko.Strings("marketing.opt_out_keywords"),
		OptInKeywords:  ko.Strings("marketing.opt_in_keywords"),
		OptOutReply:    ko.String("marketing.opt_out_reply"),
		OptInReply:     ko.String("marketing.opt_in_reply"),
	}
}

func idParam(r *fastglue.Request, name string) int {
	v, _ := strconv.Atoi(fmt.Sprint(r.RequestCtx.UserValue(name)))
	return v
}

func badRequest(r *fastglue.Request, app *App) error {
	return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("globals.messages.badRequest"), nil, envelope.InputError)
}

// ---- Segments ----

type segmentWithCount struct {
	amodels.Segment
	Contacts int `json:"contacts"`
}

func handleGetSegments(r *fastglue.Request) error {
	app := r.Context.(*App)
	segments, err := app.audience.GetSegments()
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	out := make([]segmentWithCount, len(segments))
	for i, s := range segments {
		n, err := app.audience.CountMembers(context.Background(), s.Rules)
		if err != nil {
			n = -1
		}
		out[i] = segmentWithCount{Segment: s, Contacts: n}
	}
	return r.SendEnvelope(out)
}

func handleGetSegment(r *fastglue.Request) error {
	app := r.Context.(*App)
	s, err := app.audience.GetSegment(idParam(r, "id"))
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(s)
}

func handleCreateSegment(r *fastglue.Request) error {
	app := r.Context.(*App)
	var req amodels.Segment
	if err := r.Decode(&req, "json"); err != nil {
		return badRequest(r, app)
	}
	s, err := app.audience.CreateSegment(req)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(s)
}

func handleUpdateSegment(r *fastglue.Request) error {
	app := r.Context.(*App)
	var req amodels.Segment
	if err := r.Decode(&req, "json"); err != nil {
		return badRequest(r, app)
	}
	s, err := app.audience.UpdateSegment(idParam(r, "id"), req)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(s)
}

func handleDeleteSegment(r *fastglue.Request) error {
	app := r.Context.(*App)
	if err := app.audience.DeleteSegment(idParam(r, "id")); err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(true)
}

type segmentPreviewReq struct {
	Rules    amodels.Rules `json:"rules"`
	Page     int           `json:"page"`
	PageSize int           `json:"page_size"`
}

// handlePreviewSegment returns the contacts that unsaved rules select.
func handlePreviewSegment(r *fastglue.Request) error {
	app := r.Context.(*App)
	var req segmentPreviewReq
	if err := r.Decode(&req, "json"); err != nil {
		return badRequest(r, app)
	}
	if req.PageSize == 0 {
		req.PageSize = 20
	}
	return sendMembersPage(r, app, req.Rules, req.Page, req.PageSize)
}

// handleGetSegmentContacts returns one page of a saved segment's contacts.
func handleGetSegmentContacts(r *fastglue.Request) error {
	app := r.Context.(*App)
	s, err := app.audience.GetSegment(idParam(r, "id"))
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	page, pageSize := getPagination(r)
	return sendMembersPage(r, app, s.Rules, page, pageSize)
}

func sendMembersPage(r *fastglue.Request, app *App, rules amodels.Rules, page, pageSize int) error {
	members, total, err := app.audience.ListMembers(context.Background(), rules, page, pageSize)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	pageSize = min(max(pageSize, 1), 100)
	return r.SendEnvelope(envelope.PageResults{
		Results:    members,
		Total:      total,
		PerPage:    pageSize,
		TotalPages: (total + pageSize - 1) / pageSize,
		Page:       max(page, 1),
	})
}

// handleExportSegment downloads a segment's contacts as CSV, in the import format.
func handleExportSegment(r *fastglue.Request) error {
	app := r.Context.(*App)
	s, err := app.audience.GetSegment(idParam(r, "id"))
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	var buf bytes.Buffer
	buf.WriteString("\ufeff")
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{"id", "first_name", "last_name", "email", "phone", "country", "whatsapp", "tags", "marketing_consent", "created_at"})
	err = app.audience.EachMember(context.Background(), s.Rules, 1000, func(batch []amodels.Member) error {
		for _, m := range batch {
			phone := ""
			if m.WhatsApp.Valid {
				phone = "+" + m.WhatsApp.String
			} else if m.PhoneNumber.Valid && m.PhoneNumber.String != "" {
				phone = m.PhoneNumber.String
			}
			if err := w.Write([]string{
				strconv.Itoa(m.ID), csvSafe(m.FirstName), csvSafe(m.LastName), csvSafe(m.Email.String), csvSafe(phone),
				csvSafe(m.Country.String), m.WhatsApp.String, csvSafe(strings.Join(m.Tags, ";")), m.MarketingConsent,
				m.CreatedAt.UTC().Format(time.RFC3339),
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	w.Flush()
	name := fmt.Sprintf("libredesk-segment-%d-%s.csv", s.ID, time.Now().UTC().Format("20060102"))
	r.RequestCtx.Response.Header.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, name))
	r.RequestCtx.SetContentType("text/csv; charset=utf-8")
	r.RequestCtx.SetBody(buf.Bytes())
	return nil
}

// ---- Contact marketing: consent and tags ----

type contactMarketing struct {
	Consent amodels.Consent `json:"consent"`
	Tags    []amodels.Tag   `json:"tags"`
}

func handleGetContactMarketing(r *fastglue.Request) error {
	app := r.Context.(*App)
	id := idParam(r, "id")
	consent, err := app.audience.GetConsent(id)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	tags, err := app.audience.GetContactTags(id)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(contactMarketing{Consent: consent, Tags: tags})
}

type consentReq struct {
	Status string `json:"status"`
	Note   string `json:"note"`
}

func handleSetContactConsent(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		id    = idParam(r, "id")
		auser = r.RequestCtx.UserValue("user").(authmodels.User)
		req   consentReq
	)
	if err := r.Decode(&req, "json"); err != nil {
		return badRequest(r, app)
	}
	if _, err := app.user.GetContactOrVisitor(id, ""); err != nil {
		return sendErrorEnvelope(r, err)
	}
	if _, err := app.audience.SetConsent(id, req.Status, amodels.ConsentSourceAgent, auser.ID, strings.TrimSpace(req.Note)); err != nil {
		return sendErrorEnvelope(r, err)
	}
	return handleGetContactMarketing(r)
}

type contactTagsReq struct {
	TagIDs []int `json:"tag_ids"`
}

func handleSetContactTags(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)
		id  = idParam(r, "id")
		req contactTagsReq
	)
	if err := r.Decode(&req, "json"); err != nil {
		return badRequest(r, app)
	}
	if _, err := app.user.GetContactOrVisitor(id, ""); err != nil {
		return sendErrorEnvelope(r, err)
	}
	if err := app.audience.SetContactTags(id, req.TagIDs); err != nil {
		return sendErrorEnvelope(r, err)
	}
	return handleGetContactMarketing(r)
}

// ---- Marketing settings ----

func handleGetMarketingSettings(r *fastglue.Request) error {
	app := r.Context.(*App)
	return r.SendEnvelope(app.audience.Keywords())
}

func handleUpdateMarketingSettings(r *fastglue.Request) error {
	app := r.Context.(*App)
	var req amodels.KeywordSettings
	if err := r.Decode(&req, "json"); err != nil {
		return badRequest(r, app)
	}
	req.OptOutKeywords = audience.CleanKeywords(req.OptOutKeywords)
	req.OptInKeywords = audience.CleanKeywords(req.OptInKeywords)
	req.OptOutReply = strings.TrimSpace(req.OptOutReply)
	req.OptInReply = strings.TrimSpace(req.OptInReply)
	if len(req.OptOutReply) > 1000 || len(req.OptInReply) > 1000 {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("audience.replyTooLong"), nil, envelope.InputError)
	}
	if err := app.setting.Update(smodels.Marketing(req)); err != nil {
		return sendErrorEnvelope(r, err)
	}
	if err := reloadSettings(app); err != nil {
		app.lo.Error("error reloading settings", "error", err)
		return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.somethingWentWrong"), nil))
	}
	return r.SendEnvelope(app.audience.Keywords())
}

// ---- Opt-out keywords ----

// makeConsentKeywordHook returns the incoming message hook that unsubscribes (or resubscribes)
// a contact whose whole message is a keyword, leaves a private note for the agents and sends
// the configured reply.
func makeConsentKeywordHook(app *App) func(cmodels.Message) {
	return func(msg cmodels.Message) {
		if msg.Type != cmodels.MessageIncoming || msg.SenderType != cmodels.SenderTypeContact || msg.Private || msg.Channel == "email" {
			return
		}
		status, reply := app.audience.KeywordConsent(msg.TextContent)
		if status == "" {
			return
		}
		changed, err := app.audience.SetConsent(msg.SenderID, status, amodels.ConsentSourceKeyword, 0, strings.TrimSpace(msg.TextContent))
		if err != nil || !changed {
			return
		}
		app.lo.Info("marketing consent changed by keyword", "contact_id", msg.SenderID, "status", status, "conversation_uuid", msg.ConversationUUID)
		system, err := app.user.GetSystemUser()
		if err != nil {
			app.lo.Error("error fetching system user", "error", err)
			return
		}
		note := app.i18n.T("audience.optedOutNote")
		if status == amodels.ConsentGranted {
			note = app.i18n.T("audience.optedInNote")
		}
		if _, err := app.conversation.SendPrivateNote(nil, system.ID, msg.ConversationUUID, note, nil); err != nil {
			app.lo.Error("error adding consent note", "conversation_uuid", msg.ConversationUUID, "error", err)
		}
		if reply == "" {
			return
		}
		// Some channels hand the hook a message without its inbox, so take it from the conversation.
		inboxID := msg.InboxID
		if inboxID == 0 {
			conv, err := app.conversation.GetConversation(0, msg.ConversationUUID, "")
			if err != nil {
				app.lo.Error("error fetching conversation for consent reply", "conversation_uuid", msg.ConversationUUID, "error", err)
				return
			}
			inboxID = conv.InboxID
		}
		meta := map[string]any{"is_automated": true}
		if _, err := app.conversation.QueueReply(nil, inboxID, system.ID, msg.SenderID, msg.ConversationUUID, reply, nil, nil, nil, "", meta); err != nil {
			app.lo.Error("error sending consent reply", "conversation_uuid", msg.ConversationUUID, "error", err)
		}
	}
}

// ---- Contact import ----

func handleImportContacts(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		auser = r.RequestCtx.UserValue("user").(authmodels.User)
	)
	file, err := r.RequestCtx.FormFile("file")
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.Ts("globals.messages.required", "name", "{globals.terms.file}"), nil, envelope.InputError)
	}
	defaultCountry := strings.ToUpper(strings.TrimSpace(string(r.RequestCtx.FormValue("default_country"))))
	f, err := file.Open()
	if err != nil {
		app.lo.Error("error opening uploaded file", "error", err)
		return sendErrorEnvelope(r, envelope.NewError(envelope.GeneralError, app.i18n.T("globals.messages.somethingWentWrong"), nil))
	}
	defer f.Close()
	reader := csv.NewReader(f)
	reader.TrimLeadingSpace = true
	reader.FieldsPerRecord = -1
	records, err := reader.ReadAll()
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("validation.invalidCsvFile"), nil, envelope.InputError)
	}
	if len(records) < 2 {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.T("importer.csvMustContainHeadersAndData"), nil, envelope.InputError)
	}
	if len(records)-1 > audience.MaxImportRows {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, app.i18n.Ts("audience.tooManyRows", "max", strconv.Itoa(audience.MaxImportRows)), nil, envelope.InputError)
	}
	cols, err := audience.ParseImportHeader(records[0])
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, err.Error(), nil, envelope.InputError)
	}
	fileName := file.Filename
	if err := app.importer.Submit(contactImportNamespace, func() error {
		return processContactImport(app, cols, records[1:], defaultCountry, auser.ID, fileName)
	}); err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(true)
}

func handleGetContactImportStatus(r *fastglue.Request) error {
	app := r.Context.(*App)
	status, err := app.importer.GetStatus(contactImportNamespace)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(status)
}

// maxImportLogLines bounds the per-row messages kept for the import status.
const maxImportLogLines = 200

func processContactImport(app *App, cols audience.ImportColumns, records [][]string, defaultCountry string, actorID int, fileName string) error {
	ns := contactImportNamespace
	app.importer.UpdateCounts(ns, len(records), 0, 0)
	app.importer.AddLog(ns, app.i18n.Ts("importer.startingImport", "count", strconv.Itoa(len(records)), "type", "contacts"))

	// Attribute columns must name a contact attribute.
	attrTypes := map[string]string{}
	defs, err := app.customAttribute.GetAll("contact")
	if err != nil {
		return err
	}
	for _, d := range defs {
		attrTypes[d.Key] = d.DataType
	}
	for key := range cols.Attributes {
		if _, ok := attrTypes[key]; !ok {
			return fmt.Errorf("unknown contact attribute %q: create it first in Admin > Custom attributes", key)
		}
	}

	logged, created, updated := 0, 0, 0
	for i, rec := range records {
		rowNum := i + 2 // header is line 1
		row, err := audience.ParseImportRow(cols, rec, defaultCountry)
		if err == nil {
			var isNew bool
			isNew, err = importContactRow(app, row, attrTypes, actorID, fileName)
			if isNew {
				created++
			} else if err == nil {
				updated++
			}
		}
		if err != nil {
			app.importer.UpdateCounts(ns, 0, 0, 1)
			if logged < maxImportLogLines {
				app.importer.AddLog(ns, fmt.Sprintf("line %d: %v", rowNum, err))
				logged++
			}
			continue
		}
		app.importer.UpdateCounts(ns, 0, 1, 0)
	}
	app.importer.AddLog(ns, fmt.Sprintf("created %d, updated %d", created, updated))
	return nil
}

// importContactRow creates or updates the contact of one row: matched by WhatsApp number
// first, then by email. Names, phone and country are overwritten when given; the email is
// only filled in. Tags are added, never removed.
func importContactRow(app *App, row audience.ImportRow, attrTypes map[string]string, actorID int, fileName string) (bool, error) {
	contactID, matchedByPhone := 0, false
	if row.WAID != "" {
		id, err := app.user.GetContactIDByChannelIdentity("whatsapp", row.WAID)
		if err == nil {
			contactID, matchedByPhone = id, true
		} else if !isNotFound(err) {
			return false, err
		}
	}
	if contactID == 0 && row.Email != "" {
		c, err := app.user.GetContactByEmail(row.Email)
		if err == nil {
			contactID = c.ID
		} else if !isNotFound(err) {
			return false, err
		}
	}

	created := false
	if contactID == 0 {
		first := row.FirstName
		if first == "" {
			first = strings.Split(row.Email, "@")[0]
			if row.WAID != "" {
				first = "+" + row.WAID
			}
		}
		contact := umodels.User{
			Type:             umodels.UserTypeContact,
			FirstName:        first,
			LastName:         row.LastName,
			Email:            null.NewString(row.Email, row.Email != ""),
			CustomAttributes: []byte(`{}`),
		}
		if row.WAID != "" {
			id, err := app.user.UpsertContactByChannelIdentity("whatsapp", row.WAID, &contact)
			if err != nil {
				return false, err
			}
			contactID = id
			if err := app.user.SetContactPhoneIfMissing(id, row.PhoneLocal, row.PhoneCountry); err != nil {
				return false, err
			}
		} else {
			if err := app.user.CreateContact(&contact); err != nil {
				return false, err
			}
			contactID = contact.ID
		}
		created = true
	} else {
		if err := app.user.UpdateContactBasicInfo(contactID, row.FirstName, row.LastName, "", row.PhoneLocal, row.PhoneCountry); err != nil {
			return false, err
		}
		if row.Email != "" {
			if err := app.audience.SetContactEmailIfMissing(contactID, row.Email); err != nil {
				return false, err
			}
		}
		if row.WAID != "" && !matchedByPhone {
			if _, err := app.user.LinkChannelIdentity(contactID, "whatsapp", row.WAID); err != nil {
				return false, err
			}
		}
	}

	if row.Country != "" {
		if err := app.audience.SetContactCountry(contactID, row.Country); err != nil {
			return created, err
		}
	}
	if len(row.Attributes) > 0 {
		attrs := map[string]any{}
		for key, v := range row.Attributes {
			val, err := importAttributeValue(attrTypes[key], v)
			if err != nil {
				return created, fmt.Errorf("attribute %s: %w", key, err)
			}
			attrs[key] = val
		}
		if err := app.user.SaveCustomAttributes(contactID, attrs, false); err != nil {
			return created, err
		}
	}
	if err := app.audience.AddContactTagsByName(contactID, row.Tags); err != nil {
		return created, err
	}
	if row.Consent != "" {
		if _, err := app.audience.SetConsent(contactID, row.Consent, amodels.ConsentSourceImport, actorID, fileName); err != nil {
			return created, err
		}
	}
	return created, nil
}

func importAttributeValue(dataType, v string) (any, error) {
	switch dataType {
	case "number":
		n, err := strconv.ParseFloat(strings.ReplaceAll(v, ",", "."), 64)
		if err != nil {
			return nil, fmt.Errorf("%q is not a number", v)
		}
		return n, nil
	case "checkbox":
		switch strings.ToLower(v) {
		case "1", "true", "yes", "si", "sí", "y", "s":
			return true, nil
		case "0", "false", "no", "n":
			return false, nil
		}
		return nil, fmt.Errorf("%q is not yes or no", v)
	}
	return v, nil
}

func isNotFound(err error) bool {
	e, ok := err.(envelope.Error)
	return ok && e.ErrorType == envelope.NotFoundError
}
