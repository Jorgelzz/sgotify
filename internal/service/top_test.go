package service

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jorgelzz/sgotify/internal/storage"
)

// topNow é o "agora" congelado dos testes do top (o relógio é injetado).
var topNow = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

type betweenCall struct {
	user     string
	from, to time.Time
}

// fakePlays é o histórico de brinquedo: uma gaveta por usuário e, como o banco de
// verdade, Between devolve só o que está em [from, to) DAQUELE usuário.
type fakePlays struct {
	byUser map[string][]storage.Play
	err    error
	calls  []betweenCall
}

func newFakePlays() *fakePlays { return &fakePlays{byUser: map[string][]storage.Play{}} }

func (f *fakePlays) Between(_ context.Context, userID string, from, to time.Time) ([]storage.Play, error) {
	f.calls = append(f.calls, betweenCall{userID, from, to})
	if f.err != nil {
		return nil, f.err
	}
	var out []storage.Play
	for _, p := range f.byUser[userID] {
		if !p.PlayedAt.Before(from) && p.PlayedAt.Before(to) {
			out = append(out, p)
		}
	}
	return out, nil
}

// add põe plays de uma faixa na gaveta do usuário: `ago` é "há quanto tempo".
func (f *fakePlays) add(user, trackID string, ago ...time.Duration) {
	for _, d := range ago {
		f.byUser[user] = append(f.byUser[user], topPlay(trackID, d))
	}
}

func topPlay(trackID string, ago time.Duration) storage.Play {
	return storage.Play{
		PlayedAt:      topNow.Add(-ago),
		TrackID:       trackID,
		TrackName:     "Nome " + trackID,
		Artist:        "Artista " + trackID,
		AlbumImageURL: "img-" + trackID,
	}
}

func newTop(f *fakePlays) *TopService {
	s := NewTopService(f)
	s.now = func() time.Time { return topNow }
	return s
}

func week(t *testing.T, s *TopService, user string, limit int) []TrackCount {
	t.Helper()
	got, err := s.Week(context.Background(), user, limit)
	if err != nil {
		t.Fatalf("Week(%s, %d): %v", user, limit, err)
	}
	return got
}

func topIDs(tracks []TrackCount) []string {
	out := make([]string, 0, len(tracks))
	for _, tc := range tracks {
		out = append(out, tc.TrackID)
	}
	return out
}

func topPlays(tracks []TrackCount) []int {
	out := make([]int, 0, len(tracks))
	for _, tc := range tracks {
		out = append(out, tc.Plays)
	}
	return out
}

const (
	hour = time.Hour
	day  = 24 * time.Hour
)

// Conta os plays por faixa e ordena do mais ouvido para o menos ouvido, e traz os
// dados da faixa (nome, artista, capa).
func TestWeekCountsAndSortsByPlays(t *testing.T) {
	f := newFakePlays()
	f.add(ana, "um", day)                      // 1 play
	f.add(ana, "tres", 1*hour, 2*hour, 3*hour) // 3 plays
	f.add(ana, "dois", 4*hour, 5*hour)         // 2 plays
	s := newTop(f)

	got := week(t, s, ana, 10)

	if want := []string{"tres", "dois", "um"}; !slices.Equal(topIDs(got), want) {
		t.Errorf("ordem = %v, esperado %v", topIDs(got), want)
	}
	if want := []int{3, 2, 1}; !slices.Equal(topPlays(got), want) {
		t.Errorf("plays = %v, esperado %v", topPlays(got), want)
	}
	first := got[0]
	if first.Name != "Nome tres" || first.Artist != "Artista tres" || first.ImageURL != "img-tres" {
		t.Errorf("dados da faixa = %+v", first)
	}
}

const (
	ana = "ana"
	bia = "bia"
)

// EMPATE: quem foi tocado mais recentemente vem primeiro. Inserido nas duas
// ordens, o resultado é o mesmo: o map do Go não tem ordem, e o resultado não pode
// depender de sorte.
func TestWeekBreaksTiesByMostRecentPlay(t *testing.T) {
	for _, order := range [][]string{{"antiga", "recente"}, {"recente", "antiga"}} {
		f := newFakePlays()
		for _, id := range order {
			switch id {
			case "antiga":
				f.add(ana, id, 5*day, 6*day) // 2 plays, o último há 5 dias
			case "recente":
				f.add(ana, id, 1*hour, 3*day) // 2 plays, o último há 1 hora
			}
		}

		got := week(t, newTop(f), ana, 10)

		if want := []string{"recente", "antiga"}; !slices.Equal(topIDs(got), want) {
			t.Errorf("inserção %v: ordem = %v, esperado %v", order, topIDs(got), want)
		}
	}
}

