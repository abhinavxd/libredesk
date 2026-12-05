package livechat

import (
	"testing"
	"time"

	"github.com/zerodha/logf"
)

func newTestLiveChat(t *testing.T) *LiveChat {
	t.Helper()
	lo := logf.New(logf.Opts{Level: logf.FatalLevel})
	lc, err := New(nil, nil, Opts{ID: 3, Lo: &lo})
	if err != nil {
		t.Fatal(err)
	}
	return lc
}

func receive(t *testing.T, c *Client) string {
	t.Helper()
	select {
	case b := <-c.Channel:
		return string(b)
	case <-time.After(time.Second):
		return ""
	}
}

func TestWidgetUpdatesReachTheInstanceHoldingTheWidget(t *testing.T) {
	// The same inbox on two instances, with a bus that hands every payload to both.
	a, b := newTestLiveChat(t), newTestLiveChat(t)
	publish := func(inboxID int, contactID string, payload []byte) {
		if inboxID != 3 {
			t.Errorf("published for inbox %d", inboxID)
		}
		for _, lc := range []*LiveChat{a, b} {
			lc.DeliverLocal(contactID, payload, "test")
		}
	}
	a.SetPublisher(publish)
	b.SetPublisher(publish)

	widget, err := b.AddClient("42", func() {})
	if err != nil {
		t.Fatal(err)
	}
	other, err := b.AddClient("7", func() {})
	if err != nil {
		t.Fatal(err)
	}

	a.BroadcastTypingToClients("conv", 42, true)
	if got := receive(t, widget); got != `{"data":{"conversation_uuid":"conv","is_typing":true},"type":"typing"}` {
		t.Fatalf("widget on the other instance got %q", got)
	}
	a.BroadcastConversationToClients("conv", 42, map[string]any{"uuid": "conv"})
	if got := receive(t, widget); got != `{"data":{"uuid":"conv"},"type":"conversation_update"}` {
		t.Fatalf("widget got %q", got)
	}
	select {
	case got := <-other.Channel:
		t.Fatalf("another contact's widget got %s", got)
	default:
	}
}

func TestWithoutAPublisherWidgetUpdatesStayLocal(t *testing.T) {
	lc := newTestLiveChat(t)
	widget, err := lc.AddClient("42", func() {})
	if err != nil {
		t.Fatal(err)
	}
	lc.BroadcastMessageToClients("conv", 42, map[string]string{"uuid": "m"})
	if got := receive(t, widget); got != `{"data":{"uuid":"m"},"type":"new_message"}` {
		t.Fatalf("widget got %q", got)
	}
	if n := lc.DeliverLocal("99", []byte("x"), "test"); n != 0 {
		t.Fatalf("delivered to %d clients of a contact with no widget open", n)
	}
}
