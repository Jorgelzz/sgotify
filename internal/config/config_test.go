package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Todas as variáveis opcionais. O setValidEnv zera TODAS, para que nenhum valor
// do seu terminal vaze para dentro dos testes e os "padrões" sejam testados de verdade.
var optionalVars = []string{
	"SPOTIFY_REDIRECT_URI", "PORT", "FRONTEND_URL", "CORS_ALLOWED_ORIGIN",
	"TIMEZONE", "COLLECT_INTERVAL_MINUTES",
}

// setValidEnv monta o ambiente mínimo válido: as 3 obrigatórias preenchidas, as
// opcionais ausentes e uma pasta SEM .env (para o Load não ler o seu .env real).
// Cada teste parte daqui e muda só o que quer testar.
func setValidEnv(t *testing.T) {
	t.Helper()
	inDirWithEnvFile(t, "")
	t.Setenv("SPOTIFY_CLIENT_ID", "client-123")
	t.Setenv("DB_URL", "postgres://u:p@localhost:5432/db")
	t.Setenv("SESSION_SECRET", "segredo")
	clearEnv(t, optionalVars...)
}

// Sem nenhuma opcional, cada campo recebe o seu padrão (o mesmo do .env.example).
func TestLoadDefaults(t *testing.T) {
	setValidEnv(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() devolveu erro: %v", err)
	}

	// As três obrigatórias vêm do ambiente, sem alteração.
	if cfg.ClientID != "client-123" {
		t.Errorf("ClientID = %q", cfg.ClientID)
	}
	if cfg.DBURL != "postgres://u:p@localhost:5432/db" {
		t.Errorf("DBURL = %q", cfg.DBURL)
	}
	if cfg.SessionSecret != "segredo" {
		t.Errorf("SessionSecret = %q", cfg.SessionSecret)
	}

	// Os padrões.
	if cfg.RedirectURI != "http://127.0.0.1:8080/callback" {
		t.Errorf("RedirectURI = %q", cfg.RedirectURI)
	}
	if cfg.Port != "8080" {
		t.Errorf("Port = %q", cfg.Port)
	}
	if cfg.FrontendURL != "http://127.0.0.1:5173" {
		t.Errorf("FrontendURL = %q", cfg.FrontendURL)
	}
	if cfg.CORSAllowedOrigin != "http://127.0.0.1:5173" {
		t.Errorf("CORSAllowedOrigin = %q", cfg.CORSAllowedOrigin)
	}
	if cfg.Timezone == nil || cfg.Timezone.String() != "America/Sao_Paulo" {
		t.Errorf("Timezone = %v", cfg.Timezone)
	}
	if cfg.CollectInterval != 20*time.Minute {
		t.Errorf("CollectInterval = %v, esperado 20m", cfg.CollectInterval)
	}
}

// Cada opcional, quando definida, vence o padrão e chega ao campo certo. Valores
// todos DIFERENTES entre si: assim, dois campos trocados no Load não passam batido.
func TestLoadCustomValues(t *testing.T) {
	setValidEnv(t)
	t.Setenv("SPOTIFY_REDIRECT_URI", "http://127.0.0.1:9000/cb")
	t.Setenv("PORT", "9000")
	t.Setenv("FRONTEND_URL", "http://127.0.0.1:3000")
	t.Setenv("CORS_ALLOWED_ORIGIN", "http://127.0.0.1:3001")
	t.Setenv("TIMEZONE", "UTC")
	t.Setenv("COLLECT_INTERVAL_MINUTES", "5")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() devolveu erro: %v", err)
	}

	if cfg.RedirectURI != "http://127.0.0.1:9000/cb" {
		t.Errorf("RedirectURI = %q", cfg.RedirectURI)
	}
	if cfg.Port != "9000" {
		t.Errorf("Port = %q", cfg.Port)
	}
	if cfg.FrontendURL != "http://127.0.0.1:3000" {
		t.Errorf("FrontendURL = %q", cfg.FrontendURL)
	}
	if cfg.CORSAllowedOrigin != "http://127.0.0.1:3001" {
		t.Errorf("CORSAllowedOrigin = %q", cfg.CORSAllowedOrigin)
	}
	if cfg.Timezone.String() != "UTC" {
		t.Errorf("Timezone = %v", cfg.Timezone)
	}
	if cfg.CollectInterval != 5*time.Minute {
		t.Errorf("CollectInterval = %v, esperado 5m", cfg.CollectInterval)
	}
}

