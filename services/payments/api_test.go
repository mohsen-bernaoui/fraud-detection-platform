//go:build integration

// Against a real YugabyteDB and RabbitMQ: TEST_DATABASE_URL and TEST_AMQP_URL.
package main

import (
	"context"
	"encoding/json"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/mohsen-bernaoui/fraud-detection-platform/services/internal/platform"
	riskpb "github.com/mohsen-bernaoui/fraud-detection-platform/services/internal/riskpb/risk/v1"
)

type fakeEngine struct {
	riskpb.UnimplementedRiskEngineServer
	calls atomic.Int32
}

func (f *fakeEngine) Score(context.Context, *riskpb.ScoreRequest) (*riskpb.ScoreResponse, error) {
	f.calls.Add(1)
	return &riskpb.ScoreResponse{Action: riskpb.Action_ACTION_APPROVE}, nil
}

func engineAt(t *testing.T, address string) riskpb.RiskEngineClient {
	t.Helper()
	connection, err := grpc.NewClient(address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { connection.Close() })
	return riskpb.NewRiskEngineClient(connection)
}

func startEngine(t *testing.T) (*fakeEngine, riskpb.RiskEngineClient) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeEngine{}
	server := grpc.NewServer()
	riskpb.RegisterRiskEngineServer(server, fake)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	return fake, engineAt(t, listener.Addr().String())
}

func setup(t *testing.T, engine riskpb.RiskEngineClient) api {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Fatal("TEST_DATABASE_URL is not set")
	}
	migrations, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	pool, err := platform.Database(context.Background(), url, migrations)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	keys, err := parseKeys("shop:test-key-123")
	if err != nil {
		t.Fatal(err)
	}
	outbox := platform.NewOutbox(pool, platform.NewPublisher(os.Getenv("TEST_AMQP_URL")))
	return api{store: store{pool: pool, outbox: outbox}, engine: engine, keys: keys}
}

const body = `{"card_token":"tok_1","card_last4":"4242","device_id":"dev_1","merchant_category":"travel","country":"TN","amount_cents":2500}`

func post(a api, apiKey, idempotencyKey, payment string) (int, response) {
	request := httptest.NewRequest(http.MethodPost, "/api/payments", strings.NewReader(payment))
	request.Header.Set("X-API-Key", apiKey)
	request.Header.Set("Idempotency-Key", idempotencyKey)
	recorder := httptest.NewRecorder()
	a.routes().ServeHTTP(recorder, request)
	var got response
	_ = json.Unmarshal(recorder.Body.Bytes(), &got)
	return recorder.Code, got
}

func waiting(t *testing.T, a api, paymentID string) int {
	t.Helper()
	var count int
	err := a.store.pool.QueryRow(context.Background(),
		"SELECT count(*) FROM outbox WHERE payload->>'payment_id' = $1", paymentID).Scan(&count)
	if err != nil {
		t.Fatal(err)
	}
	return count
}

func TestRefusals(t *testing.T) {
	_, engine := startEngine(t)
	a := setup(t, engine)
	for name, c := range map[string]struct {
		apiKey, idempotencyKey, body string
		want                         int
	}{
		"no api key":     {"", "k1", body, 401},
		"wrong api key":  {"test-key-124", "k1", body, 401},
		"no idempotency": {"test-key-123", "", body, 400},
		"unknown field":  {"test-key-123", "k1", `{"card_number":"4111111111111111"}`, 400},
		"two objects":    {"test-key-123", "k1", body + body, 400},
		"not json":       {"test-key-123", "k1", "amount=1", 400},
		"too large":      {"test-key-123", "k1", `{"card_token":"` + strings.Repeat("a", 20_000) + `"}`, 400},
	} {
		if status, _ := post(a, c.apiKey, c.idempotencyKey, c.body); status != c.want {
			t.Errorf("%s: got %d, want %d", name, status, c.want)
		}
	}
}

