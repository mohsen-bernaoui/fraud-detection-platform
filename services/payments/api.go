package main

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/mohsen-bernaoui/fraud-detection-platform/services/internal/platform"
	riskpb "github.com/mohsen-bernaoui/fraud-detection-platform/services/internal/riskpb/risk/v1"
)

type api struct {
	store  store
	engine riskpb.RiskEngineClient
	// SHA-256 of each API key, by merchant id.
	keys map[string][32]byte
}

type response struct {
	PaymentID string `json:"payment_id"`
	decision
}

// parseKeys reads "merchant:key,merchant:key".
func parseKeys(list string) (map[string][32]byte, error) {
	keys := map[string][32]byte{}
	for _, pair := range strings.Split(list, ",") {
		merchant, key, found := strings.Cut(strings.TrimSpace(pair), ":")
		if !found || merchant == "" || len(key) < 8 {
			return nil, errors.New("API_KEYS must be merchant:key pairs with keys of 8 characters or more")
		}
		keys[merchant] = sha256.Sum256([]byte(key))
	}
	return keys, nil
}

func (a api) merchant(key string) (string, bool) {
	given := sha256.Sum256([]byte(key))
	found := ""
	for merchant, expected := range a.keys {
		if subtle.ConstantTimeCompare(given[:], expected[:]) == 1 {
			found = merchant
		}
	}
	return found, found != ""
}

func (a api) routes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc("POST /api/payments", a.create)
	return mux
}

func (a api) create(w http.ResponseWriter, r *http.Request) {
	merchant, ok := a.merchant(r.Header.Get("X-API-Key"))
	if !ok {
		platform.WriteError(w, http.StatusUnauthorized, "a valid X-API-Key header is required")
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if !identifier.MatchString(key) {
		platform.WriteError(w, http.StatusBadRequest, "Idempotency-Key must be 1 to 64 letters, digits, - or _")
		return
	}
	var in input
	if err := platform.ReadJSON(w, r, &in); err != nil {
		platform.WriteError(w, http.StatusBadRequest, "the body must be one JSON payment with known fields")
		return
	}
	if err := in.validate(); err != nil {
		platform.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	canonical, err := json.Marshal(in)
	if err != nil {
		platform.Fail(w, r, err)
		return
	}
	hash := sha256.Sum256(canonical)

	payment, err := a.store.claim(r.Context(), merchant, key, hash[:], in)
	if err != nil {
		platform.Fail(w, r, err)
		return
	}
	if !bytes.Equal(payment.Hash, hash[:]) {
		platform.WriteError(w, http.StatusUnprocessableEntity, "this Idempotency-Key was used for a different payment")
		return
	}
	if payment.Decision != nil {
		platform.WriteJSON(w, http.StatusOK, response{payment.ID, *payment.Decision})
		return
	}
	// Either new, or left unanswered by a crash: score it. The engine answers a repeat the same way.
	answer, err := a.store.decide(r.Context(), payment, score(r.Context(), a.engine, payment))
	if err != nil {
		platform.Fail(w, r, err)
		return
	}
	platform.WriteJSON(w, http.StatusCreated, response{payment.ID, answer})
}
