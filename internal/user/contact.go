package user

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/abhinavxd/libredesk/internal/dbutil"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/user/models"
	wmodels "github.com/abhinavxd/libredesk/internal/webhook/models"
	"github.com/lib/pq"
	"github.com/volatiletech/null/v9"
)

var ErrUnknownChannelIdentity = errors.New("no known owner for channel identity change")

type ChannelIdentityOwner struct {
	ContactID  int       `db:"contact_id"`
	Identifier string    `db:"identifier"`
	ValidFrom  null.Time `db:"valid_from"`
}

type ChannelIdentityChange struct {
	OldPhone        string
	NewPhone        string
	OldUserID       string
	NewUserID       string
	OldParentUserID string
	NewParentUserID string
	AccountID       string
	ChangedAt       time.Time
}

// ResolveContact resolves user.ID to a contact by external_user_id or email, creating one if absent; policy decides if a matched contact may be updated.
func (u *Manager) ResolveContact(user *models.User, policy models.ContactPolicy) error {
	if len(user.CustomAttributes) == 0 {
		user.CustomAttributes = []byte("{}")
	}

	user.Email = null.NewString(strings.ToLower(strings.TrimSpace(user.Email.String)), user.Email.Valid)

	if policy == models.ContactSync {
		return u.syncContact(user)
	}
	return u.reuseContact(user)
}

