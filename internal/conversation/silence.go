package conversation

import (
	"strings"

	amodels "github.com/abhinavxd/libredesk/internal/automation/models"
	"github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
)

const silencedTagName = "silenced"

// NormalizeSilencedEmail canonicalizes an email address for silence lookup and storage.
func NormalizeSilencedEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// IsEmailSilenced reports whether inbound conversations from email should be auto-closed silently.
func (m *Manager) IsEmailSilenced(email string) (bool, error) {
	normalized := NormalizeSilencedEmail(email)
	if normalized == "" {
		return false, nil
	}
	var exists bool
	if err := m.q.IsEmailSilencedStmt.Get(&exists, normalized); err != nil {
		m.lo.Error("error checking silenced email", "email", normalized, "error", err)
		return false, err
	}
	return exists, nil
}

// ListSilencedEmails returns all silenced email addresses ordered newest first.
func (m *Manager) ListSilencedEmails() ([]models.SilencedEmail, error) {
	out := make([]models.SilencedEmail, 0)
	if err := m.q.ListSilencedEmailsStmt.Select(&out); err != nil {
		m.lo.Error("error listing silenced emails", "error", err)
		return nil, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return out, nil
}

// SilenceEmail records email in silenced_emails and closes + tags all currently non-closed
// conversations from that sender so nothing from them remains in the Open inbox.
func (m *Manager) SilenceEmail(email string, actor umodels.User) (models.SilenceResult, error) {
	normalized := NormalizeSilencedEmail(email)
	if normalized == "" || !strings.Contains(normalized, "@") {
		return models.SilenceResult{}, envelope.NewError(envelope.InputError, m.i18n.T("globals.messages.badRequest"), nil)
	}

	if _, err := m.q.InsertSilencedEmail.Exec(normalized, actor.ID); err != nil {
		m.lo.Error("error inserting silenced email", "email", normalized, "error", err)
		return models.SilenceResult{}, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	if _, err := m.q.EnsureTagExists.Exec(silencedTagName); err != nil {
		m.lo.Warn("error ensuring silenced tag exists", "error", err)
	}

	var uuids []string
	if err := m.q.GetOpenConversationUUIDsByEmail.Select(&uuids, normalized); err != nil {
		m.lo.Error("error listing open conversations for silenced email", "email", normalized, "error", err)
		return models.SilenceResult{}, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	closedCount := 0
	for _, uuid := range uuids {
		if err := m.SetConversationTags(uuid, amodels.ActionAddTags, []string{silencedTagName}, actor); err != nil {
			m.lo.Warn("error tagging silenced conversation", "uuid", uuid, "error", err)
		}
		if err := m.UpdateConversationStatus(uuid, 0, models.StatusClosed, "", actor); err != nil {
			m.lo.Warn("error closing silenced conversation", "uuid", uuid, "error", err)
			continue
		}
		closedCount++
	}

	m.lo.Info("silenced email address", "email", normalized, "actor_id", actor.ID, "closed_count", closedCount)
	return models.SilenceResult{
		Email:       normalized,
		Silenced:    true,
		ClosedCount: closedCount,
	}, nil
}

// UnsilenceEmail removes email from silenced_emails so future messages arrive normally.
func (m *Manager) UnsilenceEmail(email string) (models.SilenceResult, error) {
	normalized := NormalizeSilencedEmail(email)
	if normalized == "" || !strings.Contains(normalized, "@") {
		return models.SilenceResult{}, envelope.NewError(envelope.InputError, m.i18n.T("globals.messages.badRequest"), nil)
	}
	if _, err := m.q.DeleteSilencedEmail.Exec(normalized); err != nil {
		m.lo.Error("error removing silenced email", "email", normalized, "error", err)
		return models.SilenceResult{}, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	m.lo.Info("unsilenced email address", "email", normalized)
	return models.SilenceResult{
		Email:    normalized,
		Silenced: false,
	}, nil
}

// AutoCloseSilencedConversation closes and tags a conversation from a silenced sender
// as the system user so it never hits the Open inbox or fires notifications.
func (m *Manager) AutoCloseSilencedConversation(conv models.Conversation) error {
	systemUser, err := m.userStore.GetSystemUser()
	if err != nil {
		return err
	}
	if _, err := m.q.EnsureTagExists.Exec(silencedTagName); err != nil {
		m.lo.Warn("error ensuring silenced tag exists", "error", err)
	}
	if err := m.SetConversationTags(conv.UUID, amodels.ActionAddTags, []string{silencedTagName}, systemUser); err != nil {
		m.lo.Warn("error tagging auto-closed silenced conversation", "uuid", conv.UUID, "error", err)
	}
	if conv.Status.String != models.StatusClosed {
		if err := m.UpdateConversationStatus(conv.UUID, 0, models.StatusClosed, "", systemUser); err != nil {
			return err
		}
	}
	m.lo.Info("auto-closed conversation from silenced email", "conversation_uuid", conv.UUID, "email", conv.Contact.Email.String)
	return nil
}
