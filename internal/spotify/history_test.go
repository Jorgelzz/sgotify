package spotify

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// Duas faixas do histórico, a mais recente primeiro (como o Spotify manda). O
// played_at tem milissegundos, e a segunda faixa é um arquivo local (id nulo).
const recentBody = `{
	"items": [
		{
			"played_at": "2026-11-29T11:59:30.123Z",
			"track": {
				"id": "t1", "name": "Song One", "duration_ms": 200000,
				"artists": [{"name": "Artist A"}, {"name": "Artist B"}],
				"album": {"name": "Album", "images": [{"url": "u0"}, {"url": "u1"}, {"url": "u2"}]}
			}
		},
		{
			"played_at": "2026-11-29T11:50:00.000Z",
			"track": {"id": null, "name": "Arquivo local", "artists": [{"name": "Eu"}], "album": {"name": "", "images": []}}
		}
	],
	"limit": 50
}`

// Chamada certa: GET em /me/player/recently-played com limit=50 e NADA mais (sem
// after quando o tempo é zero), e o token É O DO USUÁRIO pedido.
func TestRecentlyPlayedRequestWithoutAfter(t *testing.T) {
	store := newMemStore(map[string]Token{"ana": validTok("ana"), "bia": validTok("bia")})
	c, got := newUserClient(t, 200, recentBody, store, &fakeRefresher{})

	if _, err := c.RecentlyPlayed(context.Background(), "ana", time.Time{}); err != nil {
		t.Fatalf("RecentlyPlayed() erro: %v", err)
	}

	got.mu.Lock()
	method, path, query := got.method, got.path, got.query
	got.mu.Unlock()
	if method != "GET" || path != "/me/player/recently-played" {
		t.Errorf("chamou %s %s, esperado GET /me/player/recently-played", method, path)
	}
	if query.Get("limit") != "50" {
		t.Errorf("limit = %q, esperado 50 (o máximo do Spotify)", query.Get("limit"))
	}
	if query.Has("after") {
		t.Errorf("com o tempo zero o parâmetro after não deve ir, veio %q", query.Get("after"))
	}
	if len(query) != 1 {
		t.Errorf("a query deveria ter só o limit, veio %v", query)
	}
	if h := lastAuthorization(got); h != "Bearer at-ana" {
		t.Errorf("Authorization = %q, esperado o token da Ana", h)
	}
	if store.loads["ana"] != 1 || store.loads["bia"] != 0 {
		t.Errorf("leituras no store = %v, esperado só a Ana", store.loads)
	}

	// Outro usuário: o token dele.
	if _, err := c.RecentlyPlayed(context.Background(), "bia", time.Time{}); err != nil {
		t.Fatal(err)
	}
	if h := lastAuthorization(got); h != "Bearer at-bia" {
		t.Errorf("para a Bia, Authorization = %q", h)
	}
}

// O after vai em MILISSEGUNDOS Unix (não segundos, nem RFC 3339). O valor esperado
// foi calculado à parte: 2026-11-29T12:00:00.123Z = 1795953600123 ms.
func TestRecentlyPlayedSendsAfterInMilliseconds(t *testing.T) {
	store := newMemStore(map[string]Token{"ana": validTok("ana")})
	c, got := newUserClient(t, 200, recentBody, store, &fakeRefresher{})
	after := time.Date(2026, 11, 29, 12, 0, 0, 123_000_000, time.UTC)

	if _, err := c.RecentlyPlayed(context.Background(), "ana", after); err != nil {
		t.Fatal(err)
	}

	got.mu.Lock()
	query := got.query
	got.mu.Unlock()
	if v := query.Get("after"); v != "1795953600123" {
		t.Errorf("after = %q, esperado 1795953600123 (ms)", v)
	}
	if query.Get("limit") != "50" {
		t.Errorf("limit = %q, esperado 50 junto com o after", query.Get("limit"))
	}
	if len(query) != 2 {
		t.Errorf("a query deveria ter só limit e after, veio %v", query)
	}
}

