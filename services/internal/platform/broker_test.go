//go:build integration

// Against a real RabbitMQ: TEST_AMQP_URL.
package platform

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	amqp "github.com/rabbitmq/amqp091-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

// run publishes one message to the case queue, consumes it with handle and reports how many
// messages ended up in the dead-letter queue.
func run(t *testing.T, headers map[string]string, handle func(context.Context, []byte) error, done <-chan struct{}) int {
	t.Helper()
	url := os.Getenv("TEST_AMQP_URL")
	connection, err := amqp.Dial(url)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	channel, err := connection.Channel()
	if err != nil {
		t.Fatal(err)
	}
	if err := declare(channel); err != nil {
		t.Fatal(err)
	}
	for _, queue := range []string{CasesQueue, CasesQueue + ".dead"} {
		if _, err := channel.QueuePurge(queue, false); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := NewPublisher(url).Event(ctx, "payment.scored", headers, []byte("{}")); err != nil {
		t.Fatal(err)
	}
	stopped := make(chan struct{})
	consuming, stop := context.WithCancel(ctx)
	go func() { Consume(consuming, url, CasesQueue, handle); close(stopped) }()
	select {
	case <-done:
	case <-ctx.Done():
	}
	time.Sleep(time.Second) // let the acknowledgement or dead-letter arrive
	stop()
	<-stopped
	dead, err := channel.QueueDeclarePassive(CasesQueue+".dead", true, false, false, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	return dead.Messages
}

func TestAnOutageDoesNotThrowMessagesAway(t *testing.T) {
	tries, done := 0, make(chan struct{})
	dead := run(t, nil, func(context.Context, []byte) error {
		tries++
		if tries <= 8 {
			return errors.New("dial tcp: connection refused")
		}
		close(done)
		return nil
	}, done)
	if tries != 9 || dead != 0 {
		t.Fatalf("handled after %d tries, %d dead-lettered", tries, dead)
	}
}

func TestAMessageTheDatabaseCanNeverStoreIsSetAside(t *testing.T) {
	tries, done := 0, make(chan struct{})
	dead := run(t, nil, func(context.Context, []byte) error {
		tries++
		if tries == 1 {
			defer close(done)
		}
		return &pgconn.PgError{Code: "23514", Message: "violates check constraint"}
	}, done)
	if tries != 1 || dead != 1 {
		t.Fatalf("%d tries, %d dead-lettered", tries, dead)
	}
}

func TestHandlingAMessageContinuesItsTrace(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder)))
	otel.SetTextMapPropagator(propagation.TraceContext{})
	const id = "0af7651916cd43dd8448eb211c80319c"
	done := make(chan struct{})
	run(t, map[string]string{"traceparent": "00-" + id + "-b7ad6b7169203331-01"}, func(context.Context, []byte) error {
		close(done)
		return nil
	}, done)
	for _, span := range recorder.Ended() {
		if span.Name() == "process "+CasesQueue && span.SpanKind() == trace.SpanKindConsumer && span.SpanContext().TraceID().String() == id {
			return
		}
	}
	t.Fatalf("no consumer span in trace %s, got %d spans", id, len(recorder.Ended()))
}
