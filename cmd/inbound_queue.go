package main

import (
	"context"
	"encoding/json"
	"time"

	"github.com/abhinavxd/libredesk/internal/streamqueue"
)

const (
	inboundStream      = "libredesk:inbound"
	inboundStreamGroup = "libredesk"
	inboundConsumer    = "inbound"

	// Longer than the slowest job (Telegram allows 3 minutes, media downloads included) so the
	// reclaimer never runs a job that is still in flight on another worker.
	inboundReclaimMinIdle = 10 * time.Minute

	inboundEnqueueTimeout = 5 * time.Second

	inboundKindMeta     = "meta"
	inboundKindTelegram = "telegram"
)

// inboundJob is a webhook delivery that passed its signature check, stored until processed.
// Body is the raw request body, parsed again by the worker.
type inboundJob struct {
	Kind    string          `json:"kind"`
	Channel string          `json:"channel,omitempty"`
	InboxID int             `json:"inbox_id"`
	Body    json.RawMessage `json:"body"`
}

// InboundQueue stores Messenger, Instagram and Telegram webhook deliveries in a Redis stream
// and processes them in the background. The webhook answers as soon as the delivery is stored,
// so a slow database or media download no longer makes the provider retry or give up, and a
// restart does not lose deliveries that were received but not yet processed.
type InboundQueue struct {
	queue *streamqueue.Queue
}

func newInboundQueue(app *App) (*InboundQueue, error) {
	q, err := streamqueue.New(streamqueue.Opts{
		Redis:        app.redis,
		Logger:       app.lo,
		Stream:       inboundStream,
		Group:        inboundStreamGroup,
		Consumer:     inboundConsumer,
		Handler:      handleInboundJob(app),
		ClaimMinIdle: inboundReclaimMinIdle,
	})
	if err != nil {
		return nil, err
	}
	return &InboundQueue{queue: q}, nil
}

// Run consumes the stream until Close is called.
func (q *InboundQueue) Run() { q.queue.Run() }

// Close stops the queue and waits for in-flight jobs. Unfinished jobs stay in Redis for the next start.
func (q *InboundQueue) Close() { q.queue.Close() }

// Enqueue durably stores a delivery. A nil error means it will be processed.
func (q *InboundQueue) Enqueue(job inboundJob) error {
	data, err := json.Marshal(job)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), inboundEnqueueTimeout)
	defer cancel()
	return q.queue.Enqueue(ctx, data)
}

// enqueueOrProcess stores the job in the queue. Without a queue (Redis was unavailable at
// start) the job runs right away, as before the queue existed.
func enqueueOrProcess(app *App, job inboundJob) error {
	if q := app.inboundQueue; q != nil {
		err := q.Enqueue(job)
		if err == nil {
			return nil
		}
		app.lo.Warn("error storing inbound delivery, processing it now", "kind", job.Kind, "inbox_id", job.InboxID, "error", err)
	}
	return processInboundJob(app.ctx, app, job)
}

// handleInboundJob drops jobs that cannot be decoded, and keeps the others pending until they succeed.
func handleInboundJob(app *App) streamqueue.Handler {
	return func(ctx context.Context, payload []byte) error {
		var job inboundJob
		if err := json.Unmarshal(payload, &job); err != nil {
			app.lo.Error("error decoding inbound job, dropping", "error", err)
			return nil
		}
		return processInboundJob(ctx, app, job)
	}
}

func processInboundJob(ctx context.Context, app *App, job inboundJob) error {
	switch job.Kind {
	case inboundKindMeta:
		ctx, cancel := context.WithTimeout(ctx, metaEventTimeout)
		defer cancel()
		return processMetaDelivery(ctx, app, job.Channel, job.InboxID, job.Body)
	case inboundKindTelegram:
		ctx, cancel := context.WithTimeout(ctx, telegramUpdateTimeout)
		defer cancel()
		return processTelegramDelivery(ctx, app, job.InboxID, job.Body)
	default:
		app.lo.Error("unknown inbound job kind, dropping", "kind", job.Kind)
		return nil
	}
}

func startInboundQueue(app *App) {
	q, err := newInboundQueue(app)
	if err != nil {
		app.lo.Error("error starting inbound queue, webhooks will be processed synchronously", "error", err)
		return
	}
	app.inboundQueue = q
	go q.Run()
	app.lo.Info("inbound webhook queue started", "stream", inboundStream)
}
