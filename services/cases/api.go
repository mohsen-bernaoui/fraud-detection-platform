package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/mohsen-bernaoui/fraud-detection-platform/services/internal/platform"
	riskpb "github.com/mohsen-bernaoui/fraud-detection-platform/services/internal/riskpb/risk/v1"
)

var (
	identifier = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	statuses   = []string{"open", "fraud", "legitimate"}
	scenarios  = []string{"card_testing", "stolen_abroad", "spending_spree"}
)

var (
	writeJSON  = platform.WriteJSON
	writeError = platform.WriteError
)

type api struct {
	auth      auth
	store     store
	hub       *hub
	engine    riskpb.RiskEngineClient
	simulator string
}

type ruleBody struct {
	Threshold int64 `json:"threshold"`
	Points    int32 `json:"points"`
	Enabled   bool  `json:"enabled"`
	Version   int32 `json:"version"`
}

type rule struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Description    string `json:"description"`
	ThresholdLabel string `json:"threshold_label"`
	ruleBody
}

type outcome struct {
	Approved      int32 `json:"approved"`
	Held          int32 `json:"held"`
	Declined      int32 `json:"declined"`
	FraudsCaught  int32 `json:"frauds_caught"`
	HonestFlagged int32 `json:"honest_flagged"`
}

func toRule(r *riskpb.Rule) rule {
	return rule{r.Id, r.Name, r.Description, r.ThresholdLabel,
		ruleBody{r.Threshold, r.Points, r.Enabled, r.Version}}
}

func toOutcome(o *riskpb.Outcome) outcome {
	return outcome{o.GetApproved(), o.GetHeld(), o.GetDeclined(), o.GetFraudsCaught(), o.GetHonestFlagged()}
}

func (a api) routes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc("POST /api/auth/login", a.login)
	mux.HandleFunc("GET /api/live", a.auth.require("", a.hub.stream))
	mux.HandleFunc("GET /api/activity", a.auth.require("", a.activity))
	mux.HandleFunc("GET /api/overview", a.auth.require("", a.summary))
	mux.HandleFunc("GET /api/cases", a.auth.require("", a.queue))
	mux.HandleFunc("GET /api/cases/{id}", a.auth.require("", a.detail))
	mux.HandleFunc("POST /api/cases/{id}/resolve", a.auth.require("", a.resolve))
	mux.HandleFunc("GET /api/rules", a.auth.require("", a.rules))
	mux.HandleFunc("PUT /api/rules/{id}", a.auth.require("admin", a.updateRule))
	mux.HandleFunc("POST /api/rules/{id}/what-if", a.auth.require("", a.whatIf))
	mux.HandleFunc("POST /api/demo/{scenario}", a.auth.require("", a.attack))
	return mux
}

func (a api) login(w http.ResponseWriter, r *http.Request) {
	var body struct{ Username, Password string }
	if err := platform.ReadJSON(w, r, &body); err != nil || !identifier.MatchString(body.Username) ||
		body.Password == "" || len(body.Password) > 72 {
		writeError(w, http.StatusBadRequest, "enter a username and a password")
		return
	}
	u, token, err := a.auth.signIn(r.Context(), body.Username, body.Password)
	switch {
	case errors.Is(err, errBadCredentials):
		writeError(w, http.StatusUnauthorized, err.Error())
	case err != nil:
		platform.Fail(w, r, err)
	default:
		writeJSON(w, http.StatusOK, map[string]string{"token": token, "username": u.Name, "role": u.Role})
	}
}

// limit reads ?limit=, between 1 and 200.
func limit(r *http.Request) int {
	n, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil {
		return 50
	}
	return min(max(n, 1), 200)
}

func (a api) activity(w http.ResponseWriter, r *http.Request, _ user) {
	found, err := a.store.recent(r.Context(), limit(r))
	if err != nil {
		platform.Fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, found)
}

