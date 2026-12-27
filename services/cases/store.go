package main

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mohsen-bernaoui/fraud-detection-platform/services/internal/events"
	"github.com/mohsen-bernaoui/fraud-detection-platform/services/internal/platform"
)

var (
	errNoCase   = errors.New("no such case")
	errResolved = errors.New("someone else resolved this case")
)

type store struct {
	pool   *pgxpool.Pool
	outbox *platform.Outbox
}

// payment is a scored payment as the console shows it. Status is empty when it needs no review.
type payment struct {
	ID         string          `json:"id"`
	MerchantID string          `json:"merchant_id"`
	Category   string          `json:"merchant_category"`
	CardToken  string          `json:"card_token"`
	CardLast4  string          `json:"card_last4"`
	DeviceID   string          `json:"device_id"`
	Country    string          `json:"country"`
	Amount     int64           `json:"amount_cents"`
	At         time.Time       `json:"at"`
	Action     string          `json:"action"`
	Score      int32           `json:"score"`
	Reasons    []events.Reason `json:"reasons"`
	ModelRisk  *int32          `json:"model_risk,omitempty"`
	Status     string          `json:"status,omitempty"`
	Version    int             `json:"version,omitempty"`
	ResolvedBy string          `json:"resolved_by,omitempty"`
	ResolvedAt *time.Time      `json:"resolved_at,omitempty"`
}

const selectPayment = `SELECT p.id, p.merchant_id, p.category, p.card_token, p.card_last4, p.device_id, p.country,
	p.amount_cents, p.at, p.action, p.score, p.reasons,
	coalesce(c.status, ''), coalesce(c.version, 0), coalesce(c.resolved_by, ''), c.resolved_at, p.model_risk
	FROM payments p LEFT JOIN cases c ON c.payment_id = p.id `

func scanPayment(row pgx.CollectableRow) (payment, error) {
	var (
		p       payment
		reasons []byte
	)
	err := row.Scan(&p.ID, &p.MerchantID, &p.Category, &p.CardToken, &p.CardLast4, &p.DeviceID, &p.Country,
		&p.Amount, &p.At, &p.Action, &p.Score, &reasons, &p.Status, &p.Version, &p.ResolvedBy, &p.ResolvedAt, &p.ModelRisk)
	if err != nil {
		return p, err
	}
	p.At = p.At.UTC()
	return p, json.Unmarshal(reasons, &p.Reasons)
}

func (s store) list(ctx context.Context, tail string, args ...any) ([]payment, error) {
	rows, err := s.pool.Query(ctx, selectPayment+tail, args...)
	if err != nil {
		return nil, err
	}
	found, err := pgx.CollectRows(rows, scanPayment)
	if found == nil {
		found = []payment{}
	}
	return found, err
}

// record stores a scored payment and opens a case when a person has to look. It reports whether
// the payment was new, because the broker can deliver the same message twice.
func (s store) record(ctx context.Context, e events.PaymentScored) (bool, error) {
	if e.Reasons == nil {
		e.Reasons = []events.Reason{}
	}
	reasons, err := json.Marshal(e.Reasons)
	if err != nil {
		return false, err
	}
	fresh := false
	err = platform.Transaction(ctx, s.pool, func(tx pgx.Tx) error {
		inserted, err := tx.Exec(ctx, `INSERT INTO payments
			(id, merchant_id, category, card_token, card_last4, device_id, country, amount_cents, at, action, score, reasons, model_risk)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13) ON CONFLICT (id) DO NOTHING`,
			e.PaymentID, e.MerchantID, e.Category, e.CardToken, e.CardLast4, e.DeviceID, e.Country,
			e.Amount, e.At, e.Action, e.Score, reasons, e.ModelRisk)
		if err != nil {
			return err
		}
		fresh = inserted.RowsAffected() == 1
		if fresh && e.Action != "approve" {
			_, err = tx.Exec(ctx, "INSERT INTO cases (payment_id) VALUES ($1) ON CONFLICT DO NOTHING", e.PaymentID)
		}
		return err
	})
	return fresh, err
}

