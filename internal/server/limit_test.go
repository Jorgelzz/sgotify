package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jorgelzz/sgotify/internal/ratelimit"
	"github.com/jorgelzz/sgotify/internal/session"
)

const wantBody429 = `{"error":"too many requests"}`

// fakeLimiter é um userLimiter de brinquedo: responde o que o teste mandar e
// anota para QUEM perguntaram.
type fakeLimiter struct {
	ok   bool
	wait time.Duration
	ids  []string
}

func (f *fakeLimiter) Allow(id string) (bool, time.Duration) {
	f.ids = append(f.ids, id)
	return f.ok, f.wait
}

// asUser entrega a requisição "já autenticada": o que o RequireSession faria.
func asUser(r *http.Request, id string) *http.Request {
	return r.WithContext(session.WithUser(r.Context(), id))
}

func apiRequest() *http.Request { return httptest.NewRequest(http.MethodGet, "/api/x", nil) }

// ------------------------------------------------------------------ LimitPerUser

func TestLimitPerUserPassesWhenAllowed(t *testing.T) {
	lim := &fakeLimiter{ok: true}
	next := &spy{}

	rec := run(LimitPerUser(lim), next, asUser(apiRequest(), "maria"))

	if !next.called || rec.Code != http.StatusTeapot {
		t.Errorf("o próximo handler deveria rodar: called=%v status=%d", next.called, rec.Code)
	}
	if len(lim.ids) != 1 || lim.ids[0] != "maria" {
		t.Errorf("o limitador foi consultado para %v, esperado só [maria]", lim.ids)
	}
	// O usuário continua no context para o handler de baixo.
	if !next.hasUse || next.user != "maria" {
		t.Errorf("o handler enxergou (%q, %v), esperado (maria, true)", next.user, next.hasUse)
	}
}

func TestLimitPerUserRejectsWith429(t *testing.T) {
	lim := &fakeLimiter{ok: false, wait: 3 * time.Second}
	next := &spy{}

	rec := run(LimitPerUser(lim), next, asUser(apiRequest(), "maria"))

	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("status = %d, esperado 429", rec.Code)
	}
	if got := strings.TrimSpace(rec.Body.String()); got != wantBody429 {
		t.Errorf("corpo = %q, esperado %q", got, wantBody429)
	}
	h := rec.Result().Header
	if ct := h.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q, esperado application/json", ct)
	}
	if got := h.Get("Retry-After"); got != "3" {
		t.Errorf("Retry-After = %q, esperado 3", got)
	}
	if next.called {
		t.Error("o próximo handler RODOU com o limite estourado (e chamaria o Spotify)")
	}
}

// Retry-After é em segundos INTEIROS, arredondado PARA CIMA (voltar antes da hora
// só gasta outro pedido negado) e nunca menor que 1 (0 diria "tente já").
func TestLimitPerUserRetryAfterRoundsUpAndIsAtLeastOne(t *testing.T) {
	tests := []struct {
		wait time.Duration
		want string
	}{
		{0, "1"},
		{time.Nanosecond, "1"},
		{time.Millisecond, "1"},
		{time.Second, "1"},
		{time.Second + time.Nanosecond, "2"},
		{1500 * time.Millisecond, "2"},
		{2 * time.Second, "2"},
		{59*time.Second + 1, "60"},
		{time.Minute, "60"},
	}
	for _, tt := range tests {
		t.Run(tt.wait.String(), func(t *testing.T) {
			rec := run(LimitPerUser(&fakeLimiter{wait: tt.wait}), &spy{}, asUser(apiRequest(), "maria"))

			if got := rec.Result().Header.Get("Retry-After"); got != tt.want {
				t.Errorf("espera %v → Retry-After %q, esperado %q", tt.wait, got, tt.want)
			}
		})
	}
}

// FALHA FECHADO: sem usuário no context (alguém montou o middleware fora do
// RequireSession), nada de limitar "todo mundo junto" na chave vazia nem de
// deixar passar: é 401, o limitador nem é consultado e o handler não roda.
func TestLimitPerUserFailsClosedWithoutUser(t *testing.T) {
	tests := map[string]*http.Request{
		"sem usuário":   apiRequest(),
		"usuário vazio": asUser(apiRequest(), ""),
	}
	for name, req := range tests {
		t.Run(name, func(t *testing.T) {
			lim := &fakeLimiter{ok: true}
			next := &spy{}

			rec := run(LimitPerUser(lim), next, req)

			assert401(t, rec, next)
			if len(lim.ids) != 0 {
				t.Errorf("o limitador foi consultado (%v) sem usuário autenticado", lim.ids)
			}
		})
	}
}

func TestLimitPerUserPanicsWithoutLimiter(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("LimitPerUser(nil) deveria entrar em pânico (erro de programação)")
		}
	}()

	LimitPerUser(nil)
}

// ------------------------------------------------------------------- Protected

// A ORDEM importa: a sessão vem ANTES do limite. Quem não está autenticado leva
// 401 e NÃO consulta (nem cria entrada no) limitador: senão qualquer anônimo
// poderia encher a memória, ou gastar a cota de outra pessoa.
func TestProtectedChecksSessionBeforeTheLimit(t *testing.T) {
	lim := &fakeLimiter{ok: true}
	next := &spy{}

	rec := run(Protected(fakeSessions{}, lim), next, apiRequest())

	assert401(t, rec, next)
	if len(lim.ids) != 0 {
		t.Errorf("o limitador foi consultado (%v) antes de a sessão ser validada", lim.ids)
	}
}

