package user

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/abhinavxd/libredesk/internal/dbutil"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/lib/pq"
	"github.com/volatiletech/null/v9"
	"golang.org/x/crypto/bcrypt"
)

// MonitorUserAvailability sweeps inactive users to offline; cadence stays well below the 5-min threshold.
func (u *Manager) MonitorUserAvailability(ctx context.Context, onUsersOffline func([]models.OfflineUser)) {
	ticker := time.NewTicker(60 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if users := u.MarkInactiveUsersOffline(); len(users) > 0 && onUsersOffline != nil {
				onUsersOffline(users)
			}
		case <-ctx.Done():
			return
		}
	}
}

// GetAgent retrieves an agent (or AI assistant) by ID and caches it.
func (u *Manager) GetAgent(id int, email string) (models.User, error) {
	agent, err := u.Get(id, email, []string{models.UserTypeAgent, models.UserTypeAIAssistant})
	if err != nil {
		return models.User{}, err
	}

	u.agentCacheMu.Lock()
	u.agentCache[agent.ID] = cachedAgent{user: agent, expiresAt: time.Now().Add(agentCacheTTL)}
	u.agentCacheMu.Unlock()

	return agent, nil
}

// GetAgentFromCache returns a cached agent; expired entries are treated as misses.
func (u *Manager) GetAgentFromCache(id int) (models.User, bool) {
	u.agentCacheMu.RLock()
	defer u.agentCacheMu.RUnlock()
	c, exists := u.agentCache[id]
	if !exists || time.Now().After(c.expiresAt) {
		return models.User{}, false
	}
	return c.user, true
}

// GetAgentCachedOrLoad returns the cached agent or loads from DB.
func (u *Manager) GetAgentCachedOrLoad(id int) (models.User, error) {
	if agent, exists := u.GetAgentFromCache(id); exists {
		return agent, nil
	}
	return u.GetAgent(id, "")
}

// InvalidateAgentCache drops a single agent from the cache.
func (u *Manager) InvalidateAgentCache(id int) {
	u.lo.Debug("invalidating agent cache", "agent_id", id)
	u.agentCacheMu.Lock()
	defer u.agentCacheMu.Unlock()
	delete(u.agentCache, id)
}

// UpdateAgentMeta merges a JSON patch into an agent's meta column and invalidates cache.
func (u *Manager) UpdateAgentMeta(id int, patch map[string]any) error {
	b, err := json.Marshal(patch)
	if err != nil {
		return err
	}
	if _, err := u.q.UpdateUserMeta.Exec(b, id); err != nil {
		u.lo.Error("error updating user meta", "user_id", id, "error", err)
		return err
	}
	u.InvalidateAgentCache(id)
	return nil
}

// InvalidateAllAgentCache clears the entire agent cache.
func (u *Manager) InvalidateAllAgentCache() {
	u.agentCacheMu.Lock()
	defer u.agentCacheMu.Unlock()
	u.agentCache = make(map[int]cachedAgent)
}

