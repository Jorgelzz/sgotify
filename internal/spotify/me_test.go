package spotify

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// UserID chama GET /me com o token que RECEBEU como parâmetro (e não um do
// banco): no /callback o token ainda nem foi salvo. Devolve o id da conta.
func TestUserIDReturnsID(t *testing.T) {
	c, got := newAPIServer(t, 200, `{"id":"jorge.luiz","display_name":"Jorge","email":"nao-usar@x.com"}`)

	id, err := c.UserID(context.Background(), "token-do-parametro")

	if err != nil {
		t.Fatalf("UserID() devolveu erro: %v", err)
	}
	if id != "jorge.luiz" {
		t.Errorf("id = %q, esperado \"jorge.luiz\"", id)
	}
	got.mu.Lock()
	defer got.mu.Unlock()
	if got.path != "/me" {
		t.Errorf("caminho = %q, esperado /me", got.path)
	}
	if auth := got.header.Get("Authorization"); auth != "Bearer token-do-parametro" {
		t.Errorf("Authorization = %q, esperado o token do parâmetro", auth)
	}
}

// O 403 (conta fora da lista do dashboard, no modo de desenvolvimento do Spotify)
// precisa chegar a quem chama com o status, para o log dizer o motivo.
func TestUserIDKeepsAPIError(t *testing.T) {
	c, _ := newAPIServer(t, 403, `{"error":{"status":403,"message":"User not registered in the Developer Dashboard"}}`)

	id, err := c.UserID(context.Background(), "tok")

	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != 403 {
		t.Fatalf("err = %v, esperado *APIError com Status 403 (o errors.As precisa enxergar através do embrulho)", err)
	}
	if id != "" {
		t.Errorf("com erro, o id deveria vir vazio, veio %q", id)
	}
}

// Tudo o que não for um id de verdade é erro: um usuário sem dono NUNCA pode
// entrar no sistema (seria o dono de tudo o que não tem dono).
func TestUserIDRejectsBadResponses(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
	}{
		{"corpo vazio {}", 200, `{}`},
		{"id vazio", 200, `{"id":""}`},
		{"id com tipo errado", 200, `{"id":123}`},
		{"JSON quebrado", 200, `{"id":"abc"`},
		{"204 sem conteúdo", 204, ``},
		{"401", 401, `{"error":{"status":401,"message":"Invalid access token"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := newAPIServer(t, tt.status, tt.body)

			id, err := c.UserID(context.Background(), "tok-secreto")

			if err == nil {
				t.Fatalf("deveria dar erro, mas devolveu o id %q", id)
			}
			if id != "" {
				t.Errorf("com erro, o id deveria vir vazio, veio %q", id)
			}
			if strings.Contains(err.Error(), "tok-secreto") {
				t.Errorf("o erro vazou o token: %v", err)
			}
		})
	}
}

// Token vazio: erro, sem chamar o Spotify.
func TestUserIDEmptyToken(t *testing.T) {
	c, got := newAPIServer(t, 200, `{"id":"x"}`)

	if _, err := c.UserID(context.Background(), ""); err == nil {
		t.Error("token vazio deveria devolver erro")
	}
	got.mu.Lock()
	defer got.mu.Unlock()
	if got.calls != 0 {
		t.Errorf("o servidor recebeu %d chamadas, esperado 0", got.calls)
	}
}
