package webhook

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/abhinavxd/libredesk/internal/webhook/models"
	"github.com/jmoiron/sqlx"
	"github.com/zerodha/logf"
)

const testEncryptionKey = "0123456789abcdef0123456789abcdef"

type receivedDelivery struct {
	deliveryID string
	attempt    string
	event      string
	signature  string
	body       string
}

type recordingReceiver struct {
	mu         sync.Mutex
	deliveries []receivedDelivery
	statuses   []int
	fallback   int
	arrived    chan struct{}
}

// newRecordingReceiver answers with the given statuses in turn, then 200.
func newRecordingReceiver(statuses ...int) *recordingReceiver {
	return &recordingReceiver{statuses: statuses, fallback: http.StatusOK, arrived: make(chan struct{}, 256)}
}

func (r *recordingReceiver) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	body, _ := io.ReadAll(req.Body)
	r.mu.Lock()
	r.deliveries = append(r.deliveries, receivedDelivery{
		deliveryID: req.Header.Get("X-Libredesk-Delivery-Id"),
		attempt:    req.Header.Get("X-Libredesk-Delivery-Attempt"),
		event:      req.Header.Get("X-Libredesk-Event"),
		signature:  req.Header.Get("X-Libredesk-Signature"),
		body:       string(body),
	})
	status := r.fallback
	if len(r.statuses) > 0 {
		status = r.statuses[0]
		r.statuses = r.statuses[1:]
	}
	r.mu.Unlock()
	w.WriteHeader(status)
	r.arrived <- struct{}{}
}

func (r *recordingReceiver) received() []receivedDelivery {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]receivedDelivery(nil), r.deliveries...)
}

func (r *recordingReceiver) waitFor(t *testing.T, count int) []receivedDelivery {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for len(r.received()) < count {
		select {
		case <-r.arrived:
		case <-deadline:
			t.Fatalf("received %d deliveries, want %d", len(r.received()), count)
		}
	}
	return r.received()
}

type managerOpts struct {
	maxRetries   int
	retryBackoff time.Duration
	workers      int
}

