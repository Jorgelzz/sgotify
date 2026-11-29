// ORDEM DE CRIAÇÃO: 8ª (Etapa 8: música atual), depois do types.go.
//
// POR QUE EXISTE:
//
//	As chamadas do player do Spotify, feitas COMO um usuário (o token dele vem do
//	banco e é renovado sozinho pelo Client.get).
package spotify

import "context"

const currentlyPlayingPath = "/me/player/currently-playing"

// CurrentlyPlaying devolve o que o usuário está ouvindo agora.
//
//   - 204 do Spotify (nada tocando) NÃO é erro: devolve o Playback zerado
//     (IsPlaying=false, Item=nil).
//   - Pausado: o Spotify devolve a faixa com IsPlaying=false. Repassamos como veio;
//     quem decide o que mostrar é o service.
//   - Item pode ser nil (anúncio, podcast): quem usa precisa checar.
//   - Sem token do usuário: ErrNoToken. Erro do Spotify: *APIError (errors.As).
//
// Não manda additional_types: com ele, podcasts viriam como "episode"; sem ele,
// vêm como item nulo, e o sistema só trata músicas.
func (c *Client) CurrentlyPlaying(ctx context.Context, userID string) (Playback, error) {
	var pb Playback
	found, err := c.get(ctx, userID, currentlyPlayingPath, nil, &pb)
	if err != nil {
		return Playback{}, err
	}
	if !found {
		return Playback{}, nil
	}
	return pb, nil
}