// queue lists cases with one status: open ones riskiest first, finished ones newest first.
func (s store) queue(ctx context.Context, status string, limit int) ([]payment, int, error) {
	var total int
	if err := s.pool.QueryRow(ctx, "SELECT count(*) FROM cases WHERE status = $1", status).Scan(&total); err != nil {
		return nil, 0, err
	}
	order := "ORDER BY c.resolved_at DESC"
	if status == "open" {
		order = "ORDER BY p.score DESC, p.at DESC"
	}
	found, err := s.list(ctx, "WHERE c.status = $1 "+order+" LIMIT $2", status, limit)
	return found, total, err
}

func (s store) recent(ctx context.Context, limit int) ([]payment, error) {
	return s.list(ctx, "ORDER BY p.at DESC LIMIT $1", limit)
}

// find returns one payment and what else its card or device did lately.
func (s store) find(ctx context.Context, id string) (payment, []payment, error) {
	found, err := s.list(ctx, "WHERE p.id = $1", id)
	if err != nil {
		return payment{}, nil, err
	}
	if len(found) == 0 {
		return payment{}, nil, errNoCase
	}
	p := found[0]
	related, err := s.list(ctx, "WHERE (p.card_token = $1 OR p.device_id = $2) AND p.id <> $3 ORDER BY p.at DESC LIMIT 12",
		p.CardToken, p.DeviceID, p.ID)
	return p, related, err
}

// resolve records a verdict once. The version the analyst read has to still be current.
func (s store) resolve(ctx context.Context, id, verdict, analyst string, version int) error {
	err := platform.Transaction(ctx, s.pool, func(tx pgx.Tx) error {
		updated, err := tx.Exec(ctx, `UPDATE cases SET status = $2, resolved_by = $3, resolved_at = now(), version = version + 1
			WHERE payment_id = $1 AND status = 'open' AND version = $4`, id, verdict, analyst, version)
		if err != nil {
			return err
		}
		if updated.RowsAffected() == 0 {
			var exists bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM cases WHERE payment_id = $1)", id).Scan(&exists); err != nil {
				return err
			}
			if exists {
				return errResolved
			}
			return errNoCase
		}
		event := events.CaseResolved{PaymentID: id, Verdict: verdict, Analyst: analyst}
		if err := tx.QueryRow(ctx, "SELECT card_token, device_id FROM payments WHERE id = $1", id).
			Scan(&event.CardToken, &event.DeviceID); err != nil {
			return err
		}
		return s.outbox.Add(ctx, tx, events.CaseResolvedKey, event)
	})
	if err == nil {
		s.outbox.Wake()
	}
	return err
}

type minute struct {
	At       time.Time `json:"at"`
	Approved int       `json:"approved"`
	Held     int       `json:"held"`
	Declined int       `json:"declined"`
}

type overview struct {
	Minutes        []minute `json:"minutes"`
	Open           int      `json:"open"`
	ConfirmedFraud int      `json:"confirmed_fraud"`
}

// overview counts the last half hour minute by minute, including the minutes with nothing in them.
func (s store) overview(ctx context.Context, now time.Time) (overview, error) {
	const span = 30
	start := now.UTC().Truncate(time.Minute).Add(-(span - 1) * time.Minute)
	result := overview{Minutes: make([]minute, span)}
	for i := range result.Minutes {
		result.Minutes[i].At = start.Add(time.Duration(i) * time.Minute)
	}
	rows, err := s.pool.Query(ctx, `SELECT date_trunc('minute', at), action, count(*) FROM payments
		WHERE at >= $1 GROUP BY 1, 2`, start)
	if err != nil {
		return result, err
	}
	var (
		at     time.Time
		action string
		count  int
	)
	if _, err := pgx.ForEachRow(rows, []any{&at, &action, &count}, func() error {
		i := int(at.UTC().Sub(start) / time.Minute)
		if i < 0 || i >= span {
			return nil
		}
		switch action {
		case "approve":
			result.Minutes[i].Approved = count
		case "review":
			result.Minutes[i].Held = count
		case "decline":
			result.Minutes[i].Declined = count
		}
		return nil
	}); err != nil {
		return result, err
	}
	err = s.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE status = 'open'), count(*) FILTER (WHERE status = 'fraud')
		FROM cases`).Scan(&result.Open, &result.ConfirmedFraud)
	return result, err
}
