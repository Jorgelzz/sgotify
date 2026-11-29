package handlers

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jorgelzz/sgotify/internal/spotify"
)

// captureLog troca a saída do log por um buffer durante o teste e a RESTAURA no
// fim (t.Cleanup), para um teste não interferir nos outros nem no terminal.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(old) })
	return &buf
}

// decodeBody lê o corpo da resposta como um objeto JSON genérico.
func decodeBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("o corpo não é um JSON válido: %v\ncorpo: %q", err, rec.Body.String())
	}
	return got
}

// assertJSONResponse confere status, tipo de conteúdo e o conteúdo do JSON
// (comparação exata das chaves: nem a mais, nem a menos).
func assertJSONResponse(t *testing.T, rec *httptest.ResponseRecorder, status int, want map[string]any) {
	t.Helper()
	if rec.Code != status {
		t.Errorf("status = %d, esperado %d", rec.Code, status)
	}
	// rec.Result().Header é a cópia dos headers tirada NO MOMENTO do WriteHeader, ou
	// seja, o que um servidor de verdade enviaria. O rec.Header() mostra o mapa
	// "vivo" e aceitaria um header mudado tarde demais (que na vida real seria ignorado).
	if ct := rec.Result().Header.Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Errorf("Content-Type = %q, esperado application/json; charset=utf-8", ct)
	}
	got := decodeBody(t, rec)
	if len(got) != len(want) {
		t.Errorf("corpo = %v, esperado %v", got, want)
		return
	}
	for key, value := range want {
		if got[key] != value {
			t.Errorf("corpo[%q] = %v, esperado %v", key, got[key], value)
		}
	}
}

// ----------------------------------------------------------------- writeJSON

// A ORDEM importa em Go: header primeiro, depois WriteHeader, depois o corpo.
// Depois do WriteHeader, mudar o header não adianta mais (já foi enviado). O
// Content-Type e o status chegando certos provam a ordem.
func TestWriteJSON(t *testing.T) {
	rec := httptest.NewRecorder()

	writeJSON(rec, http.StatusCreated, map[string]any{"name": "Fazenda", "plays": 3})

	assertJSONResponse(t, rec, http.StatusCreated, map[string]any{"name": "Fazenda", "plays": float64(3)})
}

// Texto com acento, aspas e quebra de linha sobrevive à ida e volta.
func TestWriteJSONSpecialCharacters(t *testing.T) {
	rec := httptest.NewRecorder()
	value := "Não é \"fácil\"\nsegunda linha <b>&"

	writeJSON(rec, http.StatusOK, map[string]any{"title": value})

	if got := decodeBody(t, rec)["title"]; got != value {
		t.Errorf("title = %q, esperado %q", got, value)
	}
}

// Se o valor NÃO consegue virar JSON (um canal, por exemplo), o cliente recebe
// um 500 limpo, e não uma resposta pela metade com status 200. Por isso o JSON é
// montado em memória ANTES de qualquer byte ser enviado. O motivo vai ao log.
func TestWriteJSONUnencodableValueIsAnInternalError(t *testing.T) {
	logs := captureLog(t)
	rec := httptest.NewRecorder()

	writeJSON(rec, http.StatusOK, map[string]any{"bad": make(chan int)})

	assertJSONResponse(t, rec, http.StatusInternalServerError, map[string]any{"error": "internal error"})
	if !strings.Contains(logs.String(), "json") {
		t.Errorf("o motivo deveria ir ao log, log: %q", logs.String())
	}
}

// ---------------------------------------------------------------- writeError

func TestWriteError(t *testing.T) {
	rec := httptest.NewRecorder()

	writeError(rec, http.StatusBadRequest, "limit must be an integer from 1 to 50")

	assertJSONResponse(t, rec, http.StatusBadRequest, map[string]any{"error": "limit must be an integer from 1 to 50"})
}

// ------------------------------------------------------------- upstreamError

// Quem nunca fez login no Spotify (ErrNoToken) recebe 401 com o caminho do login,
// para o front poder mandar a pessoa para lá. Funciona mesmo que o erro tenha
// sido "embrulhado" por outra camada (%w), por isso o errors.Is.
func TestUpstreamErrorNoToken(t *testing.T) {
	wrapped := fmt.Errorf("lendo o token: %w", spotify.ErrNoToken)
	for name, err := range map[string]error{"direto": spotify.ErrNoToken, "embrulhado": wrapped} {
		t.Run(name, func(t *testing.T) {
			rec := httptest.NewRecorder()

			upstreamError(rec, err)

			assertJSONResponse(t, rec, http.StatusUnauthorized, map[string]any{
				"error":     "not logged in to Spotify",
				"login_url": "/login",
			})
		})
	}
}

