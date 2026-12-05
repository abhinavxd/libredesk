package user

import (
	"github.com/abhinavxd/libredesk/internal/envelope"
)

// MergeResult counts what moved to the kept contact.
type MergeResult struct {
	Conversations int `db:"conversations" json:"conversations"`
	Messages      int `db:"messages" json:"messages"`
	Notes         int `db:"notes" json:"notes"`
	Identities    int `db:"identities" json:"identities"`
	Removed       int `db:"removed" json:"-"`
}

// MergeContacts moves the conversations, messages, notes and channel identities (Telegram,
// WhatsApp...) of the contact mergedID to keepID, fills keepID's empty details (phone,
// country, avatar...) from it, and deletes mergedID. Either contact may be a visitor; the
// result is a contact if either was one.
func (u *Manager) MergeContacts(keepID, mergedID int) (MergeResult, error) {
	var res MergeResult
	if keepID <= 0 || mergedID <= 0 || keepID == mergedID {
		return res, envelope.NewError(envelope.InputError, u.i18n.T("contact.merge.invalid"), nil)
	}
	tx, err := u.db.Beginx()
	if err != nil {
		u.lo.Error("error starting contact merge", "error", err)
		return res, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	defer tx.Rollback()

	var locked []struct {
		ID   int    `db:"id"`
		Type string `db:"type"`
	}
	if err := tx.Stmtx(u.q.LockContactsForMerge).Select(&locked, keepID, mergedID); err != nil {
		u.lo.Error("error locking contacts for merge", "error", err)
		return res, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	if len(locked) != 2 {
		return res, envelope.NewError(envelope.NotFoundError, u.i18n.Ts("globals.messages.notFound", "name", u.i18n.T("globals.terms.contact")), nil)
	}
	if err := tx.Stmtx(u.q.MergeContactInto).Get(&res, keepID, mergedID); err != nil {
		u.lo.Error("error merging contacts", "keep_id", keepID, "merged_id", mergedID, "error", err)
		return res, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	if err := tx.Commit(); err != nil {
		u.lo.Error("error committing contact merge", "error", err)
		return res, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	u.lo.Info("contacts merged", "keep_id", keepID, "merged_id", mergedID, "conversations", res.Conversations, "messages", res.Messages)
	return res, nil
}
