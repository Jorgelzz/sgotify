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

// saoPaulo é UTC-3 fixo (o Brasil não tem mais horário de verão). Fuso fixo deixa o
// teste igual em qualquer máquina.
var saoPaulo = time.FixedZone("BRT", -3*60*60)

// at monta um instante no horário de São Paulo.
func at(year int, month time.Month, day, hour, min int) time.Time {
	return time.Date(year, month, day, hour, min, 0, 0, saoPaulo)
}

func calPlay(trackID string, when time.Time) storage.Play {
	return storage.Play{
		PlayedAt:      when.UTC(), // o banco devolve em UTC
		TrackID:       trackID,
		TrackName:     "Nome " + trackID,
		Artist:        "Artista " + trackID,
		AlbumImageURL: "img-" + trackID,
	}
}

func (f *fakePlays) addAt(user, trackID string, whens ...time.Time) {
	for _, w := range whens {
		f.byUser[user] = append(f.byUser[user], calPlay(trackID, w))
	}
}

func month(t *testing.T, f *fakePlays, user string, year int, m time.Month) []DayTop {
	t.Helper()
	got, err := NewCalendarService(f, saoPaulo).Month(context.Background(), user, year, m)
	if err != nil {
		t.Fatalf("Month(%s, %d-%02d): %v", user, year, m, err)
	}
	return got
}

func dates(days []DayTop) []string {
	out := make([]string, 0, len(days))
	for _, d := range days {
		out = append(out, d.Date)
	}
	return out
}

func winners(days []DayTop) []string {
	out := make([]string, 0, len(days))
	for _, d := range days {
		out = append(out, d.TrackID)
	}
	return out
}

// Por dia, vence a faixa com MAIS plays. A saída vem em ordem de data e só com os
// dias que tiveram plays.
func TestCalendarPicksTheMostPlayedTrackOfEachDay(t *testing.T) {
	f := newFakePlays()
	f.addAt(ana, "b", at(2026, 11, 6, 9, 0), at(2026, 11, 6, 10, 0), at(2026, 11, 6, 11, 0))
	f.addAt(ana, "a", at(2026, 11, 5, 8, 0), at(2026, 11, 5, 9, 0))
	f.addAt(ana, "c", at(2026, 11, 5, 20, 0)) // o mais recente do dia 5, mas só 1 play

	got := month(t, f, ana, 2026, time.November)

	if want := []string{"2026-11-05", "2026-11-06"}; !slices.Equal(dates(got), want) {
		t.Errorf("dias = %v, esperado %v (em ordem e só os com plays)", dates(got), want)
	}
	if want := []string{"a", "b"}; !slices.Equal(winners(got), want) {
		t.Errorf("vencedores = %v, esperado %v", winners(got), want)
	}
	if got[0].Plays != 2 || got[1].Plays != 3 {
		t.Errorf("plays = %d e %d, esperado 2 e 3", got[0].Plays, got[1].Plays)
	}
	if d := got[0]; d.Name != "Nome a" || d.Artist != "Artista a" || d.ImageURL != "img-a" {
		t.Errorf("dados do vencedor = %+v", d)
	}
}

// EMPATE no dia: vence a tocada por último. Empate total: o TrackID (o mesmo
// critério do top da semana).
func TestCalendarTies(t *testing.T) {
	f := newFakePlays()
	f.addAt(ana, "cedo", at(2026, 11, 5, 8, 0))
	f.addAt(ana, "tarde", at(2026, 11, 5, 22, 0))
	f.addAt(ana, "y", at(2026, 11, 6, 10, 0))
	f.addAt(ana, "x", at(2026, 11, 6, 10, 0)) // mesmo instante que o "y"

	got := month(t, f, ana, 2026, time.November)

	if want := []string{"tarde", "x"}; !slices.Equal(winners(got), want) {
		t.Errorf("vencedores = %v, esperado %v", winners(got), want)
	}
}

// O FUSO decide o dia. 23h30 em São Paulo do dia 10 já é 02h30 UTC do dia 11: tem
// que contar no dia 10. Agrupar pelo dia em UTC erraria aqui.
func TestCalendarGroupsByTheLocalDay(t *testing.T) {
	f := newFakePlays()
	f.addAt(ana, "noite", at(2026, 11, 10, 23, 30))                      // = 2026-11-11 02:30 UTC
	f.addAt(ana, "noite", time.Date(2026, 11, 11, 2, 0, 0, 0, time.UTC)) // = 2026-11-10 23:00 BRT
	f.addAt(ana, "manha-11", at(2026, 11, 11, 9, 0))                     // dia 11 de verdade

	got := month(t, f, ana, 2026, time.November)

	if want := []string{"2026-11-10", "2026-11-11"}; !slices.Equal(dates(got), want) {
		t.Fatalf("dias = %v, esperado %v (o dia é o de São Paulo)", dates(got), want)
	}
	if got[0].TrackID != "noite" || got[0].Plays != 2 {
		t.Errorf("dia 10 = %+v, esperado 'noite' com 2 plays", got[0])
	}
}

