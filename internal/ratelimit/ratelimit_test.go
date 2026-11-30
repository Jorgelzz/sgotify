package ratelimit

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"golang.org/x/time/rate"
)

// fakeClock só anda quando o teste manda (sem time.Sleep).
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

func newLimiter(t *testing.T, r rate.Limit, burst int) (*PerUser, *fakeClock) {
	t.Helper()
	p, err := New(r, burst)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	clk := newFakeClock()
	p.now = clk.Now
	return p, clk
}

// Cabe a rajada inteira; a partir daí, negado, com o tempo certo de espera.
func TestAllowsTheBurstThenDenies(t *testing.T) {
	p, _ := newLimiter(t, 1, 3) // 1 por segundo, rajada de 3

	for i := 1; i <= 3; i++ {
		if ok, wait := p.Allow("ana"); !ok || wait != 0 {
			t.Fatalf("pedido %d: (%v, %v), esperado (true, 0)", i, ok, wait)
		}
	}

	ok, wait := p.Allow("ana")
	if ok {
		t.Fatal("o 4º pedido deveria ser negado")
	}
	if wait != time.Second {
		t.Errorf("espera = %v, esperado 1s (o tempo de 1 ficha a 1/s)", wait)
	}
}

// As fichas voltam com o tempo.
func TestTokensRefillOverTime(t *testing.T) {
	p, clk := newLimiter(t, 1, 1)
	p.Allow("ana") // gasta a única ficha

	clk.Advance(500 * time.Millisecond)
	ok, wait := p.Allow("ana")
	if ok || wait != 500*time.Millisecond {
		t.Errorf("meio segundo depois: (%v, %v), esperado (false, 500ms)", ok, wait)
	}

	clk.Advance(500 * time.Millisecond)
	if ok, _ := p.Allow("ana"); !ok {
		t.Error("1s depois da primeira, deveria ter uma ficha de novo")
	}
}

// Pedido NEGADO não gasta cota: insistir não aumenta a espera. (Sem o Cancel, cada
// negado reservaria uma ficha futura e a espera iria para 2s, 3s, 4s...)
func TestDeniedRequestsDoNotConsumeQuota(t *testing.T) {
	p, clk := newLimiter(t, 1, 1)
	p.Allow("ana")

	var waits []time.Duration
	for i := 0; i < 5; i++ {
		ok, wait := p.Allow("ana")
		if ok {
			t.Fatal("deveria ser negado")
		}
		waits = append(waits, wait)
	}

	for i, w := range waits {
		if w != time.Second {
			t.Errorf("negado %d: espera = %v, esperado 1s sempre (negar não gasta cota)", i+1, w)
		}
	}
	clk.Advance(time.Second)
	if ok, _ := p.Allow("ana"); !ok {
		t.Error("depois de 1s deveria passar: os negados não tomaram fichas do futuro")
	}
}

// A cota de uma pessoa NÃO é consumida pela outra.
func TestUsersHaveSeparateQuotas(t *testing.T) {
	p, _ := newLimiter(t, 1, 2)

	p.Allow("ana")
	p.Allow("ana")
	if ok, _ := p.Allow("ana"); ok {
		t.Fatal("a Ana deveria ter estourado")
	}

	for i := 1; i <= 2; i++ {
		if ok, _ := p.Allow("bia"); !ok {
			t.Errorf("a Bia deveria ter a rajada cheia: pedido %d negado", i)
		}
	}
	if ok, _ := p.Allow("bia"); ok {
		t.Error("o 3º da Bia deveria ser negado (o limite é dela)")
	}
}

// Disputa de verdade: 200 goroutines do MESMO usuário, relógio parado: passam
// exatamente `burst`, nem mais, nem menos.
func TestConcurrentRequestsNeverExceedTheBurst(t *testing.T) {
	p, _ := newLimiter(t, 0.001, 10)

	var wg sync.WaitGroup
	var mu sync.Mutex
	allowed := 0
	for i := 0; i < 200; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if ok, _ := p.Allow("ana"); ok {
				mu.Lock()
				allowed++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	if allowed != 10 {
		t.Errorf("passaram %d, esperado exatamente 10 (a rajada)", allowed)
	}
}

// O mapa de usuários é compartilhado: muita gente nova ao mesmo tempo não pode
// corromper o mapa nem perder entradas. (O teste acima, com um usuário só, não pega
// falta de lock: o mapa só é escrito uma vez. Sem -race, o jeito é provocar escritas
// simultâneas de verdade: o runtime do Go derruba o teste com "concurrent map
// writes" quando as flagra.)
func TestConcurrentNewUsersDoNotCorruptTheMap(t *testing.T) {
	p, _ := newLimiter(t, 100, 100)

	const users = 300
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < users; i++ {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			<-start
			for j := 0; j < 20; j++ {
				if ok, _ := p.Allow(id); !ok {
					t.Errorf("%s: pedido %d negado, a cota é de 100", id, j+1)
					return
				}
			}
		}(fmt.Sprintf("user-%d", i))
	}
	close(start)
	wg.Wait()

	if n := len(p.entries); n != users {
		t.Errorf("entradas = %d, esperado %d", n, users)
	}
}

