// ORDEM DE CRIAÇÃO: 10ª (Etapa 10: coletor), primeiro arquivo da etapa.
//
// POR QUE EXISTE:
//
//	O histórico recente do usuário no Spotify (/me/player/recently-played), feito
//	COMO ele (o token vem do banco e é renovado sozinho). O Spotify só entrega as
//	50 últimas faixas: quem copia isso para o nosso banco, de tempos em tempos, é
//	o coletor (internal/collector). Aqui fica só a chamada e o formato.
package spotify

import (
	"context"
	"net/url"
	"strconv"
	"time"
)

const (
	recentlyPlayedPath = "/me/player/recently-played"

	// recentlyPlayedLimit é o máximo que o Spotify aceita por chamada.
	recentlyPlayedLimit = 50
)

// PlayedItem é UM item do histórico: quando a faixa foi ouvida e qual era.
type PlayedItem struct {
	// PlayedAt é o instante em que a faixa foi ouvida (o Spotify manda com
	// milissegundos, em UTC).
	PlayedAt time.Time `json:"played_at"`
	// Track pode vir zerada ("track": null) ou sem ID (arquivo local). Quem usa
	// decide o que fazer: o coletor ignora faixa sem ID.
	Track Track `json:"track"`
}

// recentlyPlayedResponse é o envelope da resposta: só a lista interessa.
type recentlyPlayedResponse struct {
	Items []PlayedItem `json:"items"`
}

// RecentlyPlayed devolve as últimas faixas (no máximo 50) que o usuário ouviu, da
// mais recente para a mais antiga.
//
//   - after zero: sem filtro, as 50 últimas.
//   - after informado: só o que foi ouvido DEPOIS desse instante (o instante em si
//     fica de fora: é o Spotify quem exclui). Vai como milissegundos Unix.
//   - Nada novo (lista vazia) ou 204: lista vazia, sem erro.
//   - Sem token do usuário: ErrNoToken. Erro do Spotify: *APIError (errors.As).
//   - Com erro, a lista vem vazia (nunca um pedaço da resposta).
func (c *Client) RecentlyPlayed(ctx context.Context, userID string, after time.Time) ([]PlayedItem, error) {
	query := url.Values{"limit": {strconv.Itoa(recentlyPlayedLimit)}}
	if !after.IsZero() {
		query.Set("after", strconv.FormatInt(after.UnixMilli(), 10))
	}

	// No 204 (sem conteúdo) o get devolve found=false e deixa resp intacto: a lista
	// fica vazia, sem erro. Por isso o found não precisa ser olhado.
	var resp recentlyPlayedResponse
	if _, err := c.get(ctx, userID, recentlyPlayedPath, query, &resp); err != nil {
		return nil, err
	}
	return resp.Items, nil
}
