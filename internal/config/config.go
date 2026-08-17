package config

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

type Config struct {
	GRPCPort      int
	StoreAddr     string
	TrackerAddr   string
	EvalInterval  time.Duration
	EvalBatchSize int

	LLMBaseURL string
	LLMModel   string
	LLMTimeout time.Duration
}

func Load() (*Config, error) {
	cfg := &Config{
		GRPCPort:      getEnvInt("GRPC_PORT", 50052),
		StoreAddr:     getEnv("STORE_ADDR", "localhost:3500"),
		TrackerAddr:   getEnv("TRACKER_ADDR", "localhost:50051"),
		EvalInterval:  getEnvDuration("EVAL_INTERVAL", 5*time.Minute),
		EvalBatchSize: getEnvInt("EVAL_BATCH_SIZE", 1),
		LLMBaseURL:    getEnv("LLM_BASE_URL", "http://localhost:11434"),
		LLMModel:      getEnv("LLM_MODEL", "llama3"),
		LLMTimeout:    getEnvDuration("LLM_TIMEOUT", 60*time.Second),
	}

	if cfg.EvalInterval < time.Second {
		return nil, fmt.Errorf("EVAL_INTERVAL must be >= 1s, got %s", cfg.EvalInterval)
	}
	return cfg, nil
}

func getEnv(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}

func getEnvDuration(key string, fallback time.Duration) time.Duration {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return fallback
}
