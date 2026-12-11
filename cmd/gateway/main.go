package main

import (
	"flag"
	"log/slog"
	"os"
	"strconv"
	"time"

	"vyshbuild/internal/gateway"
	"vyshbuild/internal/httpx"
)

func main() {
	healthcheck := flag.Bool("healthcheck", false, "run HTTP healthcheck against local service and exit")
	flag.Parse()

	port := httpx.EnvOrDefault("PORT", "8080")
	if *healthcheck {
		os.Exit(httpx.RunHealthcheck("http://127.0.0.1:" + port + "/health"))
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	storingURL := httpx.EnvOrDefault("STORING_BASE_URL", "http://localhost:8081")
	analysisURL := httpx.EnvOrDefault("ANALYSIS_BASE_URL", "http://localhost:8082")
	timeoutSec := parseEnvInt64("HTTP_TIMEOUT_SECONDS", 10)
	maxFileSize := parseEnvInt64("MAX_FILE_SIZE_BYTES", gateway.DefaultMaxFileSize)

	timeout := time.Duration(timeoutSec) * time.Second
	storingClient := gateway.NewHTTPStoringClient(storingURL, timeout)
	analysisClient := gateway.NewHTTPAnalysisClient(analysisURL, timeout)

	svc := gateway.NewService(storingClient, analysisClient)
	handler := gateway.NewHandler(svc, maxFileSize, logger)

	if err := httpx.ListenAndServe(":"+port, handler, logger); err != nil {
		logger.Error("gateway server failed", "error", err)
		os.Exit(1)
	}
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
