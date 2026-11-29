// ORDEM DE CRIAÇÃO: 1ª (Etapa 1: configuração)
//
// POR QUE EXISTE:
//
//	Sem este pacote, cada parte do programa chamaria os.Getenv por conta própria
//	e um valor errado só explodiria no meio de uma requisição. Aqui lê-se TUDO
//	uma vez, na partida, valida e entrega uma struct pronta. Não depende de
//	nenhum outro pacote do projeto (todos dependem dele), por isso vem primeiro.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"time"
	_ "time/tzdata" // embute o banco de fusos no binário (o Windows não traz um)

	"github.com/joho/godotenv"
)

// Config reúne tudo o que o programa lê do ambiente. É preenchida por Load, uma
// vez, e depois só é lida: ninguém a altera.
type Config struct {
	// Obrigatórias (sem padrão: o Load recusa se faltarem).
	ClientID      string // SPOTIFY_CLIENT_ID: id público do app (com PKCE não há client secret)
	DBURL         string // DB_URL: conexão com o PostgreSQL
	SessionSecret string // SESSION_SECRET: chave que assina o cookie de sessão

	// Opcionais (têm padrão).
	RedirectURI       string         // SPOTIFY_REDIRECT_URI: idêntico ao cadastrado no dashboard
	Port              string         // PORT: porta do servidor
	FrontendURL       string         // FRONTEND_URL: para onde o /callback leva o browser
	CORSAllowedOrigin string         // CORS_ALLOWED_ORIGIN: origem liberada no CORS
	Timezone          *time.Location // TIMEZONE: decide "em que dia" cada música foi ouvida
	CollectInterval   time.Duration  // COLLECT_INTERVAL_MINUTES: período do coletor

	// Calculado (não vem de variável).
	SecureCookies bool // true se SPOTIFY_REDIRECT_URI é https: liga o atributo Secure dos cookies
}

// Load monta a Config a partir das variáveis de ambiente. Antes de ler qualquer
// uma, carrega o arquivo .env (se existir) para o ambiente: assim o mesmo código
// funciona em desenvolvimento (com .env) e em produção (variáveis exportadas).
//
// A leitura do arquivo é feita pela biblioteca godotenv. Duas propriedades dela
// que o sistema usa (e que os testes garantem):
//   - godotenv.Load NÃO sobrescreve variável que já existe no ambiente, então o
//     que foi exportado no terminal continua mandando mais que o arquivo;
//   - arquivo inexistente devolve um erro "not exist", que aqui NÃO é problema
//     (em produção não há .env); qualquer outro erro é.
//
// Todo erro cita o NOME da variável, e nunca o valor das secretas (SESSION_SECRET,
// DB_URL): mensagens de erro vão parar em logs.
func Load() (Config, error) {
	if err := godotenv.Load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Config{}, fmt.Errorf("carregando .env: %w", err)
	}

	// Obrigatórias: se faltar uma, não há padrão que sirva.
	clientID, err := requireEnv("SPOTIFY_CLIENT_ID")
	if err != nil {
		return Config{}, err
	}
	dbURL, err := requireEnv("DB_URL")
	if err != nil {
		return Config{}, err
	}
	sessionSecret, err := requireEnv("SESSION_SECRET")
	if err != nil {
		return Config{}, err
	}

	// Opcionais que precisam ser convertidas/validadas.
	tz := getEnv("TIMEZONE", "America/Sao_Paulo")
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return Config{}, fmt.Errorf("TIMEZONE inválido %q: %w", tz, err)
	}

	intervalStr := getEnv("COLLECT_INTERVAL_MINUTES", "20")
	minutes, err := strconv.Atoi(intervalStr)
	if err != nil {
		return Config{}, fmt.Errorf("COLLECT_INTERVAL_MINUTES inválido %q (use um número inteiro de minutos): %w", intervalStr, err)
	}
	if minutes <= 0 { // o time.NewTicker entra em pânico com zero ou negativo
		return Config{}, fmt.Errorf("COLLECT_INTERVAL_MINUTES deve ser maior que zero, recebi %q", intervalStr)
	}

	// O redirect precisa ser uma URL absoluta http(s): uma torta nunca bateria com a
	// cadastrada no dashboard, e o cálculo do Secure (abaixo) ficaria errado em silêncio.
	redirectURI := getEnv("SPOTIFY_REDIRECT_URI", "http://127.0.0.1:8080/callback")
	redirect, err := url.Parse(redirectURI)
	if err != nil || (redirect.Scheme != "http" && redirect.Scheme != "https") || redirect.Host == "" {
		// O erro do url.Parse repetiria o valor; a mensagem fica só com o necessário.
		return Config{}, fmt.Errorf("SPOTIFY_REDIRECT_URI inválido %q (use uma URL completa, como http://127.0.0.1:8080/callback)", redirectURI)
	}

	return Config{
		ClientID:          clientID,
		DBURL:             dbURL,
		SessionSecret:     sessionSecret,
		RedirectURI:       redirectURI,
		SecureCookies:     redirect.Scheme == "https", // url.Parse já normaliza o esquema para minúsculas
		Port:              getEnv("PORT", "8080"),
		FrontendURL:       getEnv("FRONTEND_URL", "http://127.0.0.1:5173"),
		CORSAllowedOrigin: getEnv("CORS_ALLOWED_ORIGIN", "http://127.0.0.1:5173"),
		Timezone:          loc,
		CollectInterval:   time.Duration(minutes) * time.Minute,
	}, nil
}

// getEnv devolve o valor da variável, ou o padrão se ela estiver vazia ou ausente.
// É o ÚNICO lugar onde "padrão" é decidido: assim o .env.example e o código não
// ficam dizendo coisas diferentes sem ninguém notar.
func getEnv(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

// requireEnv devolve o valor da variável obrigatória, ou um erro que cita o NOME
// dela (nunca o valor) se estiver vazia ou ausente.
func requireEnv(key string) (string, error) {
	value := os.Getenv(key)
	if value == "" {
		return "", fmt.Errorf("%s é obrigatória (veja o .env.example)", key)
	}
	return value, nil
}
