package user

import (
	"fmt"
	"strings"

	"github.com/abhinavxd/libredesk/internal/stringutil"
	"github.com/abhinavxd/libredesk/internal/user/models"
	wmodels "github.com/abhinavxd/libredesk/internal/webhook/models"
	"github.com/volatiletech/null/v9"
)

// CreateVisitor creates a new visitor user.
func (u *Manager) CreateVisitor(user *models.User) error {
	// Normalize email address.
	user.Email = null.NewString(strings.ToLower(user.Email.String), user.Email.Valid)

	if user.FirstName == "" && user.LastName == "" {
		user.FirstName = DefaultVisitorName(user.Email)
	}

	if err := u.q.InsertVisitor.Get(user, user.Email, user.FirstName, user.LastName, user.CustomAttributes, user.PhoneNumber, user.PhoneNumberCountryCode); err != nil {
		u.lo.Error("error inserting contact", "error", err)
		return fmt.Errorf("insert contact: %w", err)
	}
	u.SendContactWebhook(wmodels.EventContactCreated, user.ID)
	return nil
}

// GetVisitor retrieves a visitor user by ID
func (u *Manager) GetVisitor(id int) (models.User, error) {
	return u.Get(id, "", []string{models.UserTypeVisitor})
}

// DefaultVisitorName uses the email prefix when a visitor starts a chat without a name.
func DefaultVisitorName(email null.String) string {
	if !email.Valid || email.String == "" {
		return "Visitor"
	}
	local, _, _ := strings.Cut(email.String, "@")
	return stringutil.CapitalizeFirst(local)
}