// O MÊS também é o do fuso: [1º dia 00:00 local, 1º dia do mês seguinte 00:00
// local). O começo é inclusivo e o fim, exclusivo.
func TestCalendarMonthWindowIsInTheConfiguredZone(t *testing.T) {
	f := newFakePlays()
	f.addAt(ana, "outubro", at(2026, 10, 31, 22, 0)) // = 01/11 01:00 UTC, mas é OUTUBRO aqui
	f.addAt(ana, "inicio", at(2026, 11, 1, 0, 0))    // exatamente o começo: entra
	f.addAt(ana, "fim", at(2026, 11, 30, 23, 0))     // = 01/12 02:00 UTC, mas é NOVEMBRO aqui
	f.addAt(ana, "dezembro", at(2026, 12, 1, 0, 0))  // exatamente o fim: fica de fora

	got := month(t, f, ana, 2026, time.November)

	if want := []string{"inicio", "fim"}; !slices.Equal(winners(got), want) {
		t.Errorf("vencedores = %v, esperado %v", winners(got), want)
	}
	if len(f.calls) != 1 {
		t.Fatalf("%d consultas, esperado 1", len(f.calls))
	}
	c := f.calls[0]
	if !c.from.Equal(at(2026, 11, 1, 0, 0)) || !c.to.Equal(at(2026, 12, 1, 0, 0)) {
		t.Errorf("janela pedida = [%v, %v), esperado [01/11 00:00 BRT, 01/12 00:00 BRT)", c.from, c.to)
	}
}

// Meses de tamanhos diferentes e a virada de ano: o fim é sempre o dia 1º do mês
// seguinte (nunca "dia 31" fixo).
func TestCalendarMonthLengthsAndYearRollover(t *testing.T) {
	tests := []struct {
		year     int
		m        time.Month
		from, to time.Time
	}{
		{2026, time.February, at(2026, 2, 1, 0, 0), at(2026, 3, 1, 0, 0)},  // 28 dias
		{2028, time.February, at(2028, 2, 1, 0, 0), at(2028, 3, 1, 0, 0)},  // bissexto
		{2026, time.April, at(2026, 4, 1, 0, 0), at(2026, 5, 1, 0, 0)},     // 30 dias
		{2026, time.December, at(2026, 12, 1, 0, 0), at(2027, 1, 1, 0, 0)}, // vira o ano
	}
	for _, tt := range tests {
		f := newFakePlays()
		month(t, f, ana, tt.year, tt.m)

		c := f.calls[0]
		if !c.from.Equal(tt.from) || !c.to.Equal(tt.to) {
			t.Errorf("%d-%02d: janela = [%v, %v), esperado [%v, %v)", tt.year, tt.m, c.from, c.to, tt.from, tt.to)
		}
	}
	// E o último dia de fevereiro de 2028 (29) aparece como dia de verdade.
	f := newFakePlays()
	f.addAt(ana, "bissexto", at(2028, 2, 29, 12, 0))
	if got := dates(month(t, f, ana, 2028, time.February)); !slices.Equal(got, []string{"2028-02-29"}) {
		t.Errorf("dias = %v, esperado [2028-02-29]", got)
	}
}

// Mês sem plays: lista vazia NÃO nula.
func TestCalendarEmptyMonthIsEmptyNotNil(t *testing.T) {
	got, err := NewCalendarService(newFakePlays(), saoPaulo).Month(context.Background(), ana, 2026, time.November)

	if err != nil || got == nil || len(got) != 0 {
		t.Errorf("(%v, %v), esperado lista vazia, não nula, sem erro", got, err)
	}
}

// SÓ os plays do usuário.
func TestCalendarOnlyUsesTheUsersOwnPlays(t *testing.T) {
	f := newFakePlays()
	f.addAt(ana, "da-ana", at(2026, 11, 5, 10, 0))
	f.addAt(bia, "da-bia", at(2026, 11, 5, 10, 0), at(2026, 11, 5, 11, 0), at(2026, 11, 7, 9, 0))

	got := month(t, f, ana, 2026, time.November)

	if want := []string{"da-ana"}; !slices.Equal(winners(got), want) {
		t.Errorf("vencedores da Ana = %v, esperado %v", winners(got), want)
	}
	if f.calls[0].user != ana {
		t.Errorf("consultou %q, esperado ana", f.calls[0].user)
	}
}

