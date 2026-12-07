package channels

import (
	"testing"

	"github.com/abhinavxd/libredesk/internal/notification/models"
)

func TestPushRoute(t *testing.T) {
	for _, tt := range []struct {
		nType models.NotificationType
		want  string
	}{
		{models.NotificationTypeNewReply, "/inboxes/assigned/conversation/c1?scrollTo=m1"},
		{models.NotificationTypeMention, "/inboxes/mentioned/conversation/c1?scrollTo=m1"},
		{models.NotificationTypeUnassignedMessage, "/inboxes/unassigned/conversation/c1?scrollTo=m1"},
	} {
		if got := pushRoute(tt.nType, "c1", "m1"); got != tt.want {
			t.Errorf("pushRoute(%s) = %q, want %q", tt.nType, got, tt.want)
		}
	}
}