// O instante é o mesmo em qualquer fuso: o valor enviado não depende do fuso do
// time.Time recebido (o banco devolve UTC, mas ninguém deve precisar saber).
func TestRecentlyPlayedAfterIgnoresTheTimeZone(t *testing.T) {
	store := newMemStore(map[string]Token{"ana": validTok("ana")})
	c, got := newUserClient(t, 200, recentBody, store, &fakeRefresher{})
	saoPaulo := time.FixedZone("BRT", -3*60*60)
	after := time.Date(2026, 11, 29, 9, 0, 0, 123_000_000, saoPaulo) // = 12:00:00.123Z

	if _, err := c.RecentlyPlayed(context.Background(), "ana", after); err != nil {
		t.Fatal(err)
	}

	got.mu.Lock()
	v := got.query.Get("after")
	got.mu.Unlock()
	if v != "1795953600123" {
		t.Errorf("after = %q, esperado 1795953600123 (o mesmo instante)", v)
	}
}

func TestRecentlyPlayedParsesTheItems(t *testing.T) {
	store := newMemStore(map[string]Token{"ana": validTok("ana")})
	c, _ := newUserClient(t, 200, recentBody, store, &fakeRefresher{})

	items, err := c.RecentlyPlayed(context.Background(), "ana", time.Time{})

	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("%d itens, esperado 2", len(items))
	}
	first := items[0]
	if want := time.Date(2026, 11, 29, 11, 59, 30, 123_000_000, time.UTC); !first.PlayedAt.Equal(want) {
		t.Errorf("PlayedAt = %v, esperado %v (com os milissegundos)", first.PlayedAt, want)
	}
	if first.Track.ID != "t1" || first.Track.Name != "Song One" {
		t.Errorf("faixa = %+v", first.Track)
	}
	if first.Track.ArtistNames() != "Artist A, Artist B" || first.Track.ImageURL() != "u1" {
		t.Errorf("artistas = %q, capa = %q", first.Track.ArtistNames(), first.Track.ImageURL())
	}
	// A ordem do Spotify é preservada (a mais recente primeiro).
	if items[1].Track.Name != "Arquivo local" || !items[0].PlayedAt.After(items[1].PlayedAt) {
		t.Errorf("a ordem mudou: %v / %v", items[0].Track.Name, items[1].Track.Name)
	}
}

// Arquivo local: "id": null vira ID vazio (sem erro). Quem usa decide ignorar.
// Faixa nula também não derruba a leitura.
func TestRecentlyPlayedToleratesNullIDsAndNullTracks(t *testing.T) {
	store := newMemStore(map[string]Token{"ana": validTok("ana")})
	body := `{"items":[
		{"played_at":"2026-11-29T11:00:00.000Z","track":{"id":null,"name":"local"}},
		{"played_at":"2026-11-29T10:00:00.000Z","track":null}
	]}`
	c, _ := newUserClient(t, 200, body, store, &fakeRefresher{})

	items, err := c.RecentlyPlayed(context.Background(), "ana", time.Time{})

	if err != nil || len(items) != 2 {
		t.Fatalf("(%d itens, %v), esperado 2 itens sem erro", len(items), err)
	}
	if items[0].Track.ID != "" || items[0].Track.Name != "local" {
		t.Errorf("id nulo: %+v", items[0].Track)
	}
	if items[1].Track.ID != "" || items[1].Track.Name != "" {
		t.Errorf("faixa nula deveria vir zerada: %+v", items[1].Track)
	}
}

// Nada novo desde o `after`: lista vazia, sem erro (acontece o tempo todo).
func TestRecentlyPlayedEmptyList(t *testing.T) {
	store := newMemStore(map[string]Token{"ana": validTok("ana")})
	for name, body := range map[string]string{"items vazio": `{"items":[]}`, "sem items": `{}`} {
		c, _ := newUserClient(t, 200, body, store, &fakeRefresher{})

		items, err := c.RecentlyPlayed(context.Background(), "ana", time.Time{})

		if err != nil || len(items) != 0 {
			t.Errorf("%s: (%v, %v), esperado lista vazia sem erro", name, items, err)
		}
	}
}

