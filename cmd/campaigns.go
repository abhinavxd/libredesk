package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/csv"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	authmodels "github.com/abhinavxd/libredesk/internal/auth/models"
	"github.com/abhinavxd/libredesk/internal/campaign"
	cpmodels "github.com/abhinavxd/libredesk/internal/campaign/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	wtmodels "github.com/abhinavxd/libredesk/internal/whatsapp/template/models"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/fastglue"
)

const (
	// campaignTick is how often the worker looks for work. Batches are a second's worth of a
	// campaign's rate.
	campaignTick = time.Second
	// campaignStaleEvery is how many ticks pass between checks for abandoned sends.
	campaignStaleEvery = 60
)

type campaignReq struct {
	Name           string          `json:"name"`
	InboxID        int             `json:"inbox_id"`
	SegmentID      int             `json:"segment_id"`
	TemplateID     int             `json:"template_id"`
	TemplateParams cpmodels.Params `json:"template_params"`
	ConsentMode    string          `json:"consent_mode"`
	RatePerMinute  int             `json:"rate_per_minute"`
}

func (req campaignReq) campaign() cpmodels.Campaign {
	return cpmodels.Campaign{
		Name:           req.Name,
		InboxID:        req.InboxID,
		SegmentID:      null.NewInt(req.SegmentID, req.SegmentID > 0),
		TemplateID:     null.NewInt(req.TemplateID, req.TemplateID > 0),
		TemplateParams: req.TemplateParams,
		ConsentMode:    req.ConsentMode,
		RatePerMinute:  req.RatePerMinute,
	}
}

type campaignWithStats struct {
	cpmodels.Campaign
	Stats cpmodels.Stats `json:"stats"`
}

func handleGetCampaigns(r *fastglue.Request) error {
	app := r.Context.(*App)
	out, err := app.campaign.GetAll()
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(out)
}

func sendCampaign(r *fastglue.Request, app *App, c cpmodels.Campaign) error {
	stats, err := app.campaign.Stats(context.Background(), c.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(campaignWithStats{Campaign: c, Stats: stats})
}

func handleGetCampaign(r *fastglue.Request) error {
	app := r.Context.(*App)
	c, err := app.campaign.Get(idParam(r, "id"))
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return sendCampaign(r, app, c)
}

func handleCreateCampaign(r *fastglue.Request) error {
	var (
		app   = r.Context.(*App)
		auser = r.RequestCtx.UserValue("user").(authmodels.User)
		req   campaignReq
	)
	if err := r.Decode(&req, "json"); err != nil {
		return badRequest(r, app)
	}
	c, err := app.campaign.Create(req.campaign(), auser.ID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return sendCampaign(r, app, c)
}

func handleUpdateCampaign(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)
		req campaignReq
	)
	if err := r.Decode(&req, "json"); err != nil {
		return badRequest(r, app)
	}
	c, err := app.campaign.Update(idParam(r, "id"), req.campaign())
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return sendCampaign(r, app, c)
}

func handleDeleteCampaign(r *fastglue.Request) error {
	app := r.Context.(*App)
	if err := app.campaign.Delete(idParam(r, "id")); err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(true)
}

// handleScheduleCampaign starts a draft now or at scheduled_at.
func handleScheduleCampaign(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)
		req struct {
			ScheduledAt *time.Time `json:"scheduled_at"`
		}
	)
	if len(r.RequestCtx.PostBody()) > 0 {
		if err := r.Decode(&req, "json"); err != nil {
			return badRequest(r, app)
		}
	}
	var at time.Time
	if req.ScheduledAt != nil {
		at = *req.ScheduledAt
	}
	c, err := app.campaign.Schedule(idParam(r, "id"), at)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	app.lo.Info("campaign scheduled", "campaign_id", c.ID, "scheduled_at", c.ScheduledAt.Time)
	return sendCampaign(r, app, c)
}

// handleCampaignAction applies unschedule, pause, resume or cancel.
func handleCampaignAction(r *fastglue.Request) error {
	app := r.Context.(*App)
	id := idParam(r, "id")
	var (
		c   cpmodels.Campaign
		err error
	)
	action := fmt.Sprint(r.RequestCtx.UserValue("action"))
	switch action {
	case "unschedule":
		c, err = app.campaign.Unschedule(id)
	case "pause":
		c, err = app.campaign.Pause(id)
	case "resume":
		c, err = app.campaign.Resume(id)
	case "cancel":
		c, err = app.campaign.Cancel(id)
	default:
		return badRequest(r, app)
	}
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	app.lo.Info("campaign "+action, "campaign_id", id)
	return sendCampaign(r, app, c)
}