// Cada obrigatória ausente é recusada, e o erro CITA O NOME da variável: é isso
// que diz a quem está configurando o que falta (um teste só com "deu erro"
// deixaria passar uma mensagem trocada, como "DB_URL é obrigatória" para o
// SESSION_SECRET).
func TestLoadRequiredVariableMissing(t *testing.T) {
	for _, name := range []string{"SPOTIFY_CLIENT_ID", "DB_URL", "SESSION_SECRET"} {
		t.Run(name, func(t *testing.T) {
			setValidEnv(t)
			t.Setenv(name, "")

			_, err := Load()
			if err == nil {
				t.Fatalf("sem %s, Load() deveria falhar", name)
			}
			if !strings.Contains(err.Error(), name) {
				t.Errorf("o erro deveria citar %s, veio: %v", name, err)
			}
		})
	}
}

// Valores inválidos nas opcionais também são recusados, citando a variável, e a
// mensagem de erro NUNCA pode carregar os segredos (ficam em logs).
func TestLoadInvalidValues(t *testing.T) {
	tests := []struct {
		name  string // nome da variável
		value string
	}{
		{"COLLECT_INTERVAL_MINUTES", "abc"},
		{"COLLECT_INTERVAL_MINUTES", "0"},
		{"COLLECT_INTERVAL_MINUTES", "-5"},
		{"COLLECT_INTERVAL_MINUTES", "20s"},
		{"TIMEZONE", "Marte/Olimpo"},
	}
	for _, tt := range tests {
		t.Run(tt.name+"="+tt.value, func(t *testing.T) {
			setValidEnv(t)
			t.Setenv(tt.name, tt.value)

			_, err := Load()
			if err == nil {
				t.Fatalf("%s=%q deveria ser recusado", tt.name, tt.value)
			}
			if !strings.Contains(err.Error(), tt.name) {
				t.Errorf("o erro deveria citar %s, veio: %v", tt.name, err)
			}
			for _, secret := range []string{"segredo", "u:p@"} {
				if strings.Contains(err.Error(), secret) {
					t.Errorf("o erro vazou um segredo (%q): %v", secret, err)
				}
			}
		})
	}
}

// ------------------------------------------------------------ leitura do .env
//
// O parsing do arquivo (comentários, aspas, CRLF...) é responsabilidade da
// biblioteca godotenv, que tem os testes dela. Aqui testamos só o que o NOSSO
// sistema espera dela, passando pelo Load() de verdade.

