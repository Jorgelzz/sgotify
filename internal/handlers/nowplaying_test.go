package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jorgelzz/sgotify/internal/service"
	"github.com/jorgelzz/sgotify/internal/session"
	"github.com/jorgelzz/sgotify/internal/spotify"
)

// fakeNowPlaying responde por usuário e REGISTRA para quem foi perguntado.
type fakeNowPlaying struct {
	byUser map[string]service.NowPlaying
	err    error
	asked  []string
}

func (f *fakeNowPlaying) Get(_ context.Context, userID string) (service.NowPlaying, error) {
	f.asked = append(f.asked, userID)
	if f.err != nil {
		return service.NowPlaying{}, f.err
	}
	return f.byUser[userID], nil
}

var playingNow = service.NowPlaying{
	Playing: true, Track: "Get Lucky", Artist: "Daft Punk", Image: "https://img/mid", ProgressMS: 12345, DurationMS: 369000,
}

// asUser monta a requisição COMO o RequireSession a deixaria depois de validar o
// cookie: o usuário no context.
func asUser(user, target string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, target, nil)
	return r.WithContext(session.WithUser(r.Context(), user))
}

func doNowPlaying(svc nowPlayingAPI, r *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	NowPlaying(svc)(rec, r)
	return rec
}

const unauthenticatedBody = "authentication required"

func assertUnauthenticated(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	assertJSONResponse(t, rec, http.StatusUnauthorized, map[string]any{
		"error":     unauthenticatedBody,
		"login_url": "/login",
	})
}

// Tocando: 200 com o JSON completo.
func TestNowPlayingPlaying(t *testing.T) {
	svc := &fakeNowPlaying{byUser: map[string]service.NowPlaying{"ana": playingNow}}

	rec := doNowPlaying(svc, asUser("ana", "/api/now-playing"))

	assertJSONResponse(t, rec, http.StatusOK, map[string]any{
		"playing":     true,
		"track":       "Get Lucky",
		"artist":      "Daft Punk",
		"image":       "https://img/mid",
		"progress_ms": float64(12345),
		"duration_ms": float64(369000),
	})
}

// Nada tocando ou pausado: SÓ {"playing": false}. E mesmo que o service devolvesse
// uma faixa junto com Playing=false (um erro dele), ela NÃO sai: o handler nem
// serializa o resultado nesse caso.
func TestNowPlayingNotPlayingSendsOnlyPlayingFalse(t *testing.T) {
	tests := map[string]service.NowPlaying{
		"zerado (nada tocando ou pausado)":          {},
		"service vazando a faixa com Playing=false": {Playing: false, Track: "FAIXA-PAUSADA", Artist: "ARTISTA-PAUSADO", Image: "IMG", ProgressMS: 5, DurationMS: 9},
	}
	for name, np := range tests {
		t.Run(name, func(t *testing.T) {
			svc := &fakeNowPlaying{byUser: map[string]service.NowPlaying{"ana": np}}

			rec := doNowPlaying(svc, asUser("ana", "/api/now-playing"))

			assertJSONResponse(t, rec, http.StatusOK, map[string]any{"playing": false})
			if strings.Contains(rec.Body.String(), "PAUSADA") || strings.Contains(rec.Body.String(), "PAUSADO") {
				t.Errorf("a faixa pausada vazou: %s", rec.Body.String())
			}
		})
	}
}

// O usuário vem SÓ do context (da sessão): o service recebe o dono da sessão,
// e nada que o cliente mande (query, cabeçalho, cookie) o troca.
func TestNowPlayingUsesOnlyTheSessionUser(t *testing.T) {
	svc := &fakeNowPlaying{byUser: map[string]service.NowPlaying{"ana": playingNow}}
	r := asUser("ana", "/api/now-playing?user=mallory&user_id=mallory&spotify_user_id=mallory&id=mallory")
	r.Header.Set("X-User-ID", "mallory")
	r.Header.Set("X-Spotify-User", "mallory")
	r.Header.Set("Authorization", "Bearer mallory")
	r.AddCookie(&http.Cookie{Name: "user", Value: "mallory"})

	doNowPlaying(svc, r)

	if len(svc.asked) != 1 || svc.asked[0] != "ana" {
		t.Errorf("o service foi consultado para %v, esperado só [ana] (o dono da sessão)", svc.asked)
	}
}

