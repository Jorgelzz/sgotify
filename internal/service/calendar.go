// ORDEM DE CRIAÇÃO: 12ª (Etapa 12: calendário), depois do top.go.
//
// POR QUE EXISTE:
//
//	A regra mais rica do projeto: para cada dia de um mês, qual foi a música mais
//	ouvida POR ESTA PESSOA. Fica fora do HTTP e do SQL justamente por isso: o
//	banco devolve instantes (UTC), e o "dia" de cada instante é decidido AQUI, no
//	fuso configurado (TIMEZONE).
//
// POR QUE O FUSO IMPORTA: uma música às 23h em São Paulo (UTC-3) já é 02h do dia
// SEGUINTE em UTC. Agrupar pelo dia em UTC poria a música no dia errado.
package service

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jorgelzz/sgotify/internal/storage"
)

// dayLayout é o formato da data de cada dia na resposta (AAAA-MM-DD).
const dayLayout = "2006-01-02"

// DayTop é a música mais ouvida de um dia, no formato do NOSSO sistema (e do JSON).
type DayTop struct {
	Date string `json:"date"` // o dia, no fuso configurado (AAAA-MM-DD)
	// TrackID é só para uso interno; o `json:"-"` o tira do JSON.
	TrackID  string `json:"-"`
	Name     string `json:"track"` // "track", como no now-playing (contrato do guide-structure §7)
	Artist   string `json:"artist"`
	ImageURL string `json:"image"`
	Plays    int    `json:"plays"`
}

// CalendarService calcula o calendário de um usuário.
type CalendarService struct {
	plays playLister
	loc   *time.Location
}

// NewCalendarService monta o service sobre o histórico, no fuso que decide "em que
// dia" cada play aconteceu. Entra em pânico se loc for nil: o time.Date entraria em
// pânico depois, no meio de uma requisição; melhor estourar na montagem.
func NewCalendarService(plays playLister, loc *time.Location) *CalendarService {
	if loc == nil {
		panic("service: NewCalendarService precisa de um fuso horário")
	}
	return &CalendarService{plays: plays, loc: loc}
}

// Month devolve, para cada dia do mês com plays, a faixa mais ouvida pelo usuário.
//
//   - userID vazio → ErrNoUser, ANTES de qualquer consulta.
//   - mês fora de 1..12 → erro, sem consultar (o time.Date "normalizaria" o mês 13
//     para janeiro do ano seguinte, em silêncio).
//   - Janela: [1º dia do mês 00:00, 1º dia do mês seguinte 00:00), NO FUSO
//     configurado. O fim exclusivo dispensa saber quantos dias o mês tem.
//   - Cada play cai no dia LOCAL (PlayedAt no fuso configurado).
//   - Por dia vence o mesmo critério do top (byMostListened): mais plays; empate, a
//     tocada por último; empate de novo, o TrackID.
//   - Saída em ordem de data; dias sem plays NÃO aparecem. Mês vazio: lista vazia,
//     não nula.
func (s *CalendarService) Month(ctx context.Context, userID string, year int, month time.Month) ([]DayTop, error) {
	if userID == "" {
		return nil, ErrNoUser
	}
	if month < time.January || month > time.December {
		return nil, fmt.Errorf("calendário: mês inválido %d", month)
	}

	from := time.Date(year, month, 1, 0, 0, 0, 0, s.loc)
	to := from.AddDate(0, 1, 0)
	plays, err := s.plays.Between(ctx, userID, from, to)
	if err != nil {
		return nil, fmt.Errorf("calendário: %w", err)
	}

	// Separa os plays por dia LOCAL; depois cada dia é um "top 1".
	byDay := make(map[string][]storage.Play)
	for _, p := range plays {
		day := p.PlayedAt.In(s.loc).Format(dayLayout)
		byDay[day] = append(byDay[day], p)
	}

	out := make([]DayTop, 0, len(byDay))
	for day, dayPlays := range byDay {
		tallies := tallyByTrack(dayPlays)
		if len(tallies) == 0 {
			continue // só havia plays sem TrackID neste dia
		}
		best := slices.MinFunc(tallies, byMostListened)
		out = append(out, DayTop{
			Date:     day,
			TrackID:  best.play.TrackID,
			Name:     best.play.TrackName,
			Artist:   best.play.Artist,
			ImageURL: best.play.AlbumImageURL,
			Plays:    best.count,
		})
	}
	// AAAA-MM-DD em texto já ordena como data.
	slices.SortFunc(out, func(a, b DayTop) int { return cmp.Compare(a.Date, b.Date) })
	return out, nil
}