// GetAgentsCompact returns agents and AI assistants matching search, all of them when pageSize is 0.
func (u *Manager) GetAgentsCompact(search, userType string, enabledOnly bool, page, pageSize int) ([]models.UserCompact, error) {
	var users = make([]models.UserCompact, 0)
	if err := u.q.GetAgentsCompact.Select(&users, pq.Array([]string{models.UserTypeAgent, models.UserTypeAIAssistant}), search, userType, enabledOnly, pageSize, dbutil.PageOffset(page, pageSize), dbutil.ContainsPattern(search)); err != nil {
		u.lo.Error("error fetching users from db", "error", err)
		return users, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return users, nil
}

// GetAgentsCompactByIDs returns the agents and AI assistants with the given IDs.
func (u *Manager) GetAgentsCompactByIDs(ids []int) ([]models.UserCompact, error) {
	var users = make([]models.UserCompact, 0)
	if err := u.q.GetAgentsCompactByIDs.Select(&users, pq.Array([]string{models.UserTypeAgent, models.UserTypeAIAssistant}), pq.Array(ids)); err != nil {
		u.lo.Error("error fetching users by ids from db", "error", err)
		return users, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return users, nil
}

// CreateAgent creates a new agent user.
func (u *Manager) CreateAgent(firstName, lastName, email string, roles []string) (models.User, error) {
	password, err := u.generatePassword()
	if err != nil {
		u.lo.Error("error generating password", "error", err)
		return models.User{}, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	var id = 0
	avatarURL := null.String{}
	email = strings.TrimSpace(strings.ToLower(email))
	if err := u.q.InsertAgent.QueryRow(email, firstName, lastName, password, avatarURL, pq.Array(roles)).Scan(&id); err != nil {
		if dbutil.IsUniqueViolationError(err) {
			return models.User{}, envelope.NewError(envelope.GeneralError, u.i18n.T("user.sameEmailAlreadyExists"), nil)
		}
		// The insert joins the named roles, so an unknown role yields no row.
		if errors.Is(err, sql.ErrNoRows) {
			return models.User{}, envelope.NewError(envelope.InputError, u.i18n.T("validation.invalidRole"), nil)
		}
		u.lo.Error("error creating user", "error", err)
		return models.User{}, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return u.Get(id, "", []string{models.UserTypeAgent})
}

// UpdateAgent returns the saved account fields and role names.
func (u *Manager) UpdateAgent(id int, firstName, lastName, email string, roles []string, enabled bool, availabilityStatus, newPassword string) (models.User, error) {
	var (
		hashedPassword any
		err            error
	)

	// Set password?
	if newPassword != "" {
		if !IsStrongPassword(newPassword) {
			return models.User{}, envelope.NewError(envelope.InputError, PasswordHint, nil)
		}
		hashedPassword, err = bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
		if err != nil {
			u.lo.Error("error generating bcrypt password", "error", err)
			return models.User{}, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
		}
		u.lo.Info("setting new password for user", "user_id", id)
	}

	// Update user in the database.
	// COALESCE preserves the stored status only on NULL, an empty string hits the enum cast.
	availability := null.String{}
	if availabilityStatus != "" {
		availability = null.StringFrom(availabilityStatus)
	}

	var updated models.User
	if err := u.q.UpdateAgent.Get(&updated, id, firstName, lastName, email, pq.Array(roles), null.String{}, hashedPassword, enabled, availability); err != nil {
		if dbutil.IsUniqueViolationError(err) {
			return models.User{}, envelope.NewError(envelope.GeneralError, u.i18n.T("user.sameEmailAlreadyExists"), nil)
		}
		u.lo.Error("error updating user", "error", err)
		return models.User{}, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return updated, nil
}

// SoftDeleteAgent returns the agent email and reports only the first deletion so retries can finish cleanup.
func (u *Manager) SoftDeleteAgent(id int) (string, bool, error) {
	systemUser, err := u.GetSystemUser()
	if err != nil {
		return "", false, err
	}
	if id == systemUser.ID {
		return "", false, envelope.NewError(envelope.InputError, u.i18n.T("user.cannotDeleteSystemUser"), nil)
	}

	var email null.String
	var deleted bool
	if err := u.q.SoftDeleteAgent.QueryRow(id).Scan(&email, &deleted); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", false, envelope.NewError(envelope.NotFoundError, u.i18n.Ts("globals.messages.notFound", "name", u.i18n.T("globals.terms.agent")), nil)
		}
		u.lo.Error("error deleting user", "error", err)
		return "", false, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return email.String, deleted, nil
}

// MarkInactiveUsersOffline sets users offline if they have been inactive for more than 5 minutes.
func (u *Manager) MarkInactiveUsersOffline() []models.OfflineUser {
	var users []models.OfflineUser
	if err := u.q.UpdateInactiveOffline.Select(&users); err != nil {
		u.lo.Error("error setting users offline", "error", err)
		return nil
	}
	for _, user := range users {
		u.InvalidateAgentCache(user.ID)
	}
	if len(users) > 0 {
		u.lo.Info("set inactive users offline", "count", len(users))
	}
	return users
}

// MarkAgentOffline sets an online or idle agent offline and reports whether the status changed.
func (u *Manager) MarkAgentOffline(id int) bool {
	res, err := u.q.SetAgentOffline.Exec(id)
	if err != nil {
		u.lo.Error("error setting agent offline", "user_id", id, "error", err)
		return false
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false
	}
	u.InvalidateAgentCache(id)
	return true
}

// GetAllAgents returns a list of all agents.
func (u *Manager) GetAgents() ([]models.UserCompact, error) {
	// Some dirty hack.
	return u.GetAllUsers(1, 999999999, []string{models.UserTypeAgent}, "desc", "users.updated_at", "", "")
}
