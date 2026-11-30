package service

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

// ------------------------------------------------------------------- fakes

// fakeClock é um relógio que SÓ anda quando o teste manda (sem time.Sleep).
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newFakeClock() *fakeClock { return &fakeClock{t: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)} }

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// upstream é o "service de verdade" da vez: conta as chamadas POR USUÁRIO e
// devolve o que o teste mandar (ou o próximo valor de uma sequência).
type upstream struct {
	mu     sync.Mutex
	calls  map[string]int
	asked  []string
	values map[string]NowPlaying
	err    error
	// onCall roda DENTRO da chamada (para bloquear e provar concorrência).
	onCall func(userID string)
}

func newUpstream() *upstream {
	return &upstream{calls: map[string]int{}, values: map[string]NowPlaying{}}
}

func (u *upstream) Get(_ context.Context, userID string) (NowPlaying, error) {
	u.mu.Lock()
	u.calls[userID]++
	u.asked = append(u.asked, userID)
	hook, err, v := u.onCall, u.err, u.values[userID]
	u.mu.Unlock()
	if hook != nil {
		hook(userID)
	}
	if userID == "" {
		return NowPlaying{}, ErrNoUser
	}
	if err != nil {
		return NowPlaying{}, err
	}
	return v, nil
}

func (u *upstream) count(userID string) int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.calls[userID]
}

func (u *upstream) total() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.asked)
}

func (u *upstream) set(userID string, np NowPlaying) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.values[userID] = np
}

func (u *upstream) setErr(err error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.err = err
}

const testTTL = 2 * time.Second

func song(name string) NowPlaying {
	return NowPlaying{Playing: true, Track: name, Artist: "Artista", ProgressMS: 1000, DurationMS: 200000}
}

func newCache(t *testing.T, up *upstream) (*CachedNowPlaying, *fakeClock) {
	t.Helper()
	c, err := NewCachedNowPlaying(up, testTTL)
	if err != nil {
		t.Fatalf("NewCachedNowPlaying: %v", err)
	}
	clk := newFakeClock()
	c.now = clk.Now
	return c, clk
}

func mustGet(t *testing.T, c *CachedNowPlaying, user string) NowPlaying {
	t.Helper()
	got, err := c.Get(context.Background(), user)
	if err != nil {
		t.Fatalf("Get(%q): %v", user, err)
	}
	return got
}

// ------------------------------------------------------------------- o cache

// Várias consultas seguidas dentro do prazo viram UMA chamada ao Spotify.
func TestCacheSecondCallWithinTTLDoesNotCallUpstream(t *testing.T) {
	up := newUpstream()
	up.set("ana", song("A"))
	c, clk := newCache(t, up)

	first := mustGet(t, c, "ana")
	clk.Advance(testTTL - time.Nanosecond) // ainda dentro do prazo
	second := mustGet(t, c, "ana")

	if up.count("ana") != 1 {
		t.Errorf("chamadas ao Spotify = %d, esperado 1", up.count("ana"))
	}
	if first != second || first.Track != "A" {
		t.Errorf("respostas = %+v e %+v, esperado a mesma", first, second)
	}
}

// Exatamente no prazo (ou depois) já está vencido: consulta de novo e vê a mudança.
func TestCacheExpiresAtTheTTL(t *testing.T) {
	up := newUpstream()
	up.set("ana", song("A"))
	c, clk := newCache(t, up)
	mustGet(t, c, "ana")

	up.set("ana", song("B")) // a pessoa trocou de música
	clk.Advance(testTTL)     // fronteira exata
	got := mustGet(t, c, "ana")

	if up.count("ana") != 2 || got.Track != "B" {
		t.Errorf("chamadas = %d, faixa = %q; esperado 2 e B", up.count("ana"), got.Track)
	}
	// E o novo valor volta a ser cacheado.
	mustGet(t, c, "ana")
	if up.count("ana") != 2 {
		t.Errorf("o valor renovado deveria ser cacheado: chamadas = %d", up.count("ana"))
	}
}

// A chave é o usuário: a entrada de A NUNCA responde por B.
func TestCacheNeverSharesBetweenUsers(t *testing.T) {
	up := newUpstream()
	up.set("ana", song("da Ana"))
	up.set("bia", song("da Bia"))
	c, _ := newCache(t, up)

	a := mustGet(t, c, "ana")
	b := mustGet(t, c, "bia") // dentro do prazo da Ana, mas é OUTRA pessoa
	a2 := mustGet(t, c, "ana")
	b2 := mustGet(t, c, "bia")

	if a.Track != "da Ana" || a2.Track != "da Ana" || b.Track != "da Bia" || b2.Track != "da Bia" {
		t.Errorf("respostas misturadas: %q %q %q %q", a.Track, b.Track, a2.Track, b2.Track)
	}
	if up.count("ana") != 1 || up.count("bia") != 1 {
		t.Errorf("chamadas = ana %d, bia %d; esperado 1 e 1", up.count("ana"), up.count("bia"))
	}
}