func TestSameKeyIsOnePayment(t *testing.T) {
	fake, engine := startEngine(t)
	a := setup(t, engine)
	key := uuid.NewString()

	firstStatus, first := post(a, "test-key-123", key, body)
	againStatus, again := post(a, "test-key-123", key, body)

	if firstStatus != 201 || againStatus != 200 || first.PaymentID != again.PaymentID {
		t.Fatalf("got %d %s then %d %s", firstStatus, first.PaymentID, againStatus, again.PaymentID)
	}
	if fake.calls.Load() != 1 || waiting(t, a, first.PaymentID) != 1 {
		t.Fatalf("engine called %d times, %d events", fake.calls.Load(), waiting(t, a, first.PaymentID))
	}
	other := strings.Replace(body, "2500", "999999", 1)
	if status, _ := post(a, "test-key-123", key, other); status != 422 {
		t.Fatalf("a reused key with another amount got %d", status)
	}
}

func TestDuplicatesArrivingTogether(t *testing.T) {
	_, engine := startEngine(t)
	a := setup(t, engine)
	key := uuid.NewString()

	var wait sync.WaitGroup
	ids := make(chan string, 12)
	for range 12 {
		wait.Go(func() {
			status, got := post(a, "test-key-123", key, body)
			if status != 200 && status != 201 {
				t.Errorf("status %d", status)
			}
			ids <- got.PaymentID
		})
	}
	wait.Wait()
	close(ids)

	seen := map[string]bool{}
	for id := range ids {
		seen[id] = true
	}
	if len(seen) != 1 {
		t.Fatalf("%d different payments for one key", len(seen))
	}
	for id := range seen {
		if waiting(t, a, id) != 1 {
			t.Fatalf("%d events for one payment", waiting(t, a, id))
		}
	}
}

type opinionated struct {
	riskpb.UnimplementedRiskEngineServer
}

func (opinionated) Score(context.Context, *riskpb.ScoreRequest) (*riskpb.ScoreResponse, error) {
	risk := int32(83)
	return &riskpb.ScoreResponse{Action: riskpb.Action_ACTION_APPROVE, ModelRisk: &risk}, nil
}

// The model's estimate is for analysts: it travels with the event and never reaches the merchant.
func TestModelEstimateGoesToAnalystsOnly(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	riskpb.RegisterRiskEngineServer(server, opinionated{})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	a := setup(t, engineAt(t, listener.Addr().String()))

	request := httptest.NewRequest(http.MethodPost, "/api/payments", strings.NewReader(body))
	request.Header.Set("X-API-Key", "test-key-123")
	request.Header.Set("Idempotency-Key", uuid.NewString())
	recorder := httptest.NewRecorder()
	a.routes().ServeHTTP(recorder, request)
	var got response
	if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil || got.Action != "approve" {
		t.Fatalf("got %s %v", recorder.Body, err)
	}
	if strings.Contains(recorder.Body.String(), "model_risk") {
		t.Fatalf("the merchant was told the model's estimate: %s", recorder.Body)
	}

	var sent *int32
	err = a.store.pool.QueryRow(context.Background(),
		"SELECT (payload->>'model_risk')::int FROM outbox WHERE payload->>'payment_id' = $1", got.PaymentID).Scan(&sent)
	if err != nil || sent == nil || *sent != 83 {
		t.Fatalf("the event carries %v %v", sent, err)
	}
}

func TestEngineDownHoldsThePayment(t *testing.T) {
	a := setup(t, engineAt(t, "127.0.0.1:1"))
	status, got := post(a, "test-key-123", uuid.NewString(), body)
	if status != 201 || got.Action != "review" || len(got.Reasons) != 1 || got.Reasons[0].Rule != "engine_unavailable" {
		t.Fatalf("got %d %+v", status, got)
	}
}

func TestBrokerDownKeepsTheEvent(t *testing.T) {
	_, engine := startEngine(t)
	a := setup(t, engine)
	_, got := post(a, "test-key-123", uuid.NewString(), body)

	down := platform.NewOutbox(a.store.pool, platform.NewPublisher("amqp://nobody:nothing@127.0.0.1:1/"))
	if err := down.Flush(context.Background()); err == nil {
		t.Fatal("publishing to nothing succeeded")
	}
	if waiting(t, a, got.PaymentID) != 1 {
		t.Fatal("the event was lost")
	}
	up := platform.NewOutbox(a.store.pool, platform.NewPublisher(os.Getenv("TEST_AMQP_URL")))
	// One flush takes 200; drain whatever earlier tests left.
	for range 20 {
		if err := up.Flush(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if waiting(t, a, got.PaymentID) != 0 {
		t.Fatal("the event was not published")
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
