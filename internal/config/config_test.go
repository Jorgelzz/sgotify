package config

import (
	"os"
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
