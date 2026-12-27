// Command cases serves the analyst console: the review queue, the live stream, verdicts and rules.
package main

import (
	"context"
	"embed"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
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
	platform.Logger("cases")
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		slog.Error("cases stopped", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	shutdownTracing, err := platform.Tracing(ctx, "cases")
	if err != nil {
		return err
	}
	defer shutdownTracing(context.Background())

	migrations, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		return err
	}
	pool, err := platform.Database(ctx, os.Getenv("DATABASE_URL"), migrations)
	if err != nil {
		return err
	}
	defer pool.Close()

	signIn, err := newAuth(pool, os.Getenv("JWT_SECRET"))
	if err != nil {
		return err
	}
	if password := os.Getenv("DEMO_PASSWORD"); password != "" {
		if err := signIn.seed(ctx, password); err != nil {
			return err
		}
	}

	connection, err := grpc.NewClient(platform.Env("ENGINE_ADDR", "localhost:50051"),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithStatsHandler(otelgrpc.NewClientHandler()))
	if err != nil {
		return err
	}
	defer connection.Close()

	broker := os.Getenv("AMQP_URL")
	publisher := platform.NewPublisher(broker)
	outbox := platform.NewOutbox(pool, publisher)
	cases := store{pool: pool, outbox: outbox}
	viewers := newHub()
	go outbox.Run(ctx)
	go platform.Consume(ctx, broker, platform.CasesQueue, onScored(cases, publisher))
	go platform.Watch(ctx, broker, viewers.send)

	a := api{
		auth:      signIn,
		store:     cases,
		hub:       viewers,
		engine:    riskpb.NewRiskEngineClient(connection),
		simulator: strings.TrimRight(platform.Env("SIMULATOR_URL", "http://localhost:8081"), "/"),
	}
	// The live stream stays open for minutes, so it is not traced.
	traced := otelhttp.NewHandler(a.routes(), "cases",
		otelhttp.WithSpanNameFormatter(func(_ string, r *http.Request) string { return r.Method + " " + r.URL.Path }),
		otelhttp.WithFilter(func(r *http.Request) bool { return r.URL.Path != "/healthz" && r.URL.Path != "/api/live" }))
	return platform.Serve(ctx, platform.Env("HTTP_ADDR", ":8080"), traced)
}