// 204 (sem conteúdo) não é erro: nada a devolver.
func TestRecentlyPlayed204IsNotAnError(t *testing.T) {
	store := newMemStore(map[string]Token{"ana": validTok("ana")})
	c, _ := newUserClient(t, 204, ``, store, &fakeRefresher{})

	items, err := c.RecentlyPlayed(context.Background(), "ana", time.Time{})

	if err != nil || len(items) != 0 {
		t.Errorf("204: (%v, %v), esperado lista vazia sem erro", items, err)
	}
}

// Erros do Spotify continuam *APIError (o coletor olha o status), e com erro o
// resultado vem vazio.
func TestRecentlyPlayedSpotifyErrors(t *testing.T) {
	for _, status := range []int{401, 403, 429, 500} {
		store := newMemStore(map[string]Token{"ana": validTok("ana")})
		c, _ := newUserClient(t, status, `{"error":{"message":"x"}}`, store, &fakeRefresher{})

		items, err := c.RecentlyPlayed(context.Background(), "ana", time.Time{})

		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Status != status {
			t.Errorf("status %d: erro = %v, esperado *APIError com esse status", status, err)
		}
		if len(items) != 0 {
			t.Errorf("status %d: com erro, a lista deveria vir vazia: %v", status, items)
		}
	}
}

// Sem token do usuário: ErrNoToken e o Spotify nem é chamado (o coletor usa isso
// para PULAR quem ainda não entrou, ou revogou o acesso).
func TestRecentlyPlayedWithoutToken(t *testing.T) {
	c, got := newUserClient(t, 200, recentBody, newMemStore(nil), &fakeRefresher{})

	_, err := c.RecentlyPlayed(context.Background(), "ninguem", time.Time{})

	if !errors.Is(err, ErrNoToken) {
		t.Errorf("erro = %v, esperado ErrNoToken", err)
	}
	if got.calls != 0 {
		t.Errorf("o Spotify foi chamado %d vez(es)", got.calls)
	}
}

func TestRecentlyPlayedEmptyUserID(t *testing.T) {
	c, got := newUserClient(t, 200, recentBody, newMemStore(nil), &fakeRefresher{})

	if _, err := c.RecentlyPlayed(context.Background(), "", time.Time{}); err == nil {
		t.Error("usuário vazio deveria dar erro")
	}
	if got.calls != 0 {
		t.Error("o Spotify não pode ser chamado sem usuário")
	}
}

// Campo com o TIPO errado (played_at que não é data): erro, e o resultado vem
// vazio (nunca um pedaço da resposta).
func TestRecentlyPlayedWrongFieldTypeReturnsNothing(t *testing.T) {
	store := newMemStore(map[string]Token{"ana": validTok("ana")})
	body := `{"items":[
		{"played_at":"2026-11-29T11:00:00.000Z","track":{"id":"t1"}},
		{"played_at":"ontem","track":{"id":"t2"}}
	]}`
	c, _ := newUserClient(t, 200, body, store, &fakeRefresher{})

	items, err := c.RecentlyPlayed(context.Background(), "ana", time.Time{})

	if err == nil {
		t.Fatal("played_at inválido deveria dar erro")
	}
	if len(items) != 0 {
		t.Errorf("com erro, a lista deveria vir vazia (e não a metade lida): %v", items)
	}
}

// Resposta que não é JSON: erro, sem repetir o corpo.
func TestRecentlyPlayedGarbageBody(t *testing.T) {
	store := newMemStore(map[string]Token{"ana": validTok("ana")})
	c, _ := newUserClient(t, 200, `<html>CORPO-SECRETO</html>`, store, &fakeRefresher{})

	_, err := c.RecentlyPlayed(context.Background(), "ana", time.Time{})

	if err == nil {
		t.Fatal("deveria dar erro")
	}
	if strings.Contains(err.Error(), "CORPO-SECRETO") {
		t.Errorf("o erro vazou o corpo: %v", err)
	}
}
