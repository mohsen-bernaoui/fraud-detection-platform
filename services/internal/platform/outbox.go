package platform

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"
)

// Outbox stores an event in the same transaction as the change it describes, and publishes it
// afterwards. A broker outage delays events; it cannot lose them. A crash between publishing and
// deleting sends one twice, so consumers ignore repeats.
//
// The table is: outbox(id bigint identity, routing_key text, payload jsonb, headers jsonb).
type Outbox struct {
	pool      *pgxpool.Pool
	publisher *Publisher
	wake      chan struct{}
}

func NewOutbox(pool *pgxpool.Pool, publisher *Publisher) *Outbox {
	return &Outbox{pool: pool, publisher: publisher, wake: make(chan struct{}, 1)}
}

// Add stores the event inside the caller's transaction. Call Wake after committing.
func (o *Outbox) Add(ctx context.Context, tx pgx.Tx, key string, event any) error {
	payload, err := json.Marshal(event)
	if err != nil {
		return err
	}
	headers, err := json.Marshal(Inject(ctx))
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "INSERT INTO outbox (routing_key, payload, headers) VALUES ($1, $2, $3)",
		key, payload, headers)
	return err
}

// Wake asks the relay to publish now instead of at its next tick.
func (o *Outbox) Wake() {
	select {
	case o.wake <- struct{}{}:
	default:
	}
}

// Run relays events until ctx ends.
func (o *Outbox) Run(ctx context.Context) {
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-o.wake:
		case <-tick.C:
		}
		if err := o.Flush(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("events are waiting for the broker", "error", err)
			time.Sleep(time.Second)
		}
	}
}

type pending struct {
	ID      int64
	Key     string
	Payload []byte
	Headers []byte
}

// Flush publishes what is waiting, oldest first, and stops at the first failure.
func (o *Outbox) Flush(ctx context.Context) error {
	rows, err := o.pool.Query(ctx, "SELECT id, routing_key, payload, headers FROM outbox ORDER BY id LIMIT 200")
	if err != nil {
		return err
	}
	waiting, err := pgx.CollectRows(rows, pgx.RowToStructByPos[pending])
	if err != nil {
		return err
	}
	for _, event := range waiting {
		headers := map[string]string{}
		if err := json.Unmarshal(event.Headers, &headers); err != nil {
			return err
		}
		// A span for the publish, as a child of the request that stored the event.
		traced, span := otel.Tracer("outbox").Start(Extract(ctx, headers), "publish "+event.Key,
			trace.WithSpanKind(trace.SpanKindProducer))
		err := o.publisher.Event(traced, event.Key, Inject(traced), event.Payload)
		span.End()
		if err != nil {
			return err
		}
		if _, err := o.pool.Exec(ctx, "DELETE FROM outbox WHERE id = $1", event.ID); err != nil {
			return err
		}
	}
	return nil
}