// Duas pessoas, duas respostas: cada requisição recebe a música DA SUA sessão.
func TestNowPlayingKeepsUsersApart(t *testing.T) {
	other := playingNow
	other.Track = "Outra Musica"
	svc := &fakeNowPlaying{byUser: map[string]service.NowPlaying{"ana": playingNow, "bia": other}}

	a := doNowPlaying(svc, asUser("ana", "/api/now-playing"))
	b := doNowPlaying(svc, asUser("bia", "/api/now-playing"))

	if got := decodeBody(t, a)["track"]; got != "Get Lucky" {
		t.Errorf("Ana recebeu %v", got)
	}
	if got := decodeBody(t, b)["track"]; got != "Outra Musica" {
		t.Errorf("Bia recebeu %v", got)
	}
}

// Sem usuário no context (alguém montou a rota sem o RequireSession): 401 e o
// service NEM é chamado. Fecha a porta mesmo se a camada de fora falhar.
func TestNowPlayingWithoutSessionUserIsRejected(t *testing.T) {
	tests := map[string]*http.Request{
		"sem usuário":               httptest.NewRequest(http.MethodGet, "/api/now-playing", nil),
		"usuário vazio":             asUser("", "/api/now-playing"),
		"query tentando ser alguém": httptest.NewRequest(http.MethodGet, "/api/now-playing?user=ana&user_id=ana", nil),
	}
	for name, r := range tests {
		t.Run(name, func(t *testing.T) {
			svc := &fakeNowPlaying{byUser: map[string]service.NowPlaying{"ana": playingNow}}

			rec := doNowPlaying(svc, r)

			assertUnauthenticated(t, rec)
			if len(svc.asked) != 0 {
				t.Errorf("o service foi consultado sem sessão: %v", svc.asked)
			}
			if strings.Contains(rec.Body.String(), "Get Lucky") {
				t.Error("dados de alguém vazaram para uma requisição sem sessão")
			}
		})
	}
}

// Sem token do Spotify: 401 com login_url (a pessoa precisa entrar de novo). Vale
// também embrulhado, e não é um defeito: não polui o log.
func TestNowPlayingNoTokenIs401WithLoginURL(t *testing.T) {
	wrapped := fmt.Errorf("música atual: %w", spotify.ErrNoToken)
	for name, err := range map[string]error{"direto": spotify.ErrNoToken, "embrulhado": wrapped} {
		t.Run(name, func(t *testing.T) {
			logs := captureLog(t)
			svc := &fakeNowPlaying{err: err}

			rec := doNowPlaying(svc, asUser("ana", "/api/now-playing"))

			assertJSONResponse(t, rec, http.StatusUnauthorized, map[string]any{
				"error":     "not logged in to Spotify",
				"login_url": "/login",
			})
			if logs.Len() != 0 {
				t.Errorf("ErrNoToken é esperado e não deveria ir ao log: %q", logs.String())
			}
		})
	}
}

// Qualquer outra falha: 502 com mensagem GENÉRICA; o detalhe real vai só ao log.
func TestNowPlayingUpstreamFailureIs502AndDoesNotLeak(t *testing.T) {
	tests := map[string]error{
		"erro comum":      errors.New("dial tcp 10.0.0.7:443: DETALHE-INTERNO"),
		"erro do Spotify": &spotify.APIError{Status: 429, Message: "DETALHE-INTERNO rate limit"},
		"embrulhado":      fmt.Errorf("música atual: %w", errors.New("DETALHE-INTERNO")),
	}
	for name, err := range tests {
		t.Run(name, func(t *testing.T) {
			logs := captureLog(t)
			svc := &fakeNowPlaying{err: err}

			rec := doNowPlaying(svc, asUser("ana", "/api/now-playing"))

			assertJSONResponse(t, rec, http.StatusBadGateway, map[string]any{"error": "could not reach Spotify"})
			if strings.Contains(rec.Body.String(), "DETALHE-INTERNO") {
				t.Errorf("o corpo vazou o detalhe: %s", rec.Body.String())
			}
			if !strings.Contains(logs.String(), "DETALHE-INTERNO") {
				t.Errorf("o erro real deveria ir ao log: %q", logs.String())
			}
		})
	}
}

// Se o service reclamar de "sem usuário" (não deveria chegar aqui), é 401 de
// autenticação, e não um 502 enganoso de "Spotify fora do ar".
func TestNowPlayingServiceErrNoUserIs401(t *testing.T) {
	svc := &fakeNowPlaying{err: fmt.Errorf("camada: %w", service.ErrNoUser)}

	rec := doNowPlaying(svc, asUser("ana", "/api/now-playing"))

	assertUnauthenticated(t, rec)
}

// Sem service é erro de programação: estoura na montagem, não numa requisição.
func TestNowPlayingPanicsWithoutService(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("NowPlaying(nil) deveria entrar em pânico na montagem")
		}
	}()

	NowPlaying(nil)
}
