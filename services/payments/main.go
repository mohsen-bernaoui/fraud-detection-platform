// Command payments is the door merchants knock on: it stores each payment, asks the risk
// engine about it, and announces the answer.
package main

import (
	"context"
	"embed"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/mohsen-bernaoui/fraud-detection-platform/services/internal/platform"
	riskpb "github.com/mohsen-bernaoui/fraud-detection-platform/services/internal/riskpb/risk/v1"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

func main() {
	platform.Logger("payments")
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		slog.Error("payments stopped", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	shutdownTracing, err := platform.Tracing(ctx, "payments")
	if err != nil {
		return err
	}
	defer shutdownTracing(context.Background())

	keys, err := parseKeys(os.Getenv("API_KEYS"))
	if err != nil {
		return err
	}
	migrations, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		return err
	}
	pool, err := platform.Database(ctx, os.Getenv("DATABASE_URL"), migrations)
	if err != nil {
		return err
	}
	defer pool.Close()

	connection, err := grpc.NewClient(platform.Env("ENGINE_ADDR", "localhost:50051"),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithStatsHandler(otelgrpc.NewClientHandler()))
	if err != nil {
		return err
	}
	defer connection.Close()

	outbox := platform.NewOutbox(pool, platform.NewPublisher(os.Getenv("AMQP_URL")))
	go outbox.Run(ctx)

	a := api{store: store{pool: pool, outbox: outbox}, engine: riskpb.NewRiskEngineClient(connection), keys: keys}
	traced := otelhttp.NewHandler(a.routes(), "payments",
		otelhttp.WithSpanNameFormatter(func(_ string, r *http.Request) string { return r.Method + " " + r.URL.Path }),
		otelhttp.WithFilter(func(r *http.Request) bool { return r.URL.Path != "/healthz" }))
	return platform.Serve(ctx, platform.Env("HTTP_ADDR", ":8080"), traced)
}
