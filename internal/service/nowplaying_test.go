package service

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sort"
	"testing"

	"github.com/jorgelzz/sgotify/internal/spotify"
)

// fakePlayer responde por usuário e REGISTRA para quem foi perguntado: assim o
// teste prova não só o resultado, mas "quem foi consultado".
type fakePlayer struct {
	byUser map[string]spotify.Playback
	err    error
	asked  []string
}

func (f *fakePlayer) CurrentlyPlaying(_ context.Context, userID string) (spotify.Playback, error) {
	f.asked = append(f.asked, userID)
	if f.err != nil {
		return spotify.Playback{}, f.err
	}
	return f.byUser[userID], nil
}

func track() *spotify.Track {
	return &spotify.Track{
		ID:         "t1",
		Name:       "Get Lucky",
		DurationMS: 369000,
		Artists:    []spotify.Artist{{Name: "Daft Punk"}, {Name: "Pharrell Williams"}},
		Album: spotify.Album{
			Name:   "Random Access Memories",
			Images: []spotify.Image{{URL: "big"}, {URL: "mid"}, {URL: "small"}},
		},
	}
}

func playing(item *spotify.Track) spotify.Playback {
	return spotify.Playback{IsPlaying: true, ProgressMS: 12345, Type: "track", Item: item}
}

func get(t *testing.T, p *fakePlayer, user string) (NowPlaying, error) {
	t.Helper()
	return NewNowPlayingService(p).Get(context.Background(), user)
}

// Tocando: o formato do Spotify vira o NOSSO formato.
func TestNowPlayingTranslatesAPlayingTrack(t *testing.T) {
	p := &fakePlayer{byUser: map[string]spotify.Playback{"ana": playing(track())}}

	got, err := get(t, p, "ana")

	if err != nil {
		t.Fatal(err)
	}
	want := NowPlaying{
		Playing:    true,
		Track:      "Get Lucky",
		Artist:     "Daft Punk, Pharrell Williams",
		Image:      "mid",
		ProgressMS: 12345,
		DurationMS: 369000,
	}
	if got != want {
		t.Errorf("Get() = %+v\nesperado %+v", got, want)
	}
}

// O service pergunta pelo usuário CERTO, uma vez.
func TestNowPlayingAsksForTheRightUser(t *testing.T) {
	p := &fakePlayer{byUser: map[string]spotify.Playback{"ana": playing(track())}}

	get(t, p, "ana")

	if !reflect.DeepEqual(p.asked, []string{"ana"}) {
		t.Errorf("consultados = %v, esperado só [ana]", p.asked)
	}
}

// Cada pessoa recebe a SUA música: o resultado de uma não vaza para a outra.
func TestNowPlayingKeepsUsersApart(t *testing.T) {
	other := track()
	other.Name = "Outra Musica"
	p := &fakePlayer{byUser: map[string]spotify.Playback{
		"ana": playing(track()),
		"bia": playing(other),
	}}

	a, _ := get(t, p, "ana")
	b, _ := get(t, p, "bia")
	c, _ := get(t, p, "cris") // ninguém tocando

	if a.Track != "Get Lucky" || b.Track != "Outra Musica" {
		t.Errorf("faixas = (%q, %q), esperado (Get Lucky, Outra Musica)", a.Track, b.Track)
	}
	if c.Playing || c.Track != "" {
		t.Errorf("a Cris não ouve nada, veio %+v", c)
	}
}

// Quando NÃO está tocando (pausado, nada tocando, anúncio/podcast sem faixa), o
// resultado é TUDO zerado: nem o nome da faixa pausada vaza.
func TestNowPlayingNotPlayingLeaksNothing(t *testing.T) {
	paused := playing(track())
	paused.IsPlaying = false

	tests := map[string]spotify.Playback{
		"pausado (o Spotify manda a faixa com is_playing=false)": paused,
		"nada tocando (204: Playback zerado)":                    {},
		"tocando mas sem faixa (anúncio/podcast: item nulo)":     {IsPlaying: true, ProgressMS: 500, Type: "ad", Item: nil},
		"pausado sem faixa": {IsPlaying: false, ProgressMS: 500},
	}
	for name, pb := range tests {
		t.Run(name, func(t *testing.T) {
			p := &fakePlayer{byUser: map[string]spotify.Playback{"ana": pb}}

			got, err := get(t, p, "ana")

			if err != nil {
				t.Fatal(err)
			}
			if got != (NowPlaying{}) {
				t.Errorf("Get() = %+v, esperado tudo zerado (Playing=false e nada da faixa)", got)
			}
		})
	}
}

