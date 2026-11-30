// ORDEM DE CRIAÇÃO: 8ª (Etapa 8: limite por usuário), depois do cache da música atual.
//
// POR QUE EXISTE:
//
//	O limite de uso do Spotify é do APLICATIVO (todos os usuários somados). Como o
//	cadastro é aberto a qualquer conta, uma pessoa insistindo (ou um script em loop)
//	poderia esgotar a cota de todo mundo. O cache curto já ajuda, mas não impede
//	que a pessoa continue pedindo: aqui cada usuário tem a SUA cota, e estourar a
//	própria não atrapalha os outros.
//
// COMO FUNCIONA (balde de fichas, "token bucket"):
//
//	Cada usuário tem um balde com até `burst` fichas. Cada pedido gasta uma ficha e
//	o balde ganha `rate` fichas por segundo. Balde vazio → pedido negado, com a
//	informação de QUANTO esperar. A rajada (burst) deixa a pessoa abrir a página e
//	disparar alguns pedidos de uma vez sem ser barrada; a taxa limita o uso contínuo.
//
// Só conhece strings (o id do usuário): não sabe nada de HTTP nem de sessão. Quem
// decide qual id usar e como responder ao estouro é o middleware (internal/server).
package ratelimit

import (
	"errors"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

const (
	// idleTTL é o tempo mínimo sem pedidos para a entrada de um usuário ser
	// esquecida (senão o mapa cresceria para sempre, uma entrada por conta que já
	// passou por aqui).
	idleTTL = 10 * time.Minute

	// sweepInterval é de quanto em quanto tempo, no máximo, o mapa é varrido.
	// Varrer a cada pedido seria custo à toa.
	sweepInterval = time.Minute

	// maxIdle limita o tempo de espera calculado para taxas minúsculas (a conversão
	// de um número gigante para time.Duration estouraria).
	maxIdle = 365 * 24 * time.Hour
)

// entry é o balde de um usuário e a última vez em que ele pediu.
type entry struct {
	limiter  *rate.Limiter
	lastUsed time.Time
}

// PerUser dá a cada usuário o seu próprio balde de fichas. Seguro para uso
// concorrente.
type PerUser struct {
	rate  rate.Limit
	burst int

	// idle é quanto uma entrada precisa ficar parada para ser apagada: o MAIOR entre
	// idleTTL e o tempo de o balde encher de novo. Apagar reinicia o balde (cheio);
	// se isso acontecesse ANTES de ele ter enchido sozinho, apagar viraria uma
	// brecha (cota nova de graça). Com a espera maior que o tempo de encher, apagar
	// não muda nada para o usuário.
	idle time.Duration

	now func() time.Time // injetável para os testes, que não usam sleep

	mu        sync.Mutex
	entries   map[string]*entry
	lastSweep time.Time
}

// New cria o limitador: `r` fichas por segundo, balde de até `burst`. Recusa
// valores que não fazem sentido, na montagem do servidor e não no meio de uma
// requisição: taxa <= 0 (ninguém nunca passaria depois da rajada) e rajada < 1
// (ninguém passaria nunca).
func New(r rate.Limit, burst int) (*PerUser, error) {
	if r <= 0 {
		return nil, errors.New("ratelimit: a taxa precisa ser maior que zero")
	}
	if burst < 1 {
		return nil, errors.New("ratelimit: a rajada precisa ser de pelo menos 1")
	}

	// Tempo de o balde ir de vazio a cheio.
	refill := min(float64(burst)/float64(r)*float64(time.Second), float64(maxIdle))

	return &PerUser{
		rate:    r,
		burst:   burst,
		idle:    max(idleTTL, time.Duration(refill)),
		now:     time.Now,
		entries: make(map[string]*entry),
	}, nil
}

// Allow gasta uma ficha do usuário, se houver.
//
//   - Havia ficha: (true, 0).
//   - Balde vazio: (false, quanto esperar até a próxima ficha). O pedido NEGADO não
//     gasta cota: se gastasse, quem insiste ficaria cada vez mais tempo bloqueado e
//     o "espere N segundos" mentiria.
func (p *PerUser) Allow(userID string) (ok bool, retryAfter time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()

	now := p.now()
	p.sweep(now)

	e, found := p.entries[userID]
	if !found {
		e = &entry{limiter: rate.NewLimiter(p.rate, p.burst)}
		p.entries[userID] = e
	}
	e.lastUsed = now

	// Reserve calcula quanto seria preciso esperar; se for mais que zero, devolve a
	// ficha (CancelAt) e nega.
	res := e.limiter.ReserveN(now, 1)
	if wait := res.DelayFrom(now); wait > 0 {
		res.CancelAt(now)
		return false, wait
	}
	return true, 0
}

// sweep apaga as entradas paradas há mais que `idle`. Chamada com p.mu travado.
func (p *PerUser) sweep(now time.Time) {
	if now.Sub(p.lastSweep) < sweepInterval {
		return
	}
	p.lastSweep = now
	for id, e := range p.entries {
		if now.Sub(e.lastUsed) > p.idle {
			delete(p.entries, id)
		}
	}
}
