package inbox

import (
	"context"
	"testing"

	"github.com/abhinavxd/libredesk/internal/conversation/models"
)

type fakeStatsInbox struct {
	id      int
	channel string
}

func (f *fakeStatsInbox) Close() error                      { return nil }
func (f *fakeStatsInbox) Identifier() int                   { return f.id }
func (f *fakeStatsInbox) Receive(context.Context) error     { return nil }
func (f *fakeStatsInbox) Send(models.OutboundMessage) error { return nil }
func (f *fakeStatsInbox) Name() string                      { return "" }
func (f *fakeStatsInbox) FromAddress() string               { return "" }
func (f *fakeStatsInbox) FromNameTemplate() string          { return "" }
func (f *fakeStatsInbox) ReplyToAddress() string            { return "" }
func (f *fakeStatsInbox) Channel() string                   { return f.channel }

type fakeLiveChatStatsInbox struct {
	fakeStatsInbox
	connected int
}

func (f *fakeLiveChatStatsInbox) ConnectedClients() int { return f.connected }

func TestManagerLiveChatConnections(t *testing.T) {
	m := &Manager{
		inboxes: map[int]Inbox{
			1: &fakeLiveChatStatsInbox{
				fakeStatsInbox: fakeStatsInbox{id: 1, channel: ChannelLiveChat},
				connected:      4,
			},
			2: &fakeStatsInbox{id: 2, channel: ChannelEmail},
		},
	}

	if got := m.LiveChatConnections(); got != 4 {
		t.Fatalf("LiveChatConnections() = %d, want 4", got)
	}
}
