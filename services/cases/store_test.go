//go:build integration

// Against a real YugabyteDB and RabbitMQ: TEST_DATABASE_URL and TEST_AMQP_URL.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/mohsen-bernaoui/fraud-detection-platform/services/internal/events"
	"github.com/mohsen-bernaoui/fraud-detection-platform/services/internal/platform"
)

func setup(t *testing.T) (store, *platform.Publisher) {
	t.Helper()
	migrations, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	pool, err := platform.Database(context.Background(), os.Getenv("TEST_DATABASE_URL"), migrations)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	signIn, err := newAuth(pool, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := signIn.seed(context.Background(), "demo1234"); err != nil {
		t.Fatal(err)
	}
	publisher := platform.NewPublisher(os.Getenv("TEST_AMQP_URL"))
	return store{pool: pool, outbox: platform.NewOutbox(pool, publisher)}, publisher
}

func scored(action string) events.PaymentScored {
	return events.PaymentScored{
		PaymentID: uuid.NewString(), MerchantID: "shop", Category: "travel", CardToken: "tok_" + uuid.NewString(),
		CardLast4: "4242", DeviceID: "dev_1", Country: "TN", Amount: 1200, At: time.Now().UTC(), Action: action,
		Score: 50, Reasons: []events.Reason{{Rule: "velocity", Detail: "5 payments", Points: 45}},
	}
}

func count(t *testing.T, s store, query, id string) int {
	t.Helper()
	var n int
	if err := s.pool.QueryRow(context.Background(), query, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

const casesFor = "SELECT count(*) FROM cases WHERE payment_id = $1"

func TestRedeliveryMakesOneCaseAndApprovalsMakeNone(t *testing.T) {
	s, publisher := setup(t)
	handle := onScored(s, publisher)
	held, fine := scored("review"), scored("approve")
	for _, event := range []events.PaymentScored{held, held, held, fine} {
		body, _ := json.Marshal(event)
		if err := handle(context.Background(), body); err != nil {
			t.Fatal(err)
		}
	}
	if got := count(t, s, casesFor, held.PaymentID); got != 1 {
		t.Fatalf("%d cases for a message delivered three times", got)
	}
	if got := count(t, s, casesFor, fine.PaymentID); got != 0 {
		t.Fatalf("an approved payment opened %d cases", got)
	}
}

func TestModelEstimateIsKeptWhenThereIsOne(t *testing.T) {
	s, _ := setup(t)
	risk := int32(83)
	with, without := scored("review"), scored("review")
	with.ModelRisk = &risk
	for _, event := range []events.PaymentScored{with, without} {
		if _, err := s.record(context.Background(), event); err != nil {
			t.Fatal(err)
		}
	}
	found, _, err := s.find(context.Background(), with.PaymentID)
	if err != nil || found.ModelRisk == nil || *found.ModelRisk != 83 {
		t.Fatalf("got %v %v", found.ModelRisk, err)
	}
	found, _, err = s.find(context.Background(), without.PaymentID)
	if err != nil || found.ModelRisk != nil {
		t.Fatalf("an estimate appeared from nowhere: %v %v", found.ModelRisk, err)
	}
}

func TestTwoAnalystsCannotBothResolve(t *testing.T) {
	s, _ := setup(t)
	for range 5 {
		event := scored("decline")
		if _, err := s.record(context.Background(), event); err != nil {
			t.Fatal(err)
		}
		var wait sync.WaitGroup
		results := make([]error, 2)
		for i, verdict := range []string{"fraud", "legitimate"} {
			wait.Go(func() {
				results[i] = s.resolve(context.Background(), event.PaymentID, verdict, []string{"analyst", "admin"}[i], 1)
			})
		}
		wait.Wait()

		won, refused := 0, 0
		for _, err := range results {
			switch {
			case err == nil:
				won++
			case errors.Is(err, errResolved):
				refused++
			default:
				t.Fatal(err)
			}
		}
		sent := count(t, s, "SELECT count(*) FROM outbox WHERE payload->>'payment_id' = $1", event.PaymentID)
		if won != 1 || refused != 1 || sent != 1 {
			t.Fatalf("%d won, %d refused, %d events", won, refused, sent)
		}
	}
	if err := s.resolve(context.Background(), uuid.NewString(), "fraud", "analyst", 1); !errors.Is(err, errNoCase) {
		t.Fatalf("unknown case: %v", err)
	}
}

func TestAPoisonMessageIsSetAsideAndTheNextOneStillArrives(t *testing.T) {
	s, publisher := setup(t)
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

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	// Publishing declares the queues, so purge after the first publish.
	if err := publisher.Event(ctx, events.CaseResolvedKey+".none", nil, []byte("{}")); err != nil {
		t.Fatal(err)
	}
	for _, queue := range []string{platform.CasesQueue, platform.CasesQueue + ".dead"} {
		if _, err := channel.QueuePurge(queue, false); err != nil {
			t.Fatal(err)
		}
	}
	event := scored("review")
	good, _ := json.Marshal(event)
	for _, body := range [][]byte{[]byte("not json"), []byte(`{"payment_id":"../x"}`), good} {
		if err := publisher.Event(ctx, events.PaymentScoredKey, nil, body); err != nil {
			t.Fatal(err)
		}
	}
	go platform.Consume(ctx, url, platform.CasesQueue, onScored(s, publisher))

	for {
		dead, err := channel.QueueDeclarePassive(platform.CasesQueue+".dead", true, false, false, false, nil)
		if err != nil {
			t.Fatal(err)
		}
		if dead.Messages == 2 && count(t, s, casesFor, event.PaymentID) == 1 {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("%d dead letters, %d cases", dead.Messages, count(t, s, casesFor, event.PaymentID))
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// YugabyteDB keeps tables made by a transaction that rolled back, so a migration can stop with
// its tables there and nothing recorded. The next start has to finish it.
func TestAnInterruptedMigrationIsFinishedOnTheNextStart(t *testing.T) {
	migrations, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	url := os.Getenv("TEST_DATABASE_URL")
	pool, err := platform.Database(ctx, url, migrations)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, "DELETE FROM goose_db_version WHERE version_id > 0"); err != nil {
		t.Fatal(err)
	}
	again, err := platform.Database(ctx, url, migrations)
	if err != nil {
		t.Fatal(err)
	}
	again.Close()
}