// Faixa sem artista e sem capa: não dá pânico; os campos vêm vazios.
func TestNowPlayingTrackWithoutArtistOrImage(t *testing.T) {
	bare := &spotify.Track{Name: "So Nome", DurationMS: 1000}
	p := &fakePlayer{byUser: map[string]spotify.Playback{"ana": playing(bare)}}

	got, err := get(t, p, "ana")

	if err != nil {
		t.Fatal(err)
	}
	want := NowPlaying{Playing: true, Track: "So Nome", ProgressMS: 12345, DurationMS: 1000}
	if got != want {
		t.Errorf("Get() = %+v, esperado %+v", got, want)
	}
}

// Sem usuário: ErrNoUser ANTES de qualquer consulta (o player nem é chamado).
func TestNowPlayingEmptyUserIsErrNoUser(t *testing.T) {
	p := &fakePlayer{byUser: map[string]spotify.Playback{"": playing(track())}}

	got, err := get(t, p, "")

	if !errors.Is(err, ErrNoUser) {
		t.Errorf("erro = %v, esperado ErrNoUser", err)
	}
	if len(p.asked) != 0 {
		t.Errorf("o player foi consultado com usuário vazio: %v", p.asked)
	}
	if got != (NowPlaying{}) {
		t.Errorf("com erro, o resultado deveria vir zerado: %+v", got)
	}
}

// Erros do player passam INTACTOS (errors.Is/As funcionam): o handler precisa
// reconhecer "sem token" (401) e "erro do Spotify" (502). O ErrNoUser, por outro
// lado, é só do usuário vazio.
func TestNowPlayingPassesPlayerErrorsThrough(t *testing.T) {
	apiErr := &spotify.APIError{Status: 429, Message: "rate limit"}
	tests := []struct {
		name string
		err  error
		is   error
	}{
		{"sem token", spotify.ErrNoToken, spotify.ErrNoToken},
		{"sem token embrulhado", wrap(spotify.ErrNoToken), spotify.ErrNoToken},
		{"erro do Spotify", apiErr, apiErr},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := &fakePlayer{err: tt.err}

			got, err := get(t, p, "ana")

			if !errors.Is(err, tt.is) {
				t.Errorf("errors.Is(err, %v) = false; erro: %v", tt.is, err)
			}
			if errors.Is(err, ErrNoUser) {
				t.Error("um erro do player não é ErrNoUser")
			}
			if got != (NowPlaying{}) {
				t.Errorf("com erro, o resultado deveria vir zerado: %+v", got)
			}
		})
	}

	// E o *APIError continua acessível com errors.As (para ler o status).
	p := &fakePlayer{err: apiErr}
	_, err := get(t, p, "ana")
	var got *spotify.APIError
	if !errors.As(err, &got) || got.Status != 429 {
		t.Errorf("errors.As(*APIError) falhou: %v", err)
	}
}

func wrap(err error) error { return errors.Join(errors.New("contexto"), err) }

// O formato do JSON é parte do contrato com o front: chaves exatas, e o
// progress_ms 0 (começo da faixa) NÃO some.
func TestNowPlayingJSONKeys(t *testing.T) {
	raw, err := json.Marshal(NowPlaying{Playing: true, Track: "t", Artist: "a", Image: "i", ProgressMS: 0, DurationMS: 0})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}

	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	want := []string{"artist", "duration_ms", "image", "playing", "progress_ms", "track"}
	if !reflect.DeepEqual(keys, want) {
		t.Errorf("chaves = %v, esperado %v", keys, want)
	}
	if m["playing"] != true || m["progress_ms"] != float64(0) {
		t.Errorf("valores = %v", m)
	}
}
