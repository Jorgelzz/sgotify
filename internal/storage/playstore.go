// ORDEM DE CRIAÇÃO: 9ª (Etapa 9), depois do storage.go.
//
// POR QUE EXISTE:
//
//	Implementa o Store com SQL: guarda os plays de CADA pessoa na tabela plays. É
//	o que dá ao sistema memória além das 50 faixas que o Spotify entrega, e o que
//	garante que o histórico de A nunca aparece para B: TODA consulta filtra pelo
//	dono (spotify_user_id = $1).
package storage

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// PlayStore guarda os plays no PostgreSQL.
type PlayStore struct {
	db *sql.DB
}

// Checagem em tempo de COMPILAÇÃO: se o PlayStore deixar de satisfazer o contrato,
// o programa nem compila.
var _ Store = (*PlayStore)(nil)

// NewPlayStore cria o PlayStore sobre um *sql.DB já aberto (veja Open).
func NewPlayStore(db *sql.DB) *PlayStore {
	return &PlayStore{db: db}
}

// Add guarda os plays do usuário numa ÚNICA transação e devolve quantos eram novos.
//
// O ON CONFLICT DO NOTHING ignora o que já existe (a chave primária é usuário +
// instante + faixa), e o RowsAffected de cada INSERT é 1 (novo) ou 0 (já existia):
// somados, dão o número de novos. Lista vazia: (0, nil) sem tocar no banco.
//
// Todos os valores vão como parâmetros ($1, $2...), nunca concatenados no SQL: o
// userID e os nomes das faixas vêm do Spotify, isto é, de fora.
func (s *PlayStore) Add(ctx context.Context, userID string, plays []Play) (int, error) {
	if userID == "" {
		return 0, ErrEmptyUserID
	}
	if len(plays) == 0 {
		return 0, nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("abrindo a transação dos plays: %w", err)
	}
	// Se sair por erro antes do Commit, desfaz tudo. Depois de um Commit bem
	// sucedido o Rollback não faz nada.
	defer tx.Rollback()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO plays (spotify_user_id, played_at, track_id, track_name, artist, album_image_url)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT DO NOTHING`)
	if err != nil {
		return 0, fmt.Errorf("preparando a gravação dos plays: %w", err)
	}
	defer stmt.Close()

	added := 0
	for _, p := range plays {
		res, err := stmt.ExecContext(ctx, userID, p.PlayedAt.UTC(), p.TrackID, p.TrackName, p.Artist, p.AlbumImageURL)
		if err != nil {
			return 0, fmt.Errorf("gravando o play de %q: %w", p.TrackID, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, fmt.Errorf("contando o play gravado: %w", err)
		}
		added += int(n)
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("confirmando os plays: %w", err)
	}
	return added, nil
}

// Between devolve os plays DO USUÁRIO no intervalo [from, to): o fim é exclusivo,
// para janelas vizinhas (dia a dia, mês a mês) nunca contarem um play duas vezes.
// O filtro pelo dono está em TODA consulta: é ele que isola uma pessoa da outra.
func (s *PlayStore) Between(ctx context.Context, userID string, from, to time.Time) ([]Play, error) {
	if userID == "" {
		return nil, ErrEmptyUserID
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT played_at, track_id, track_name, artist, album_image_url
		FROM plays
		WHERE spotify_user_id = $1 AND played_at >= $2 AND played_at < $3
		ORDER BY played_at, track_id`,
		userID, from.UTC(), to.UTC())
	if err != nil {
		return nil, fmt.Errorf("lendo os plays do usuário: %w", err)
	}
	defer rows.Close() // devolve a conexão ao pool, qualquer que seja o caminho de saída

	var plays []Play
	for rows.Next() {
		var p Play
		if err := rows.Scan(&p.PlayedAt, &p.TrackID, &p.TrackName, &p.Artist, &p.AlbumImageURL); err != nil {
			return nil, fmt.Errorf("lendo um play: %w", err)
		}
		p.PlayedAt = p.PlayedAt.UTC() // o instante é o mesmo; só padroniza o fuso
		plays = append(plays, p)
	}
	// O loop também termina se a leitura FALHAR no meio; só o rows.Err() revela.
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("lendo os plays do usuário: %w", err)
	}
	return plays, nil
}

// LastPlayedAt devolve o instante do play mais recente DO USUÁRIO, ou o tempo zero
// se ele não tem nenhum. O max() sem linhas devolve NULL (e não "nenhuma linha"),
// por isso o sql.NullTime.
func (s *PlayStore) LastPlayedAt(ctx context.Context, userID string) (time.Time, error) {
	if userID == "" {
		return time.Time{}, ErrEmptyUserID
	}
	var last sql.NullTime
	err := s.db.QueryRowContext(ctx,
		`SELECT max(played_at) FROM plays WHERE spotify_user_id = $1`, userID).Scan(&last)
	if err != nil {
		return time.Time{}, fmt.Errorf("lendo o último play do usuário: %w", err)
	}
	if !last.Valid {
		return time.Time{}, nil
	}
	return last.Time.UTC(), nil
}
