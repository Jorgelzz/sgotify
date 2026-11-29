package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/joho/godotenv"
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

// Load monta a Config a partir das variáveis de ambiente. Antes de ler qualquer
// uma, carrega o arquivo .env (se existir) para o ambiente: assim o mesmo código
// funciona em desenvolvimento (com .env) e em produção (variáveis exportadas).
//
// A leitura do arquivo é feita pela biblioteca godotenv. Duas propriedades dela
// que o sistema usa (e que os testes abaixo garantem):
//   - godotenv.Load NÃO sobrescreve variável que já existe no ambiente, então o
//     que foi exportado no terminal continua mandando mais que o arquivo;
//   - arquivo inexistente devolve um erro "not exist", que aqui NÃO é problema
//     (em produção não há .env); qualquer outro erro é.
func Load() (Config, error) {
	if err := godotenv.Load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Config{}, fmt.Errorf("carregando .env: %w", err)
	}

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
