package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"vyshbuild/internal/analysis"
	"vyshbuild/internal/httpx"
)

func main() {
	healthcheck := flag.Bool("healthcheck", false, "run HTTP healthcheck against local service and exit")
	flag.Parse()

	port := httpx.EnvOrDefault("PORT", "8082")
	if *healthcheck {
		os.Exit(httpx.RunHealthcheck("http://127.0.0.1:" + port + "/health"))
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		logger.Error("DATABASE_URL environment variable is required")
		os.Exit(1)
	}
	storingURL := httpx.EnvOrDefault("STORING_BASE_URL", "http://localhost:8081")
	timeoutSec := parseEnvInt64("HTTP_TIMEOUT_SECONDS", 10)
	maxFileSize := parseEnvInt64("MAX_FILE_SIZE_BYTES", analysis.DefaultMaxFileSize)

	db, err := connectPostgres(dbURL, logger)
	if err != nil {
		logger.Error("failed to connect to analysis database", "error", err)
		os.Exit(1)
	}
	defer db.Close()

	repo := analysis.NewPostgresRepository(db)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	err = repo.Migrate(ctx)
	cancel()
	if err != nil {
		logger.Error("failed to migrate analysis schema", "error", err)
		os.Exit(1)
	}

	storingClient := analysis.NewHTTPStoringClient(
		storingURL,
		time.Duration(timeoutSec)*time.Second,
		maxFileSize,
	)
	analyzer := analysis.NewAnalyzer(analysis.DefaultChecks(maxFileSize))
	svc := analysis.NewService(repo, storingClient, analyzer)
	handler := analysis.NewHandler(svc, logger)

	if err := httpx.ListenAndServe(":"+port, handler, logger); err != nil {
		logger.Error("file-analysis server failed", "error", err)
		os.Exit(1)
	}
}

func connectPostgres(dbURL string, logger *slog.Logger) (*sql.DB, error) {
	db, err := sql.Open("pgx", dbURL)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(30 * time.Minute)

	var lastErr error
	for attempt := 1; attempt <= 15; attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		lastErr = db.PingContext(ctx)
		cancel()
		if lastErr == nil {
			return db, nil
		}
		logger.Warn("waiting for analysis database", "attempt", attempt, "error", lastErr)
		time.Sleep(time.Second)
	}
	_ = db.Close()
	return nil, fmt.Errorf("database did not become ready: %w", lastErr)
}

func parseEnvInt64(key string, fallback int64) int64 {
	raw := os.Getenv(key)
	if raw == "" {
		return fallback
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || v <= 0 {
		return fallback
	}
	return v
}
