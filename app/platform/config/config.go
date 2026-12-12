// Package config reads settings from the environment and an optional .env file.
package config

import (
	"bufio"
	"errors"
	"log/slog"
	"os"
	"strconv"
	"strings"
)

// Config is the engine's runtime configuration.
type Config struct {
	Addr             string
	DBPath           string
	APIKey           string
	CreditsPerMinute int
	LogLevel         slog.Level
}

// Load reads the configuration. Variables already set win over .env.
func Load() (Config, error) {
	loadDotEnv(".env")
	cfg := Config{
		Addr:             ":" + env("PORT", "8080"),
		DBPath:           env("DB_PATH", "data/tickwatch.db"),
		APIKey:           firstNonEmpty(os.Getenv("TWELVEDATA_API_KEY"), os.Getenv("API_KEY")),
		CreditsPerMinute: 600,
	}
	if v, err := strconv.Atoi(os.Getenv("CREDITS_PER_MINUTE")); err == nil && v > 0 {
		cfg.CreditsPerMinute = v
	}
	if err := cfg.LogLevel.UnmarshalText([]byte(env("LOG_LEVEL", "INFO"))); err != nil {
		cfg.LogLevel = slog.LevelInfo
	}
	if cfg.APIKey == "" {
		return cfg, errors.New("TWELVEDATA_API_KEY is not set")
	}
	return cfg, nil
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// loadDotEnv sets KEY=VALUE lines from path that are not set yet.
func loadDotEnv(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.Trim(strings.TrimSpace(v), `"'`)
		if _, set := os.LookupEnv(k); !set {
			_ = os.Setenv(k, v)
		}
	}
}