// handleCampaignReach counts who a campaign over a segment would reach.
func handleCampaignReach(r *fastglue.Request) error {
	var (
		app = r.Context.(*App)
		req struct {
			SegmentID   int    `json:"segment_id"`
			ConsentMode string `json:"consent_mode"`
		}
	)
	if err := r.Decode(&req, "json"); err != nil || req.SegmentID <= 0 {
		return badRequest(r, app)
	}
	s, err := app.audience.GetSegment(req.SegmentID)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	reach, err := app.campaign.Reach(context.Background(), s.Rules, req.ConsentMode)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	return r.SendEnvelope(reach)
}

func handleGetCampaignRecipients(r *fastglue.Request) error {
	app := r.Context.(*App)
	page, _ := strconv.Atoi(string(r.RequestCtx.QueryArgs().Peek("page")))
	pageSize, _ := strconv.Atoi(string(r.RequestCtx.QueryArgs().Peek("page_size")))
	state := string(r.RequestCtx.QueryArgs().Peek("state"))
	id := idParam(r, "id")
	if _, err := app.campaign.Get(id); err != nil {
		return sendErrorEnvelope(r, err)
	}
	out, total, err := app.campaign.ListRecipients(context.Background(), id, state, page, pageSize)
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	pageSize = min(max(pageSize, 1), 100)
	return r.SendEnvelope(envelope.PageResults{
		Results:    out,
		Total:      total,
		PerPage:    pageSize,
		TotalPages: (total + pageSize - 1) / pageSize,
		Page:       max(page, 1),
	})
}

