package spotify

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

// apiCall guarda o que o servidor falso da API do Spotify recebeu. O handler roda
// em outra goroutine, então o acesso passa por um mutex.
type apiCall struct {
	mu     sync.Mutex
	calls  int
	method string
	path   string
	query  url.Values
	header http.Header
}

// newAPIServer sobe um servidor falso da API que responde sempre com
// (status, body) e devolve um Client já apontado para ele.
func newAPIServer(t *testing.T, status int, body string) (*Client, *apiCall) {
	t.Helper()
	got := &apiCall{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.mu.Lock()
		got.calls++
		got.method = r.Method
		got.path = r.URL.Path
		got.query = r.URL.Query()
		got.header = r.Header.Clone()
		got.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)

	c := NewClient(nil, nil)
	c.baseURL = srv.URL
	return c, got
}

type item struct {
	Name string `json:"name"`
}

// A requisição sai como deve: GET, no caminho pedido, com a query escapada e o
// token no cabeçalho Authorization (e só ali: nunca na URL, que vai para logs).
func TestGetWithTokenSendsCorrectRequest(t *testing.T) {
	c, got := newAPIServer(t, 200, `{"name":"x"}`)
	query := url.Values{"limit": {"10"}, "after": {"a b&c=d"}}

	var out item
	if _, err := c.getWithToken(context.Background(), "tok-123", "/me/player", query, &out); err != nil {
		t.Fatalf("getWithToken() devolveu erro: %v", err)
	}

	got.mu.Lock()
	defer got.mu.Unlock()
	if got.method != http.MethodGet {
		t.Errorf("método = %s, esperado GET", got.method)
	}
	if got.path != "/me/player" {
		t.Errorf("caminho = %q, esperado /me/player", got.path)
	}
	if got.query.Get("limit") != "10" || got.query.Get("after") != "a b&c=d" || len(got.query) != 2 {
		t.Errorf("query = %v, esperado limit=10 e after=\"a b&c=d\" (e nada mais)", got.query)
	}
	if auth := got.header.Get("Authorization"); auth != "Bearer tok-123" {
		t.Errorf("Authorization = %q, esperado \"Bearer tok-123\"", auth)
	}
}

// Sem query, a URL não ganha um "?" sobrando.
func TestGetWithTokenNoQueryString(t *testing.T) {
	c, got := newAPIServer(t, 200, `{}`)

	if _, err := c.getWithToken(context.Background(), "tok", "/me", nil, &item{}); err != nil {
		t.Fatal(err)
	}

	got.mu.Lock()
	defer got.mu.Unlock()
	if len(got.query) != 0 {
		t.Errorf("query = %v, esperado vazia", got.query)
	}
}

// 200 com JSON: decodifica em out e diz que ENCONTROU.
func TestGetWithTokenDecodesJSON(t *testing.T) {
	c, _ := newAPIServer(t, 200, `{"name":"Fazenda"}`)

	var out item
	found, err := c.getWithToken(context.Background(), "tok", "/x", nil, &out)

	if err != nil || !found {
		t.Fatalf("found = %v, err = %v; esperado true, nil", found, err)
	}
	if out.Name != "Fazenda" {
		t.Errorf("out.Name = %q, esperado \"Fazenda\"", out.Name)
	}
}

// 204 é "não há nada" (ex.: nenhuma música tocando): NÃO é erro, e o out fica intacto.
func TestGetWithTokenNoContent(t *testing.T) {
	c, _ := newAPIServer(t, 204, ``)
	out := item{Name: "intacto"}

	found, err := c.getWithToken(context.Background(), "tok", "/x", nil, &out)

	if err != nil {
		t.Fatalf("204 não é erro, veio: %v", err)
	}
	if found {
		t.Error("204 deveria devolver found=false")
	}
	if out.Name != "intacto" {
		t.Errorf("com 204, o out deveria ficar intacto, veio %+v", out)
	}
}

// Status de erro vira *APIError com o status e a mensagem do Spotify. O erro
// NÃO pode virar texto puro: quem chama usa errors.As para olhar o status
// (401 → refazer login, 403 → sem permissão, 429 → esperar...).
func TestGetWithTokenAPIError(t *testing.T) {
	tests := []struct {
		name        string
		status      int
		body        string
		wantMessage string
	}{
		{"401 token expirado", 401, `{"error":{"status":401,"message":"The access token expired"}}`, "The access token expired"},
		{"403 fora do dashboard", 403, `{"error":{"status":403,"message":"User not registered in the Developer Dashboard"}}`, "User not registered in the Developer Dashboard"},
		{"429 limite de uso", 429, `{"error":{"status":429,"message":"API rate limit exceeded"}}`, "API rate limit exceeded"},
		{"500 com corpo que não é JSON", 500, `<html>erro interno</html>`, ""},
		{"502 com corpo vazio", 502, ``, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := newAPIServer(t, tt.status, tt.body)

			found, err := c.getWithToken(context.Background(), "tok-secreto", "/x", nil, &item{})

			if found {
				t.Error("com erro, found deveria ser false")
			}
			var apiErr *APIError
			if !errors.As(err, &apiErr) {
				t.Fatalf("err = %v (%T), esperado *APIError", err, err)
			}
			if apiErr.Status != tt.status {
				t.Errorf("Status = %d, esperado %d", apiErr.Status, tt.status)
			}
			if apiErr.Message != tt.wantMessage {
				t.Errorf("Message = %q, esperado %q", apiErr.Message, tt.wantMessage)
			}
			if strings.Contains(err.Error(), "tok-secreto") {
				t.Errorf("o erro vazou o token: %v", err)
			}
		})
	}
}

