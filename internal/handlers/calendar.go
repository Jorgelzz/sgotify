// ORDEM DE CRIAÇÃO: 12ª (Etapa 12: calendário), depois do service/calendar.go.
//
// POR QUE EXISTE:
//
//	A ponta HTTP de GET /api/calendar?month=AAAA-MM: descobre DE QUEM é a
//	requisição, lê e valida o mês (ou usa o mês atual NO FUSO configurado), chama o
//	service e escolhe status e formato. A regra (dia local, vencedor do dia) mora
//	no service.
package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jorgelzz/sgotify/internal/service"
)

// monthLayout é o formato do parâmetro month e do campo month da resposta.
const monthLayout = "2006-01"

// calendarAPI é o que o handler precisa do service. Declarada AQUI, por quem consome.
type calendarAPI interface {
	Month(ctx context.Context, userID string, year int, month time.Month) ([]service.DayTop, error)
}

// Garante, em tempo de compilação, que o service de verdade serve.
var _ calendarAPI = (*service.CalendarService)(nil)

// calendarResponse é o corpo da resposta.
type calendarResponse struct {
	Month string           `json:"month"`
	Days  []service.DayTop `json:"days"`
}

// Calendar devolve o handler de GET /api/calendar, com o relógio de verdade.
// loc é o fuso configurado (TIMEZONE): ele decide qual é "o mês atual".
func Calendar(svc calendarAPI, loc *time.Location) http.HandlerFunc {
	return calendarHandler(svc, loc, time.Now)
}

// calendarHandler é o Calendar com o relógio INJETADO, para o teste fixar "hoje".
//
//   - Sem usuário na sessão: 401 e o service NÃO é chamado (antes de validar o mês).
//   - ?month=AAAA-MM: lido com time.ParseInLocation, que já recusa mês inexistente
//     (13, 00) e formatos tortos (2026-1, 202611, 2026-11-01). Inválido: 400 e o
//     service não é chamado.
//   - Sem month (ou vazio): o mês ATUAL no fuso configurado. Às 02:00 UTC de 1º/dez
//     ainda é novembro em São Paulo: em UTC o "mês atual" estaria errado.
//   - Erro do service: 500 genérico (detalhe só no log). ErrNoUser: 401.
//   - Sucesso: 200 com {"month": "AAAA-MM", "days": [...]}; days nunca é null.
//
// Entra em pânico se svc ou loc forem nil (erro de programação, na montagem).
func calendarHandler(svc calendarAPI, loc *time.Location, now func() time.Time) http.HandlerFunc {
	if svc == nil {
		panic("handlers: Calendar precisa de um service")
	}
	if loc == nil {
		panic("handlers: Calendar precisa de um fuso horário")
	}
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := userOrReject(w, r)
		if !ok {
			return
		}

		var year int
		var month time.Month
		if raw := r.URL.Query().Get("month"); raw == "" {
			today := now().In(loc)
			year, month = today.Year(), today.Month()
		} else {
			parsed, err := time.ParseInLocation(monthLayout, raw, loc)
			if err != nil {
				writeError(w, http.StatusBadRequest, "month must be in the format YYYY-MM")
				return
			}
			year, month = parsed.Year(), parsed.Month()
		}

		days, err := svc.Month(r.Context(), userID, year, month)
		if err != nil {
			if errors.Is(err, service.ErrNoUser) {
				rejectUnauthenticated(w)
				return
			}
			internalError(w, err)
			return
		}
		if days == nil {
			days = []service.DayTop{} // nunca "days": null
		}
		writeJSON(w, http.StatusOK, calendarResponse{
			Month: fmt.Sprintf("%04d-%02d", year, int(month)),
			Days:  days,
		})
	}
}
