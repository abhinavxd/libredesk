package conversation

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/abhinavxd/libredesk/internal/conversation/models"
)

// RunUnsnoozer runs the conversation unsnoozer.
func (c *Manager) RunUnsnoozer(ctx context.Context, unsnoozeInterval time.Duration) {
	ticker := time.NewTicker(unsnoozeInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.unsnoozeAll(ctx)
		}
	}
}

// unsnoozeAll unsnoozes all snoozed conversations.
func (c *Manager) unsnoozeAll(ctx context.Context) {
	var uuids []string
	if err := c.q.UnsnoozeAll.SelectContext(ctx, &uuids); err != nil {
		if !errors.Is(err, context.Canceled) {
			c.lo.Error("error unsnoozing all conversations", "error", err)
		}
		return
	}
	if len(uuids) == 0 {
		return
	}
	c.lo.Info(fmt.Sprintf("unsnoozed %d conversations", len(uuids)))

	systemUser, err := c.userStore.GetSystemUser()
	if err != nil {
		c.lo.Error("error fetching system user for unsnooze webhooks", "error", err)
	}
	for _, uuid := range uuids {
		c.sendStatusReopenedWebhook(uuid, models.StatusSnoozed, systemUser.ID)
		c.BroadcastConversationUpdate(uuid, map[string]any{"status": models.StatusOpen, "snoozed_until": nil})
	}
}