// Empate total (mesmos plays e mesmo instante do último): decide o TrackID, para o
// resultado ser SEMPRE o mesmo.
func TestWeekTotalTieIsDecidedByTrackID(t *testing.T) {
	// Repete várias vezes: a ordem de um map muda a cada volta, então sem o critério
	// final o resultado só sairia certo por sorte, e a sorte não dura 40 vezes.
	for i := 0; i < 20; i++ {
		for _, order := range [][]string{{"b", "a", "c"}, {"c", "b", "a"}} {
			f := newFakePlays()
			for _, id := range order {
				f.add(ana, id, 2*hour)
			}

			got := week(t, newTop(f), ana, 10)

			if want := []string{"a", "b", "c"}; !slices.Equal(topIDs(got), want) {
				t.Fatalf("inserção %v (volta %d): ordem = %v, esperado %v", order, i, topIDs(got), want)
			}
		}
	}
}

func TestWeekRespectsTheLimit(t *testing.T) {
	f := newFakePlays()
	f.add(ana, "a", 1*hour, 2*hour, 3*hour, 4*hour, 5*hour)
	f.add(ana, "b", 1*hour, 2*hour, 3*hour, 4*hour)
	f.add(ana, "c", 1*hour, 2*hour, 3*hour)
	f.add(ana, "d", 1*hour, 2*hour)
	f.add(ana, "e", 1*hour)
	s := newTop(f)

	tests := []struct {
		limit int
		want  []string
	}{
		{1, []string{"a"}},
		{3, []string{"a", "b", "c"}},
		{5, []string{"a", "b", "c", "d", "e"}},
		{50, []string{"a", "b", "c", "d", "e"}}, // limite maior que as faixas: vêm todas
	}
	for _, tt := range tests {
		if got := topIDs(week(t, s, ana, tt.limit)); !slices.Equal(got, tt.want) {
			t.Errorf("limit %d: %v, esperado %v", tt.limit, got, tt.want)
		}
	}
}

// Limite < 1 não faz sentido (o handler já barra): devolve vazio, sem pânico (fatiar
// com limite negativo estouraria) e sem nem consultar o banco.
func TestWeekNonPositiveLimitReturnsEmpty(t *testing.T) {
	for _, limit := range []int{0, -1, -50} {
		f := newFakePlays()
		f.add(ana, "a", hour)

		got, err := newTop(f).Week(context.Background(), ana, limit)

		if err != nil || got == nil || len(got) != 0 {
			t.Errorf("limit %d: (%v, %v), esperado lista vazia (não nula) sem erro", limit, got, err)
		}
		if len(f.calls) != 0 {
			t.Errorf("limit %d: o banco foi consultado", limit)
		}
	}
}

// SÓ os plays DO usuário: a Bia ouviu muito mais, e nada disso aparece para a Ana.
func TestWeekOnlyCountsTheUsersOwnPlays(t *testing.T) {
	f := newFakePlays()
	f.add(ana, "da-ana", hour)
	f.add(bia, "da-bia", 1*hour, 2*hour, 3*hour, 4*hour)
	s := newTop(f)

	gotAna := week(t, s, ana, 10)
	gotBia := week(t, s, bia, 10)

	if want := []string{"da-ana"}; !slices.Equal(topIDs(gotAna), want) {
		t.Errorf("top da Ana = %v, esperado %v", topIDs(gotAna), want)
	}
	if want := []string{"da-bia"}; !slices.Equal(topIDs(gotBia), want) {
		t.Errorf("top da Bia = %v, esperado %v", topIDs(gotBia), want)
	}
	if len(f.calls) != 2 || f.calls[0].user != ana || f.calls[1].user != bia {
		t.Errorf("consultas = %+v, esperado uma para cada usuário pedido", f.calls)
	}
}

func TestWeekEmptyUserIsErrNoUser(t *testing.T) {
	f := newFakePlays()
	f.add("", "a", hour) // mesmo que existisse algo na gaveta sem dono

	got, err := newTop(f).Week(context.Background(), "", 10)

	if !errors.Is(err, ErrNoUser) {
		t.Errorf("erro = %v, esperado ErrNoUser", err)
	}
	if len(got) != 0 {
		t.Errorf("resultado = %v, esperado vazio", got)
	}
	if len(f.calls) != 0 {
		t.Error("o banco foi consultado sem usuário")
	}
}

