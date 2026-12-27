package main

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/mohsen-bernaoui/fraud-detection-platform/services/internal/events"
	riskpb "github.com/mohsen-bernaoui/fraud-detection-platform/services/internal/riskpb/risk/v1"
)

type decision struct {
	Action  string          `json:"action"`
	Score   int32           `json:"score"`
	Reasons []events.Reason `json:"reasons"`
	// The model's advisory estimate. It goes to analysts through the event, never to the merchant.
	ModelRisk *int32 `json:"-"`
}

// score asks the engine. When it cannot answer the payment is held for a person; a payment is
// never approved just because nobody checked it.
func score(ctx context.Context, engine riskpb.RiskEngineClient, p record) decision {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	answer, err := engine.Score(ctx, &riskpb.ScoreRequest{
		PaymentId:        p.ID,
		CardToken:        p.CardToken,
		DeviceId:         p.DeviceID,
		MerchantCategory: p.Category,
		Country:          p.Country,
		AmountCents:      p.Amount,
		At:               timestamppb.New(p.CreatedAt),
	})
	if err != nil || answer.Action == riskpb.Action_ACTION_UNSPECIFIED {
		slog.ErrorContext(ctx, "engine did not score", "payment", p.ID, "error", err)
		return decision{Action: "review", Reasons: []events.Reason{{
			Rule:   "engine_unavailable",
			Detail: "The risk engine did not answer, so the payment is held",
		}}}
	}
	result := decision{
		Action:  strings.ToLower(strings.TrimPrefix(answer.Action.String(), "ACTION_")),
		Score:   answer.Score,
		Reasons: []events.Reason{},

		ModelRisk: answer.ModelRisk,
	}
	for _, reason := range answer.Reasons {
		result.Reasons = append(result.Reasons, events.Reason{Rule: reason.Rule, Detail: reason.Detail, Points: reason.Points})
	}
	return result
}
