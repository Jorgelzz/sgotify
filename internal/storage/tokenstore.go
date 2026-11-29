// ORDEM DE CRIAÇÃO: 3ª (Etapa 3), depois do postgres.go.
//
// POR QUE EXISTE:
//
//	Implementa a interface spotify.TokenStore com SQL: guarda o token de CADA
//	pessoa numa linha. É o que permite o coletor rodar por dias sem ninguém
//	fazer login de novo, e o que garante que o token de A nunca aparece para B.
package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jorgelzz/sgotify/internal/spotify"
)

// ErrEmptyUserID é devolvido quando o userID vem vazio. Uma linha com id "" seria
// um "usuário" sem dono, que qualquer sessão mal montada poderia acessar.
var ErrEmptyUserID = errors.New("userID vazio")

// TokenStore guarda os tokens no PostgreSQL, uma linha por usuário.
type TokenStore struct {
	db *sql.DB
}

// Checagem em tempo de COMPILAÇÃO: se o TokenStore deixar de satisfazer a
// interface do pacote spotify, o programa nem compila. (O "_" descarta o valor;
// só interessa o erro de tipo.)
var _ spotify.TokenStore = (*TokenStore)(nil)

// NewTokenStore cria o TokenStore sobre um *sql.DB já aberto (veja Open).
func NewTokenStore(db *sql.DB) *TokenStore {
	return &TokenStore{db: db}
}

// Save grava o token do usuário, criando a linha ou SUBSTITUINDO a que existe
// (upsert). O conflito é sempre na chave DO USUÁRIO: o comando nunca toca na
// linha de outra pessoa.
//
// Todos os valores vão como parâmetros ($1, $2...) e NUNCA concatenados no
// texto do SQL: é isso que impede SQL injection. O userID vem do Spotify, isto
// é, de fora, e é tratado como entrada não confiável.
func (s *TokenStore) Save(ctx context.Context, userID string, t spotify.Token) error {
	if userID == "" {
		return ErrEmptyUserID
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO spotify_tokens (spotify_user_id, access_token, refresh_token, expires_at)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (spotify_user_id) DO UPDATE SET
			access_token  = EXCLUDED.access_token,
			refresh_token = EXCLUDED.refresh_token,
			expires_at    = EXCLUDED.expires_at,
			updated_at    = now()`,
		userID, t.AccessToken, t.RefreshToken, t.ExpiresAt)
	if err != nil {
		return fmt.Errorf("gravando o token do usuário: %w", err)
	}
	return nil
}

// Load devolve o token do usuário. Se ele nunca fez login, devolve
// spotify.ErrNoToken (e não sql.ErrNoRows): quem chama decide "responder 401"
// sem precisar conhecer SQL.
func (s *TokenStore) Load(ctx context.Context, userID string) (spotify.Token, error) {
	if userID == "" {
		return spotify.Token{}, ErrEmptyUserID
	}
	var t spotify.Token
	err := s.db.QueryRowContext(ctx, `
		SELECT access_token, refresh_token, expires_at
		FROM spotify_tokens
		WHERE spotify_user_id = $1`, userID).
		Scan(&t.AccessToken, &t.RefreshToken, &t.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return spotify.Token{}, spotify.ErrNoToken
	}
	if err != nil {
		return spotify.Token{}, fmt.Errorf("lendo o token do usuário: %w", err)
	}
	t.ExpiresAt = t.ExpiresAt.UTC() // o instante é o mesmo; só padroniza o fuso
	return t, nil
}

// Users lista o id de todos os usuários que já fizeram login, em ordem. O
// coletor percorre essa lista a cada rodada. Sem ninguém, devolve lista vazia
// (e não é erro).
func (s *TokenStore) Users(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT spotify_user_id FROM spotify_tokens ORDER BY spotify_user_id`)
	if err != nil {
		return nil, fmt.Errorf("listando usuários: %w", err)
	}
	defer rows.Close() // devolve a conexão ao pool, qualquer que seja o caminho de saída

	var users []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("lendo um usuário: %w", err)
		}
		users = append(users, id)
	}
	// O loop também termina se a leitura FALHAR no meio; só o rows.Err() revela.
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listando usuários: %w", err)
	}
	return users, nil
}
