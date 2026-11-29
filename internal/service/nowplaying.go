// ORDEM DE CRIAÇÃO: 8ª (Etapa 8: música atual), depois do service.go.
//
// POR QUE EXISTE:
//
//	Traduz "o que o Spotify diz que está tocando" para "o que o NOSSO sistema
//	mostra". Aqui moram as decisões: o que conta como "tocando", e o que NÃO pode
//	vazar quando não está.
package service

import (
	"context"
	"fmt"

	"github.com/jorgelzz/sgotify/internal/spotify"
)

// playerAPI é o que o service precisa do Spotify. Declarada AQUI, por quem
// consome; o *spotify.Client a satisfaz sozinho e o teste usa um falso.
type playerAPI interface {
	CurrentlyPlaying(ctx context.Context, userID string) (spotify.Playback, error)
}

// Garante, em tempo de compilação, que o Client de verdade serve.
var _ playerAPI = (*spotify.Client)(nil)

// NowPlaying é a música atual no formato do NOSSO sistema (e do JSON da API).
//
// Sem omitempty de propósito: progress_ms = 0 (começo da faixa) é um valor
// legítimo e não pode sumir do JSON. Quando NÃO está tocando, TODOS os campos vêm
// zerados (veja Get).
type NowPlaying struct {
	Playing    bool   `json:"playing"`
	Track      string `json:"track"`
	Artist     string `json:"artist"`
	Image      string `json:"image"`
	ProgressMS int    `json:"progress_ms"`
	DurationMS int    `json:"duration_ms"`
}

// NowPlayingService decide o que é a música atual de um usuário.
type NowPlayingService struct {
	player playerAPI
}

// NewNowPlayingService monta o service sobre uma fonte de "o que está tocando".
func NewNowPlayingService(player playerAPI) *NowPlayingService {
	return &NowPlayingService{player: player}
}

// Get devolve a música atual do usuário.
//
//   - userID vazio → ErrNoUser, ANTES de qualquer consulta.
//   - "Tocando" = o Spotify diz is_playing E há uma faixa. Caso contrário
//     (pausado, nada tocando, anúncio ou podcast sem faixa) devolve o NowPlaying
//     TODO zerado: a faixa pausada não vaza para o resultado.
//   - Erros do player passam intactos (%w): quem chama reconhece ErrNoToken (a
//     pessoa precisa entrar de novo) e *APIError (o Spotify falhou).
func (s *NowPlayingService) Get(ctx context.Context, userID string) (NowPlaying, error) {
	if userID == "" {
		return NowPlaying{}, ErrNoUser
	}

	pb, err := s.player.CurrentlyPlaying(ctx, userID)
	if err != nil {
		return NowPlaying{}, fmt.Errorf("música atual: %w", err)
	}
	if !pb.IsPlaying || pb.Item == nil {
		return NowPlaying{}, nil
	}

	return NowPlaying{
		Playing:    true,
		Track:      pb.Item.Name,
		Artist:     pb.Item.ArtistNames(),
		Image:      pb.Item.ImageURL(),
		ProgressMS: pb.ProgressMS,
		DurationMS: pb.Item.DurationMS,
	}, nil
}