// Autenticado: o limite é pelo usuário DA SESSÃO.
func TestProtectedLimitsTheSessionUser(t *testing.T) {
	lim := &fakeLimiter{ok: true}
	next := &spy{}

	run(Protected(fakeSessions{id: "maria", ok: true}, lim), next, apiRequest())

	if !next.called {
		t.Fatal("o próximo handler deveria rodar")
	}
	if len(lim.ids) != 1 || lim.ids[0] != "maria" {
		t.Errorf("o limitador foi consultado para %v, esperado [maria]", lim.ids)
	}
}

func TestProtectedRejectsWith429WhenOverTheLimit(t *testing.T) {
	lim := &fakeLimiter{ok: false, wait: time.Second}
	next := &spy{}

	rec := run(Protected(fakeSessions{id: "maria", ok: true}, lim), next, apiRequest())

	if rec.Code != http.StatusTooManyRequests || next.called {
		t.Errorf("status=%d called=%v, esperado 429 sem chamar o handler", rec.Code, next.called)
	}
}

func TestProtectedPanicsWithoutItsParts(t *testing.T) {
	tests := map[string]func(){
		"sem sessão":    func() { Protected(nil, &fakeLimiter{}) },
		"sem limitador": func() { Protected(fakeSessions{}, nil) },
	}
	for name, call := range tests {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Error("deveria entrar em pânico (erro de programação)")
				}
			}()

			call()
		})
	}
}

// -------------------------------------------- de ponta a ponta, com peças de verdade

// Sessão REAL + limitador REAL + pilha REAL (Logger, cabeçalhos, CORS, mux).
func TestRealLimiterThroughTheFullStack(t *testing.T) {
	captureLog(t)
	manager := newManager(t)
	// Rajada de 2 e reposição de 1 ficha a cada ~17 min: dentro do teste não volta nada.
	limiter, err := ratelimit.New(0.001, 2)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	routes := testRoutes()
	routes.Protect = Protected(manager, limiter)
	routes.NowPlaying = func(w http.ResponseWriter, r *http.Request) {
		calls++
		io.WriteString(w, "nowplaying")
	}
	h, err := New(routes, testOrigin)
	if err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(time.Hour).Unix()
	get := func(path, cookie string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Header.Set("Origin", testOrigin)
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: "sgotify_session", Value: cookie})
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec
	}
	ana := handSigned(mwSecret, "ana", future)
	bia := handSigned(mwSecret, "bia", future)
	carlaForjada := handSigned("ffffffffffffffffffffffffffffffff", "carla", future)
	carla := handSigned(mwSecret, "carla", future)

	// Cookies forjados em nome da Carla: 401, não gastam a cota dela.
	for i := 0; i < 10; i++ {
		if rec := get("/api/now-playing", carlaForjada); rec.Code != http.StatusUnauthorized {
			t.Fatalf("cookie forjado → %d, esperado 401", rec.Code)
		}
	}

	// A Ana usa a rajada inteira...
	for i := 1; i <= 2; i++ {
		if rec := get("/api/now-playing", ana); rec.Code != http.StatusOK {
			t.Fatalf("pedido %d da Ana → %d, esperado 200", i, rec.Code)
		}
	}
	// ...e o terceiro é barrado, com tudo o que o front precisa para entender.
	rec := get("/api/now-playing", ana)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("3º pedido da Ana → %d, esperado 429", rec.Code)
	}
	if calls != 2 {
		t.Errorf("o handler rodou %d vezes, esperado 2 (o 429 não chega nele)", calls)
	}
	got := rec.Result().Header
	if secs, err := strconv.Atoi(got.Get("Retry-After")); err != nil || secs < 990 || secs > 1000 {
		t.Errorf("Retry-After = %q, esperado ~1000 (1 ficha a 0,001/s)", got.Get("Retry-After"))
	}
	if got.Get("Access-Control-Allow-Origin") != testOrigin || got.Get("Access-Control-Allow-Credentials") != "true" {
		t.Errorf("o 429 sem CORS: o front não conseguiria LER a resposta: %v", got)
	}
	if got.Get("Cache-Control") != "no-store" || got.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("o 429 sem os cabeçalhos de segurança: %v", got)
	}

	// A Bia não paga pela Ana.
	if rec := get("/api/now-playing", bia); rec.Code != http.StatusOK {
		t.Errorf("a Bia → %d, esperado 200 (a cota é por usuário)", rec.Code)
	}
	// A Carla verdadeira tem a rajada inteira: os 10 forjados não gastaram nada.
	for i := 1; i <= 2; i++ {
		if rec := get("/api/now-playing", carla); rec.Code != http.StatusOK {
			t.Errorf("pedido %d da Carla → %d, esperado 200 (forjados não gastam a cota dela)", i, rec.Code)
		}
	}
	// Rotas abertas não entram na conta, nem com a Ana já estourada.
	for i := 0; i < 5; i++ {
		if rec := get("/health", ana); rec.Code != http.StatusOK {
			t.Errorf("/health → %d, esperado 200 (rota aberta não é limitada)", rec.Code)
		}
	}
}