// "Nada tocando" (valor zerado) TAMBÉM é cacheado: o que vale é "já consultei", e
// não "o valor tem conteúdo".
func TestCacheAlsoCachesNothingPlaying(t *testing.T) {
	up := newUpstream() // sem valor para a Ana: NowPlaying zerado
	c, _ := newCache(t, up)

	mustGet(t, c, "ana")
	mustGet(t, c, "ana")
	mustGet(t, c, "ana")

	if up.count("ana") != 1 {
		t.Errorf("chamadas = %d, esperado 1 (o 'nada tocando' também é cacheado)", up.count("ana"))
	}
}

// Erros NÃO são cacheados: a próxima consulta tenta de novo. E, vencido o prazo,
// um erro NÃO devolve o valor velho (nunca servimos música antiga como se fosse atual).
func TestCacheDoesNotCacheErrorsNorServeStale(t *testing.T) {
	up := newUpstream()
	up.set("ana", song("A"))
	c, clk := newCache(t, up)

	boom := errors.New("spotify fora do ar")
	up.setErr(boom)
	if _, err := c.Get(context.Background(), "ana"); !errors.Is(err, boom) {
		t.Fatalf("erro = %v, esperado %v", err, boom)
	}
	if _, err := c.Get(context.Background(), "ana"); !errors.Is(err, boom) {
		t.Fatalf("o erro NÃO deveria ter sido cacheado como sucesso: %v", err)
	}
	if up.count("ana") != 2 {
		t.Errorf("chamadas = %d, esperado 2 (erro não é cacheado)", up.count("ana"))
	}

	up.setErr(nil)
	mustGet(t, c, "ana") // sucesso, agora cacheado
	clk.Advance(testTTL)
	up.setErr(boom)
	got, err := c.Get(context.Background(), "ana")
	if !errors.Is(err, boom) {
		t.Errorf("vencido o prazo, o erro deveria aparecer, veio (%+v, %v)", got, err)
	}
	if got != (NowPlaying{}) {
		t.Errorf("com erro, o resultado deveria vir zerado (nada de valor velho): %+v", got)
	}
}

// Um service que (por defeito) devolve um valor JUNTO com o erro: o cache zera o
// resultado em qualquer erro, e nada disso vira cache.
type leakyUpstream struct{ err error }

func (l leakyUpstream) Get(context.Context, string) (NowPlaying, error) {
	return song("VAZOU"), l.err
}

func TestCacheZeroesTheResultOnAnyError(t *testing.T) {
	boom := errors.New("falhou")
	c, err := NewCachedNowPlaying(leakyUpstream{err: boom}, testTTL)
	if err != nil {
		t.Fatal(err)
	}

	got, gotErr := c.Get(context.Background(), "ana")

	if !errors.Is(gotErr, boom) {
		t.Fatalf("erro = %v", gotErr)
	}
	if got != (NowPlaying{}) {
		t.Errorf("com erro, o resultado deveria vir zerado, veio %+v", got)
	}
}

// Os erros do service passam intactos: o handler precisa do errors.Is/As.
func TestCachePassesErrorsThroughIntact(t *testing.T) {
	up := newUpstream()
	up.setErr(fmt.Errorf("camada: %w", ErrNoUser))
	c, _ := newCache(t, up)

	_, err := c.Get(context.Background(), "ana")

	if !errors.Is(err, ErrNoUser) {
		t.Errorf("errors.Is(err, ErrNoUser) = false: %v", err)
	}
}

// Sem usuário: segue direto para o service (que responde ErrNoUser) e NÃO cria
// entrada no cache (senão qualquer lixo viraria chave).
func TestCacheEmptyUserCreatesNoEntry(t *testing.T) {
	up := newUpstream()
	c, _ := newCache(t, up)

	_, err := c.Get(context.Background(), "")

	if !errors.Is(err, ErrNoUser) {
		t.Errorf("erro = %v, esperado ErrNoUser", err)
	}
	if n := len(c.entries); n != 0 {
		t.Errorf("o cache criou %d entrada(s) para o usuário vazio", n)
	}
}

// ------------------------------------------------------------------- concorrência