// O texto do erro mostra o status e a mensagem do Spotify (vai para o log; é o
// que revela, por exemplo, o 403 de "usuário fora do dashboard").
func TestAPIErrorMessage(t *testing.T) {
	withMsg := (&APIError{Status: 403, Message: "User not registered"}).Error()
	if !strings.Contains(withMsg, "403") || !strings.Contains(withMsg, "User not registered") {
		t.Errorf("Error() = %q, deveria mostrar o status e a mensagem", withMsg)
	}
	noMsg := (&APIError{Status: 502}).Error()
	if !strings.Contains(noMsg, "502") {
		t.Errorf("Error() = %q, deveria mostrar o status", noMsg)
	}
}

// A mensagem do Spotify é limitada: um servidor defeituoso não pode encher o log.
func TestGetWithTokenLongErrorMessageIsTruncated(t *testing.T) {
	long := strings.Repeat("X", 5000)
	c, _ := newAPIServer(t, 400, `{"error":{"status":400,"message":"`+long+`"}}`)

	_, err := c.getWithToken(context.Background(), "tok", "/x", nil, &item{})

	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("err = %v, esperado *APIError", err)
	}
	if len(apiErr.Message) > 200 {
		t.Errorf("Message com %d caracteres, esperado no máximo 200", len(apiErr.Message))
	}
	if apiErr.Message == "" {
		t.Error("a mensagem truncada não deveria ficar vazia")
	}
}

// 200 com JSON quebrado: erro (que NÃO é *APIError: o Spotify respondeu 200) e
// sem repetir o corpo na mensagem.
func TestGetWithTokenInvalidJSON(t *testing.T) {
	c, _ := newAPIServer(t, 200, `{"name": "SEGREDO-NO-CORPO"`)

	found, err := c.getWithToken(context.Background(), "tok", "/x", nil, &item{})

	if err == nil {
		t.Fatal("JSON quebrado deveria devolver erro")
	}
	if found {
		t.Error("com erro, found deveria ser false")
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		t.Errorf("JSON quebrado com status 200 não é um APIError: %v", err)
	}
	if strings.Contains(err.Error(), "SEGREDO-NO-CORPO") {
		t.Errorf("o erro repetiu o corpo da resposta: %v", err)
	}
}

// Resposta absurdamente grande é recusada (limite de leitura de 1 MiB). O JSON
// seria VÁLIDO se lido inteiro: só o limite o derruba.
func TestGetWithTokenRejectsHugeResponse(t *testing.T) {
	c, _ := newAPIServer(t, 200, `{"name":"`+strings.Repeat("A", 2<<20)+`"}`)

	if _, err := c.getWithToken(context.Background(), "tok", "/x", nil, &item{}); err == nil {
		t.Error("uma resposta de 2 MiB deveria ser recusada")
	}
}

// Token vazio é erro ANTES de falar com o Spotify: mandar "Bearer " vazio só
// geraria um 401 confuso (e uma chamada à toa).
func TestGetWithTokenEmptyToken(t *testing.T) {
	c, got := newAPIServer(t, 200, `{}`)

	if _, err := c.getWithToken(context.Background(), "", "/x", nil, &item{}); err == nil {
		t.Error("token vazio deveria devolver erro")
	}

	got.mu.Lock()
	defer got.mu.Unlock()
	if got.calls != 0 {
		t.Errorf("o servidor recebeu %d chamadas com token vazio, esperado 0", got.calls)
	}
}

// O ctx comanda a chamada: cancelado, a requisição nem sai.
func TestGetWithTokenRespectsContext(t *testing.T) {
	c, got := newAPIServer(t, 200, `{}`)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := c.getWithToken(ctx, "tok", "/x", nil, &item{})

	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, esperado context.Canceled", err)
	}
	got.mu.Lock()
	defer got.mu.Unlock()
	if got.calls != 0 {
		t.Errorf("o servidor recebeu %d chamadas com o ctx cancelado, esperado 0", got.calls)
	}
}

// Servidor fora do ar vira erro comum (e não *APIError: não houve resposta).
func TestGetWithTokenServerDown(t *testing.T) {
	c, _ := newAPIServer(t, 200, `{}`)
	down := httptest.NewServer(http.NotFoundHandler())
	c.baseURL = down.URL
	down.Close()

	_, err := c.getWithToken(context.Background(), "tok", "/x", nil, &item{})

	if err == nil {
		t.Fatal("com o servidor fora do ar, deveria devolver erro")
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		t.Errorf("sem resposta não existe status: não deveria ser *APIError: %v", err)
	}
}

// O http.Client padrão do Go não tem limite de tempo; o do Client precisa ter.
func TestNewClientDefaults(t *testing.T) {
	c := NewClient(nil, nil)

	if c.httpClient == nil || c.httpClient.Timeout <= 0 {
		t.Error("o http.Client do Client precisa ter Timeout maior que zero")
	}
	if c.baseURL != "https://api.spotify.com/v1" {
		t.Errorf("baseURL = %q", c.baseURL)
	}
}
