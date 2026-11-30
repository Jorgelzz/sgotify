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
)

// fakeTop responde o que o teste mandar e REGISTRA para quem e com que limite foi
// perguntado.
type fakeTop struct {
	tracks []service.TrackCount
	err    error
	users  []string
	limits []int
}

func (f *fakeTop) Week(_ context.Context, userID string, limit int) ([]service.TrackCount, error) {
	f.users = append(f.users, userID)
	f.limits = append(f.limits, limit)
	if f.err != nil {
		return nil, f.err
	}
	return f.tracks, nil
}

func doTop(svc topAPI, r *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	TopWeek(svc)(rec, r)
	return rec
}

var twoTracks = []service.TrackCount{
	{TrackID: "id-secreto-1", Name: "Get Lucky", Artist: "Daft Punk", ImageURL: "https://img/1", Plays: 7},
	{TrackID: "id-secreto-2", Name: "One More Time", Artist: "Daft Punk", ImageURL: "https://img/2", Plays: 3},
}

// O limit: opcional, padrão 10, inteiro de 1 a 50. Fora disso, 400 e o service NEM
// é chamado (não adianta ir ao banco com um pedido inválido).
func TestTopWeekLimit(t *testing.T) {
	tests := []struct {
		query     string
		wantLimit int // 0 = deve dar 400
	}{
		{"", 10},
		{"?limit=", 10}, // presente mas vazio: vale o padrão
		{"?limit=1", 1},
		{"?limit=10", 10},
		{"?limit=50", 50},
		{"?limit=0", 0},
		{"?limit=51", 0},
		{"?limit=-3", 0},
		{"?limit=abc", 0},
		{"?limit=1.5", 0},
		{"?limit=%205", 0},                 // " 5": com espaço não é inteiro
		{"?limit=99999999999999999999", 0}, // não cabe num int
	}
	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			svc := &fakeTop{tracks: twoTracks}

			rec := doTop(svc, asUser("ana", "/api/top-week"+tt.query))

			if tt.wantLimit == 0 {
				assertJSONResponse(t, rec, http.StatusBadRequest, map[string]any{
					"error": "limit must be an integer from 1 to 50",
				})
				if len(svc.users) != 0 {
					t.Error("com limit inválido o service não deveria ser chamado")
				}
				return
			}
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, esperado 200", rec.Code)
			}
			if len(svc.limits) != 1 || svc.limits[0] != tt.wantLimit {
				t.Errorf("o service recebeu limit %v, esperado [%d]", svc.limits, tt.wantLimit)
			}
		})
	}
}

// O formato: {"tracks": [{track, artist, image, plays}, ...]} na ordem do service.
// O ID da faixa NÃO aparece.
func TestTopWeekResponseShape(t *testing.T) {
	svc := &fakeTop{tracks: twoTracks}

	rec := doTop(svc, asUser("ana", "/api/top-week"))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, esperado 200", rec.Code)
	}
	if ct := rec.Result().Header.Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Errorf("Content-Type = %q", ct)
	}
	body := decodeBody(t, rec)
	if len(body) != 1 {
		t.Errorf("o corpo deveria ter só a chave tracks, veio %v", body)
	}
	tracks, ok := body["tracks"].([]any)
	if !ok || len(tracks) != 2 {
		t.Fatalf("tracks = %v, esperado uma lista com 2 faixas", body["tracks"])
	}
	first, _ := tracks[0].(map[string]any)
	want := map[string]any{"track": "Get Lucky", "artist": "Daft Punk", "image": "https://img/1", "plays": float64(7)}
	if len(first) != len(want) {
		t.Errorf("1ª faixa = %v, esperado exatamente %v", first, want)
	}
	for k, v := range want {
		if first[k] != v {
			t.Errorf("1ª faixa[%q] = %v, esperado %v", k, first[k], v)
		}
	}
	if second, _ := tracks[1].(map[string]any); second["track"] != "One More Time" {
		t.Errorf("a ordem do service não foi mantida: %v", tracks)
	}
	if raw := rec.Body.String(); strings.Contains(raw, "id-secreto") || strings.Contains(strings.ToLower(raw), "track_id") {
		t.Errorf("o ID da faixa vazou: %s", raw)
	}
}

// Sem plays: "tracks": [] (lista vazia), NUNCA null: o front faz tracks.map(...) sem
// precisar checar null.
func TestTopWeekEmptyListIsNeverNull(t *testing.T) {
	for name, tracks := range map[string][]service.TrackCount{"nil": nil, "vazia": {}} {
		t.Run(name, func(t *testing.T) {
			rec := doTop(&fakeTop{tracks: tracks}, asUser("ana", "/api/top-week"))

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d", rec.Code)
			}
			if got := strings.TrimSpace(rec.Body.String()); got != `{"tracks":[]}` {
				t.Errorf("corpo = %s, esperado {\"tracks\":[]}", got)
			}
		})
	}
}

// O usuário vem SÓ do context (da sessão). Um ?user= na URL é ignorado.
func TestTopWeekAsksForTheSessionUser(t *testing.T) {
	svc := &fakeTop{}

	doTop(svc, asUser("ana", "/api/top-week?user=bia&limit=5"))

	if len(svc.users) != 1 || svc.users[0] != "ana" {
		t.Errorf("o service foi chamado para %v, esperado [ana] (o ?user= não manda nada)", svc.users)
	}
}

// Sem usuário: 401 e o service NÃO é chamado. Vale mesmo com limit inválido (quem
// não está logado leva 401 antes de qualquer outra coisa).
func TestTopWeekWithoutUserIs401(t *testing.T) {
	for _, target := range []string{"/api/top-week", "/api/top-week?limit=abc"} {
		t.Run(target, func(t *testing.T) {
			svc := &fakeTop{tracks: twoTracks}

			rec := doTop(svc, httptest.NewRequest(http.MethodGet, target, nil))

			assertUnauthenticated(t, rec)
			if len(svc.users) != 0 {
				t.Error("o service foi chamado sem usuário")
			}
		})
	}
}

// Erro do service (o banco caiu): 500 genérico; o detalhe vai SÓ para o log.
func TestTopWeekServiceErrorIs500(t *testing.T) {
	logs := captureLog(t)
	svc := &fakeTop{err: fmt.Errorf("top da semana: %w", errors.New("conexão recusada em 10.0.0.5:5432"))}

	rec := doTop(svc, asUser("ana", "/api/top-week"))

	assertJSONResponse(t, rec, http.StatusInternalServerError, map[string]any{"error": "internal error"})
	if strings.Contains(rec.Body.String(), "10.0.0.5") {
		t.Errorf("o detalhe interno vazou na resposta: %s", rec.Body.String())
	}
	if !strings.Contains(logs.String(), "10.0.0.5") {
		t.Errorf("o detalhe deveria ir para o log; log = %q", logs.String())
	}
}

// ErrNoUser do service é problema de autenticação (401), não do servidor (500).
func TestTopWeekErrNoUserIs401(t *testing.T) {
	rec := doTop(&fakeTop{err: service.ErrNoUser}, asUser("ana", "/api/top-week"))

	assertUnauthenticated(t, rec)
}

func TestTopWeekPanicsWithoutService(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("TopWeek(nil) deveria entrar em pânico (erro de programação)")
		}
	}()

	TopWeek(nil)
}