// CreateContact inserts an agent-created contact. Channel-sourced contacts go through ResolveContact.
func (u *Manager) CreateContact(user *models.User) error {
	password, err := u.newContactPassword()
	if err != nil {
		return envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	user.Email = null.NewString(strings.ToLower(strings.TrimSpace(user.Email.String)), user.Email.Valid)
	if user.Email.Valid {
		if _, err := u.GetContactByEmail(user.Email.String); err == nil {
			return envelope.NewError(envelope.InputError, u.i18n.T("contact.alreadyExistsWithEmail"), nil)
		} else if envErr, ok := err.(envelope.Error); !ok || envErr.ErrorType != envelope.NotFoundError {
			return err
		}
	}
	if err := u.q.InsertContact.QueryRow(user.Email, user.FirstName, user.LastName, password, user.PhoneNumber, user.PhoneNumberCountryCode, user.Country).Scan(&user.ID); err != nil {
		if dbutil.IsUniqueViolationError(err) {
			return envelope.NewError(envelope.InputError, u.i18n.T("contact.alreadyExistsWithEmail"), nil)
		}
		u.lo.Error("error creating contact", "error", err)
		return envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	u.SendContactWebhook(wmodels.EventContactCreated, user.ID)
	return nil
}

// UpdateContactBasicInfo updates only the name, email and phone of a contact.
func (u *Manager) UpdateContactBasicInfo(id int, firstName, lastName, email, phoneNumber, phoneNumberCountryCode string) error {
	if _, err := u.updateContactRow(wmodels.EventContactUpdated, u.q.UpdateContactBasicInfo, id, firstName, lastName, strings.ToLower(strings.TrimSpace(email)), phoneNumber, phoneNumberCountryCode); err != nil {
		u.lo.Error("error updating contact basic info", "error", err)
		return fmt.Errorf("updating contact basic info: %w", err)
	}
	return nil
}

func (u *Manager) UpdateContact(id int, user models.User, removeAvatar bool) error {
	user.Email = null.NewString(strings.ToLower(strings.TrimSpace(user.Email.String)), user.Email.Valid)
	if _, err := u.updateContactRow(wmodels.EventContactUpdated, u.q.UpdateContact, id, user.FirstName, user.LastName, user.Email, removeAvatar, user.PhoneNumber, user.PhoneNumberCountryCode, user.Country); err != nil {
		if dbutil.IsUniqueViolationError(err) {
			return envelope.NewError(envelope.InputError, u.i18n.T("contact.alreadyExistsWithEmail"), nil)
		}
		u.lo.Error("error updating user", "error", err)
		return envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return nil
}

// DeleteContact permanently deletes a contact or visitor; conversations, messages, and notes are removed by DB cascades.
func (u *Manager) DeleteContact(id int) error {
	var (
		contact    models.User
		contactErr error
		notify     = u.hasSubscribers(wmodels.EventContactDeleted)
	)
	if notify {
		contact, contactErr = u.GetContactOrVisitor(id, "" /** email **/)
	}
	res, err := u.q.DeleteContact.Exec(id)
	if err != nil {
		u.lo.Error("error deleting contact", "contact_id", id, "error", err)
		return envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	if rows, _ := res.RowsAffected(); rows == 0 {
		return envelope.NewError(envelope.NotFoundError, u.i18n.T("validation.notFoundUser"), nil)
	}
	if notify && contactErr == nil {
		u.sendContactDeletedWebhook(contact, 0 /** mergedIntoID **/)
	}
	return nil
}

// ExportContactData returns a contact's profile, non-private conversation messages, and CSAT responses as JSON.
func (u *Manager) ExportContactData(id int) ([]byte, error) {
	var data []byte
	if err := u.q.ExportContactData.Get(&data, id); err != nil {
		u.lo.Error("error exporting contact data", "contact_id", id, "error", err)
		return nil, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return data, nil
}

func (u *Manager) GetContacts(page, pageSize int, order, orderBy string, filtersJSON, location string) ([]models.UserCompact, error) {
	if pageSize > maxListPageSize {
		pageSize = maxListPageSize
	}
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 10
	}
	return u.GetAllUsers(page, pageSize, []string{models.UserTypeContact, models.UserTypeVisitor}, order, orderBy, filtersJSON, location)
}

// reuseContact resolves to an existing contact without ever updating it, inserting one only if absent.
func (u *Manager) reuseContact(user *models.User) error {
	// An unknown ext_id falls back to the email lookup, else a duplicate contact with the same email gets inserted.
	lookup := func() (models.User, error) {
		if user.ExternalUserID.String != "" {
			existing, err := u.GetContactByExternalID(user.ExternalUserID.String)
			if envErr, ok := err.(envelope.Error); !ok || envErr.ErrorType != envelope.NotFoundError || user.Email.String == "" {
				return existing, err
			}
		}
		return u.GetContactByEmail(user.Email.String)
	}

	reuse := func(existing models.User) {
		user.ID = existing.ID
		if existing.Email.String != "" {
			user.Email = existing.Email
		}
	}

	existing, err := lookup()
	if err == nil {
		reuse(existing)
		return nil
	}
	if envErr, ok := err.(envelope.Error); !ok || envErr.ErrorType != envelope.NotFoundError {
		return err
	}

	password, err := u.newContactPassword()
	if err != nil {
		return err
	}

	err = u.q.InsertContactIfAbsent.QueryRow(user.Email, user.FirstName, user.LastName, password, user.AvatarURL, user.ExternalUserID, user.CustomAttributes).Scan(&user.ID)
	if err == nil {
		u.SendContactWebhook(wmodels.EventContactCreated, user.ID)
		return nil
	}
	if err != sql.ErrNoRows {
		u.lo.Error("error inserting contact", "error", err)
		return fmt.Errorf("insert contact: %w", err)
	}

	// No returned row means a concurrent request inserted the contact - reuse it.
	existing, err = lookup()
	if err != nil {
		return err
	}
	reuse(existing)
	return nil
}

// syncContact resolves to an existing contact and updates its name/email, enriching external_user_id, inserting one if absent.
func (u *Manager) syncContact(user *models.User) error {
	// Check if email matches an existing contact without ext_id - enrich it.
	if user.ExternalUserID.String != "" {
		if user.Email.Valid && user.Email.String != "" {
			existing, emailErr := u.GetContactByEmailWithoutExtID(user.Email.String)
			if emailErr != nil {
				if envErr, ok := emailErr.(envelope.Error); !ok || envErr.ErrorType != envelope.NotFoundError {
					return emailErr
				}
			} else {
				enriched, setErr := u.SetExternalUserID(existing.ID, user.ExternalUserID.String)
				if setErr != nil && !dbutil.IsUniqueViolationError(setErr) {
					return setErr
				}
				if enriched {
					user.ID = existing.ID
					return nil
				}
				// ext_id already belongs to another contact, or the contact was deleted mid-flight - fall through to upsert.
				u.lo.Info("skipping contact enrichment, falling back to upsert", "contact_id", existing.ID, "ext_id", user.ExternalUserID.String)
			}
		}

		password, err := u.newContactPassword()
		if err != nil {
			return err
		}

		var created, changed bool
		// Upsert by ext_id - creates new or updates email/name on ext_id conflict.
		if err := u.q.InsertContactWithExtID.QueryRow(user.Email, user.FirstName, user.LastName, password, user.AvatarURL, user.ExternalUserID, user.CustomAttributes, user.PhoneNumber, user.PhoneNumberCountryCode).Scan(&user.ID, &created, &changed); err != nil {
			u.lo.Error("error inserting contact with external ID", "error", err)
			return fmt.Errorf("inserting contact with external ID: %w", err)
		}
		u.sendContactSavedWebhook(user.ID, created, changed)
		return nil
	}

	if user.Email.Valid && user.Email.String != "" {
		// An ext_id contact owns this email - reuse it; the no-ext-id upsert below can't match it and would insert a duplicate.
		existing, err := u.GetContactByEmail(user.Email.String)
		if err == nil && existing.ExternalUserID.String != "" {
			user.ID = existing.ID
			return nil
		}

		// Other error than not found - fail.
		if err != nil {
			if envErr, ok := err.(envelope.Error); !ok || envErr.ErrorType != envelope.NotFoundError {
				return err
			}
		}
	}

	password, err := u.newContactPassword()
	if err != nil {
		return err
	}

	var created, changed bool
	// No ext_id contact for this email - insert new, or update the existing no-ext-id contact's name.
	if err := u.q.InsertContactNoExtID.QueryRow(user.Email, user.FirstName, user.LastName, password, user.AvatarURL).Scan(&user.ID, &created, &changed); err != nil {
		u.lo.Error("error inserting contact", "error", err)
		return fmt.Errorf("insert contact: %w", err)
	}
	u.sendContactSavedWebhook(user.ID, created, changed)
	return nil
}

func (u *Manager) newContactPassword() ([]byte, error) {
	password, err := u.generatePassword()
	if err != nil {
		u.lo.Error("generating password", "error", err)
		return nil, fmt.Errorf("generating password: %w", err)
	}
	return password, nil
}

func (u *Manager) GetContactIDByChannelIdentity(channel, identifier string) (int, error) {
	var id int
	if err := u.q.GetContactIDByChannelIdentity.Get(&id, channel, identifier); err != nil {
		if err == sql.ErrNoRows {
			return 0, envelope.NewError(envelope.NotFoundError, u.i18n.T("validation.notFoundUser"), nil)
		}
		u.lo.Error("error fetching contact by channel identity", "channel", channel, "error", err)
		return 0, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return id, nil
}

func (u *Manager) LinkChannelIdentity(contactID int, channel, identifier string) (int, error) {
	return u.ActivateChannelIdentity(contactID, channel, identifier, time.Now().Truncate(time.Second) /** sentAt **/)
}

// ActivateChannelIdentity returns zero when the identifier was retired or belongs to another contact.
func (u *Manager) ActivateChannelIdentity(contactID int, channel, identifier string, sentAt time.Time) (int, error) {
	var linkedID int
	err := u.q.ActivateChannelIdentity.Get(&linkedID, contactID, channel, identifier, null.NewTime(sentAt, !sentAt.IsZero()), false /** phone change **/)
	if err != nil && err != sql.ErrNoRows {
		return 0, fmt.Errorf("linking channel identity: %w", err)
	}
	return linkedID, nil
}

// UpdateChannelIdentities skips changes whose previous identifiers belong to different contacts.
func (u *Manager) UpdateChannelIdentities(channel string, change ChannelIdentityChange) error {
	at := change.ChangedAt
	if at.IsZero() {
		at = time.Now()
	}
	tx, err := u.db.Beginx()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	previous := []string{change.OldPhone, change.OldUserID, change.OldParentUserID}
	current := []string{change.NewPhone, change.NewUserID, change.NewParentUserID}
	var owners []struct {
		ContactID int `db:"contact_id"`
		Previous  bool
	}
	if err := tx.Stmtx(u.q.FindContactsForIdentityChange).Select(&owners, channel, pq.Array(previous), pq.Array(current), at); err != nil {
		return err
	}
	if len(owners) == 0 || (len(owners) > 1 && !owners[0].Previous) {
		return ErrUnknownChannelIdentity
	}
	if len(owners) > 1 {
		u.lo.Warn("skipping channel identity change with conflicting owners", "channel", channel, "owners", owners)
		return nil
	}
	owner := owners[0].ContactID

	var rotated, phoneSet bool
	for i, newID := range current {
		oldID := previous[i]
		if newID == "" || newID == oldID {
			continue
		}
		rotated = true
		phone := newID == change.NewPhone
		var linkedID int
		// A later change may have retired the replacement before this event arrived.
		err := tx.Stmtx(u.q.ActivateChannelIdentity).Get(&linkedID, owner, channel, newID, at, phone)
		if err != nil && err != sql.ErrNoRows {
			return fmt.Errorf("linking channel identity: %w", err)
		}
		if linkedID == owner && phone {
			res, err := tx.Stmtx(u.q.SetContactPhoneIfMissing).Exec(owner, newID, "" /** countryCode **/)
			if err != nil {
				return fmt.Errorf("setting contact phone number: %w", err)
			}
			if rows, _ := res.RowsAffected(); rows > 0 {
				phoneSet = true
			}
		} else if linkedID == owner {
			if _, err := tx.Stmtx(u.q.RegisterChannelAccount).Exec(linkedID, channel, newID, change.AccountID, oldID); err != nil {
				return fmt.Errorf("registering channel account: %w", err)
			}
		}
		if oldID != "" {
			if _, err := tx.Stmtx(u.q.RetireChannelIdentity).Exec(owner, channel, oldID, at); err != nil {
				return fmt.Errorf("retiring channel identity: %w", err)
			}
		}
	}

	// When either number is hidden, retire older phones after confirming any replacement.
	if owners[0].Previous && rotated && (change.OldPhone == "" || change.NewPhone == "") {
		if _, err := tx.Stmtx(u.q.RetireWhatsAppPhoneNumbers).Exec(owner, channel, at); err != nil {
			return fmt.Errorf("retiring channel phone: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if phoneSet {
		u.SendContactWebhook(wmodels.EventContactUpdated, owner)
	}
	return nil
}

// UpsertContactByChannelIdentity creates a contact only if the channel identifier is still unclaimed.
func (u *Manager) UpsertContactByChannelIdentity(channel, identifier, firstName, lastName string, validFrom time.Time) (int, error) {
	password, err := u.generatePassword()
	if err != nil {
		return 0, fmt.Errorf("generating password: %w", err)
	}
	var (
		id         int
		insertedID sql.NullInt64
	)
	if err := u.q.UpsertContactWithChannelIdentity.QueryRow(
		channel, identifier, firstName, lastName, password, null.NewTime(validFrom, !validFrom.IsZero()),
	).Scan(&id, &insertedID); err != nil {
		u.lo.Error("error upserting contact with channel identity", "channel", channel, "identifier", identifier, "error", err)
		return 0, fmt.Errorf("upserting contact with channel identity: %w", err)
	}
	// A concurrent upsert can win the identity insert. The row this statement created is then orphaned.
	if insertedID.Valid && int(insertedID.Int64) != id {
		if _, err := u.q.DeleteOrphanedContact.Exec(insertedID.Int64); err != nil {
			u.lo.Error("error deleting orphaned contact after identity race", "user_id", insertedID.Int64, "error", err)
		}
	} else if insertedID.Valid {
		u.SendContactWebhook(wmodels.EventContactCreated, id)
	}
	return id, nil
}

// UpdateChannelUsername keeps the last shared username for display only.
func (u *Manager) UpdateChannelUsername(id int, channel, username string, sentAt time.Time) error {
	var changed bool
	err := u.q.UpdateChannelUsername.Get(&changed, id, channel, username, null.NewTime(sentAt, !sentAt.IsZero()))
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	if changed {
		u.SendContactWebhook(wmodels.EventContactUpdated, id)
	}
	return nil
}

// SetContactPhoneIfMissing sets phone_number only when it is empty, never clobbering an agent-curated value.
func (u *Manager) SetContactPhoneIfMissing(id int, phone, countryCode string) error {
	if id == 0 || phone == "" {
		return nil
	}
	res, err := u.q.SetContactPhoneIfMissing.Exec(id, phone, countryCode)
	if err != nil {
		u.lo.Error("error setting contact phone number", "id", id, "error", err)
		return fmt.Errorf("setting contact phone number: %w", err)
	}
	if rows, _ := res.RowsAffected(); rows > 0 {
		u.SendContactWebhook(wmodels.EventContactUpdated, id)
	}
	return nil
}

func (u *Manager) GetChannelIdentities(contactID int) ([]models.ChannelIdentity, error) {
	out := make([]models.ChannelIdentity, 0)
	if err := u.q.GetChannelIdentitiesByContact.Select(&out, contactID); err != nil {
		u.lo.Error("error fetching channel identities", "contact_id", contactID, "error", err)
		return nil, fmt.Errorf("fetching channel identities: %w", err)
	}
	return out, nil
}

// FindContactsByChannelIdentities ranks blocked contacts first, then prefers open conversations in this inbox.
func (u *Manager) FindContactsByChannelIdentities(channel string, identifiers []string, inboxID int) ([]ChannelIdentityOwner, error) {
	var owners []ChannelIdentityOwner
	err := u.q.FindContactsByChannelIdentities.Select(&owners, channel, pq.Array(identifiers), inboxID)
	return owners, err
}

// GetChannelRecipient prefers an active phone number over an identifier known to the sending account.
func (u *Manager) GetChannelRecipient(contactID int, channel, accountID string) (string, error) {
	return u.GetChannelRecipientContext(context.Background(), contactID, channel, accountID)
}

// GetChannelRecipientContext applies the send deadline while waiting for a connection and looking up the recipient.
func (u *Manager) GetChannelRecipientContext(ctx context.Context, contactID int, channel, accountID string) (string, error) {
	var identifier string
	if err := u.q.GetChannelRecipient.GetContext(ctx, &identifier, contactID, channel, accountID); err != nil {
		if err == sql.ErrNoRows {
			return "", nil
		}
		return "", fmt.Errorf("fetching channel recipient: %w", err)
	}
	return identifier, nil
}

// ResolveHistoricalSender matches a sender at send time and records newly disclosed phones as retired.
func (u *Manager) ResolveHistoricalSender(channel string, identifiers []string, sentAt time.Time, phone string) (int, error) {
	if sentAt.IsZero() {
		return 0, nil
	}
	var id int
	err := u.q.ResolveHistoricalSender.Get(&id, channel, pq.Array(identifiers), sentAt, phone)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	return id, err
}

// LinkChannelReceipt links a receipt's identifier without reactivating a retired identifier.
func (u *Manager) LinkChannelReceipt(contactID int, channel, identifier, accountID string, at time.Time) error {
	_, err := u.q.LinkChannelReceipt.Exec(contactID, channel, identifier, accountID, null.NewTime(at, !at.IsZero()))
	return err
}

// RegisterChannelAccount records which accounts can use this identifier.
func (u *Manager) RegisterChannelAccount(contactID int, channel, identifier, accountID string) error {
	_, err := u.q.RegisterChannelAccount.Exec(contactID, channel, identifier, accountID, "" /** previousIdentifier **/)
	return err
}

// UpdateContactNameIfDefault replaces the name only while it still equals defaultName, never over agent edits.
func (u *Manager) UpdateContactNameIfDefault(id int, firstName, lastName, defaultName string) error {
	if id == 0 || firstName == "" {
		return nil
	}
	res, err := u.q.UpdateContactNameIfDefault.Exec(id, firstName, lastName, defaultName)
	if err != nil {
		u.lo.Error("error updating contact name", "id", id, "error", err)
		return fmt.Errorf("updating contact name: %w", err)
	}
	if rows, _ := res.RowsAffected(); rows > 0 {
		u.SendContactWebhook(wmodels.EventContactUpdated, id)
	}
	return nil
}

// sendContactSavedWebhook sends created or updated for an upserted contact, and nothing when no value changed.
func (u *Manager) sendContactSavedWebhook(id int, created, changed bool) {
	if created {
		u.SendContactWebhook(wmodels.EventContactCreated, id)
	} else if changed {
		u.SendContactWebhook(wmodels.EventContactUpdated, id)
	}
}
