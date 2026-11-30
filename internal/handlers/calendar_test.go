package handlers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jorgelzz/sgotify/internal/service"
)

var brt = time.FixedZone("BRT", -3*60*60)

type monthCall struct {
	user  string
	year  int
	month time.Month
}

// fakeCalendar responde o que o teste mandar e REGISTRA o que foi pedido.
type fakeCalendar struct {
	days  []service.DayTop
	err   error
	calls []monthCall
}

func (f *fakeCalendar) Month(_ context.Context, userID string, year int, month time.Month) ([]service.DayTop, error) {
	f.calls = append(f.calls, monthCall{userID, year, month})
	if f.err != nil {
		return nil, f.err
	}
	return f.days, nil
}

// fixedClock: 2026-11-15 12:00 UTC, um "hoje" qualquer no meio de novembro.
func fixedClock() time.Time { return time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC) }

func doCalendar(svc calendarAPI, now func() time.Time, r *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	calendarHandler(svc, brt, now)(rec, r)
	return rec
}

var twoDays = []service.DayTop{
	{Date: "2026-11-05", TrackID: "id-secreto-1", Name: "Get Lucky", Artist: "Daft Punk", ImageURL: "https://img/1", Plays: 4},
	{Date: "2026-11-06", TrackID: "id-secreto-2", Name: "Digital Love", Artist: "Daft Punk", ImageURL: "https://img/2", Plays: 2},
}

// Mês válido: o service recebe ano e mês certos; a resposta é
// {"month": "2026-11", "days": [{date, track, artist, image, plays}, ...]}.
func TestCalendarValidMonth(t *testing.T) {
	svc := &fakeCalendar{days: twoDays}

	rec := doCalendar(svc, fixedClock, asUser("ana", "/api/calendar?month=2026-03"))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, esperado 200", rec.Code)
	}
	if len(svc.calls) != 1 || svc.calls[0] != (monthCall{"ana", 2026, time.March}) {
		t.Errorf("chamadas = %+v, esperado [{ana 2026 March}]", svc.calls)
	}
	body := decodeBody(t, rec)
	if len(body) != 2 || body["month"] != "2026-03" {
		t.Errorf("corpo = %v, esperado month=2026-03 e days", body)
	}
	days, ok := body["days"].([]any)
	if !ok || len(days) != 2 {
		t.Fatalf("days = %v", body["days"])
	}
	first, _ := days[0].(map[string]any)
	want := map[string]any{"date": "2026-11-05", "track": "Get Lucky", "artist": "Daft Punk", "image": "https://img/1", "plays": float64(4)}
	if len(first) != len(want) {
		t.Errorf("1º dia = %v, esperado exatamente %v", first, want)
	}
	for k, v := range want {
		if first[k] != v {
			t.Errorf("1º dia[%q] = %v, esperado %v", k, first[k], v)
		}
	}
	if strings.Contains(rec.Body.String(), "id-secreto") {
		t.Errorf("o ID da faixa vazou: %s", rec.Body.String())
	}
}

// Formatos inválidos: 400 e o service NÃO é chamado.
func TestCalendarInvalidMonthIs400(t *testing.T) {
	for _, raw := range []string{"2026-13", "2026-00", "2026-1", "202611", "abc", "2026-11-01", "11-2026", "2026/11", "%202026-11"} {
		t.Run(raw, func(t *testing.T) {
			svc := &fakeCalendar{}

			rec := doCalendar(svc, fixedClock, asUser("ana", "/api/calendar?month="+raw))

			assertJSONResponse(t, rec, http.StatusBadRequest, map[string]any{"error": "month must be in the format YYYY-MM"})
			if len(svc.calls) != 0 {
				t.Error("com mês inválido o service não deveria ser chamado")
			}
		})
	}
}

// Sem month (ou vazio): o mês ATUAL no fuso configurado. Às 02:00 UTC de 1º/dez
// ainda é 30/nov em São Paulo: o mês tem que ser 2026-11 (em UTC seria 2026-12).
func TestCalendarDefaultMonthUsesTheConfiguredZone(t *testing.T) {
	earlyDecUTC := func() time.Time { return time.Date(2026, 12, 1, 2, 0, 0, 0, time.UTC) }
	for _, target := range []string{"/api/calendar", "/api/calendar?month="} {
		t.Run(target, func(t *testing.T) {
			svc := &fakeCalendar{}

			rec := doCalendar(svc, earlyDecUTC, asUser("ana", target))

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d", rec.Code)
			}
			if len(svc.calls) != 1 || svc.calls[0].year != 2026 || svc.calls[0].month != time.November {
				t.Errorf("chamadas = %+v, esperado 2026-11 (o mês em São Paulo)", svc.calls)
			}
			if got := decodeBody(t, rec)["month"]; got != "2026-11" {
				t.Errorf("month = %v, esperado 2026-11", got)
			}
		})
	}
}

