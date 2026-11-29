// ORDEM DE CRIAÇÃO: 2ª (Etapa 2: OAuth e PKCE), primeiro arquivo do pacote.
//
// POR QUE EXISTE:
//
//	O Token é o dado que todo o resto do pacote manipula, e o auth.go devolve
//	um Token. Por isso vem antes dele. Aqui também ficam a interface TokenStore
//	(quem guarda tokens) e o erro "essa pessoa nunca fez login".
package spotify

import (
	"context"
	"errors"
	"time"
)

// expiryMargin é a folga com que consideramos o token vencido ANTES do vencimento
// real: um token que expira no meio de uma chamada ao Spotify daria erro 401.
const expiryMargin = 30 * time.Second

// ErrNoToken diz que não há token guardado para aquele usuário, isto é, a pessoa
// nunca fez login (ou o token foi apagado). Quem recebe este erro responde 401.
var ErrNoToken = errors.New("nenhum token guardado para este usuário")

// Token é o par de credenciais que o Spotify entrega depois do login.
type Token struct {
	AccessToken  string    // vale ~1 hora; vai no cabeçalho Authorization de cada chamada
	RefreshToken string    // não expira; serve para pedir um AccessToken novo
	ExpiresAt    time.Time // momento (já calculado) em que o AccessToken deixa de valer
}

// Expired diz se o AccessToken já venceu OU está prestes a vencer (margem de
// expiryMargin). Um Token zerado (nunca preenchido) também conta como vencido.
func (t Token) Expired() bool {
	return t.expiredAt(time.Now())
}

// expiredAt é o Expired com o "agora" escolhido por quem chama: existe para o
// teste usar um relógio fixo, sem depender da hora real.
func (t Token) expiredAt(now time.Time) bool {
	return now.Add(expiryMargin).After(t.ExpiresAt)
}

// TokenStore guarda e devolve o Token de cada usuário, identificado pelo id da
// conta Spotify (userID). É declarada AQUI, do lado de quem a consome, e o
// pacote storage a implementa: assim o storage importa o spotify (para devolver
// spotify.Token) e não o contrário, evitando um ciclo de imports.
type TokenStore interface {
	// Save grava (ou substitui) o token do usuário.
	Save(ctx context.Context, userID string, t Token) error
	// Load devolve o token do usuário, ou ErrNoToken se ele nunca fez login.
	Load(ctx context.Context, userID string) (Token, error)
}