func (a api) summary(w http.ResponseWriter, r *http.Request, _ user) {
	result, err := a.store.overview(r.Context(), time.Now())
	if err != nil {
		platform.Fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a api) queue(w http.ResponseWriter, r *http.Request, _ user) {
	wanted := r.URL.Query().Get("status")
	if wanted == "" {
		wanted = "open"
	}
	if !slices.Contains(statuses, wanted) {
		writeError(w, http.StatusBadRequest, "status must be open, fraud or legitimate")
		return
	}
	found, total, err := a.store.queue(r.Context(), wanted, limit(r))
	if err != nil {
		platform.Fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": found, "total": total})
}

// caseID rejects anything that is not an id before it reaches the database.
func caseID(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := r.PathValue("id")
	if !identifier.MatchString(id) {
		writeError(w, http.StatusNotFound, errNoCase.Error())
		return "", false
	}
	return id, true
}

func (a api) detail(w http.ResponseWriter, r *http.Request, _ user) {
	id, ok := caseID(w, r)
	if !ok {
		return
	}
	p, related, err := a.store.find(r.Context(), id)
	switch {
	case errors.Is(err, errNoCase):
		writeError(w, http.StatusNotFound, err.Error())
	case err != nil:
		platform.Fail(w, r, err)
	default:
		writeJSON(w, http.StatusOK, map[string]any{"payment": p, "related": related})
	}
}

func (a api) resolve(w http.ResponseWriter, r *http.Request, u user) {
	id, ok := caseID(w, r)
	if !ok {
		return
	}
	var body struct {
		Verdict string
		Version int
	}
	if err := platform.ReadJSON(w, r, &body); err != nil || (body.Verdict != "fraud" && body.Verdict != "legitimate") {
		writeError(w, http.StatusBadRequest, "verdict must be fraud or legitimate, with the case version")
		return
	}
	err := a.store.resolve(r.Context(), id, body.Verdict, u.Name, body.Version)
	switch {
	case errors.Is(err, errNoCase):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, errResolved):
		writeError(w, http.StatusConflict, err.Error())
	case err != nil:
		platform.Fail(w, r, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// engineFailed turns the engine's gRPC status into the matching HTTP one.
func engineFailed(w http.ResponseWriter, r *http.Request, err error) {
	switch status.Code(err) {
	case codes.InvalidArgument:
		writeError(w, http.StatusBadRequest, status.Convert(err).Message())
	case codes.NotFound:
		writeError(w, http.StatusNotFound, "unknown rule")
	case codes.Aborted:
		writeError(w, http.StatusConflict, "someone else changed this rule, reload it")
	default:
		slog.ErrorContext(r.Context(), "engine call failed", "error", err)
		writeError(w, http.StatusServiceUnavailable, "the risk engine is not answering")
	}
}

func within(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), 8*time.Second)
}

func (a api) rules(w http.ResponseWriter, r *http.Request, _ user) {
	ctx, cancel := within(r)
	defer cancel()
	answer, err := a.engine.ListRules(ctx, &riskpb.ListRulesRequest{})
	if err != nil {
		engineFailed(w, r, err)
		return
	}
	rules := []rule{}
	for _, found := range answer.Rules {
		rules = append(rules, toRule(found))
	}
	writeJSON(w, http.StatusOK, rules)
}

func readRule(w http.ResponseWriter, r *http.Request) (string, ruleBody, bool) {
	var body ruleBody
	id := r.PathValue("id")
	if !identifier.MatchString(id) {
		writeError(w, http.StatusNotFound, "unknown rule")
		return "", body, false
	}
	if err := platform.ReadJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "send threshold, points and enabled")
		return "", body, false
	}
	return id, body, true
}

func (a api) updateRule(w http.ResponseWriter, r *http.Request, u user) {
	id, body, ok := readRule(w, r)
	if !ok {
		return
	}
	ctx, cancel := within(r)
	defer cancel()
	updated, err := a.engine.UpdateRule(ctx, &riskpb.UpdateRuleRequest{
		Id: id, Threshold: body.Threshold, Points: body.Points, Enabled: body.Enabled, Version: body.Version,
	})
	if err != nil {
		engineFailed(w, r, err)
		return
	}
	slog.InfoContext(ctx, "rule changed", "rule", id, "by", u.Name,
		"threshold", body.Threshold, "points", body.Points, "enabled", body.Enabled)
	writeJSON(w, http.StatusOK, toRule(updated))
}

func (a api) whatIf(w http.ResponseWriter, r *http.Request, _ user) {
	id, body, ok := readRule(w, r)
	if !ok {
		return
	}
	ctx, cancel := within(r)
	defer cancel()
	answer, err := a.engine.WhatIf(ctx, &riskpb.WhatIfRequest{
		Id: id, Threshold: body.Threshold, Points: body.Points, Enabled: body.Enabled,
	})
	if err != nil {
		engineFailed(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sample":       answer.Sample,
		"frauds_total": answer.FraudsTotal,
		"current":      toOutcome(answer.Current),
		"proposed":     toOutcome(answer.Proposed),
	})
}

// attack asks the simulator to misbehave. It only ever sends made-up payments to our own API.
func (a api) attack(w http.ResponseWriter, r *http.Request, u user) {
	scenario := r.PathValue("scenario")
	if !slices.Contains(scenarios, scenario) {
		writeError(w, http.StatusNotFound, "no such scenario")
		return
	}
	ctx, cancel := within(r)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, a.simulator+"/attacks/"+scenario, nil)
	if err != nil {
		platform.Fail(w, r, err)
		return
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		slog.ErrorContext(ctx, "simulator not reachable", "error", err)
		writeError(w, http.StatusServiceUnavailable, "the simulator is not running")
		return
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusAccepted {
		writeError(w, http.StatusConflict, "an attack is already running")
		return
	}
	slog.InfoContext(ctx, "attack started", "scenario", scenario, "by", u.Name)
	w.WriteHeader(http.StatusAccepted)
}
