package server

import (
	"bytes"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

const testOrigin = "http://127.0.0.1:5173"

// captureLog troca a saída do log padrão por um buffer e RESTAURA no fim do teste.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	oldOut, oldFlags := log.Writer(), log.Flags()
	log.SetOutput(&buf)
	t.Cleanup(func() {
		log.SetOutput(oldOut)
		log.SetFlags(oldFlags)
	})
	return &buf
}

// okHandler responde 200 "ok" e registra se rodou.
type okHandler struct{ called bool }

func (h *okHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.called = true
	io.WriteString(w, "ok")
}

func mustCORS(t *testing.T, origin string) func(http.Handler) http.Handler {
	t.Helper()
	mw, err := CORS(origin)
	if err != nil {
		t.Fatalf("CORS(%q) devolveu erro: %v", origin, err)
	}
	return mw
}

// preflight monta o OPTIONS que o navegador manda antes de uma chamada de outra origem.
func preflight(path string) *http.Request {
	r := httptest.NewRequest(http.MethodOptions, path, nil)
	r.Header.Set("Origin", testOrigin)
	r.Header.Set("Access-Control-Request-Method", "POST")
	r.Header.Set("Access-Control-Request-Headers", "content-type")
	return r
}

// stack monta o servidor COMPLETO (Logger + SecurityHeaders + CORS + mux) sobre
// uma tabela de brinquedo com uma rota aberta e uma protegida.
func stack(t *testing.T) (http.Handler, *okHandler) {
	t.Helper()
	secret := &okHandler{}
	table := []route{
		{"GET /open", false, func(Routes) http.HandlerFunc { return marker("open") }},
		{"GET /api/secret", true, func(Routes) http.HandlerFunc { return secret.ServeHTTP }},
	}
	h, err := build(table, Routes{Protect: RequireSession(fakeSessions{})}, testOrigin)
	if err != nil {
		t.Fatal(err)
	}
	return h, secret
}

// ------------------------------------------------------------------ SecurityHeaders

// Os dois cabeçalhos vão em TODA resposta (inclusive erros), e valem mesmo que o
// handler escreva logo o corpo: por isso são postos ANTES de chamar o próximo
// (depois do WriteHeader seriam ignorados).
func TestSecurityHeadersOnEveryKindOfResponse(t *testing.T) {
	handlers := map[string]http.HandlerFunc{
		"200 com corpo":      func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "x") },
		"401":                func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(401) },
		"500":                func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "boom", 500) },
		"204 sem corpo":      func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) },
		"redirect":           func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/x", 302) },
		"não escreve nada":   func(http.ResponseWriter, *http.Request) {},
		"escreve sem Header": func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("y")) },
	}
	for name, next := range handlers {
		t.Run(name, func(t *testing.T) {
			rec := httptest.NewRecorder()

			SecurityHeaders(next).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

			h := rec.Result().Header // o que realmente foi para a rede
			if got := h.Get("X-Content-Type-Options"); got != "nosniff" {
				t.Errorf("X-Content-Type-Options = %q, esperado nosniff", got)
			}
			if got := h.Get("Cache-Control"); got != "no-store" {
				t.Errorf("Cache-Control = %q, esperado no-store", got)
			}
		})
	}
}

// ------------------------------------------------------------------ CORS (o middleware)

func TestCORSAddsTheHeadersToNormalResponses(t *testing.T) {
	next := &okHandler{}
	rec := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/x", nil)
	r.Header.Set("Origin", testOrigin)

	mustCORS(t, testOrigin)(next).ServeHTTP(rec, r)

	h := rec.Result().Header
	if !next.called {
		t.Error("uma requisição normal deve chegar ao próximo handler")
	}
	if got := h.Get("Access-Control-Allow-Origin"); got != testOrigin {
		t.Errorf("Allow-Origin = %q, esperado %q", got, testOrigin)
	}
	if h.Get("Access-Control-Allow-Origin") == "*" {
		t.Error("Allow-Origin NUNCA pode ser * (com cookies o navegador recusa, e abriria a API)")
	}
	if got := h.Get("Access-Control-Allow-Credentials"); got != "true" {
		t.Errorf("Allow-Credentials = %q, esperado true (sem isso o navegador não manda o cookie)", got)
	}
	if !strings.Contains(h.Get("Vary"), "Origin") {
		t.Errorf("Vary = %q, deveria incluir Origin", h.Get("Vary"))
	}
}

