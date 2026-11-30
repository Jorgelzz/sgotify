// ORDEM DE CRIAÇÃO: 8ª (Etapa 8: música atual), depois do service.
//
// POR QUE EXISTE:
//
//	A ponta HTTP de GET /api/now-playing: um "tradutor" entre a requisição e o
//	service. Ela só descobre DE QUEM é a requisição (userOrReject), chama o
//	service e escolhe o status e o formato da resposta. A regra ("o que é estar
//	tocando") mora no service.
package handlers

import (
	"context"
	"errors"
	"net/http"

	"github.com/jorgelzz/sgotify/internal/service"
)

// nowPlayingAPI é o que o handler precisa do service. Declarada AQUI, por quem
// consome; o *service.NowPlayingService a satisfaz sozinho e o teste usa um falso.
type nowPlayingAPI interface {
	Get(ctx context.Context, userID string) (service.NowPlaying, error)
}

// Garante, em tempo de compilação, que o service de verdade serve.
var (
	_ nowPlayingAPI = (*service.NowPlayingService)(nil)
	_ nowPlayingAPI = (*service.CachedNowPlaying)(nil) // com o cache curto por usuário
)

// NowPlaying devolve o handler de GET /api/now-playing.
//
//   - Sem usuário na sessão: 401 e o service NÃO é chamado (userOrReject).
//   - Tocando: 200 com o JSON completo.
//   - Nada tocando ou pausado: 200 com SÓ {"playing": false}. O resultado do
//     service nem é serializado nesse caso: a faixa pausada não vaza, mesmo que o
//     service a devolvesse por engano.
//   - Sem token do Spotify: 401 com login_url. Outra falha do Spotify: 502 com
//     mensagem genérica (o detalhe vai só ao log). Os dois vêm do upstreamError.
//
// Entra em pânico se svc for nil: é erro de programação, melhor estourar na
// montagem do servidor do que no meio de uma requisição.
func NowPlaying(svc nowPlayingAPI) http.HandlerFunc {
	if svc == nil {
		panic("handlers: NowPlaying precisa de um service")
	}
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := userOrReject(w, r)
		if !ok {
			return
		}

		np, err := svc.Get(r.Context(), userID)
		if err != nil {
			if errors.Is(err, service.ErrNoUser) {
				// Não deveria chegar aqui (o userOrReject já garante o usuário), mas se
				// chegar é um problema de autenticação, não do Spotify.
				rejectUnauthenticated(w)
				return
			}
			upstreamError(w, err)
			return
		}

		if !np.Playing {
			writeJSON(w, http.StatusOK, map[string]bool{"playing": false})
			return
		}
		writeJSON(w, http.StatusOK, np)
	}
}