// Qualquer outra falha do Spotify vira 502 (o problema é de quem está do outro
// lado), com mensagem GENÉRICA. O erro real vai SÓ para o log: ele pode conter
// endereços, mensagens do Spotify, detalhes que não são da conta do cliente.
func TestUpstreamErrorHidesTheDetail(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{"erro comum", errors.New("dial tcp 10.0.0.7:443: DETALHE-INTERNO")},
		{"erro de API do Spotify", &spotify.APIError{Status: 403, Message: "DETALHE-INTERNO do Spotify"}},
		{"erro embrulhado", fmt.Errorf("camada: %w", errors.New("DETALHE-INTERNO"))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := captureLog(t)
			rec := httptest.NewRecorder()

			upstreamError(rec, tt.err)

			assertJSONResponse(t, rec, http.StatusBadGateway, map[string]any{"error": "could not reach Spotify"})
			if strings.Contains(rec.Body.String(), "DETALHE-INTERNO") {
				t.Errorf("o corpo vazou o detalhe interno: %s", rec.Body.String())
			}
			if !strings.Contains(logs.String(), "DETALHE-INTERNO") {
				t.Errorf("o erro real deveria ir ao log, log: %q", logs.String())
			}
		})
	}
}

// O 401 do "não logou no Spotify" é uma situação normal (não um defeito): não
// precisa poluir o log como se fosse erro.
func TestUpstreamErrorNoTokenIsNotLogged(t *testing.T) {
	logs := captureLog(t)

	upstreamError(httptest.NewRecorder(), spotify.ErrNoToken)

	if logs.Len() != 0 {
		t.Errorf("ErrNoToken é esperado e não deveria ir ao log, log: %q", logs.String())
	}
}

// -------------------------------------------------------------- userOrReject

// Com usuário no context (o que o RequireSession deixa), devolve o usuário e NÃO
// escreve nada na resposta (o handler segue).
func TestUserOrRejectWithUser(t *testing.T) {
	rec := httptest.NewRecorder()

	id, ok := userOrReject(rec, asUser("ana", "/api/x"))

	if !ok || id != "ana" {
		t.Errorf("userOrReject = (%q, %v), esperado (ana, true)", id, ok)
	}
	if rec.Body.Len() != 0 || len(rec.Result().Header) != 0 {
		t.Errorf("não deveria escrever nada: corpo %q, headers %v", rec.Body.String(), rec.Result().Header)
	}
}

// Sem usuário (ou vazio), responde 401 com o login_url e devolve false: o handler PARA.
func TestUserOrRejectWithoutUser(t *testing.T) {
	for name, r := range map[string]*http.Request{
		"sem usuário":           httptest.NewRequest(http.MethodGet, "/api/x", nil),
		"usuário vazio":         asUser("", "/api/x"),
		"só a query diz quem é": httptest.NewRequest(http.MethodGet, "/api/x?user=ana", nil),
	} {
		t.Run(name, func(t *testing.T) {
			rec := httptest.NewRecorder()

			id, ok := userOrReject(rec, r)

			if ok || id != "" {
				t.Errorf("userOrReject = (%q, %v), esperado ('', false)", id, ok)
			}
			assertJSONResponse(t, rec, http.StatusUnauthorized, map[string]any{
				"error":     "authentication required",
				"login_url": "/login",
			})
		})
	}
}

// -------------------------------------------------------------- internalError

func TestInternalErrorHidesTheDetail(t *testing.T) {
	logs := captureLog(t)
	rec := httptest.NewRecorder()

	internalError(rec, errors.New("pq: password authentication failed DETALHE-INTERNO"))

	assertJSONResponse(t, rec, http.StatusInternalServerError, map[string]any{"error": "internal error"})
	if strings.Contains(rec.Body.String(), "DETALHE-INTERNO") {
		t.Errorf("o corpo vazou o detalhe interno: %s", rec.Body.String())
	}
	if !strings.Contains(logs.String(), "DETALHE-INTERNO") {
		t.Errorf("o erro real deveria ir ao log, log: %q", logs.String())
	}
}