// ------------------------------------------------------------------- limpeza

// O mapa não cresce para sempre: ociosos saem, ativos ficam (a MESMA entrada).
func TestSweepsIdleUsers(t *testing.T) {
	p, clk := newLimiter(t, 10, 10)
	for i := 0; i < 500; i++ {
		p.Allow(fmt.Sprintf("user-%d", i))
	}
	p.Allow("ativa")
	ativa := p.entries["ativa"]
	if len(p.entries) != 501 {
		t.Fatalf("entradas = %d, esperado 501", len(p.entries))
	}

	clk.Advance(idleTTL - time.Minute)
	p.Allow("ativa")
	clk.Advance(2 * time.Minute)
	p.Allow("ativa")

	if n := len(p.entries); n != 1 {
		t.Errorf("entradas = %d, esperado 1", n)
	}
	if p.entries["ativa"] != ativa {
		t.Error("a entrada ativa foi apagada e recriada")
	}
}

// A varredura anda no máximo a cada sweepInterval: varrer o mapa inteiro a cada
// pedido seria custo O(n) por requisição.
func TestSweepIsThrottled(t *testing.T) {
	p, clk := newLimiter(t, 10, 10)
	p.Allow("parada") // lastUsed = t0

	clk.Advance(idleTTL - 30*time.Second)
	p.Allow("outra") // varre agora; a "parada" ainda não expirou

	clk.Advance(45 * time.Second) // agora a "parada" já passou do idle...
	p.Allow("outra")              // ...mas a última varredura foi há só 45s: não varre

	if _, still := p.entries["parada"]; !still {
		t.Error("varreu de novo antes de passar o sweepInterval")
	}

	clk.Advance(30 * time.Second) // 75s desde a última varredura: agora varre
	p.Allow("outra")
	if _, still := p.entries["parada"]; still {
		t.Error("passou o sweepInterval e a entrada ociosa continua lá")
	}
}

// Apagar uma entrada reinicia o balde dela. Se isso acontecesse ANTES de o balde
// ter enchido de novo, apagar viraria uma brecha (cota nova de graça). Por isso a
// espera para apagar é pelo menos o tempo de o balde encher.
func TestSweepNeverGivesFreeQuota(t *testing.T) {
	// 1 ficha, reposição de 1 a cada 1000 s: o balde leva 1000 s para encher,
	// bem mais que o idleTTL (10 min).
	p, clk := newLimiter(t, 0.001, 1)
	if ok, _ := p.Allow("ana"); !ok {
		t.Fatal("o primeiro pedido deveria passar")
	}

	clk.Advance(idleTTL + 2*sweepInterval) // passou do idleTTL, mas o balde NÃO encheu
	p.Allow("bia")                         // dispara a limpeza

	if ok, _ := p.Allow("ana"); ok {
		t.Error("a Ana foi apagada antes de o balde encher e ganhou cota de graça")
	}
}

// ...e depois que o balde de fato encheu, apagar é inofensivo: a pessoa teria
// cota cheia de qualquer forma.
func TestSweepOfFullBucketsIsHarmless(t *testing.T) {
	p, clk := newLimiter(t, 0.001, 1)
	p.Allow("ana")

	clk.Advance(2000 * time.Second) // balde cheio faz tempo, e passou do idle
	p.Allow("bia")                  // limpeza

	if _, still := p.entries["ana"]; still {
		t.Error("a Ana deveria ter sido varrida (ociosa e com o balde cheio)")
	}
	if ok, _ := p.Allow("ana"); !ok {
		t.Error("a Ana de volta deveria ter a cota cheia")
	}
}

// ------------------------------------------------------------------- construtor

func TestNewValidates(t *testing.T) {
	tests := []struct {
		name  string
		r     rate.Limit
		burst int
	}{
		{"taxa zero", 0, 5},
		{"taxa negativa", -1, 5},
		{"rajada zero", 1, 0},
		{"rajada negativa", 1, -3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := New(tt.r, tt.burst)

			if err == nil || p != nil {
				t.Errorf("deveria recusar (erro e nil), veio (%v, %v)", p, err)
			}
		})
	}
}

// A espera para apagar acompanha o tempo de o balde encher, mas tem teto: uma taxa
// minúscula não pode estourar a conta (e virar espera negativa = varrer tudo).
func TestIdleFollowsRefillTimeWithACap(t *testing.T) {
	tests := []struct {
		name  string
		r     rate.Limit
		burst int
		want  time.Duration
	}{
		{"balde enche rápido: vale o mínimo", 10, 10, idleTTL},
		{"balde enche devagar: vale o tempo de encher", 0.001, 1, 1000 * time.Second},
		{"taxa minúscula: vale o teto", 1e-12, 1, maxIdle},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := New(tt.r, tt.burst)
			if err != nil {
				t.Fatal(err)
			}
			if p.idle != tt.want {
				t.Errorf("idle = %v, esperado %v", p.idle, tt.want)
			}
		})
	}
}

func TestNewAcceptsMinimalConfiguration(t *testing.T) {
	if _, err := New(0.5, 1); err != nil {
		t.Errorf("taxa 0.5 e rajada 1 deveriam ser aceitas: %v", err)
	}
}
