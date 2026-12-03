// ORDEM DE CRIAÇÃO: 10ª (Etapa 10: coletor), depois do spotify/history.go.
//
// POR QUE EXISTE:
//
//	O Spotify só entrega as 50 últimas faixas de cada pessoa. Para ter um histórico
//	de semanas e meses (top da semana, calendário), alguém precisa COPIAR essas
//	faixas para o nosso banco antes que saiam da janela. É este pacote: de tempos
//	em tempos, percorre quem já fez login e guarda o que há de novo, separado por
//	pessoa.
//
//	É o primeiro código do projeto que NÃO é disparado por uma requisição HTTP: ele
//	roda sozinho, numa goroutine, até o programa receber Ctrl+C. Por isso ele nunca
//	pode derrubar o programa (erros vão para o log) e precisa parar quando o ctx é
//	cancelado.
package collector

import (
	"context"
	"errors"
	"fmt"
	"log"
	"runtime/debug"
	"time"

	"github.com/jorgelzz/sgotify/internal/spotify"
	"github.com/jorgelzz/sgotify/internal/storage"
)

// historyAPI é o que o coletor precisa do Spotify. Declarada AQUI, por quem
// consome; o *spotify.Client a satisfaz sozinho e o teste usa um falso.
type historyAPI interface {
	RecentlyPlayed(ctx context.Context, userID string, after time.Time) ([]spotify.PlayedItem, error)
}

// userLister é o que o coletor precisa para saber DE QUEM coletar: quem já fez
// login. O *storage.TokenStore a satisfaz.
type userLister interface {
	Users(ctx context.Context) ([]string, error)
}

// Garantem, em tempo de compilação, que as peças de verdade servem.
var (
	_ historyAPI = (*spotify.Client)(nil)
	_ userLister = (*storage.TokenStore)(nil)
)

// defaultIdleInterval é o tempo de espera para verificar de novo se alguém fez
// login quando o servidor sobe ainda sem nenhum usuário no banco.
const defaultIdleInterval = 5 * time.Minute

// Collector copia o histórico recente de cada usuário para o banco.
type Collector struct {
	api          historyAPI
	store        storage.Store
	users        userLister
	interval     time.Duration
	idleInterval time.Duration
}

// New monta o coletor. Recusa o que o faria falhar mais tarde, na partida: peça
// ausente (um nil estouraria no meio de uma rodada) e intervalo <= 0 (o
// time.NewTicker entra em pânico com ele).
func New(api historyAPI, store storage.Store, users userLister, interval time.Duration) (*Collector, error) {
	if api == nil || store == nil || users == nil {
		return nil, errors.New("collector: faltou o cliente do Spotify, o store ou a lista de usuários")
	}
	if interval <= 0 {
		return nil, fmt.Errorf("collector: o intervalo precisa ser maior que zero, recebi %v", interval)
	}
	return &Collector{
		api:          api,
		store:        store,
		users:        users,
		interval:     interval,
		idleInterval: defaultIdleInterval,
	}, nil
}

// Collect copia para o banco o que há de novo no histórico de UM usuário e devolve
// quantos plays eram novos.
//
// IDEMPOTENTE: roda de novo sobre as mesmas faixas sem duplicar nada. Duas defesas:
//  1. só pede ao Spotify o que veio DEPOIS do último play que já temos DESTE usuário
//     (cada pessoa com o seu ponto de partida);
//  2. mesmo que o Spotify repita faixas, a gravação ignora o que já existe.
//
// Limite do desenho: se uma pessoa ouvir mais de 50 faixas entre duas rodadas, as
// mais antigas se perdem (é o teto do Spotify por chamada). Com rodadas de
// poucos minutos isso não acontece na prática.
//
// Os erros sobem com a causa preservada (errors.Is): sem login válido, por
// exemplo, vem spotify.ErrNoToken.
func (c *Collector) Collect(ctx context.Context, userID string) (int, error) {
	if userID == "" {
		return 0, storage.ErrEmptyUserID
	}

	last, err := c.store.LastPlayedAt(ctx, userID)
	if err != nil {
		return 0, fmt.Errorf("lendo o último play guardado: %w", err)
	}
	items, err := c.api.RecentlyPlayed(ctx, userID, last)
	if err != nil {
		return 0, fmt.Errorf("lendo o histórico do Spotify: %w", err)
	}
	added, err := c.store.Add(ctx, userID, toPlays(items))
	if err != nil {
		return 0, fmt.Errorf("guardando os plays: %w", err)
	}
	return added, nil
}

// insufficientData diz se o item NÃO TEM o que é preciso para ser guardado. É o
// lugar único dessa decisão: uma regra nova entra aqui, sem mexer na conversão.
//   - sem ID (faixa nula, arquivo local): sem ID não há como contar "a mesma faixa";
//   - sem data: o play não tem lugar na linha do tempo (viraria o ano 1 e
//     bagunçaria o "último play").
//
// Nome, artista e capa NÃO são obrigatórios: sem eles o item ainda serve.
func insufficientData(it spotify.PlayedItem) bool {
	return it.Track.ID == "" || it.PlayedAt.IsZero()
}

// toPlays converte do formato do Spotify para o do banco (instante em UTC),
// descartando os itens com dados insuficientes.
func toPlays(items []spotify.PlayedItem) []storage.Play {
	plays := make([]storage.Play, 0, len(items))
	for _, it := range items {
		if insufficientData(it) {
			continue
		}
		plays = append(plays, storage.Play{
			PlayedAt:      it.PlayedAt.UTC(),
			TrackID:       it.Track.ID,
			TrackName:     it.Track.Name,
			Artist:        it.Track.ArtistNames(),
			AlbumImageURL: it.Track.ImageURL(),
		})
	}
	return plays
}

