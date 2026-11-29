package config

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

type Config struct {
	ClientID               string
	PORT                   string
	SessionSecret          string
	FrontendURL            string
	CorsAllowedOrigin      string
	TIMEZONE               *time.Location
	CollectIntervalMinutes time.Duration
	DBURL                  string
}

func Load() (Config, error) {

	tz := os.Getenv("TIMEZONE")
	if tz == "" {
		tz = "America/Sao_Paulo"
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return Config{}, fmt.Errorf("TIMEZONE inválido %q: %w", tz, err)
	}

	intervalStr := os.Getenv("COLLECT_INTERVAL_MINUTES")
	if intervalStr == "" {
		intervalStr = "20"
	}
	interval, err := strconv.Atoi(intervalStr)
	if err != nil {
		return Config{}, fmt.Errorf("COLLECT_INTERVAL_MINUTES inválido %q: %w", intervalStr, err)
	}
	if interval <= 0 {
		return Config{}, fmt.Errorf("COLLECT_INTERVAL_MINUTES deve ser maior que zero, recebi %q", intervalStr)
	}

	if os.Getenv("SPOTIFY_CLIENT_ID") == "" {
		return Config{}, fmt.Errorf("SPOTIFY_CLIENT_ID é obrigatória (veja o .env.example)")
	}
	if os.Getenv("DB_URL") == "" {
		return Config{}, fmt.Errorf("DB_URL é obrigatória (veja o .env.example)")
	}
	if os.Getenv("SESSION_SECRET") == "" {
		return Config{}, fmt.Errorf("SESSION_SECRET é obrigatória (veja o .env.example)")
	}

	c := &Config{
		ClientID:               os.Getenv("SPOTIFY_CLIENT_ID"),
		PORT:                   os.Getenv("PORT"),
		SessionSecret:          os.Getenv("SESSION_SECRET"),
		FrontendURL:            os.Getenv("FRONTEND_URL"),
		CorsAllowedOrigin:      os.Getenv("CORS_ALLOWED_ORIGIN"),
		TIMEZONE:               loc,
		CollectIntervalMinutes: time.Duration(interval) * time.Minute,
		DBURL:                  os.Getenv("DB_URL"),
	}

	return *c, nil
}
