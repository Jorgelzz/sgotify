package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoad(t *testing.T) {
	// Prepara o ambiente
	originalEnv := os.Getenv("SPOTIFY_CLIENT_ID")
	defer os.Setenv("SPOTIFY_CLIENT_ID", originalEnv) // restaura o valor original

	t.Setenv("SPOTIFY_CLIENT_ID", "")
	t.Setenv("DB_URL", "x")
	t.Setenv("SESSION_SECRET", "x")

	_, err := Load()
	if err == nil {
		t.Errorf("Esperado um retorno de erro pois o client está vazio %v", err)
	}
	t.Run("TestLoadSucesso", func(t *testing.T) {
		// Prepara o ambiente
		originalEnv := os.Getenv("SPOTIFY_CLIENT_ID")
		defer os.Setenv("SPOTIFY_CLIENT_ID", originalEnv) // restaura o valor original

		t.Setenv("SPOTIFY_CLIENT_ID", "123")
		t.Setenv("DB_URL", "x")
		t.Setenv("SESSION_SECRET", "x")

		_, err := Load()
		if err != nil {
			t.Errorf("Não esperava um erro %v", err)
		}
	})

	t.Run("TestLoadDataBase", func(t *testing.T) {

		originalEnv := os.Getenv("DB_URL")
		defer os.Setenv("DB_URL", originalEnv)

		t.Setenv("SPOTIFY_CLIENT_ID", "123")
		t.Setenv("DB_URL", "")
		t.Setenv("SESSION_SECRET", "x")

		_, err := Load()
		if err == nil {
			t.Errorf("Não esperava um erro %v", err)
		}
	})
	t.Run("TestLoadSessionStorage", func(t *testing.T) {

		originalEnv := os.Getenv("SESSION_SECRET")
		defer os.Setenv("SESSION_SECRET", originalEnv)

		t.Setenv("SPOTIFY_CLIENT_ID", "123")
		t.Setenv("DB_URL", "x")
		t.Setenv("SESSION_SECRET", "")

		_, err := Load()
		if err == nil {
			t.Errorf("Não esperava um erro %v", err)
		}
	})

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