// clearEnv deixa a variável AUSENTE durante o teste e a restaura ao fim.
//
// Por que os dois passos? O godotenv usa os.Setenv, que o Go NÃO desfaz sozinho
// (só o t.Setenv desfaz). O t.Setenv registra a restauração automática; o
// os.Unsetenv logo depois deixa a variável realmente ausente, para o arquivo
// poder defini-la. Sem isso, o valor vazaria para os testes seguintes.
func clearEnv(t *testing.T, keys ...string) {
	t.Helper()
	for _, k := range keys {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
}

// inDirWithEnvFile entra numa pasta temporária (t.Chdir volta ao diretório
// original no fim do teste) que contém um .env com o conteúdo dado.
// Se content for vazio, a pasta fica SEM .env.
func inDirWithEnvFile(t *testing.T, content string) {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	if content == "" {
		return
	}
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

const validEnvFile = "SPOTIFY_CLIENT_ID=from-file\nDB_URL=postgres://x\nSESSION_SECRET=secret\n"

// O Load() precisa LER o .env sozinho: o ambiente fica sem as 3 variáveis
// obrigatórias e só o arquivo as fornece.
func TestLoadReadsDotEnvFile(t *testing.T) {
	clearEnv(t, "SPOTIFY_CLIENT_ID", "DB_URL", "SESSION_SECRET")
	inDirWithEnvFile(t, validEnvFile)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() devolveu erro, esperava ler o .env: %v", err)
	}
	if cfg.ClientID != "from-file" {
		t.Errorf("ClientID = %q, esperado \"from-file\"", cfg.ClientID)
	}
}

// Variável já presente no ambiente ganha do arquivo: quem exporta no terminal
// (ou o servidor de produção) manda mais que um .env esquecido por perto.
func TestLoadEnvironmentWinsOverDotEnvFile(t *testing.T) {
	t.Setenv("SPOTIFY_CLIENT_ID", "from-env")
	clearEnv(t, "DB_URL", "SESSION_SECRET")
	inDirWithEnvFile(t, validEnvFile)

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ClientID != "from-env" {
		t.Errorf("ClientID = %q, o ambiente deveria ter ganhado do arquivo (\"from-env\")", cfg.ClientID)
	}
}

// Sem .env NÃO é erro: em produção as variáveis vêm do ambiente e o arquivo
// simplesmente não existe.
func TestLoadWithoutDotEnvFileUsesEnvironment(t *testing.T) {
	t.Setenv("SPOTIFY_CLIENT_ID", "from-env")
	t.Setenv("DB_URL", "x")
	t.Setenv("SESSION_SECRET", "x")
	inDirWithEnvFile(t, "")

	if _, err := Load(); err != nil {
		t.Errorf("sem .env, mas com o ambiente completo, Load() deveria funcionar: %v", err)
	}
}

// Sem .env E sem o ambiente: o erro é o da variável obrigatória faltando (e não
// um erro sobre o arquivo), que é a mensagem útil para quem está configurando.
func TestLoadWithoutDotEnvFileAndEnvironmentFails(t *testing.T) {
	clearEnv(t, "SPOTIFY_CLIENT_ID", "DB_URL", "SESSION_SECRET")
	inDirWithEnvFile(t, "")

	_, err := Load()
	if err == nil {
		t.Fatal("sem .env e sem variáveis, Load() deveria falhar")
	}
	if !strings.Contains(err.Error(), "SPOTIFY_CLIENT_ID") {
		t.Errorf("o erro deveria citar SPOTIFY_CLIENT_ID, veio: %v", err)
	}
}

// ------------------------------------------------------------- SecureCookies

// SecureCookies é CALCULADO a partir do SPOTIFY_REDIRECT_URI: https liga o
// atributo Secure dos cookies sozinho (esquecer de ligar em produção seria uma
// falha silenciosa); http local deixa desligado.
func TestLoadSecureCookies(t *testing.T) {
	tests := []struct {
		name        string
		redirectURI string // "" = variável ausente (usa o padrão http://127.0.0.1...)
		want        bool
	}{
		{"padrão (http local)", "", false},
		{"http explícito", "http://127.0.0.1:8080/callback", false},
		{"https liga o Secure", "https://sgotify.example.com/callback", true},
		{"esquema em maiúsculas", "HTTPS://sgotify.example.com/callback", true},
		{"https com porta", "https://sgotify.example.com:8443/callback", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setValidEnv(t)
			if tt.redirectURI != "" {
				t.Setenv("SPOTIFY_REDIRECT_URI", tt.redirectURI)
			}

			cfg, err := Load()
			if err != nil {
				t.Fatalf("Load() devolveu erro: %v", err)
			}

			if cfg.SecureCookies != tt.want {
				t.Errorf("SecureCookies = %v, esperado %v (redirect %q)", cfg.SecureCookies, tt.want, tt.redirectURI)
			}
		})
	}
}

// O SPOTIFY_REDIRECT_URI precisa ser uma URL ABSOLUTA http(s). Uma URL torta
// nunca bateria com a cadastrada no dashboard do Spotify, e pior: o cálculo do
// Secure ficaria errado sem ninguém notar. Melhor recusar na partida.
func TestLoadInvalidRedirectURI(t *testing.T) {
	tests := []string{
		"://sem-esquema",
		"127.0.0.1:8080/callback", // faltou o http://
		"/callback",               // relativa
		"callback",
		"ftp://example.com/callback", // esquema que não é http(s)
		"http://",                    // sem host
		"https:///callback",
	}
	for _, value := range tests {
		t.Run(value, func(t *testing.T) {
			setValidEnv(t)
			t.Setenv("SPOTIFY_REDIRECT_URI", value)

			_, err := Load()

			if err == nil {
				t.Fatalf("SPOTIFY_REDIRECT_URI=%q deveria ser recusado", value)
			}
			if !strings.Contains(err.Error(), "SPOTIFY_REDIRECT_URI") {
				t.Errorf("o erro deveria citar SPOTIFY_REDIRECT_URI, veio: %v", err)
			}
		})
	}
}
