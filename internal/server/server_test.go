package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jorgelzz/sgotify/internal/session"
)

// marker devolve um handler que responde o PRÓPRIO nome. Assim o teste sabe
// exatamente qual handler o servidor chamou, sem depender do código real deles.
func marker(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, name)
	}
}

// testRoutes preenche TODOS os handlers com marcadores. Quando uma rota nova
// entrar em Routes, este helper precisa ganhar o marcador dela, senão o New
// recusa (e os testes avisam).
func testRoutes() Routes {
	return Routes{
		Health:     marker("health"),
		Login:      marker("login"),
		Callback:   marker("callback"),
		Logout:     marker("logout"),
		NowPlaying: marker("nowplaying"),
		TopWeek:    marker("topweek"),
		Calendar:   marker("calendar"),
		Docs:       marker("docs"),
		OpenAPI:    marker("openapi"),
		// Aqui o Protect só deixa passar: estes testes verificam o ENCAIXE das rotas.
		// A proteção em si é testada à parte, com o denyAll e com o RequireSession.
		Protect: func(next http.Handler) http.Handler { return next },
	}
}

func newTestServer(t *testing.T) http.Handler {
	t.Helper()
	captureLog(t) // o Logger escreveria uma linha por requisição na saída do teste
	h, err := New(testRoutes(), testOrigin)
	if err != nil {
		t.Fatalf("New() devolveu erro: %v", err)
	}
	return h
}

func serve(h http.Handler, method, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	return rec
}

// Cada rota chega ao handler certo (e não ao de outra).
func TestRoutesReachTheRightHandler(t *testing.T) {
	h := newTestServer(t)
	tests := []struct {
		method string
		path   string
		want   string
	}{
		{http.MethodGet, "/health", "health"},
		{http.MethodGet, "/login", "login"},
		{http.MethodGet, "/callback", "callback"},
		{http.MethodPost, "/logout", "logout"},
		{http.MethodGet, "/api/now-playing", "nowplaying"},
		{http.MethodGet, "/api/top-week", "topweek"},
		{http.MethodGet, "/api/calendar", "calendar"},
		{http.MethodGet, "/docs", "docs"},
		{http.MethodGet, "/openapi.json", "openapi"},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			rec := serve(h, tt.method, tt.path)

			if rec.Code != http.StatusOK || rec.Body.String() != tt.want {
				t.Errorf("%s %s → %d %q, esperado 200 %q", tt.method, tt.path, rec.Code, rec.Body.String(), tt.want)
			}
		})
	}
}

// Rota que não existe é 404: não há "GET /", e um caminho parecido (barra no
// fim, caixa diferente, subcaminho) também não casa com nada.
func TestUnknownPathIs404(t *testing.T) {
	h := newTestServer(t)
	for _, path := range []string{"/", "/nope", "/health/", "/health/x", "/login/", "/HEALTH", "/api/now-playing/", "/api/nowplaying", "/api/other", "/api/top-week/", "/api/topweek", "/api/calendar/", "/api/calendar/2026-11", "/callback/extra", "/logout/", "/LOGOUT"} {
		t.Run(path, func(t *testing.T) {
			rec := serve(h, http.MethodGet, path)

			if rec.Code != http.StatusNotFound {
				t.Errorf("GET %s → %d, esperado 404", path, rec.Code)
			}
		})
	}
}

// Método errado numa rota que existe é 405 (e não 404), com o cabeçalho Allow
// dizendo o que vale. O handler NÃO chega a rodar. O mux faz isso sozinho por
// causa do "GET " no começo do padrão.
func TestWrongMethodIs405(t *testing.T) {
	h := newTestServer(t)
	for _, path := range []string{"/health", "/login", "/callback", "/api/now-playing", "/api/top-week", "/api/calendar"} {
		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions} {
			t.Run(method+" "+path, func(t *testing.T) {
				rec := serve(h, method, path)

				if rec.Code != http.StatusMethodNotAllowed {
					t.Errorf("%s %s → %d, esperado 405", method, path, rec.Code)
				}
				if !strings.Contains(rec.Header().Get("Allow"), "GET") {
					t.Errorf("Allow = %q, deveria listar GET", rec.Header().Get("Allow"))
				}
				if body := rec.Body.String(); body == "health" || body == "login" || body == "callback" {
					t.Errorf("o handler rodou com o método errado: %q", body)
				}
			})
		}
	}
}

