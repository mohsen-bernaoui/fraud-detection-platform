package platform

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	amqp "github.com/rabbitmq/amqp091-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

const (
	eventsExchange = "fraud.events"
	deadExchange   = "fraud.dlx"
	liveExchange   = "fraud.live"

	// CasesQueue receives every scored payment for the case service.
	CasesQueue = "cases.payment-scored"
)

// Work queues and the event each one receives. The Rust engine declares its own with the same
// arguments; RabbitMQ refuses a declaration that differs.
var workQueues = map[string]string{
	CasesQueue:           "payment.scored",
	"risk.case-resolved": "case.resolved",
}

// ErrPoison marks a message that will never succeed; it goes straight to the dead-letter queue.
var ErrPoison = errors.New("unreadable message")

// hopeless reports an error that would repeat for ever because the message itself is wrong:
// unreadable, or data the database refuses. Anything else is an outage, and waits.
func hopeless(err error) bool {
	var failure *pgconn.PgError
	return errors.Is(err, ErrPoison) ||
		errors.As(err, &failure) && (strings.HasPrefix(failure.Code, "22") || strings.HasPrefix(failure.Code, "23"))
}

// declare creates every exchange and queue, so nothing published is lost because a consumer
// has not started yet.
func declare(channel *amqp.Channel) error {
	for name, kind := range map[string]string{eventsExchange: "topic", deadExchange: "topic", liveExchange: "fanout"} {
		if err := channel.ExchangeDeclare(name, kind, true, false, false, false, nil); err != nil {
			return fmt.Errorf("exchange %s: %w", name, err)
		}
	}
	arguments := amqp.Table{
		"x-queue-type":           "quorum",
		"x-dead-letter-exchange": deadExchange,
		"x-delivery-limit":       int32(5),
	}
	for queue, key := range workQueues {
		if _, err := channel.QueueDeclare(queue, true, false, false, false, arguments); err != nil {
			return fmt.Errorf("queue %s: %w", queue, err)
		}
		if err := channel.QueueBind(queue, key, eventsExchange, false, nil); err != nil {
			return err
		}
		dead := queue + ".dead"
		if _, err := channel.QueueDeclare(dead, true, false, false, false, nil); err != nil {
			return fmt.Errorf("queue %s: %w", dead, err)
		}
		if err := channel.QueueBind(dead, key, deadExchange, false, nil); err != nil {
			return err
		}
	}
	return nil
}

func open(url string) (*amqp.Connection, *amqp.Channel, error) {
	connection, err := amqp.Dial(url)
	if err != nil {
		return nil, nil, err
	}
	channel, err := connection.Channel()
	if err == nil {
		err = declare(channel)
	}
	if err != nil {
		connection.Close()
		return nil, nil, err
	}
	return connection, channel, nil
}

// Publisher sends messages and waits for the broker to confirm each one.
type Publisher struct {
	url        string
	mu         sync.Mutex
	connection *amqp.Connection
	channel    *amqp.Channel
}

func NewPublisher(url string) *Publisher { return &Publisher{url: url} }

func (p *Publisher) connected() (*amqp.Channel, error) {
	if p.channel != nil && !p.channel.IsClosed() {
		return p.channel, nil
	}
	p.close()
	connection, channel, err := open(p.url)
	if err != nil {
		return nil, err
	}
	if err := channel.Confirm(false); err != nil {
		connection.Close()
		return nil, err
	}
	p.connection, p.channel = connection, channel
	return channel, nil
}

func (p *Publisher) close() {
	if p.connection != nil {
		p.connection.Close()
		p.connection, p.channel = nil, nil
	}
}

func (p *Publisher) send(ctx context.Context, exchange, key string, headers map[string]string, body []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	channel, err := p.connected()
	if err != nil {
		return err
	}
	table := amqp.Table{}
	for name, value := range headers {
		table[name] = value
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	confirmation, err := channel.PublishWithDeferredConfirmWithContext(ctx, exchange, key, false, false, amqp.Publishing{
		ContentType:  "application/json",
		DeliveryMode: amqp.Persistent,
		Headers:      table,
		Body:         body,
	})
	if err != nil {
		p.close()
		return err
	}
	confirmed, err := confirmation.WaitContext(ctx)
	if err != nil || !confirmed {
		p.close()
		return fmt.Errorf("broker did not confirm: %w", err)
	}
	return nil
}

// Event publishes to the durable event exchange.
func (p *Publisher) Event(ctx context.Context, key string, headers map[string]string, body []byte) error {
	return p.send(ctx, eventsExchange, key, headers, body)
}

// Live broadcasts to whoever is watching right now; nothing is kept for later.
func (p *Publisher) Live(ctx context.Context, body []byte) error {
	return p.send(ctx, liveExchange, "", nil, body)
}

// forever runs session again whenever it fails, until ctx ends.
func forever(ctx context.Context, what string, session func() error) {
	for ctx.Err() == nil {
		if err := session(); err != nil && ctx.Err() == nil {
			slog.Warn("broker connection lost, retrying", "consumer", what, "error", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
		}
	}
}

// Consume handles one message at a time from a work queue. A hopeless message is dead-lettered at
// once. Any other failure puts the message back until it works: RabbitMQ does not count that
// against the delivery limit, which only stops messages that keep crashing their consumer.
func Consume(ctx context.Context, url, queue string, handle func(context.Context, []byte) error) {
	forever(ctx, queue, func() error {
		connection, channel, err := open(url)
		if err != nil {
			return err
		}
		defer connection.Close()
		if err := channel.Qos(20, 0, false); err != nil {
			return err
		}
		deliveries, err := channel.ConsumeWithContext(ctx, queue, "", false, false, false, false, nil)
		if err != nil {
			return err
		}
		for delivery := range deliveries {
			headers := map[string]string{}
			for name, value := range delivery.Headers {
				if text, ok := value.(string); ok {
					headers[name] = text
				}
			}
			handling, span := otel.Tracer("platform").Start(Extract(ctx, headers), "process "+queue,
				trace.WithSpanKind(trace.SpanKindConsumer))
			err := handle(handling, delivery.Body)
			if err != nil {
				span.SetStatus(codes.Error, err.Error())
			}
			span.End()
			switch {
			case err == nil:
				err = delivery.Ack(false)
				if err != nil {
					return err
				}
			case hopeless(err):
				slog.Error("message dead-lettered", "queue", queue, "error", err)
				if err := delivery.Nack(false, false); err != nil {
					return err
				}
			default:
				slog.Warn("message will be retried", "queue", queue, "error", err)
				time.Sleep(time.Second)
				if err := delivery.Nack(false, true); err != nil {
					return err
				}
			}
		}
		return errors.New("deliveries ended")
	})
}

// Watch receives live broadcasts through a private queue that disappears with the connection.
func Watch(ctx context.Context, url string, handle func([]byte)) {
	forever(ctx, "live", func() error {
		connection, channel, err := open(url)
		if err != nil {
			return err
		}
		defer connection.Close()
		queue, err := channel.QueueDeclare("", false, true, true, false, nil)
		if err != nil {
			return err
		}
		if err := channel.QueueBind(queue.Name, "", liveExchange, false, nil); err != nil {
			return err
		}
		deliveries, err := channel.ConsumeWithContext(ctx, queue.Name, "", true, true, false, false, nil)
		if err != nil {
			return err
		}
		for delivery := range deliveries {
			handle(delivery.Body)
		}
		return errors.New("deliveries ended")
	})
}
