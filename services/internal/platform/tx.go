package platform

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Transaction runs fn and commits. A distributed database reports two writers of one row as a
// serialization failure instead of making one wait, so the loser runs again and sees the winner.
func Transaction(ctx context.Context, pool *pgxpool.Pool, fn func(pgx.Tx) error) error {
	for attempt := 1; ; attempt++ {
		err := pgx.BeginFunc(ctx, pool, fn)
		var failure *pgconn.PgError
		if attempt < 8 && errors.As(err, &failure) && (failure.Code == "40001" || failure.Code == "40P01") {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(attempt) * 20 * time.Millisecond):
				continue
			}
		}
		return err
	}
}