// O "hoje" vem do relógio INJETADO (e não do time.Now): com uma data longe da real,
// só o relógio injetado dá o mês certo.
func TestCalendarDefaultMonthUsesTheInjectedClock(t *testing.T) {
	svc := &fakeCalendar{}
	june2031 := func() time.Time { return time.Date(2031, 6, 15, 12, 0, 0, 0, time.UTC) }

	doCalendar(svc, june2031, asUser("ana", "/api/calendar"))

	if len(svc.calls) != 1 || svc.calls[0].year != 2031 || svc.calls[0].month != time.June {
		t.Errorf("chamadas = %+v, esperado 2031-06", svc.calls)
	}
}

// days nunca é null.
func TestCalendarDaysIsNeverNull(t *testing.T) {
	rec := doCalendar(&fakeCalendar{days: nil}, fixedClock, asUser("ana", "/api/calendar?month=2026-11"))

	if got := strings.TrimSpace(rec.Body.String()); got != `{"month":"2026-11","days":[]}` {
		t.Errorf("corpo = %s, esperado {\"month\":\"2026-11\",\"days\":[]}", got)
	}
}

// O usuário vem SÓ do context; ?user= é ignorado.
func TestCalendarAsksForTheSessionUser(t *testing.T) {
	svc := &fakeCalendar{}

	doCalendar(svc, fixedClock, asUser("ana", "/api/calendar?month=2026-11&user=bia"))

	if len(svc.calls) != 1 || svc.calls[0].user != "ana" {
		t.Errorf("chamadas = %+v, esperado só a Ana", svc.calls)
	}
}

// Sem usuário: 401 (mesmo com month inválido) e o service não é chamado.
func TestCalendarWithoutUserIs401(t *testing.T) {
	for _, target := range []string{"/api/calendar", "/api/calendar?month=abc"} {
		t.Run(target, func(t *testing.T) {
			svc := &fakeCalendar{}

			rec := doCalendar(svc, fixedClock, httptest.NewRequest(http.MethodGet, target, nil))

			assertUnauthenticated(t, rec)
			if len(svc.calls) != 0 {
				t.Error("o service foi chamado sem usuário")
			}
		})
	}
}

func TestCalendarServiceErrorIs500(t *testing.T) {
	logs := captureLog(t)

	rec := doCalendar(&fakeCalendar{err: errors.New("banco fora: 10.0.0.5")}, fixedClock, asUser("ana", "/api/calendar?month=2026-11"))

	assertJSONResponse(t, rec, http.StatusInternalServerError, map[string]any{"error": "internal error"})
	if strings.Contains(rec.Body.String(), "10.0.0.5") || !strings.Contains(logs.String(), "10.0.0.5") {
		t.Errorf("o detalhe deveria ir só ao log; corpo=%s log=%q", rec.Body.String(), logs.String())
	}
}

func TestCalendarErrNoUserIs401(t *testing.T) {
	rec := doCalendar(&fakeCalendar{err: service.ErrNoUser}, fixedClock, asUser("ana", "/api/calendar?month=2026-11"))

	assertUnauthenticated(t, rec)
}

// O Calendar público usa o relógio de verdade: sem month, pede o mês corrente.
func TestCalendarPublicConstructorUsesTheRealClock(t *testing.T) {
	svc := &fakeCalendar{}
	rec := httptest.NewRecorder()

	Calendar(svc, brt)(rec, asUser("ana", "/api/calendar"))

	now := time.Now().In(brt)
	if len(svc.calls) != 1 || svc.calls[0].year != now.Year() || svc.calls[0].month != now.Month() {
		t.Errorf("chamadas = %+v, esperado o mês corrente %d-%02d", svc.calls, now.Year(), now.Month())
	}
}

func TestCalendarPanicsWithoutItsParts(t *testing.T) {
	for name, build := range map[string]func(){
		"sem service": func() { Calendar(nil, brt) },
		"sem fuso":    func() { Calendar(&fakeCalendar{}, nil) },
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Error("deveria entrar em pânico (erro de programação)")
				}
			}()
			build()
		})
	}
}