// O /logout é SÓ POST: um GET (uma imagem, um link numa página qualquer) não pode
// deslogar ninguém. Qualquer outro método dá 405 com Allow: POST e o handler NÃO roda.
func TestLogoutOnlyAcceptsPost(t *testing.T) {
	h := newTestServer(t)
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions} {
		t.Run(method, func(t *testing.T) {
			rec := serve(h, method, "/logout")

			if rec.Code != http.StatusMethodNotAllowed {
				t.Errorf("%s /logout → %d, esperado 405", method, rec.Code)
			}
			if !strings.Contains(rec.Header().Get("Allow"), "POST") {
				t.Errorf("Allow = %q, deveria listar POST", rec.Header().Get("Allow"))
			}
			if rec.Body.String() == "logout" {
				t.Error("o handler do logout rodou com o método errado")
			}
		})
	}
}

// Handler ausente é erro na PARTIDA (New devolve erro citando a rota), e não um
// pânico em plena requisição meses depois.
func TestNewRejectsMissingHandlers(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*Routes)
		pattern string
	}{
		{"sem Health", func(r *Routes) { r.Health = nil }, "GET /health"},
		{"sem Login", func(r *Routes) { r.Login = nil }, "GET /login"},
		{"sem Callback", func(r *Routes) { r.Callback = nil }, "GET /callback"},
		{"sem Logout", func(r *Routes) { r.Logout = nil }, "POST /logout"},
		{"sem NowPlaying", func(r *Routes) { r.NowPlaying = nil }, "GET /api/now-playing"},
		{"sem TopWeek", func(r *Routes) { r.TopWeek = nil }, "GET /api/top-week"},
		{"sem Calendar", func(r *Routes) { r.Calendar = nil }, "GET /api/calendar"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			routes := testRoutes()
			tt.mutate(&routes)

			h, err := New(routes, testOrigin)

			if err == nil {
				t.Fatal("New deveria recusar um handler ausente")
			}
			if h != nil {
				t.Errorf("com erro, o handler deveria vir nil, veio %v", h)
			}
			if !strings.Contains(err.Error(), tt.pattern) {
				t.Errorf("o erro deveria citar %q, veio: %v", tt.pattern, err)
			}
		})
	}
}

// -------------------------------------------------- a tabela de rotas e a proteção

// Toda rota da tabela declara o MÉTODO no padrão. Sem método ("/health"), o
// mux aceitaria qualquer um (POST, DELETE...).
func TestEveryRouteDeclaresAMethod(t *testing.T) {
	withMethod := regexp.MustCompile(`^(GET|POST|PUT|PATCH|DELETE) /`)

	for _, rt := range routeTable {
		if !withMethod.MatchString(rt.pattern) {
			t.Errorf("a rota %q não declara o método (use \"GET /caminho\")", rt.pattern)
		}
	}
}

// A REDE DE SEGURANÇA. Esta é uma declaração INDEPENDENTE de quais rotas
// existem e se exigem sessão. O teste exige que a tabela real bata com ela,
// nos dois sentidos:
//   - adicionou uma rota e não a declarou aqui → o teste falha, e você é
//     obrigado a decidir "ela é protegida?" de propósito;
//   - declarou aqui "protegida" mas esqueceu o `protected: true` na tabela
//     → o teste falha. (Esquecer a proteção de uma rota /api/ é exatamente o
//     erro que deixaria dados de uma pessoa abertos a qualquer um.)
func TestRouteTableMatchesExpectedProtection(t *testing.T) {
	expected := map[string]bool{ // padrão → exige sessão?
		"GET /health":   false,
		"GET /login":    false,
		"GET /callback": false,
		// ABERTO de propósito: precisa funcionar com cookie vencido ou adulterado
		// (justamente quando se quer limpar o navegador) e é idempotente.
		"POST /logout": false,
		// PROTEGIDA: devolve dados de UMA pessoa. Esquecer o `protected: true` aqui
		// deixaria a música de qualquer um aberta a qualquer um.
		"GET /api/now-playing": true,
		// PROTEGIDA: o ranking é calculado no histórico de UMA pessoa.
		"GET /api/top-week": true,
		// PROTEGIDA: o calendário é o histórico dia a dia de UMA pessoa.
		"GET /api/calendar": true,
		// ABERTAS de propósito: documentação não carrega dado de ninguém, e quem
		// precisa dela ainda não fez login. (Se um dia o /docs mostrar dados reais,
		// revise.)
		"GET /docs":         false,
		"GET /openapi.json": false,
	}

	got := map[string]bool{}
	for _, rt := range routeTable {
		if _, dup := got[rt.pattern]; dup {
			t.Errorf("a rota %q aparece duas vezes na tabela", rt.pattern)
		}
		got[rt.pattern] = rt.protected
	}

	for pattern, wantProtected := range expected {
		gotProtected, exists := got[pattern]
		if !exists {
			t.Errorf("a rota %q sumiu da tabela", pattern)
		} else if gotProtected != wantProtected {
			t.Errorf("a rota %q: protegida = %v na tabela, esperado %v", pattern, gotProtected, wantProtected)
		}
	}
	for pattern := range got {
		if _, declared := expected[pattern]; !declared {
			t.Errorf("a rota %q existe na tabela mas NÃO foi declarada neste teste: decida se ela exige sessão e declare aqui", pattern)
		}
	}
}