// Os dados do vencedor vêm do play mais recente DELE no dia; play sem TrackID não
// conta.
func TestCalendarMetadataAndPlaysWithoutTrackID(t *testing.T) {
	f := newFakePlays()
	old := calPlay("t1", at(2026, 11, 5, 8, 0))
	old.TrackName = "Nome Antigo"
	recent := calPlay("t1", at(2026, 11, 5, 9, 0))
	recent.TrackName = "Nome Novo"
	f.byUser[ana] = []storage.Play{recent, old}
	f.addAt(ana, "", at(2026, 11, 5, 10, 0), at(2026, 11, 5, 11, 0), at(2026, 11, 5, 12, 0))
	// Um dia SÓ com plays sem TrackID: não aparece (e não pode dar pânico).
	f.addAt(ana, "", at(2026, 11, 6, 10, 0))

	got := month(t, f, ana, 2026, time.November)

	if len(got) != 1 || got[0].TrackID != "t1" || got[0].Name != "Nome Novo" || got[0].Plays != 2 {
		t.Errorf("got = %+v, esperado só o dia 5, com o t1, 2 plays, 'Nome Novo'", got)
	}
}

// Os dias saem em ordem de data. Com 10 dias inseridos do último para o primeiro,
// sair em ordem "por sorte" (a ordem de um map) é praticamente impossível.
func TestCalendarDaysAreInDateOrder(t *testing.T) {
	f := newFakePlays()
	var want []string
	for d := 20; d >= 11; d-- {
		f.addAt(ana, "t", at(2026, 11, d, 12, 0))
	}
	for d := 11; d <= 20; d++ {
		want = append(want, time.Date(2026, 11, d, 0, 0, 0, 0, time.UTC).Format("2006-01-02"))
	}

	got := month(t, f, ana, 2026, time.November)

	if !slices.Equal(dates(got), want) {
		t.Errorf("dias = %v, esperado %v", dates(got), want)
	}
}

func TestCalendarEmptyUserIsErrNoUser(t *testing.T) {
	f := newFakePlays()

	_, err := NewCalendarService(f, saoPaulo).Month(context.Background(), "", 2026, time.November)

	if !errors.Is(err, ErrNoUser) {
		t.Errorf("erro = %v, esperado ErrNoUser", err)
	}
	if len(f.calls) != 0 {
		t.Error("o banco foi consultado sem usuário")
	}
}

// Mês fora de 1..12: erro, sem consultar (o time.Date "normalizaria" o mês 13 para
// janeiro do ano seguinte, em silêncio).
func TestCalendarRejectsInvalidMonth(t *testing.T) {
	for _, m := range []time.Month{0, 13, -1} {
		f := newFakePlays()

		_, err := NewCalendarService(f, saoPaulo).Month(context.Background(), ana, 2026, m)

		if err == nil {
			t.Errorf("mês %d deveria dar erro", m)
		}
		if len(f.calls) != 0 {
			t.Errorf("mês %d: o banco foi consultado", m)
		}
	}
}

func TestCalendarPassesStoreErrorsThrough(t *testing.T) {
	boom := errors.New("boom")
	f := newFakePlays()
	f.err = boom

	got, err := NewCalendarService(f, saoPaulo).Month(context.Background(), ana, 2026, time.November)

	if !errors.Is(err, boom) || len(got) != 0 {
		t.Errorf("(%v, %v), esperado (vazio, boom)", got, err)
	}
}

func TestNewCalendarServicePanicsWithoutTimezone(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("sem fuso deveria entrar em pânico (o time.Date entraria em pânico depois, no meio de uma requisição)")
		}
	}()

	NewCalendarService(newFakePlays(), nil)
}

// O formato JSON: date, track, artist, image e plays (como o guide-structure §7). O ID da faixa não sai.
func TestDayTopJSONKeys(t *testing.T) {
	raw, err := json.Marshal(DayTop{Date: "2026-11-05", TrackID: "id-secreto", Name: "N", Artist: "A", ImageURL: "I", Plays: 2})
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
	if want := []string{"artist", "date", "image", "plays", "track"}; !slices.Equal(got, want) {
		t.Errorf("chaves = %v, esperado %v", got, want)
	}
	if strings.Contains(string(raw), "id-secreto") {
		t.Errorf("o ID da faixa vazou: %s", raw)
	}
}
