package spotify

import (
	"context"
	"errors"
	"strings"
	"testing"
)

const playingBody = `{
	"is_playing": true,
	"progress_ms": 5000,
	"currently_playing_type": "track",
	"item": {
		"id": "t1", "name": "Song", "duration_ms": 200000,
		"artists": [{"name": "Artist"}],
		"album": {"name": "Album", "images": [{"url": "u0"}, {"url": "u1"}, {"url": "u2"}]}
	}
}`

// Chamada certa: GET em /me/player/currently-playing, sem query, e o token É O DO
// USUÁRIO pedido (o userID chega ao store).
func TestCurrentlyPlayingRequest(t *testing.T) {
	store := newMemStore(map[string]Token{"ana": validTok("ana"), "bia": validTok("bia")})
	c, got := newUserClient(t, 200, playingBody, store, &fakeRefresher{})

	if _, err := c.CurrentlyPlaying(context.Background(), "ana"); err != nil {
		t.Fatalf("CurrentlyPlaying() erro: %v", err)
	}

	got.mu.Lock()
	method, path, query := got.method, got.path, got.query
	got.mu.Unlock()
	if method != "GET" || path != "/me/player/currently-playing" {
		t.Errorf("chamou %s %s, esperado GET /me/player/currently-playing", method, path)
	}
	if len(query) != 0 {
		t.Errorf("não deveria mandar query (sem additional_types, o podcast vem como item nulo), veio %v", query)
	}
	if h := lastAuthorization(got); h != "Bearer at-ana" {
		t.Errorf("Authorization = %q, esperado o token da Ana", h)
	}
	if store.loads["ana"] != 1 || store.loads["bia"] != 0 {
		t.Errorf("leituras no store = %v, esperado só a Ana", store.loads)
	}

	// Outro usuário: o token dele.
	if _, err := c.CurrentlyPlaying(context.Background(), "bia"); err != nil {
		t.Fatal(err)
	}
	if h := lastAuthorization(got); h != "Bearer at-bia" {
		t.Errorf("para a Bia, Authorization = %q", h)
	}
}

func TestCurrentlyPlayingReturnsThePlayback(t *testing.T) {
	store := newMemStore(map[string]Token{"ana": validTok("ana")})
	c, _ := newUserClient(t, 200, playingBody, store, &fakeRefresher{})

	pb, err := c.CurrentlyPlaying(context.Background(), "ana")

	if err != nil {
		t.Fatal(err)
	}
	if !pb.IsPlaying || pb.ProgressMS != 5000 || pb.Item == nil || pb.Item.Name != "Song" || pb.Item.DurationMS != 200000 {
		t.Errorf("playback = %+v / item %+v", pb, pb.Item)
	}
	if pb.Item.ArtistNames() != "Artist" || pb.Item.ImageURL() != "u1" {
		t.Errorf("artista = %q, imagem = %q", pb.Item.ArtistNames(), pb.Item.ImageURL())
	}
}

// 204 = nada tocando: NÃO é erro. Volta o Playback zerado.
func TestCurrentlyPlaying204MeansNothingPlaying(t *testing.T) {
	store := newMemStore(map[string]Token{"ana": validTok("ana")})
	c, _ := newUserClient(t, 204, ``, store, &fakeRefresher{})

	pb, err := c.CurrentlyPlaying(context.Background(), "ana")

	if err != nil {
		t.Fatalf("204 não é erro: %v", err)
	}
	if pb.IsPlaying || pb.Item != nil || pb.ProgressMS != 0 {
		t.Errorf("deveria vir zerado, veio %+v", pb)
	}
}

// Pausado: o Spotify devolve a faixa com is_playing=false. O cliente repassa como
// veio; quem decide o que mostrar é o service.
func TestCurrentlyPlayingPaused(t *testing.T) {
	store := newMemStore(map[string]Token{"ana": validTok("ana")})
	c, _ := newUserClient(t, 200, strings.Replace(playingBody, `"is_playing": true`, `"is_playing": false`, 1), store, &fakeRefresher{})

	pb, err := c.CurrentlyPlaying(context.Background(), "ana")

	if err != nil || pb.IsPlaying || pb.Item == nil {
		t.Errorf("pausado: (%+v, %v), esperado IsPlaying=false com Item preenchido", pb, err)
	}
}