// denyAll é um "Protect" de teste: barra TUDO com 401 sem chamar o próximo.
func denyAll(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "authentication required", http.StatusUnauthorized)
	})
}

// Com um Protect que barra tudo, as rotas da tabela real que são "protegidas"
// respondem 401 e o handler NÃO roda; as abertas continuam funcionando. Hoje não
// há rota protegida; este teste passa a valer sozinho quando a primeira entrar.
func TestProtectedRoutesAreBehindProtect(t *testing.T) {
	captureLog(t)
	routes := testRoutes()
	routes.Protect = denyAll
	h, err := New(routes, testOrigin)
	if err != nil {
		t.Fatal(err)
	}

	for _, rt := range routeTable {
		method, path, _ := strings.Cut(rt.pattern, " ")
		t.Run(rt.pattern, func(t *testing.T) {
			rec := serve(h, method, path)

			if rt.protected {
				if rec.Code != http.StatusUnauthorized {
					t.Errorf("%s → %d, uma rota protegida deveria dar 401 sem sessão", rt.pattern, rec.Code)
				}
				if strings.Contains(rec.Body.String(), "health") || strings.Contains(rec.Body.String(), "login") {
					t.Errorf("o handler da rota protegida rodou: %q", rec.Body.String())
				}
			} else if rec.Code != http.StatusOK {
				t.Errorf("%s → %d, uma rota aberta deveria funcionar (200)", rt.pattern, rec.Code)
			}
		})
	}
}

// O mecanismo de proteção, testado com uma tabela de brinquedo (a real ainda
// não tem rota protegida): a protegida passa pelo Protect, a aberta não.
func TestNewMuxWrapsOnlyProtectedRoutes(t *testing.T) {
	calls := 0
	table := []route{
		{"GET /open", false, func(Routes) http.HandlerFunc {
			return func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "open") }
		}},
		{"GET /secret", true, func(Routes) http.HandlerFunc {
			return func(w http.ResponseWriter, _ *http.Request) { calls++; io.WriteString(w, "secret") }
		}},
	}

	h, err := newMux(table, Routes{Protect: denyAll})
	if err != nil {
		t.Fatal(err)
	}

	if rec := serve(h, http.MethodGet, "/open"); rec.Code != 200 || rec.Body.String() != "open" {
		t.Errorf("/open → %d %q, esperado 200 open", rec.Code, rec.Body.String())
	}
	if rec := serve(h, http.MethodGet, "/secret"); rec.Code != http.StatusUnauthorized {
		t.Errorf("/secret → %d, esperado 401", rec.Code)
	}
	if calls != 0 {
		t.Errorf("o handler protegido rodou %d vez(es) sem sessão, esperado 0", calls)
	}
}

// FALHA FECHADO: uma rota protegida sem Protect configurado NÃO sobe sem
// proteção; o New recusa. O contrário (subir aberto "por engano") vazaria dados.
func TestNewMuxFailsClosedWithoutProtect(t *testing.T) {
	table := []route{
		{"GET /secret", true, func(Routes) http.HandlerFunc { return marker("secret") }},
	}

	h, err := newMux(table, Routes{ /* sem Protect */ })

	if err == nil {
		t.Fatal("uma rota protegida sem Protect deveria ser recusada")
	}
	if h != nil {
		t.Error("com erro, o handler deveria vir nil")
	}
	if !strings.Contains(err.Error(), "GET /secret") {
		t.Errorf("o erro deveria citar a rota, veio: %v", err)
	}
}