// 20 pedidos do MESMO usuário ao mesmo tempo, com o cache vazio: UMA chamada ao
// Spotify. Os outros 19 esperam e recebem o mesmo resultado.
func TestCacheConcurrentRequestsOfTheSameUserCallUpstreamOnce(t *testing.T) {
	up := newUpstream()
	up.set("ana", song("A"))
	entered := make(chan struct{}, 32)
	release := make(chan struct{})
	up.onCall = func(string) {
		entered <- struct{}{}
		<-release
	}
	c, _ := newCache(t, up)

	const n = 20
	results := make(chan string, n)
	for i := 0; i < n; i++ {
		go func() {
			got, err := c.Get(context.Background(), "ana")
			if err != nil {
				results <- "ERRO: " + err.Error()
				return
			}
			results <- got.Track
		}()
	}
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("nenhuma chamada chegou ao Spotify")
	}
	time.Sleep(100 * time.Millisecond) // dá tempo de os outros chegarem à fila
	close(release)

	for i := 0; i < n; i++ {
		select {
		case got := <-results:
			if got != "A" {
				t.Errorf("um pedido recebeu %q, esperado A", got)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("um pedido não terminou")
		}
	}
	if up.count("ana") != 1 {
		t.Errorf("chamadas ao Spotify = %d, esperado 1", up.count("ana"))
	}
}

// Uma consulta LENTA da Ana não trava a Bia: cada pessoa tem a sua entrada.
func TestCacheSlowUserDoesNotBlockAnother(t *testing.T) {
	up := newUpstream()
	up.set("ana", song("A"))
	up.set("bia", song("B"))
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	up.onCall = func(user string) {
		if user == "ana" {
			entered <- struct{}{}
			<-release
		}
	}
	c, _ := newCache(t, up)
	anaDone := make(chan struct{})
	go func() {
		c.Get(context.Background(), "ana")
		close(anaDone)
	}()
	<-entered

	done := make(chan NowPlaying, 1)
	go func() { got, _ := c.Get(context.Background(), "bia"); done <- got }()

	select {
	case got := <-done:
		if got.Track != "B" {
			t.Errorf("Bia recebeu %q", got.Track)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a Bia ficou esperando pela consulta lenta da Ana")
	}
	close(release)
	<-anaDone
}

// ------------------------------------------------------------------- limpeza de ociosos

// O mapa não cresce para sempre: quem ficou ocioso é varrido (e quem está ativo, não).
func TestCacheSweepsIdleEntries(t *testing.T) {
	up := newUpstream()
	c, clk := newCache(t, up)
	for i := 0; i < 500; i++ {
		mustGet(t, c, fmt.Sprintf("user-%d", i))
	}
	mustGet(t, c, "ativa") // vai continuar sendo usada
	if len(c.entries) != 501 {
		t.Fatalf("entradas = %d, esperado 501", len(c.entries))
	}
	ativa := c.entries["ativa"] // a MESMA entrada tem que sobreviver (e não ser recriada)

	// Passa bastante tempo; só a "ativa" aparece de novo.
	clk.Advance(idleTTL - time.Minute)
	mustGet(t, c, "ativa")
	clk.Advance(2 * time.Minute) // agora os 500 passaram do tempo ocioso
	mustGet(t, c, "ativa")

	if n := len(c.entries); n != 1 {
		t.Errorf("entradas = %d, esperado 1 (só a ativa sobrevive à limpeza)", n)
	}
	// A ativa NÃO foi apagada e recriada: é a mesma entrada de antes. (Só olhar o
	// tamanho do mapa não bastaria: apagada e recriada na mesma chamada, ele daria 1.)
	if c.entries["ativa"] != ativa {
		t.Error("a entrada ativa foi apagada pela limpeza e recriada")
	}
}

// Quem foi varrido e volta simplesmente consulta de novo (nada quebra).
func TestCacheSweptUserCanComeBack(t *testing.T) {
	up := newUpstream()
	up.set("ana", song("A"))
	c, clk := newCache(t, up)
	mustGet(t, c, "ana")

	clk.Advance(idleTTL + 2*sweepInterval)
	mustGet(t, c, "bia") // dispara a limpeza e remove a Ana
	got := mustGet(t, c, "ana")

	if got.Track != "A" || up.count("ana") != 2 {
		t.Errorf("faixa = %q, chamadas = %d; esperado A e 2", got.Track, up.count("ana"))
	}
}

// ------------------------------------------------------------------- construtor

func TestNewCachedNowPlayingValidates(t *testing.T) {
	up := newUpstream()
	tests := []struct {
		name string
		next nowPlayingGetter
		ttl  time.Duration
	}{
		{"sem service", nil, time.Second},
		{"ttl zero", up, 0},
		{"ttl negativo", up, -time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := NewCachedNowPlaying(tt.next, tt.ttl)

			if err == nil || c != nil {
				t.Errorf("deveria recusar (erro e cache nil), veio (%v, %v)", c, err)
			}
		})
	}
}