// "item": null (anúncio ou podcast) é tratado: sem pânico, Item nil.
func TestCurrentlyPlayingNullItem(t *testing.T) {
	store := newMemStore(map[string]Token{"ana": validTok("ana")})
	c, _ := newUserClient(t, 200, `{"is_playing": true, "currently_playing_type": "ad", "item": null}`, store, &fakeRefresher{})

	pb, err := c.CurrentlyPlaying(context.Background(), "ana")

	if err != nil || pb.Item != nil || pb.Type != "ad" {
		t.Errorf("item nulo: (%+v, %v)", pb, err)
	}
}

// Erros do Spotify continuam *APIError (quem chama olha o status).
func TestCurrentlyPlayingSpotifyErrors(t *testing.T) {
	for _, status := range []int{401, 403, 429, 500} {
		store := newMemStore(map[string]Token{"ana": validTok("ana")})
		c, _ := newUserClient(t, status, `{"error":{"message":"x"}}`, store, &fakeRefresher{})

		pb, err := c.CurrentlyPlaying(context.Background(), "ana")

		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Status != status {
			t.Errorf("status %d: erro = %v, esperado *APIError com esse status", status, err)
		}
		if pb.IsPlaying || pb.Item != nil {
			t.Errorf("status %d: com erro, o Playback deveria vir zerado: %+v", status, pb)
		}
	}
}

// Sem token do usuário: ErrNoToken e o Spotify nem é chamado.
func TestCurrentlyPlayingWithoutToken(t *testing.T) {
	c, got := newUserClient(t, 200, playingBody, newMemStore(nil), &fakeRefresher{})

	_, err := c.CurrentlyPlaying(context.Background(), "ninguem")

	if !errors.Is(err, ErrNoToken) {
		t.Errorf("erro = %v, esperado ErrNoToken", err)
	}
	if got.calls != 0 {
		t.Errorf("o Spotify foi chamado %d vez(es)", got.calls)
	}
}

func TestCurrentlyPlayingEmptyUserID(t *testing.T) {
	c, got := newUserClient(t, 200, playingBody, newMemStore(nil), &fakeRefresher{})

	if _, err := c.CurrentlyPlaying(context.Background(), ""); err == nil {
		t.Error("usuário vazio deveria dar erro")
	}
	if got.calls != 0 {
		t.Error("o Spotify não pode ser chamado sem usuário")
	}
}

// Campo com o TIPO errado (is_playing como texto): o decodificador preenche os
// outros campos e só no fim reclama. Com erro, o resultado vem ZERADO (nunca um
// pedaço da resposta).
func TestCurrentlyPlayingWrongFieldTypeReturnsZeroValue(t *testing.T) {
	store := newMemStore(map[string]Token{"ana": validTok("ana")})
	c, _ := newUserClient(t, 200, `{"progress_ms": 5000, "is_playing": "sim", "item": {"name": "Song"}}`, store, &fakeRefresher{})

	pb, err := c.CurrentlyPlaying(context.Background(), "ana")

	if err == nil {
		t.Fatal("campo com tipo errado deveria dar erro")
	}
	if pb.IsPlaying || pb.ProgressMS != 0 || pb.Item != nil {
		t.Errorf("com erro, o Playback deveria vir zerado, veio %+v", pb)
	}
}

// Resposta que não é JSON: erro, sem repetir o corpo.
func TestCurrentlyPlayingGarbageBody(t *testing.T) {
	store := newMemStore(map[string]Token{"ana": validTok("ana")})
	c, _ := newUserClient(t, 200, `<html>CORPO-SECRETO</html>`, store, &fakeRefresher{})

	_, err := c.CurrentlyPlaying(context.Background(), "ana")

	if err == nil {
		t.Fatal("deveria dar erro")
	}
	if strings.Contains(err.Error(), "CORPO-SECRETO") {
		t.Errorf("o erro vazou o corpo: %v", err)
	}
}