// A origem liberada é SÓ a configurada: a que a requisição diz ter NÃO é ecoada.
func TestCORSNeverEchoesTheRequestOrigin(t *testing.T) {
	for _, evil := range []string{"https://evil.example", "null", "http://127.0.0.1:5173.evil.example", ""} {
		t.Run(evil, func(t *testing.T) {
			rec := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodGet, "/api/x", nil)
			if evil != "" {
				r.Header.Set("Origin", evil)
			}

			mustCORS(t, testOrigin)(&okHandler{}).ServeHTTP(rec, r)

			if got := rec.Result().Header.Get("Access-Control-Allow-Origin"); got != testOrigin {
				t.Errorf("com Origin %q, Allow-Origin = %q, esperado sempre %q", evil, got, testOrigin)
			}
		})
	}
}

// O Vary é ACRESCENTADO: o que uma camada de fora já pôs não some.
func TestCORSKeepsAnExistingVary(t *testing.T) {
	outer := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Vary", "Accept-Encoding")
		mustCORS(t, testOrigin)(&okHandler{}).ServeHTTP(w, r)
	})
	rec := httptest.NewRecorder()

	outer.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if vary := strings.Join(rec.Result().Header.Values("Vary"), ","); !strings.Contains(vary, "Accept-Encoding") || !strings.Contains(vary, "Origin") {
		t.Errorf("Vary = %q, deveria ter Accept-Encoding E Origin", vary)
	}
}

func TestCORSPreflightAnswersByItself(t *testing.T) {
	next := &okHandler{}
	rec := httptest.NewRecorder()

	mustCORS(t, testOrigin)(next).ServeHTTP(rec, preflight("/api/x"))

	h := rec.Result().Header
	if rec.Code != http.StatusNoContent {
		t.Errorf("status = %d, esperado 204", rec.Code)
	}
	if rec.Body.Len() != 0 {
		t.Errorf("o preflight não tem corpo, veio %q", rec.Body.String())
	}
	if next.called {
		t.Error("o preflight NÃO pode chegar ao handler")
	}
	if got := h.Get("Access-Control-Allow-Origin"); got != testOrigin {
		t.Errorf("Allow-Origin = %q, esperado %q", got, testOrigin)
	}
	if got := h.Get("Access-Control-Allow-Credentials"); got != "true" {
		t.Errorf("Allow-Credentials = %q, esperado true", got)
	}
	if got := h.Get("Access-Control-Allow-Methods"); got != "GET, POST, OPTIONS" {
		t.Errorf("Allow-Methods = %q, esperado %q (o POST é do /logout)", got, "GET, POST, OPTIONS")
	}
	if got := h.Get("Access-Control-Allow-Headers"); got != "Content-Type" {
		t.Errorf("Allow-Headers = %q, esperado Content-Type", got)
	}
	if got := h.Get("Access-Control-Max-Age"); got == "" {
		t.Error("Max-Age ausente: sem ele o navegador repete o preflight a cada chamada")
	}
	if !strings.Contains(h.Get("Vary"), "Origin") {
		t.Errorf("Vary = %q, deveria incluir Origin", h.Get("Vary"))
	}
}

// Um OPTIONS comum (sem Access-Control-Request-Method) NÃO é preflight: segue
// para o próximo, que (no mux) responde 405.
func TestCORSPlainOptionsIsNotPreflight(t *testing.T) {
	next := &okHandler{}
	rec := httptest.NewRecorder()

	mustCORS(t, testOrigin)(next).ServeHTTP(rec, httptest.NewRequest(http.MethodOptions, "/api/x", nil))

	if !next.called {
		t.Error("um OPTIONS sem Access-Control-Request-Method deveria seguir para o próximo handler")
	}
}

// A origem configurada é validada na PARTIDA. O navegador compara o TEXTO exato:
// "http://x:5173/" (com barra) nunca bateria com "http://x:5173", e a falha seria
// silenciosa. O "*" é proibido (junto com cookies).
func TestCORSRejectsInvalidOrigins(t *testing.T) {
	for _, origin := range []string{
		"",
		"*",
		"http://127.0.0.1:5173/",
		"http://127.0.0.1:5173/app",
		"http://127.0.0.1:5173?x=1",
		"http://127.0.0.1:5173#frag",
		"127.0.0.1:5173",
		"//127.0.0.1:5173",
		"ftp://127.0.0.1",
		"http://",
		"http://*.example.com",
		"http://user:pass@127.0.0.1:5173",
		"http://:5173", // porta sem host
		" http://127.0.0.1:5173",
		"null",
	} {
		t.Run(origin, func(t *testing.T) {
			mw, err := CORS(origin)

			if err == nil {
				t.Fatalf("CORS(%q) deveria ser recusado", origin)
			}
			if mw != nil {
				t.Error("com erro, o middleware deveria vir nil")
			}
		})
	}
}

func TestCORSAcceptsValidOrigins(t *testing.T) {
	for _, origin := range []string{"http://127.0.0.1:5173", "http://localhost:3000", "https://app.example.com", "https://app.example.com:8443"} {
		if _, err := CORS(origin); err != nil {
			t.Errorf("CORS(%q) deveria ser aceito: %v", origin, err)
		}
	}
}

