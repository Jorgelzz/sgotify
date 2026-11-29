// ORDEM DE CRIAÇÃO: 4ª (Etapa 4), depois do client.go.
//
// POR QUE EXISTE:
//
//	O login só prova que ALGUÉM tem conta no Spotify. O "id" dessa conta é o dono
//	de tudo no sistema (tokens, histórico, calendário): vem do Spotify, nunca de
//	algo que o browser mandou.
package spotify

import (
	"context"
	"errors"
	"fmt"
)

// UserID pergunta ao Spotify (GET /me) qual é o id da conta dona do access token.
//
// Usa o token RECEBIDO como parâmetro, e não um do banco: no /callback o token
// acabou de ser trocado e ainda não foi salvo.
//
// Tudo o que não for um id de verdade é erro. Um usuário sem dono nunca pode
// entrar no sistema. Os erros de API ficam acessíveis por errors.As (%w).
func (c *Client) UserID(ctx context.Context, accessToken string) (string, error) {
	var me struct {
		ID string `json:"id"`
	}
	found, err := c.getWithToken(ctx, accessToken, "/me", nil, &me)
	if err != nil {
		return "", fmt.Errorf("consultando /me: %w", err)
	}
	if !found {
		return "", errors.New("consultando /me: o Spotify respondeu sem conteúdo")
	}
	if me.ID == "" {
		return "", errors.New("consultando /me: a resposta não trouxe o id da conta")
	}
	return me.ID, nil
}