// recoverToError converte um pânico em erro. Uso: `defer recoverToError(o_que, &err)`
// numa função com o erro NOMEADO (o recover só funciona chamado direto pelo defer).
//
// POR QUE EXISTE: o coletor roda numa goroutine, e um pânico numa goroutine
// derruba o PROGRAMA INTEIRO (o servidor HTTP junto; o net/http só protege as
// requisições). Um bug na coleta de uma pessoa não pode tirar a API do ar.
//
// O pânico NUNCA é silenciado: vai para o log com a pilha de chamadas (um pânico é
// um bug, e a pilha diz onde) e vira erro, contado como falha na rodada. Seguro
// aqui porque o que a coleta segura (cadeado do usuário, transação do banco) é
// liberado por `defer`, que também roda durante o pânico.
func recoverToError(what string, err *error) {
	r := recover()
	if r == nil {
		return
	}
	log.Printf("coletor: PÂNICO em %s: %v\n%s", what, r, debug.Stack())
	*err = fmt.Errorf("pânico em %s: %v", what, r)
}

// collectSafely é o Collect de UM usuário, com o pânico convertido em erro.
func (c *Collector) collectSafely(ctx context.Context, userID string) (n int, err error) {
	defer recoverToError(fmt.Sprintf("coleta de %q", userID), &err)
	return c.Collect(ctx, userID)
}

// listUsers é a listagem de quem já entrou, com o pânico convertido em erro.
func (c *Collector) listUsers(ctx context.Context) (users []string, err error) {
	defer recoverToError("listagem de usuários", &err)
	return c.users.Users(ctx)
}

// collectAllAndLog faz UMA rodada: lê quem já entrou e coleta cada um, UM POR VEZ.
//
//   - A lista é relida a cada rodada: quem faz login com o servidor ligado entra na
//     rodada seguinte.
//   - A falha de um usuário NÃO para os outros: vai para o log, com o id dele, e a
//     rodada segue. Pânico conta como falha (veja recoverToError). Quem não tem login
//     válido (nunca voltou, ou revogou o acesso) é pulado e contado à parte: não é
//     defeito do sistema.
//   - Se LISTAR os usuários falhar, a rodada é pulada (a próxima tenta de novo).
//   - Se o ctx for cancelado (Ctrl+C), para ali, sem encher o log com "context
//     canceled" de um desligamento normal.
//   - Termina com UMA linha-resumo (não uma por usuário: com intervalo curto,
//     encheria o log).
func (c *Collector) collectAllAndLog(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}

	users, err := c.listUsers(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		log.Printf("coletor: não consegui listar os usuários, rodada pulada: %v", err)
		return
	}
	if len(users) == 0 {
		log.Print("coletor: no users logged in yet")
		return
	}

	var added, failed, noLogin int
	for _, id := range users {
		if ctx.Err() != nil {
			return
		}
		n, err := c.collectSafely(ctx, id)
		switch {
		case err == nil:
			added += n
		case ctx.Err() != nil:
			return
		case errors.Is(err, spotify.ErrNoToken):
			noLogin++
			log.Printf("coletor: %q precisa entrar de novo: %v", id, err)
		default:
			failed++
			log.Printf("coletor: falha com %q: %v", id, err)
		}
	}
	log.Printf("coletor: %d usuário(s), %d play(s) novo(s), %d falha(s), %d sem login válido",
		len(users), added, failed, noLogin)
}

// hasUsers verifica se existe pelo menos um usuário logado no banco.
func (c *Collector) hasUsers(ctx context.Context) bool {
	if ctx.Err() != nil {
		return false
	}
	users, err := c.listUsers(ctx)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("coletor: não consegui verificar usuários logados: %v", err)
		}
		return false
	}
	return len(users) > 0
}

// waitForUsers aguarda até existir pelo menos um usuário logado, verificando a
// cada idleInterval (5 min por padrão) com um timer antes de ativar o coletor.
// Devolve false se o ctx for cancelado enquanto espera.
func (c *Collector) waitForUsers(ctx context.Context) bool {
	if c.hasUsers(ctx) {
		return true
	}
	if ctx.Err() != nil {
		return false
	}

	log.Printf("coletor: nenhum usuário logado; nova verificação em %v", c.idleInterval)
	timer := time.NewTimer(c.idleInterval)
	defer timer.Stop()

	for {
		select {
		case <-ctx.Done():
			return false
		case <-timer.C:
			if c.hasUsers(ctx) {
				return true
			}
			if ctx.Err() != nil {
				return false
			}
			log.Printf("coletor: nenhum usuário logado; nova verificação em %v", c.idleInterval)
			timer.Reset(c.idleInterval)
		}
	}
}

// Run verifica primeiro se há algum usuário logado (se não houver, espera em
// ciclos de 5 min até alguém entrar), coleta NA HORA e depois a cada intervalo,
// até o ctx ser cancelado. Bloqueia: quem chama o põe numa goroutine e espera ele
// voltar antes de fechar o banco.
//
// O time.Ticker não acumula: se uma rodada demorar mais que o intervalo, as batidas
// perdidas são descartadas (não vira uma fila de rodadas atrasadas).
func (c *Collector) Run(ctx context.Context) {
	if !c.waitForUsers(ctx) {
		return
	}

	c.collectAllAndLog(ctx)

	ticker := time.NewTicker(c.interval)
	defer ticker.Stop() // sem isso o ticker continuaria vivo depois do Run

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.collectAllAndLog(ctx)
		}
	}
}