// ------------------------------------------------------------------ o servidor completo

// Os dois cabeçalhos de segurança e os de CORS chegam em TODOS os tipos de
// resposta do servidor completo: 200, 401, 404, 405 e o preflight. O 401
// precisa do CORS, senão o front nem consegue LER o 401.
func TestFullServerHeadersOnEveryResponse(t *testing.T) {
	h, _ := stack(t)
	tests := []struct {
		name string
		req  *http.Request
		code int
	}{
		{"200", httptest.NewRequest(http.MethodGet, "/open", nil), 200},
		{"401", httptest.NewRequest(http.MethodGet, "/api/secret", nil), 401},
		{"404", httptest.NewRequest(http.MethodGet, "/nope", nil), 404},
		{"405", httptest.NewRequest(http.MethodPost, "/open", nil), 405},
		{"preflight", preflight("/open"), 204},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()

			h.ServeHTTP(rec, tt.req)

			got := rec.Result().Header
			if rec.Code != tt.code {
				t.Errorf("status = %d, esperado %d", rec.Code, tt.code)
			}
			if got.Get("X-Content-Type-Options") != "nosniff" || got.Get("Cache-Control") != "no-store" {
				t.Errorf("faltam os cabeçalhos de segurança: %v", got)
			}
			if got.Get("Access-Control-Allow-Origin") != testOrigin || got.Get("Access-Control-Allow-Credentials") != "true" {
				t.Errorf("faltam os cabeçalhos de CORS: %v", got)
			}
		})
	}
}

// O preflight funciona SEM sessão, mesmo para uma rota protegida: o navegador
// não manda cookie no preflight, e responder 401 a ele quebraria o front. O
// handler protegido (e o Protect) nem são chamados.
func TestFullServerPreflightNeedsNoSession(t *testing.T) {
	h, secret := stack(t)
	rec := httptest.NewRecorder()

	h.ServeHTTP(rec, preflight("/api/secret"))

	if rec.Code != http.StatusNoContent {
		t.Errorf("preflight de rota protegida → %d, esperado 204", rec.Code)
	}
	if secret.called {
		t.Error("o handler protegido rodou por causa de um preflight")
	}
}

// Sem preflight, a rota protegida continua exigindo sessão (o CORS não é autenticação).
func TestFullServerCORSDoesNotReplaceAuthentication(t *testing.T) {
	h, secret := stack(t)
	rec := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/secret", nil)
	r.Header.Set("Origin", testOrigin) // origem "certa", mas sem sessão

	h.ServeHTTP(rec, r)

	if rec.Code != http.StatusUnauthorized || secret.called {
		t.Errorf("status = %d, handler rodou = %v; esperado 401 e handler parado", rec.Code, secret.called)
	}
}

// New aceita a origem do .env e recusa uma inválida na partida.
func TestNewValidatesTheCORSOrigin(t *testing.T) {
	if _, err := New(testRoutes(), testOrigin); err != nil {
		t.Errorf("New com origem válida deu erro: %v", err)
	}
	for _, bad := range []string{"", "*", "http://127.0.0.1:5173/"} {
		if h, err := New(testRoutes(), bad); err == nil || h != nil {
			t.Errorf("New(origem %q) deveria recusar (erro e handler nil), veio (%v, %v)", bad, h, err)
		}
	}
}

// ------------------------------------------------------------------ Logger

var logLine = func(method, path string, status int) *regexp.Regexp {
	return regexp.MustCompile(regexp.QuoteMeta(method+" "+path+" "+strconv.Itoa(status)+" ") + `[0-9.]+(ns|µs|ms|s)\n`)
}

func TestLoggerWritesOneLinePerRequest(t *testing.T) {
	logs := captureLog(t)
	h := Logger(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	}))
	rec := httptest.NewRecorder()

	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/some/path", nil))

	if !logLine("POST", "/some/path", 418).MatchString(logs.String()) {
		t.Errorf("a linha de log deveria ter método, caminho, status e duração; log: %q", logs.String())
	}
	if n := strings.Count(logs.String(), "\n"); n != 1 {
		t.Errorf("esperado 1 linha por requisição, vieram %d: %q", n, logs.String())
	}
	if rec.Code != http.StatusTeapot {
		t.Errorf("o Logger mudou o status: %d", rec.Code)
	}
}

// Quem só escreve o corpo (sem WriteHeader) responde 200: o log também.
func TestLoggerDefaultsTo200(t *testing.T) {
	logs := captureLog(t)
	h := Logger(&okHandler{})

	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/x", nil))

	if !logLine("GET", "/x", 200).MatchString(logs.String()) {
		t.Errorf("sem WriteHeader o status é 200; log: %q", logs.String())
	}
}