// Um Protect que devolve nil quebraria o mux com pânico; é erro de partida.
func TestNewMuxRejectsProtectReturningNil(t *testing.T) {
	table := []route{
		{"GET /secret", true, func(Routes) http.HandlerFunc { return marker("secret") }},
	}
	broken := func(http.Handler) http.Handler { return nil }

	if _, err := newMux(table, Routes{Protect: broken}); err == nil {
		t.Error("um Protect que devolve nil deveria ser recusado")
	}
}

// A tabela REAL tem rota protegida, então um Routes sem Protect é recusado na
// partida: o servidor nunca sobe com os dados de uma pessoa abertos por esquecimento.
func TestNewFailsClosedWithoutProtectOnTheRealTable(t *testing.T) {
	routes := testRoutes()
	routes.Protect = nil

	h, err := New(routes, testOrigin)

	if err == nil || h != nil {
		t.Fatalf("New sem Protect deveria recusar (erro e handler nil), veio (%v, %v)", h, err)
	}
	if !strings.Contains(err.Error(), "GET /api/now-playing") {
		t.Errorf("o erro deveria citar a rota protegida: %v", err)
	}
}

// A rota REAL, com o RequireSession de verdade e um Manager de verdade: sem cookie
// é 401 e o handler NÃO roda; com o cookie assinado, o handler roda e enxerga o
// usuário certo; cookie adulterado ou de outro segredo, 401.
func TestNowPlayingRouteRequiresARealSession(t *testing.T) {
	captureLog(t)
	manager := newManager(t)
	var seenUser string
	var calls int
	routes := testRoutes()
	routes.Protect = RequireSession(manager)
	routes.NowPlaying = func(w http.ResponseWriter, r *http.Request) {
		calls++
		seenUser, _ = session.UserFrom(r.Context())
		io.WriteString(w, "nowplaying")
	}
	h, err := New(routes, testOrigin)
	if err != nil {
		t.Fatal(err)
	}
	get := func(cookie string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/api/now-playing", nil)
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: "sgotify_session", Value: cookie})
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec
	}
	future := time.Now().Add(time.Hour).Unix()

	for name, cookie := range map[string]string{
		"sem cookie":        "",
		"cookie adulterado": "a.b.c",
		"outro segredo":     handSigned("ffffffffffffffffffffffffffffffff", "ana", future),
		"vencido":           handSigned(mwSecret, "ana", time.Now().Add(-time.Hour).Unix()),
	} {
		if rec := get(cookie); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s → %d, esperado 401", name, rec.Code)
		}
	}
	if calls != 0 {
		t.Fatalf("o handler rodou %d vez(es) sem sessão válida", calls)
	}

	rec := get(handSigned(mwSecret, "ana", future))
	if rec.Code != http.StatusOK || rec.Body.String() != "nowplaying" {
		t.Errorf("com cookie válido → %d %q, esperado 200", rec.Code, rec.Body.String())
	}
	if seenUser != "ana" {
		t.Errorf("o handler enxergou o usuário %q, esperado ana", seenUser)
	}
}

// O 401 da rota protegida leva os cabeçalhos de CORS e de segurança: sem isso o
// front (outra origem) nem conseguiria LER o 401 para mandar a pessoa ao login.
func TestNowPlayingRoute401CarriesCORSAndSecurityHeaders(t *testing.T) {
	captureLog(t)
	routes := testRoutes()
	routes.Protect = RequireSession(newManager(t))
	h, err := New(routes, testOrigin)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodGet, "/api/now-playing", nil)
	r.Header.Set("Origin", testOrigin)
	rec := httptest.NewRecorder()

	h.ServeHTTP(rec, r)

	got := rec.Result().Header
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, esperado 401", rec.Code)
	}
	if got.Get("Access-Control-Allow-Origin") != testOrigin || got.Get("Access-Control-Allow-Credentials") != "true" {
		t.Errorf("faltam os cabeçalhos de CORS: %v", got)
	}
	if got.Get("Cache-Control") != "no-store" || got.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("faltam os cabeçalhos de segurança: %v", got)
	}
}
