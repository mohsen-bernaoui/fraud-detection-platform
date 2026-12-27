package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/mohsen-bernaoui/fraud-detection-platform/services/internal/events"
	"github.com/mohsen-bernaoui/fraud-detection-platform/services/internal/platform"
)

// onScored stores one scored payment and shows it to whoever is watching.
func onScored(s store, publisher *platform.Publisher) func(context.Context, []byte) error {
	return func(ctx context.Context, body []byte) error {
		var event events.PaymentScored
		if err := json.Unmarshal(body, &event); err != nil {
			return fmt.Errorf("%w: %v", platform.ErrPoison, err)
		}
		if !identifier.MatchString(event.PaymentID) || event.At.IsZero() ||
			(event.Action != "approve" && event.Action != "review" && event.Action != "decline") {
			return fmt.Errorf("%w: not a scored payment", platform.ErrPoison)
		}
		fresh, err := s.record(ctx, event)
		if err != nil || !fresh {
			return err
		}
		// Watching is best effort: the payment is stored whether or not this arrives.
		p, _, err := s.find(ctx, event.PaymentID)
		if err == nil {
			var message []byte
			if message, err = json.Marshal(p); err == nil {
				err = publisher.Live(ctx, message)
			}
		}
		if err != nil {
			slog.WarnContext(ctx, "live update lost", "payment", event.PaymentID, "error", err)
		}
		return nil
	}
}