// Quem já escreveu o corpo (status 200) e depois chama WriteHeader(500): o
// net/http IGNORA o segundo (a resposta real é 200), e o log tem que dizer 200.
func TestLoggerIgnoresALateWriteHeader(t *testing.T) {
	logs := captureLog(t)
	h := Logger(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("x"))
		w.WriteHeader(http.StatusInternalServerError)
	}))
	rec := httptest.NewRecorder()

	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/x", nil))

	if rec.Code != http.StatusOK || !logLine("GET", "/x", 200).MatchString(logs.String()) {
		t.Errorf("resposta real %d; o log deveria dizer 200: %q", rec.Code, logs.String())
	}
}

// A duração é MEDIDA: um handler que demora 20 ms aparece com pelo menos isso.
func TestLoggerMeasuresTheDuration(t *testing.T) {
	logs := captureLog(t)
	h := Logger(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(20 * time.Millisecond)
	}))

	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/slow", nil))

	fields := strings.Fields(strings.TrimSpace(logs.String()))
	d, err := time.ParseDuration(fields[len(fields)-1])
	if err != nil {
		t.Fatalf("o último campo do log deveria ser a duração: %q", logs.String())
	}
	if d < 20*time.Millisecond {
		t.Errorf("duração registrada = %v, esperado pelo menos 20ms", d)
	}
}

// Valem o PRIMEIRO status (como no net/http): um WriteHeader repetido não muda.
func TestLoggerKeepsTheFirstStatus(t *testing.T) {
	logs := captureLog(t)
	h := Logger(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte("x"))
	}))

	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/x", nil))

	if !logLine("GET", "/x", 201).MatchString(logs.String()) {
		t.Errorf("deveria registrar o primeiro status (201); log: %q", logs.String())
	}
}

// NUNCA a query string: no /callback ela traz o code do OAuth. Nem cookies, nem
// Authorization, nem o corpo.
func TestLoggerNeverLogsSecrets(t *testing.T) {
	logs := captureLog(t)
	h := Logger(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, "CORPO-SECRETO")
	}))
	r := httptest.NewRequest(http.MethodGet, "/callback?code=CODIGO-SECRETO&state=ESTADO-SECRETO", nil)
	r.Header.Set("Authorization", "Bearer TOKEN-SECRETO")
	r.AddCookie(&http.Cookie{Name: "sgotify_session", Value: "COOKIE-SECRETO"})

	h.ServeHTTP(httptest.NewRecorder(), r)

	for _, secret := range []string{"CODIGO-SECRETO", "ESTADO-SECRETO", "TOKEN-SECRETO", "COOKIE-SECRETO", "CORPO-SECRETO", "code=", "?"} {
		if strings.Contains(logs.String(), secret) {
			t.Errorf("o log vazou %q: %q", secret, logs.String())
		}
	}
	if !strings.Contains(logs.String(), "/callback ") {
		t.Errorf("o caminho (sem query) deveria estar no log: %q", logs.String())
	}
}

// Um caminho com %0a (quebra de linha) não pode forjar uma linha falsa no log
// (log injection): o caminho vai ESCAPADO.
func TestLoggerEscapesThePath(t *testing.T) {
	logs := captureLog(t)
	h := Logger(&okHandler{})

	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/x%0a2026/01/01%20FORJADO%20GET%20/admin%20200", nil))

	if n := strings.Count(logs.String(), "\n"); n != 1 {
		t.Errorf("o caminho com %%0a gerou %d linhas, esperado 1: %q", n, logs.String())
	}
}

// O embrulho do ResponseWriter não pode esconder recursos do original (Flush,
// etc.): o Unwrap deixa o http.ResponseController chegar neles.
func TestLoggerLetsResponseControllerReachTheRealWriter(t *testing.T) {
	captureLog(t)
	var flushErr error
	h := Logger(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		flushErr = http.NewResponseController(w).Flush()
	}))

	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/x", nil))

	if flushErr != nil {
		t.Errorf("o Flush não chegou ao ResponseWriter de verdade: %v", flushErr)
	}
}

// A ordem: o Logger fica POR FORA de tudo, então registra também o que o CORS e
// o mux respondem sozinhos (405 e preflight).
func TestFullServerLogsEverything(t *testing.T) {
	logs := captureLog(t)
	h, _ := stack(t)

	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/open", nil))
	h.ServeHTTP(httptest.NewRecorder(), preflight("/open"))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/secret", nil))

	for _, want := range []*regexp.Regexp{logLine("POST", "/open", 405), logLine("OPTIONS", "/open", 204), logLine("GET", "/api/secret", 401)} {
		if !want.MatchString(logs.String()) {
			t.Errorf("o log deveria conter %v; log: %q", want, logs.String())
		}
	}
}
