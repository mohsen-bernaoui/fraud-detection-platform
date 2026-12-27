// Command simulator plays the merchant: a steady stream of ordinary payments, and an attack
// now and then or on request. Every card in it is made up.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/google/uuid"

	"github.com/mohsen-bernaoui/fraud-detection-platform/services/internal/platform"
)

const (
	// Attacks that start by themselves, so the queue is not empty when nobody presses a button.
	attackEvery = 3 * time.Minute
	// An honest customer doing something unusual.
	oddityEvery = 2 * time.Minute
	// Pause between the payments of an attack, so they can be watched arriving.
	attackPace = 400 * time.Millisecond
)

var scenarios = []string{"card_testing", "stolen_abroad", "spending_spree"}

type simulator struct {
	url, key string
	client   *http.Client
	// One attack at a time, and the next one starts on other cards.
	attacking atomic.Bool
	nextCard  atomic.Int64
}

func (s *simulator) pay(ctx context.Context, p payment) error {
	body, err := json.Marshal(p)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, s.url+"/api/payments", bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("X-API-Key", s.key)
	request.Header.Set("Idempotency-Key", uuid.NewString())
	response, err := s.client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusCreated {
		return fmt.Errorf("payment refused: %s", response.Status)
	}
	return nil
}

// start runs a scenario in the background and reports false when one is already running.
func (s *simulator) start(ctx context.Context, scenario string) bool {
	if !s.attacking.CompareAndSwap(false, true) {
		return false
	}
	card := int(s.nextCard.Add(7))
	go func() {
		defer s.attacking.Store(false)
		random := rand.New(rand.NewPCG(uint64(card), uint64(time.Now().UnixNano())))
		for _, p := range attack(scenario, card, random) {
			if err := s.pay(ctx, p); err != nil {
				slog.Warn("attack payment failed", "scenario", scenario, "error", err)
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(attackPace):
			}
		}
	}()
	return true
}

func (s *simulator) traffic(ctx context.Context, perSecond float64) {
	// Seeded and positioned from the clock: a restart carries on round the cards instead of
	// paying the first ones the same amounts again, which would look like a burst.
	now := time.Now().Unix()
	random := rand.New(rand.NewPCG(1, uint64(now)))
	payments := time.NewTicker(time.Duration(float64(time.Second) / perSecond))
	attacks := time.NewTicker(attackEvery)
	oddities := time.NewTicker(oddityEvery)
	defer payments.Stop()
	defer attacks.Stop()
	defer oddities.Stop()
	failing, sent := false, int(now)
	for {
		select {
		case <-ctx.Done():
			return
		case <-attacks.C:
			s.start(ctx, scenarios[random.IntN(len(scenarios))])
		case <-oddities.C:
			if err := s.pay(ctx, unusual(random.IntN(everydayCards), random)); err != nil {
				slog.Warn("unusual payment failed", "error", err)
			}
		case <-payments.C:
			err := s.pay(ctx, usual(nth(sent), random))
			sent++
			// Say it once when the platform goes away, and once when it is back.
			if (err != nil) != failing {
				failing = err != nil
				slog.Info("payments reachable", "reachable", !failing, "error", err)
			}
		}
	}
}

func main() {
	platform.Logger("simulator")
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	perSecond, err := strconv.ParseFloat(platform.Env("PAYMENTS_PER_SECOND", "1"), 64)
	if err != nil || perSecond <= 0 || perSecond > 200 {
		slog.Error("PAYMENTS_PER_SECOND must be above 0 and at most 200")
		os.Exit(1)
	}
	s := &simulator{
		url:    platform.Env("PAYMENTS_URL", "http://localhost:8080"),
		key:    os.Getenv("API_KEY"),
		client: &http.Client{Timeout: 10 * time.Second},
	}
	s.nextCard.Store(rand.Int64N(attackCards))
	go s.traffic(ctx, perSecond)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc("POST /attacks/{scenario}", func(w http.ResponseWriter, r *http.Request) {
		scenario := r.PathValue("scenario")
		switch {
		case attack(scenario, 0, rand.New(rand.NewPCG(0, 0))) == nil:
			platform.WriteError(w, http.StatusNotFound, "no such scenario")
		case !s.start(ctx, scenario):
			platform.WriteError(w, http.StatusConflict, "an attack is already running")
		default:
			w.WriteHeader(http.StatusAccepted)
		}
	})
	if err := platform.Serve(ctx, platform.Env("HTTP_ADDR", ":8080"), mux); err != nil {
		slog.Error("simulator stopped", "error", err)
		os.Exit(1)
	}
}
