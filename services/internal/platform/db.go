package platform

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib" // goose speaks database/sql
	"github.com/pressly/goose/v3"
)

// Database connects and brings the schema up to date. The database starts slower than the
// services, and replicas may start together on an empty one, so both steps retry.
func Database(ctx context.Context, url string, migrations fs.FS) (*pgxpool.Pool, error) {
	var err error
	for attempt := 1; attempt <= 40; attempt++ {
		if err = migrate(ctx, url, migrations); err == nil {
			return pool(ctx, url)
		}
		slog.Warn("database not ready", "attempt", attempt, "error", err)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(min(time.Duration(attempt)*300*time.Millisecond, 3*time.Second)):
		}
	}
	return nil, fmt.Errorf("database: %w", err)
}

// pool keeps a few connections open: a new YugabyteDB connection loads the catalog first, which
// is too slow to do while a request waits.
func pool(ctx context.Context, url string) (*pgxpool.Pool, error) {
	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	config.MinConns = 4
	return pgxpool.NewWithConfig(ctx, config)
}

func migrate(ctx context.Context, url string, migrations fs.FS) error {
	db, err := sql.Open("pgx", url)
	if err != nil {
		return err
	}
	defer db.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, db, migrations)
	if err != nil {
		return err
	}
	_, err = provider.Up(ctx)
	return err
}
