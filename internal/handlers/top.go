// ORDEM DE CRIAÇÃO: 11ª (Etapa 11: top da semana), depois do service/top.go.
//
// POR QUE EXISTE:
//
//	A ponta HTTP de GET /api/top-week?limit=N: descobre DE QUEM é a requisição
//	(userOrReject), valida o limit, chama o service e escolhe status e formato. A
//	regra (contar, ordenar, a janela de 7 dias) mora no service.
package handlers

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/jorgelzz/sgotify/internal/service"
)

const (
	defaultTopLimit = 10
	maxTopLimit     = 50
)

// topAPI é o que o handler precisa do service. Declarada AQUI, por quem consome.
type topAPI interface {
	Week(ctx context.Context, userID string, limit int) ([]service.TrackCount, error)
}

// Garante, em tempo de compilação, que o service de verdade serve.
var _ topAPI = (*service.TopService)(nil)

// topWeekResponse é o corpo da resposta. Uma struct (e não um map) para o formato
// ficar escrito num lugar só.
type topWeekResponse struct {
	Tracks []service.TrackCount `json:"tracks"`
}

// TopWeek devolve o handler de GET /api/top-week.
//
//   - Sem usuário na sessão: 401 e o service NÃO é chamado. Vem ANTES da validação
//     do limit: quem não está logado não aprende nada sobre a rota.
//   - limit: opcional, padrão 10, inteiro de 1 a 50. Fora disso: 400 e o service não
//     é chamado.
//   - Erro do service: 500 genérico (o detalhe vai só ao log). ErrNoUser: 401.
//   - Sucesso: 200 com {"tracks": [...]}. Lista vazia sai [] e nunca null.
//
// Entra em pânico se svc for nil: é erro de programação, melhor estourar na
// montagem do servidor do que no meio de uma requisição.
func TopWeek(svc topAPI) http.HandlerFunc {
	if svc == nil {
		panic("handlers: TopWeek precisa de um service")
	}
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := userOrReject(w, r)
		if !ok {
			return
		}

		limit, ok := parseTopLimit(r.URL.Query().Get("limit"))
		if !ok {
			writeError(w, http.StatusBadRequest, "limit must be an integer from 1 to 50")
			return
		}

		tracks, err := svc.Week(r.Context(), userID, limit)
		if err != nil {
			if errors.Is(err, service.ErrNoUser) {
				rejectUnauthenticated(w)
				return
			}
			internalError(w, err)
			return
		}
		if tracks == nil {
			tracks = []service.TrackCount{} // nunca "tracks": null
		}
		writeJSON(w, http.StatusOK, topWeekResponse{Tracks: tracks})
	}
}

// parseTopLimit lê o limit da query: vazio vale o padrão; senão precisa ser um
// inteiro de 1 a maxTopLimit.
func parseTopLimit(raw string) (int, bool) {
	if raw == "" {
		return defaultTopLimit, true
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > maxTopLimit {
		return 0, false
	}
	return n, true
}