// A janela são os ÚLTIMOS 7 DIAS: [agora - 7 dias, agora). O limite de baixo é
// inclusivo (exatamente 7 dias atrás ainda conta); 8 dias atrás, não.
func TestWeekWindowIsTheLastSevenDays(t *testing.T) {
	f := newFakePlays()
	f.add(ana, "agora-menos-1s", time.Second)
	f.add(ana, "seis-dias", 6*day)
	f.add(ana, "exatos-7-dias", 7*day)
	f.add(ana, "7-dias-e-1ms", 7*day+time.Millisecond)
	f.add(ana, "oito-dias", 8*day)
	f.add(ana, "futuro", -time.Hour) // relógio adiantado: fora, o fim é exclusivo

	got := week(t, newTop(f), ana, 50)

	want := []string{"agora-menos-1s", "seis-dias", "exatos-7-dias"} // todos com 1 play: empate pelo mais recente
	if !slices.Equal(topIDs(got), want) {
		t.Errorf("faixas na janela = %v, esperado %v", topIDs(got), want)
	}
	if len(f.calls) != 1 {
		t.Fatalf("%d consultas ao banco, esperado 1", len(f.calls))
	}
	if c := f.calls[0]; !c.from.Equal(topNow.Add(-7*day)) || !c.to.Equal(topNow) {
		t.Errorf("janela pedida = [%v, %v), esperado [%v, %v)", c.from, c.to, topNow.Add(-7*day), topNow)
	}
}

// A mesma faixa com nome mudado: vale o da jogada mais RECENTE.
func TestWeekUsesTheMetadataOfTheMostRecentPlay(t *testing.T) {
	f := newFakePlays()
	old := topPlay("t1", 3*day)
	old.TrackName, old.AlbumImageURL = "Nome Antigo", "capa-antiga"
	recent := topPlay("t1", hour)
	recent.TrackName, recent.AlbumImageURL = "Nome Novo", "capa-nova"
	f.byUser[ana] = []storage.Play{recent, old} // fora de ordem de propósito

	got := week(t, newTop(f), ana, 10)

	if len(got) != 1 || got[0].Plays != 2 || got[0].Name != "Nome Novo" || got[0].ImageURL != "capa-nova" {
		t.Errorf("got = %+v, esperado 1 faixa, 2 plays, com os dados do play mais recente", got)
	}
}

// Play sem TrackID (não deveria existir: o coletor já descarta) não vira uma faixa
// "sem nome" com a contagem de todos juntos.
func TestWeekIgnoresPlaysWithoutTrackID(t *testing.T) {
	f := newFakePlays()
	f.add(ana, "", 1*hour, 2*hour, 3*hour)
	f.add(ana, "a", 4*hour)

	got := week(t, newTop(f), ana, 10)

	if want := []string{"a"}; !slices.Equal(topIDs(got), want) {
		t.Errorf("faixas = %v, esperado %v", topIDs(got), want)
	}
}

// Sem plays na semana: lista vazia NÃO nula (vira [] no JSON, nunca null).
func TestWeekWithNoPlaysIsEmptyNotNil(t *testing.T) {
	got, err := newTop(newFakePlays()).Week(context.Background(), ana, 10)

	if err != nil || got == nil || len(got) != 0 {
		t.Errorf("(%v, %v), esperado lista vazia, não nula, sem erro", got, err)
	}
}

// Erro do banco passa com a causa preservada.
func TestWeekPassesStoreErrorsThrough(t *testing.T) {
	boom := errors.New("boom")
	f := newFakePlays()
	f.err = boom

	got, err := newTop(f).Week(context.Background(), ana, 10)

	if !errors.Is(err, boom) {
		t.Errorf("erro = %v, esperado que preserve a causa", err)
	}
	if len(got) != 0 {
		t.Errorf("com erro, o resultado deveria vir vazio: %v", got)
	}
}

// O formato JSON: só track, artist, image e plays (como o guide-structure §7). O ID da faixa NÃO sai (nem como
// "TrackID": um campo exportado sem tag sairia com o nome do campo).
func TestTrackCountJSONKeys(t *testing.T) {
	tc := TrackCount{TrackID: "id-secreto-123", Name: "N", Artist: "A", ImageURL: "I", Plays: 3}

	raw, err := json.Marshal(tc)
	if err != nil {
		t.Fatal(err)
	}

	var keys map[string]any
	if err := json.Unmarshal(raw, &keys); err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(keys))
	for k := range keys {
		got = append(got, k)
	}
	slices.Sort(got)
	if want := []string{"artist", "image", "plays", "track"}; !slices.Equal(got, want) {
		t.Errorf("chaves do JSON = %v, esperado %v", got, want)
	}
	if strings.Contains(string(raw), "id-secreto-123") {
		t.Errorf("o ID da faixa vazou no JSON: %s", raw)
	}
	if keys["plays"] != float64(3) {
		t.Errorf("plays = %v, esperado 3", keys["plays"])
	}
}
