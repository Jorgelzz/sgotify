// ORDEM DE CRIAÇÃO: 7ª (Etapa 7: cliente do Spotify completo), antes do client.go.
//
// POR QUE EXISTE:
//
//	Dois pedidos do MESMO usuário podem tentar renovar o token ao mesmo tempo (um
//	handler e o coletor, por exemplo). Sem controle, os dois renovariam, e o
//	segundo poderia até invalidar o refresh token que o primeiro acabou de gravar.
//	O userLocks dá UM cadeado POR USUÁRIO: quem é da mesma pessoa espera a vez, e
//	pessoas diferentes nunca se atrapalham (um cadeado global faria a renovação
//	lenta de uma pessoa travar todas as outras).
package spotify

import (
	"context"
	"sync"
)

// userLocks guarda um cadeado por usuário. O zero value está pronto para uso.
//
// Cada cadeado é um canal com 1 vaga (e não um sync.Mutex): quem espera pode
// DESISTIR quando o ctx acaba, coisa que o sync.Mutex não sabe fazer (ele espera
// para sempre). Assim um pedido cancelado não fica preso atrás de uma renovação lenta.
//
// O mapa só cresce (uma entrada pequena por usuário que já pediu algo). Para um
// sistema com poucos usuários isso é irrelevante; com milhões, seria preciso
// limpar entradas ociosas.
type userLocks struct {
	mu    sync.Mutex // protege SÓ o mapa (consultar/criar entradas), nunca fica preso
	locks map[string]chan struct{}
}

// lock espera a vez do usuário e devolve a função que o solta. Se o ctx acabar
// antes, devolve o erro dele (e NÃO adquire nada). Um ctx já cancelado nunca adquire.
func (l *userLocks) lock(ctx context.Context, userID string) (unlock func(), err error) {
	// Sem esta checagem, com o cadeado livre e o ctx já cancelado, o select abaixo
	// escolheria ao acaso entre os dois casos.
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	l.mu.Lock()
	if l.locks == nil {
		l.locks = make(map[string]chan struct{})
	}
	ch, ok := l.locks[userID]
	if !ok {
		ch = make(chan struct{}, 1)
		l.locks[userID] = ch
	}
	l.mu.Unlock()

	select {
	case ch <- struct{}{}: // ocupou a vaga: o cadeado é seu
		return func() { <-ch }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
