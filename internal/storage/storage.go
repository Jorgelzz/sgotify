// ORDEM DE CRIAÇÃO: 9ª (Etapa 9: histórico por usuário), primeiro arquivo da etapa.
//
// POR QUE EXISTE:
//
//	Define O QUE guardamos (Play) e o CONTRATO de guardar e consultar (Store), sem
//	dizer COMO. Os services (top da semana, calendário) e o coletor só enxergam o
//	Store, e os testes deles usam um falso em memória: nenhum precisa de banco.
//	A implementação com SQL está em playstore.go.
package storage

import (
	"context"
	"time"
)

// Play é UMA vez que alguém ouviu uma faixa. O DONO não está aqui: o userID é
// passado a cada método do Store. Assim é impossível montar um Play "de outra
// pessoa" por engano, e o dono nunca vaza numa resposta JSON.
type Play struct {
	PlayedAt      time.Time `json:"played_at"`
	TrackID       string    `json:"track_id"`
	TrackName     string    `json:"track_name"`
	Artist        string    `json:"artist"`
	AlbumImageURL string    `json:"album_image_url"`
}

// Store é o histórico de plays DE CADA PESSOA. Todo método recebe o userID e só
// enxerga as linhas dele: a consulta de A nunca devolve plays de B. userID vazio
// é recusado com ErrEmptyUserID em todos os métodos.
type Store interface {
	// Add guarda os plays do usuário e devolve quantos eram NOVOS. Repetidos (mesmo
	// usuário, instante e faixa) são ignorados sem erro: o coletor relê as mesmas
	// faixas o tempo todo, e isso precisa ser inofensivo (idempotente). É tudo ou
	// nada: se uma linha falhar, nenhuma do lote é guardada.
	Add(ctx context.Context, userID string, plays []Play) (added int, err error)

	// Between devolve os plays do usuário com from <= PlayedAt < to (início
	// INCLUSIVO, fim EXCLUSIVO), do mais antigo ao mais novo, em UTC.
	Between(ctx context.Context, userID string, from, to time.Time) ([]Play, error)

	// LastPlayedAt devolve o instante do play mais recente do usuário, em UTC, ou o
	// tempo zero se ele ainda não tem nenhum (não é erro).
	LastPlayedAt(ctx context.Context, userID string) (time.Time, error)
}