// newManager builds a manager on db without starting it.
func newManager(t *testing.T, db *sqlx.DB, o managerOpts) *Manager {
	t.Helper()
	lo := logf.New(logf.Opts{})
	m, err := New(Opts{
		DB:            db,
		Lo:            &lo,
		I18n:          testutil.NewI18n(t),
		Workers:       max(o.workers, 2),
		Timeout:       2 * time.Second,
		EncryptionKey: testEncryptionKey,
		MaxRetries:    o.maxRetries,
		RetryBackoff:  max(o.retryBackoff, 10*time.Millisecond),
		PollInterval:  20 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func start(t *testing.T, m *Manager) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	m.Run(ctx)
	t.Cleanup(func() {
		cancel()
		m.Close()
	})
}

func createWebhook(t *testing.T, m *Manager, url string) models.Webhook {
	t.Helper()
	webhook, err := m.Create(models.Webhook{
		Name:     "receiver " + url,
		URL:      url,
		Events:   []string{string(models.EventConversationCreated)},
		Secret:   "receiver-secret",
		IsActive: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	return webhook
}

// setup returns a started manager with one webhook pointing at receiver.
func setup(t *testing.T, receiver http.Handler, o managerOpts) (*Manager, models.Webhook, *sqlx.DB) {
	t.Helper()
	server := httptest.NewServer(receiver)
	t.Cleanup(server.Close)
	db := testutil.NewDB(t, "webhook_delivery")
	m := newManager(t, db, o)
	webhook := createWebhook(t, m, server.URL)
	start(t, m)
	return m, webhook, db
}

func deliveryStatus(t *testing.T, db *sqlx.DB) (string, int) {
	t.Helper()
	var row struct {
		Status   string `db:"status"`
		Attempts int    `db:"attempts"`
	}
	if err := db.Get(&row, `SELECT status, attempts FROM webhook_deliveries ORDER BY id LIMIT 1`); err != nil {
		t.Fatal(err)
	}
	return row.Status, row.Attempts
}

func waitForStatus(t *testing.T, db *sqlx.DB, want string) int {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		status, attempts := deliveryStatus(t, db)
		if status == want {
			return attempts
		}
		if time.Now().After(deadline) {
			t.Fatalf("delivery status = %s after %d attempts, want %s", status, attempts, want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestRetriedDeliveriesKeepTheirIdentityBodyAndSignature(t *testing.T) {
	receiver := newRecordingReceiver(http.StatusServiceUnavailable, http.StatusTooManyRequests, http.StatusOK)
	m, _, db := setup(t, receiver, managerOpts{maxRetries: 3})

	m.TriggerEvent(models.EventConversationCreated, map[string]any{"uuid": "c-1"})

	deliveries := receiver.waitFor(t, 3)
	first := deliveries[0]
	if first.deliveryID == "" || first.signature == "" {
		t.Fatalf("the first delivery lacks its id or signature: %+v", first)
	}
	if first.event != string(models.EventConversationCreated) {
		t.Fatalf("X-Libredesk-Event = %q", first.event)
	}
	for index, delivery := range deliveries {
		if delivery.deliveryID != first.deliveryID || delivery.body != first.body || delivery.signature != first.signature {
			t.Fatalf("attempt %d differs from the first one: %+v", index+1, delivery)
		}
		if want := []string{"1", "2", "3"}[index]; delivery.attempt != want {
			t.Fatalf("attempt header = %q, want %q", delivery.attempt, want)
		}
	}
	if attempts := waitForStatus(t, db, models.DeliveryStatusDelivered); attempts != 3 {
		t.Fatalf("stored attempts = %d, want 3", attempts)
	}
}

func TestEveryDeliveryGetsItsOwnIdentity(t *testing.T) {
	receiver := newRecordingReceiver()
	m, _, _ := setup(t, receiver, managerOpts{})

	m.TriggerEvent(models.EventConversationCreated, map[string]any{"uuid": "c-1"})
	m.TriggerEvent(models.EventConversationCreated, map[string]any{"uuid": "c-2"})

	deliveries := receiver.waitFor(t, 2)
	if deliveries[0].deliveryID == deliveries[1].deliveryID {
		t.Fatalf("two events share the delivery id %q", deliveries[0].deliveryID)
	}
}

func TestOnlyTransientFailuresAreRetried(t *testing.T) {
	receiver := newRecordingReceiver(http.StatusBadRequest)
	m, _, db := setup(t, receiver, managerOpts{maxRetries: 3})

	m.TriggerEvent(models.EventConversationCreated, map[string]any{"uuid": "c-1"})

	if attempts := waitForStatus(t, db, models.DeliveryStatusFailed); attempts != 1 {
		t.Fatalf("a 400 was attempted %d times, want 1", attempts)
	}
	if got := len(receiver.received()); got != 1 {
		t.Fatalf("receiver got %d requests, want 1", got)
	}
}

func TestUnreachableReceiversAreRetried(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	url := server.URL
	server.Close()
	db := testutil.NewDB(t, "webhook_delivery")
	m := newManager(t, db, managerOpts{maxRetries: 2})
	createWebhook(t, m, url)
	start(t, m)

	m.TriggerEvent(models.EventConversationCreated, map[string]any{"uuid": "c-1"})

	if attempts := waitForStatus(t, db, models.DeliveryStatusFailed); attempts != 3 {
		t.Fatalf("unreachable receiver attempted %d times, want 3", attempts)
	}
}

func TestDeliveryStopsAfterMaxRetries(t *testing.T) {
	receiver := newRecordingReceiver()
	receiver.fallback = http.StatusServiceUnavailable
	m, _, db := setup(t, receiver, managerOpts{maxRetries: 2})

	m.TriggerEvent(models.EventConversationCreated, map[string]any{"uuid": "c-1"})

	waitForStatus(t, db, models.DeliveryStatusFailed)
	time.Sleep(100 * time.Millisecond)
	if got := len(receiver.received()); got != 3 {
		t.Fatalf("receiver got %d requests, want 3 (first + 2 retries)", got)
	}
}

func TestTestDeliveriesAreNotStoredOrRetried(t *testing.T) {
	receiver := newRecordingReceiver(http.StatusServiceUnavailable)
	m, webhook, db := setup(t, receiver, managerOpts{maxRetries: 3})

	if err := m.SendTestWebhook(webhook.ID); err != nil {
		t.Fatal(err)
	}
	receiver.waitFor(t, 1)
	time.Sleep(100 * time.Millisecond)
	if got := len(receiver.received()); got != 1 {
		t.Fatalf("test webhook sent %d times, want 1", got)
	}
	var stored int
	db.Get(&stored, `SELECT COUNT(*) FROM webhook_deliveries`)
	if stored != 0 {
		t.Fatalf("test delivery was stored %d times", stored)
	}
}

func TestDeliveriesSurviveARestart(t *testing.T) {
	receiver := newRecordingReceiver()
	server := httptest.NewServer(receiver)
	defer server.Close()
	db := testutil.NewDB(t, "webhook_delivery")

	// Queued while nothing is running, as if the process died before sending.
	stopped := newManager(t, db, managerOpts{})
	createWebhook(t, stopped, server.URL)
	stopped.TriggerEvent(models.EventConversationCreated, map[string]any{"uuid": "c-1"})
	stopped.Close()
	if status, _ := deliveryStatus(t, db); status != models.DeliveryStatusPending {
		t.Fatalf("queued delivery status = %s, want pending", status)
	}

	start(t, newManager(t, db, managerOpts{}))
	receiver.waitFor(t, 1)
	waitForStatus(t, db, models.DeliveryStatusDelivered)
}

func TestAStaleLockIsReclaimed(t *testing.T) {
	receiver := newRecordingReceiver()
	m, _, db := setup(t, receiver, managerOpts{})
	// A claim whose instance crashed: locked, with its lock expired.
	m.TriggerEvent(models.EventConversationCreated, map[string]any{"uuid": "c-1"})
	receiver.waitFor(t, 1)
	waitForStatus(t, db, models.DeliveryStatusDelivered)
	db.MustExec(`UPDATE webhook_deliveries SET status = 'pending', locked_until = NOW() - INTERVAL '1 second'`)
	m.Wake()

	receiver.waitFor(t, 2)
}

func TestTwoInstancesNeverDeliverTheSameEventTwice(t *testing.T) {
	receiver := newRecordingReceiver()
	server := httptest.NewServer(receiver)
	defer server.Close()
	db := testutil.NewDB(t, "webhook_delivery")
	a := newManager(t, db, managerOpts{workers: 4})
	b := newManager(t, db, managerOpts{workers: 4})
	createWebhook(t, a, server.URL)
	start(t, a)
	start(t, b)

	const events = 60
	for i := 0; i < events; i++ {
		if i%2 == 0 {
			a.TriggerEvent(models.EventConversationCreated, map[string]any{"n": i})
		} else {
			b.TriggerEvent(models.EventConversationCreated, map[string]any{"n": i})
		}
	}
	receiver.waitFor(t, events)
	time.Sleep(200 * time.Millisecond)

	seen := map[string]bool{}
	for _, d := range receiver.received() {
		if seen[d.deliveryID] {
			t.Fatalf("delivery %s was sent twice", d.deliveryID)
		}
		seen[d.deliveryID] = true
	}
	if len(seen) != events {
		t.Fatalf("got %d distinct deliveries, want %d", len(seen), events)
	}
}

func TestARetryIsDroppedWhenTheWebhookWasEdited(t *testing.T) {
	oldReceiver := newRecordingReceiver(http.StatusServiceUnavailable, http.StatusOK)
	newReceiver := newRecordingReceiver()
	newServer := httptest.NewServer(newReceiver)
	defer newServer.Close()
	m, webhook, db := setup(t, oldReceiver, managerOpts{maxRetries: 2, retryBackoff: 300 * time.Millisecond})

	m.TriggerEvent(models.EventConversationCreated, map[string]any{"uuid": "c-1"})
	oldReceiver.waitFor(t, 1)
	webhook.URL = newServer.URL
	if _, err := m.Update(webhook.ID, webhook); err != nil {
		t.Fatal(err)
	}

	waitForStatus(t, db, models.DeliveryStatusCancelled)
	if got := len(oldReceiver.received()) + len(newReceiver.received()); got != 1 {
		t.Fatalf("received %d deliveries after the webhook was edited, want only the first one", got)
	}
}

func TestDeliveriesOfADisabledWebhookAreCancelled(t *testing.T) {
	receiver := newRecordingReceiver()
	server := httptest.NewServer(receiver)
	defer server.Close()
	db := testutil.NewDB(t, "webhook_delivery")
	m := newManager(t, db, managerOpts{})
	webhook := createWebhook(t, m, server.URL)
	m.TriggerEvent(models.EventConversationCreated, map[string]any{"uuid": "c-1"})
	if _, err := m.Toggle(webhook.ID); err != nil {
		t.Fatal(err)
	}
	start(t, m)

	waitForStatus(t, db, models.DeliveryStatusCancelled)
	if got := len(receiver.received()); got != 0 {
		t.Fatalf("disabled webhook received %d deliveries", got)
	}
}

func TestOnlySubscribedWebhooksGetAnEvent(t *testing.T) {
	receiver := newRecordingReceiver()
	m, _, db := setup(t, receiver, managerOpts{})

	m.TriggerEvent(models.EventMessageCreated, map[string]any{"uuid": "m-1"})

	var stored int
	if err := db.Get(&stored, `SELECT COUNT(*) FROM webhook_deliveries`); err != nil {
		t.Fatal(err)
	}
	if stored != 0 {
		t.Fatalf("an unsubscribed event made %d deliveries", stored)
	}
}

func TestATargetedDeliveryIgnoresSubscriptions(t *testing.T) {
	receiver := newRecordingReceiver()
	m, webhook, _ := setup(t, receiver, managerOpts{})

	m.TriggerWebhook(webhook.ID, "priority_escalated", map[string]any{"uuid": "c-1"})

	if d := receiver.waitFor(t, 1)[0]; d.event != "priority_escalated" {
		t.Fatalf("event header = %q", d.event)
	}
}

func TestAFailedDeliveryCanBeRetriedByHand(t *testing.T) {
	receiver := newRecordingReceiver(http.StatusBadRequest)
	m, webhook, db := setup(t, receiver, managerOpts{})

	m.TriggerEvent(models.EventConversationCreated, map[string]any{"uuid": "c-1"})
	waitForStatus(t, db, models.DeliveryStatusFailed)

	deliveries, total, err := m.GetDeliveries(webhook.ID, models.DeliveryStatusFailed, 1, 10)
	if err != nil || total != 1 || len(deliveries) != 1 {
		t.Fatalf("GetDeliveries = %d rows, total %d, err %v", len(deliveries), total, err)
	}
	if deliveries[0].LastStatusCode == nil || *deliveries[0].LastStatusCode != http.StatusBadRequest {
		t.Fatalf("last status code = %v, want 400", deliveries[0].LastStatusCode)
	}
	if err := m.RetryDelivery(webhook.ID, deliveries[0].ID); err != nil {
		t.Fatal(err)
	}
	receiver.waitFor(t, 2)
	waitForStatus(t, db, models.DeliveryStatusDelivered)

	if err := m.RetryDelivery(webhook.ID+1, deliveries[0].ID); err == nil {
		t.Fatal("retrying a delivery through another webhook succeeded")
	}
}

func TestOldFinishedDeliveriesAreDeleted(t *testing.T) {
	db := testutil.NewDB(t, "webhook_delivery")
	m := newManager(t, db, managerOpts{})
	createWebhook(t, m, "http://127.0.0.1:1")
	for i := 0; i < 3; i++ {
		m.TriggerEvent(models.EventConversationCreated, map[string]any{"n": i})
	}
	db.MustExec(`UPDATE webhook_deliveries SET status = 'delivered', updated_at = NOW() - INTERVAL '30 days' WHERE id IN (SELECT id FROM webhook_deliveries ORDER BY id LIMIT 2)`)

	m.DeleteOldDeliveries(context.Background())

	var left int
	db.Get(&left, `SELECT COUNT(*) FROM webhook_deliveries`)
	if left != 1 {
		t.Fatalf("%d deliveries left, want only the pending one", left)
	}
	counts, err := m.DeliveryCounts()
	if err != nil || counts["pending"] != 1 {
		t.Fatalf("DeliveryCounts = %v, %v", counts, err)
	}
}

func TestEventsAfterCloseAreKeptForTheNextStart(t *testing.T) {
	receiver := newRecordingReceiver()
	server := httptest.NewServer(receiver)
	defer server.Close()
	db := testutil.NewDB(t, "webhook_delivery")
	m := newManager(t, db, managerOpts{})
	createWebhook(t, m, server.URL)
	start(t, m)
	m.Close()
	m.TriggerEvent(models.EventConversationCreated, map[string]any{"uuid": "c-1"})
	time.Sleep(100 * time.Millisecond)
	if got := len(receiver.received()); got != 0 {
		t.Fatalf("a closed manager sent %d deliveries", got)
	}

	start(t, newManager(t, db, managerOpts{}))
	receiver.waitFor(t, 1)
}

func TestRetryDelayDoublesUpToTheCap(t *testing.T) {
	m := &Manager{retryBackoff: 5 * time.Second}
	for attempt, want := range map[int]time.Duration{1: 5 * time.Second, 2: 10 * time.Second, 3: 20 * time.Second, 12: maxRetryBackoff} {
		if got := m.retryDelay(attempt); got != want {
			t.Errorf("retryDelay(%d) = %s, want %s", attempt, got, want)
		}
	}
}

func TestRetryableStatuses(t *testing.T) {
	for code, want := range map[int]bool{200: false, 400: false, 404: false, 408: true, 425: true, 429: true, 500: true, 503: true} {
		if got := retryableStatus(code); got != want {
			t.Errorf("retryableStatus(%d) = %v, want %v", code, got, want)
		}
	}
}
