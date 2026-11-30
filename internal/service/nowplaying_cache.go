// ORDEM DE CRIAÇÃO: 8ª (Etapa 8: música atual), depois do service e do handler.
//
// POR QUE EXISTE:
//
//	Cada GET /api/now-playing viraria uma chamada ao Spotify, e o limite de uso do
//	Spotify é do APLICATIVO (compartilhado entre todas as pessoas), não de cada
//	uma. Um front que consulta a cada 100 ms, ou um script, esgotaria a cota e
//	derrubaria o now-playing de todos. O cache guarda a resposta de cada usuário
//	por poucos segundos: consultas seguidas viram UMA chamada ao Spotify.
package service

import (
	"context"
	"errors"
	"sync"
	"time"
)

const (
	// idleTTL é quanto tempo uma entrada pode ficar SEM uso antes de ser apagada.
	// Sem essa limpeza o mapa só cresceria, uma entrada por usuário que já pediu algo.
	idleTTL = 10 * time.Minute
	// sweepInterval é de quanto em quanto tempo (no máximo) a limpeza roda. Ela é
	// feita de carona nas próprias consultas, sem goroutine nem timer à parte.
	sweepInterval = time.Minute
)

// nowPlayingGetter é o que o cache precisa do service que embrulha. O
// *NowPlayingService satisfaz sozinho, e o teste usa um falso.
type nowPlayingGetter interface {
	Get(ctx context.Context, userID string) (NowPlaying, error)
}

// Garante, em tempo de compilação, que o service de verdade serve.
var _ nowPlayingGetter = (*NowPlayingService)(nil)

// CachedNowPlaying embrulha um service de música atual com um cache curto POR
// USUÁRIO. Tem o mesmo método Get, então quem usa o service usa o cache sem mudar.
//
// Regras:
//   - a chave é SÓ o userID (que vem da sessão): a entrada de uma pessoa nunca
//     responde por outra;
//   - vale por `ttl`; exatamente no prazo já está vencido (como a sessão);
//   - erros NÃO são cacheados, e vencido o prazo um erro não devolve o valor
//     velho: nunca servimos música antiga como se fosse a atual;
//   - "nada tocando" também é cacheado (o que conta é "já consultei");
//   - pedidos simultâneos do MESMO usuário viram uma consulta só: os outros
//     esperam e recebem o mesmo resultado. Pessoas diferentes não se esperam.
//
// Limite conhecido: quem espera na fila de um usuário não desiste se o ctx dele
// acabar; a espera é limitada pelo tempo da própria consulta (o http.Client do
// Spotify tem Timeout).
type CachedNowPlaying struct {
	next nowPlayingGetter
	ttl  time.Duration
	// now existe para o teste congelar o relógio.
	now func() time.Time

	mu        sync.Mutex // protege SÓ o mapa, lastSweep e lastUsed; nunca fica preso numa consulta
	entries   map[string]*cacheEntry
	lastSweep time.Time
}

type cacheEntry struct {
	// fetch garante UMA consulta por vez para este usuário. Protege value, at e valid.
	fetch sync.Mutex
	value NowPlaying
	at    time.Time
	valid bool // false = nunca consultou com sucesso (por isso não dá para usar value != zero)

	lastUsed time.Time // protegido por CachedNowPlaying.mu
}

// NewCachedNowPlaying cria o cache. Recusa service nil e ttl que não é positivo.
func NewCachedNowPlaying(next nowPlayingGetter, ttl time.Duration) (*CachedNowPlaying, error) {
	if next == nil {
		return nil, errors.New("service: o cache precisa de um service para embrulhar")
	}
	if ttl <= 0 {
		return nil, errors.New("service: o ttl do cache precisa ser positivo")
	}
	return &CachedNowPlaying{
		next:    next,
		ttl:     ttl,
		now:     time.Now,
		entries: make(map[string]*cacheEntry),
	}, nil
}

// Get devolve a música atual do usuário, do cache se ainda vale.
func (c *CachedNowPlaying) Get(ctx context.Context, userID string) (NowPlaying, error) {
	// Sem usuário não há o que cachear: o service responde ErrNoUser, e nenhuma
	// entrada é criada (senão qualquer lixo viraria chave do mapa).
	if userID == "" {
		return c.next.Get(ctx, userID)
	}

	e := c.entry(userID)

	e.fetch.Lock() // um por vez POR USUÁRIO: quem chega junto espera e reaproveita
	defer e.fetch.Unlock()

	if e.valid && c.now().Sub(e.at) < c.ttl {
		return e.value, nil
	}

	np, err := c.next.Get(ctx, userID)
	if err != nil {
		return NowPlaying{}, err // não cacheia o erro e não devolve o valor velho
	}
	e.value, e.at, e.valid = np, c.now(), true
	return np, nil
}

// entry devolve a entrada do usuário (criando se preciso), marca o uso e, de
// carona, apaga as entradas ociosas.
func (c *CachedNowPlaying) entry(userID string) *cacheEntry {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.now()
	if now.Sub(c.lastSweep) >= sweepInterval {
		c.sweep(now)
		c.lastSweep = now
	}

	e, ok := c.entries[userID]
	if !ok {
		e = &cacheEntry{}
		c.entries[userID] = e
	}
	e.lastUsed = now
	return e
}

// sweep apaga as entradas sem uso há mais de idleTTL. Chamada com c.mu preso. Uma
// consulta em andamento dura segundos, bem menos que idleTTL, então nunca se apaga
// uma entrada que está sendo preenchida.
func (c *CachedNowPlaying) sweep(now time.Time) {
	for id, e := range c.entries {
		if now.Sub(e.lastUsed) > idleTTL {
			delete(c.entries, id)
		}
	}
}
