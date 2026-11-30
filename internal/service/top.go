// ORDEM DE CRIAÇÃO: 11ª (Etapa 11: top da semana), depois do nowplaying.go.
//
// POR QUE EXISTE:
//
//	A regra do "top da semana": das faixas que ESTA pessoa ouviu nos últimos 7 dias,
//	quais mais e quantas vezes. Os plays vêm do histórico que o coletor copiou para
//	o banco; aqui só se conta e se ordena. Não sabe de HTTP nem de SQL.
package service

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jorgelzz/sgotify/internal/storage"
)

// topWindow é a janela do "top da semana": os últimos 7 dias, em tempo exato (168
// horas), sem depender de fuso ou de horário de verão.
const topWindow = 7 * 24 * time.Hour

// playLister é o que o service precisa do histórico. Declarada AQUI, por quem
// consome; o *storage.PlayStore a satisfaz sozinho e o teste usa um falso.
type playLister interface {
	Between(ctx context.Context, userID string, from, to time.Time) ([]storage.Play, error)
}

// Garante, em tempo de compilação, que o store de verdade serve.
var _ playLister = (*storage.PlayStore)(nil)

// TrackCount é uma faixa do ranking, no formato do NOSSO sistema (e do JSON da API).
type TrackCount struct {
	// TrackID é só para uso interno (agrupar, desempatar). O `json:"-"` o tira do
	// JSON: um campo exportado SEM tag sairia como "TrackID".
	TrackID  string `json:"-"`
	Name     string `json:"track"` // "track", como no now-playing (contrato do guide-structure §7)
	Artist   string `json:"artist"`
	ImageURL string `json:"image"`
	Plays    int    `json:"plays"`
}

// TopService calcula o ranking de faixas de um usuário.
type TopService struct {
	plays playLister
	// now existe para o teste congelar "hoje".
	now func() time.Time
}

// NewTopService monta o service sobre o histórico de plays.
func NewTopService(plays playLister) *TopService {
	return &TopService{plays: plays, now: time.Now}
}

// tally é a contagem de UMA faixa enquanto se agrupa.
type tally struct {
	count int
	last  time.Time    // quando foi tocada pela última vez
	play  storage.Play // o play mais recente: dele vêm nome, artista e capa
}

// tallyByTrack agrupa os plays por faixa: quantas vezes, quando foi a última e o
// play mais recente (de onde saem nome, artista e capa). Play sem TrackID é
// ignorado. A ordem da lista devolvida NÃO significa nada (vem de um map): quem
// usa ordena com byMostListened. Usado pelo top da semana e pelo calendário.
func tallyByTrack(plays []storage.Play) []*tally {
	byTrack := make(map[string]*tally)
	for _, p := range plays {
		if p.TrackID == "" {
			continue
		}
		t, ok := byTrack[p.TrackID]
		if !ok {
			t = &tally{last: p.PlayedAt, play: p}
			byTrack[p.TrackID] = t
		}
		t.count++
		if p.PlayedAt.After(t.last) {
			t.last, t.play = p.PlayedAt, p
		}
	}
	out := make([]*tally, 0, len(byTrack))
	for _, t := range byTrack {
		out = append(out, t)
	}
	return out
}

// byMostListened é O critério de "mais ouvida" do sistema (top e calendário), no
// formato que o slices.SortFunc pede (negativo = a vem antes):
//  1. mais plays primeiro;
//  2. empate: a tocada mais recentemente;
//  3. empate de novo: o TrackID, para o resultado ser SEMPRE o mesmo.
func byMostListened(a, b *tally) int {
	if c := cmp.Compare(b.count, a.count); c != 0 {
		return c
	}
	if c := b.last.Compare(a.last); c != 0 {
		return c
	}
	return cmp.Compare(a.play.TrackID, b.play.TrackID)
}

// Week devolve as `limit` faixas mais ouvidas do usuário nos últimos 7 dias.
//
//   - userID vazio → ErrNoUser, ANTES de qualquer consulta.
//   - limit < 1 → lista vazia, sem consultar o banco (fatiar com limite negativo
//     daria pânico; quem chama, o handler, já garante 1 a 50).
//   - Janela: [agora − 7 dias, agora). O início é inclusivo, o fim é exclusivo.
//   - Ordem: mais plays primeiro. Empate: a tocada mais recentemente. Empate de
//     novo: o TrackID. O map do Go não tem ordem; sem esse critério final o
//     resultado mudaria a cada chamada.
//   - Nome, artista e capa vêm do play mais recente da faixa.
//   - Play sem TrackID é ignorado (não dá para dizer "qual faixa").
//   - Sem plays na janela: lista vazia, NÃO nula (vira [] no JSON, nunca null).
//   - Erro do banco passa com a causa preservada (%w).
func (s *TopService) Week(ctx context.Context, userID string, limit int) ([]TrackCount, error) {
	if userID == "" {
		return nil, ErrNoUser
	}
	if limit < 1 {
		return []TrackCount{}, nil
	}

	now := s.now()
	plays, err := s.plays.Between(ctx, userID, now.Add(-topWindow), now)
	if err != nil {
		return nil, fmt.Errorf("top da semana: %w", err)
	}

	ranked := tallyByTrack(plays)
	slices.SortFunc(ranked, byMostListened)
	if len(ranked) > limit {
		ranked = ranked[:limit]
	}

	out := make([]TrackCount, 0, len(ranked))
	for _, t := range ranked {
		out = append(out, TrackCount{
			TrackID:  t.play.TrackID,
			Name:     t.play.TrackName,
			Artist:   t.play.Artist,
			ImageURL: t.play.AlbumImageURL,
			Plays:    t.count,
		})
	}
	return out, nil
}
