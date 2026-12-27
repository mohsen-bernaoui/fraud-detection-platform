package main

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mohsen-bernaoui/fraud-detection-platform/services/internal/events"
	"github.com/mohsen-bernaoui/fraud-detection-platform/services/internal/platform"
)

type record struct {
	input
	ID         string
	MerchantID string
	CreatedAt  time.Time
	Hash       []byte
	// Nil until the engine has answered.
	Decision *decision
}

type store struct {
	pool   *pgxpool.Pool
	outbox *platform.Outbox
}

// claim creates the payment for this idempotency key, or returns the one that already has it.
func (s store) claim(ctx context.Context, merchant, key string, hash []byte, in input) (record, error) {
	var found record
	err := platform.Transaction(ctx, s.pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO payments
			(id, merchant_id, idempotency_key, request_hash, card_token, card_last4, device_id, category, country, amount_cents, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
			ON CONFLICT (merchant_id, idempotency_key) DO NOTHING`,
			uuid.NewString(), merchant, key, hash, in.CardToken, in.CardLast4, in.DeviceID, in.Category, in.Country,
			in.Amount, time.Now().UTC().Truncate(time.Microsecond))
		if err != nil {
			return err
		}
		found, err = read(ctx, tx, "merchant_id = $1 AND idempotency_key = $2", merchant, key)
		return err
	})
	return found, err
}

func read(ctx context.Context, tx pgx.Tx, where string, args ...any) (record, error) {
	var (
		r       record
		action  *string
		score   *int32
		reasons []byte
	)
	err := tx.QueryRow(ctx, `SELECT id, merchant_id, created_at, request_hash, card_token, card_last4, device_id,
		category, country, amount_cents, action, score, reasons FROM payments WHERE `+where, args...).Scan(
		&r.ID, &r.MerchantID, &r.CreatedAt, &r.Hash, &r.CardToken, &r.CardLast4, &r.DeviceID,
		&r.Category, &r.Country, &r.Amount, &action, &score, &reasons)
	if err != nil || action == nil {
		return r, err
	}
	r.Decision = &decision{Action: *action, Score: *score}
	return r, json.Unmarshal(reasons, &r.Decision.Reasons)
}

// decide saves the answer and the event for it together. Only the first answer counts: a
// duplicate request that was scoring at the same time gets that one back.
func (s store) decide(ctx context.Context, p record, answer decision) (decision, error) {
	reasons, err := json.Marshal(answer.Reasons)
	if err != nil {
		return decision{}, err
	}
	final := answer
	err = platform.Transaction(ctx, s.pool, func(tx pgx.Tx) error {
		final = answer
		updated, err := tx.Exec(ctx,
			"UPDATE payments SET action = $2, score = $3, reasons = $4, model_risk = $5 WHERE id = $1 AND action IS NULL",
			p.ID, answer.Action, answer.Score, reasons, answer.ModelRisk)
		if err != nil {
			return err
		}
		if updated.RowsAffected() == 0 {
			first, err := read(ctx, tx, "id = $1", p.ID)
			if err == nil && first.Decision != nil {
				final = *first.Decision
			}
			return err
		}
		return s.outbox.Add(ctx, tx, events.PaymentScoredKey, events.PaymentScored{
			PaymentID:  p.ID,
			MerchantID: p.MerchantID,
			Category:   p.Category,
			CardToken:  p.CardToken,
			CardLast4:  p.CardLast4,
			DeviceID:   p.DeviceID,
			Country:    p.Country,
			Amount:     p.Amount,
			At:         p.CreatedAt,
			Action:     answer.Action,
			Score:      answer.Score,
			Reasons:    answer.Reasons,
			ModelRisk:  answer.ModelRisk,
		})
	})
	if err == nil {
		s.outbox.Wake()
	}
	return final, err
}