// handleExportCampaign downloads every recipient with what happened to their message.
func handleExportCampaign(r *fastglue.Request) error {
	app := r.Context.(*App)
	c, err := app.campaign.Get(idParam(r, "id"))
	if err != nil {
		return sendErrorEnvelope(r, err)
	}
	var buf bytes.Buffer
	buf.WriteString("\ufeff")
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{"contact_id", "first_name", "last_name", "whatsapp", "state", "reason", "sent_at", "delivered_at", "read_at", "replied", "conversation_uuid"})
	err = app.campaign.EachRecipient(context.Background(), c.ID, func(batch []cpmodels.Recipient) error {
		for _, rc := range batch {
			wa := ""
			if rc.WAID != "" {
				wa = "+" + rc.WAID
			}
			sentAt := ""
			if rc.SentAt.Valid {
				sentAt = rc.SentAt.Time.UTC().Format(time.RFC3339)
			}
			if err := w.Write([]string{
				strconv.Itoa(rc.ContactID), csvSafe(rc.FirstName), csvSafe(rc.LastName), wa, rc.State, csvSafe(rc.Reason),
				sentAt, rc.DeliveredAt.String, rc.ReadAt.String, strconv.FormatBool(rc.Replied), rc.ConversationUUID.String,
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
	name := fmt.Sprintf("libredesk-campaign-%d-%s.csv", c.ID, time.Now().UTC().Format("20060102"))
	r.RequestCtx.Response.Header.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, name))
	r.RequestCtx.SetContentType("text/csv; charset=utf-8")
	r.RequestCtx.SetBody(buf.Bytes())
	return nil
}

// ---- Worker ----

// campaignWorker starts due campaigns, takes their audience and sends their messages at each
// campaign's pace. It runs on one node of a cluster; the claims it makes in the database also
// keep two workers from sending the same message.
func campaignWorker(ctx context.Context, app *App) {
	ticker := time.NewTicker(campaignTick)
	defer ticker.Stop()
	for tick := 0; ; tick++ {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			runCampaignTick(ctx, app, tick)
		}
	}
}

func runCampaignTick(ctx context.Context, app *App, tick int) {
	if tick%campaignStaleEvery == 0 {
		if n, err := app.campaign.FailStaleSends(); err != nil {
			app.lo.Error("error failing abandoned campaign sends", "error", err)
		} else if n > 0 {
			app.lo.Warn("campaign sends abandoned by a stopped instance marked failed", "count", n)
		}
	}
	if ids, err := app.campaign.StartDue(); err != nil {
		app.lo.Error("error starting due campaigns", "error", err)
	} else if len(ids) > 0 {
		app.lo.Info("campaigns started", "campaign_ids", ids)
	}
	if err := app.campaign.BuildAudiences(ctx); err != nil {
		app.lo.Error("error building campaign audiences", "error", err)
	}
	ids, err := app.campaign.DueCampaigns()
	if err != nil {
		app.lo.Error("error fetching due campaigns", "error", err)
		return
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		sendCampaignBatch(app, id)
	}
}

// sendCampaignBatch sends one slot's worth of a campaign's messages. A template that can no
// longer be sent or a disabled inbox pauses the campaign, with the reason, instead of failing
// every recipient.
func sendCampaignBatch(app *App, id int) {
	c, err := app.campaign.Get(id)
	if err != nil {
		return
	}
	if reason := campaignBlocked(app, c); reason != "" {
		app.lo.Warn("campaign paused", "campaign_id", id, "reason", reason)
		if err := app.campaign.PauseWithError(id, reason); err != nil {
			app.lo.Error("error pausing campaign", "campaign_id", id, "error", err)
		}
		return
	}
	claims, err := app.campaign.ClaimBatch(id)
	if err != nil {
		app.lo.Error("error claiming campaign recipients", "campaign_id", id, "error", err)
		return
	}
	senderID := int(c.CreatedBy.Int)
	if !c.CreatedBy.Valid {
		system, err := app.user.GetSystemUser()
		if err != nil {
			app.lo.Error("error fetching system user", "error", err)
			for _, cl := range claims {
				_ = app.campaign.Release(cl.ID)
			}
			return
		}
		senderID = system.ID
	}
	for _, cl := range claims {
		sendCampaignRecipient(app, c, cl, senderID)
	}
	if done, err := app.campaign.FinishIfDone(id); err != nil {
		app.lo.Error("error finishing campaign", "campaign_id", id, "error", err)
	} else if done {
		app.lo.Info("campaign completed", "campaign_id", id)
	}
}

func campaignBlocked(app *App, c cpmodels.Campaign) string {
	if !c.TemplateID.Valid {
		return app.i18n.T("campaign.error.templateRequired")
	}
	t, err := app.whatsappTemplate.GetByID(int(c.TemplateID.Int))
	if err != nil {
		return app.i18n.T("campaign.error.templateRequired")
	}
	if !strings.EqualFold(t.Status, wtmodels.StatusApproved) {
		return app.i18n.Ts("conversation.whatsapp.error.templateNotApproved", "status", t.Status)
	}
	inb, err := app.inbox.GetDBRecord(c.InboxID)
	if err != nil || !inb.Enabled {
		return app.i18n.T("status.disabledInbox")
	}
	return ""
}

// sendCampaignRecipient queues the template for one contact. The message goes to the contact's
// open conversation in the inbox or, if there is none, to a new conversation that starts
// resolved, so a campaign does not fill the inbox; the contact's reply reopens it.
func sendCampaignRecipient(app *App, c cpmodels.Campaign, cl cpmodels.Claim, senderID int) {
	logErr := func(err error) {
		if err != nil {
			app.lo.Error("error recording campaign recipient", "campaign_id", c.ID, "recipient_id", cl.ID, "error", err)
		}
	}
	contact, err := app.campaign.GetContact(cl.ContactID)
	if errors.Is(err, sql.ErrNoRows) {
		logErr(app.campaign.MarkSkipped(cl.ID, cpmodels.ReasonUnavailable))
		return
	}
	if err != nil {
		app.lo.Error("error fetching campaign contact", "contact_id", cl.ContactID, "error", err)
		logErr(app.campaign.Release(cl.ID))
		return
	}
	contact.WAID = cl.WAID
	// Consent is checked again: the contact may have written STOP since the campaign started.
	if reason := campaign.SendBlocked(c.ConsentMode, contact); reason != "" {
		logErr(app.campaign.MarkSkipped(cl.ID, reason))
		return
	}
	params, err := campaign.RenderParams(c.TemplateParams, contact)
	if err != nil {
		var missing campaign.MissingValueError
		if errors.As(err, &missing) {
			logErr(app.campaign.MarkFailed(cl.ID, cpmodels.ReasonMissingValue+":"+missing.Key))
			return
		}
		logErr(app.campaign.MarkFailed(cl.ID, err.Error()))
		return
	}

	unlock := lockWhatsAppConversation(cl.ContactID, c.InboxID)
	defer unlock()
	created := false
	convID, convUUID, err := app.conversation.GetLatestOpenConversationForContact(cl.ContactID, c.InboxID)
	if errors.Is(err, sql.ErrNoRows) {
		convID, convUUID, err = app.conversation.CreateResolvedConversation(cl.ContactID, c.InboxID, map[string]any{"campaign_id": c.ID})
		created = err == nil
	}
	if err != nil {
		app.lo.Error("error finding conversation for campaign", "campaign_id", c.ID, "contact_id", cl.ContactID, "error", err)
		logErr(app.campaign.MarkFailed(cl.ID, err.Error()))
		return
	}
	meta := map[string]any{
		"whatsapp_template_id":     int(c.TemplateID.Int),
		"whatsapp_template_params": params,
		"campaign_id":              c.ID,
	}
	msg, err := app.conversation.QueueReply(nil, c.InboxID, senderID, cl.ContactID, convUUID, "", nil, nil, nil, "", meta)
	if err != nil {
		if created {
			if derr := app.conversation.DeleteConversation(convUUID); derr != nil {
				app.lo.Error("error deleting campaign conversation", "conversation_uuid", convUUID, "error", derr)
			}
		}
		logErr(app.campaign.MarkFailed(cl.ID, err.Error()))
		return
	}
	logErr(app.campaign.MarkQueued(cl.ID, convID, msg.ID))
}
