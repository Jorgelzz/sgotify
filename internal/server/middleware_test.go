package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jorgelzz/sgotify/internal/session"
)

const mwSecret = "0123456789abcdef0123456789abcdef"

// fakeSessions é um sessionChecker de brinquedo: devolve o que o teste mandar.
type fakeSessions struct {
	id string
	ok bool
}

func (f fakeSessions) UserID(*http.Request) (string, bool) { return f.id, f.ok }

// spy é o "próximo handler": registra se rodou e QUEM ele enxergou como usuário.
type spy struct {
	called bool
	user   string
	hasUse bool
	ctxVal any
}

type ctxProbe struct{}

func (s *spy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.called = true
	s.user, s.hasUse = session.UserFrom(r.Context())
	s.ctxVal = r.Context().Value(ctxProbe{})
	w.WriteHeader(http.StatusTeapot) // status inconfundível: veio do handler
}

func run(mw func(http.Handler) http.Handler, next http.Handler, r *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	mw(next).ServeHTTP(rec, r)
	return rec
}

func newManager(t *testing.T) *session.Manager {
	t.Helper()
	m, err := session.New([]byte(mwSecret), time.Hour, false)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// handSigned monta o cookie SÓ com crypto/hmac, seguindo o formato documentado,
// sem usar o código do pacote session. Prova que o formato é o do guia.
func handSigned(secret, user string, expires int64) string {
	enc := base64.RawURLEncoding
	payload := enc.EncodeToString([]byte(user)) + "." + strconv.FormatInt(expires, 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(payload))
	return payload + "." + enc.EncodeToString(mac.Sum(nil))
}

func reqWithSession(value string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/api/x", nil)
	r.AddCookie(&http.Cookie{Name: "sgotify_session", Value: value})
	return r
}

const wantBody401 = `{"error":"authentication required","login_url":"/login"}`

func assert401(t *testing.T, rec *httptest.ResponseRecorder, next *spy) {
	t.Helper()
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, esperado 401", rec.Code)
	}
	if got := strings.TrimSpace(rec.Body.String()); got != wantBody401 {
		t.Errorf("corpo = %q, esperado %q", got, wantBody401)
	}
	if ct := rec.Result().Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q, esperado application/json", ct)
	}
	if next.called {
		t.Error("o próximo handler RODOU sem sessão válida")
	}
}

// ------------------------------------------------------------ com checker de brinquedo

func TestRequireSessionBlocksWithoutUser(t *testing.T) {
	next := &spy{}

	rec := run(RequireSession(fakeSessions{}), next, httptest.NewRequest(http.MethodGet, "/api/x", nil))

	assert401(t, rec, next)
}

func TestRequireSessionPassesTheUserToTheNextHandler(t *testing.T) {
	next := &spy{}

	rec := run(RequireSession(fakeSessions{id: "maria", ok: true}), next, httptest.NewRequest(http.MethodGet, "/api/x", nil))

	if !next.called {
		t.Fatal("o próximo handler deveria rodar")
	}
	if rec.Code != http.StatusTeapot {
		t.Errorf("status = %d, esperado o do handler (418)", rec.Code)
	}
	if !next.hasUse || next.user != "maria" {
		t.Errorf("o handler enxergou (%q, %v), esperado (maria, true)", next.user, next.hasUse)
	}
}

// Um checker que diz "ok" mas devolve usuário vazio NÃO deixa passar: usuário
// vazio nunca é "logado" (senão um bug lá embaixo abriria tudo).
func TestRequireSessionRejectsOkWithEmptyUser(t *testing.T) {
	next := &spy{}

	rec := run(RequireSession(fakeSessions{id: "", ok: true}), next, httptest.NewRequest(http.MethodGet, "/api/x", nil))

	assert401(t, rec, next)
}

// O inverso: o checker devolve um ID mas diz "não está autenticado" (ok=false).
// Quem manda é o ok, nunca o ID.
func TestRequireSessionRejectsIDWithOkFalse(t *testing.T) {
	next := &spy{}

	rec := run(RequireSession(fakeSessions{id: "maria", ok: false}), next, httptest.NewRequest(http.MethodGet, "/api/x", nil))

	assert401(t, rec, next)
}

// O que já estava no contexto da requisição continua lá (o middleware ACRESCENTA
// o usuário, não troca o contexto por um novo).
func TestRequireSessionKeepsExistingContext(t *testing.T) {
	next := &spy{}
	r := httptest.NewRequest(http.MethodGet, "/api/x", nil)
	r = r.WithContext(context.WithValue(r.Context(), ctxProbe{}, "marca"))

	run(RequireSession(fakeSessions{id: "maria", ok: true}), next, r)

	if next.ctxVal != "marca" {
		t.Errorf("o valor que já estava no contexto sumiu: %v", next.ctxVal)
	}
}

// Sem checker é erro de programação: estoura NA PARTIDA (ao montar), e não no
// meio de uma requisição.
func TestRequireSessionPanicsWithoutChecker(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("RequireSession(nil) deveria entrar em pânico na montagem")
		}
	}()

	RequireSession(nil)
}

// ------------------------------------------------------------ com o Manager de verdade

func TestRequireSessionWithRealManager(t *testing.T) {
	m := newManager(t)
	future := time.Now().Add(time.Hour).Unix()
	past := time.Now().Add(-time.Hour).Unix()

	// O cookie que o próprio Issue emite entra.
	issuedRec := httptest.NewRecorder()
	if err := m.Issue(issuedRec, "maria"); err != nil {
		t.Fatal(err)
	}
	issued := issuedRec.Result().Cookies()[0].Value

	tests := []struct {
		name  string
		value string
		want  string // "" = deve ser barrado
	}{
		{"cookie emitido pelo Issue", issued, "maria"},
		{"cookie assinado à mão", handSigned(mwSecret, "joão.silva", future), "joão.silva"},
		{"outro segredo", handSigned("ffffffffffffffffffffffffffffffff", "maria", future), ""},
		{"vencido", handSigned(mwSecret, "maria", past), ""},
		{"adulterado", issued + "x", ""},
		{"lixo", "isto.nao.eh-cookie", ""},
		{"vazio", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			next := &spy{}

			rec := run(RequireSession(m), next, reqWithSession(tt.value))

			if tt.want == "" {
				assert401(t, rec, next)
				return
			}
			if !next.called || next.user != tt.want {
				t.Errorf("handler enxergou (%q, called=%v), esperado %q", next.user, next.called, tt.want)
			}
		})
	}
}

// Dois cookies, dois usuários: cada requisição enxerga o PRÓPRIO.
func TestRequireSessionKeepsUsersApart(t *testing.T) {
	m := newManager(t)
	future := time.Now().Add(time.Hour).Unix()
	mw := RequireSession(m)

	a, b := &spy{}, &spy{}
	run(mw, a, reqWithSession(handSigned(mwSecret, "ana", future)))
	run(mw, b, reqWithSession(handSigned(mwSecret, "bia", future)))

	if a.user != "ana" || b.user != "bia" {
		t.Errorf("usuários = (%q, %q), esperado (ana, bia)", a.user, b.user)
	}
}

// Query string, cabeçalhos e outros cookies NÃO escolhem o usuário. Esta é a
// regra que separa os dados de uma pessoa dos de outra.
func TestRequireSessionIgnoresEverythingButTheSessionCookie(t *testing.T) {
	m := newManager(t)
	future := time.Now().Add(time.Hour).Unix()
	mw := RequireSession(m)

	t.Run("sem sessão, tudo isso junto continua barrado", func(t *testing.T) {
		next := &spy{}
		r := httptest.NewRequest(http.MethodGet, "/api/x?user=maria&user_id=maria&spotify_user_id=maria", nil)
		r.Header.Set("X-User-ID", "maria")
		r.Header.Set("Authorization", "Bearer maria")
		r.AddCookie(&http.Cookie{Name: "user", Value: "maria"})

		assert401(t, run(mw, next, r), next)
	})

	t.Run("com sessão da ana, tentar ser a bia não funciona", func(t *testing.T) {
		next := &spy{}
		r := reqWithSession(handSigned(mwSecret, "ana", future))
		r.URL.RawQuery = "user=bia&user_id=bia"
		r.Header.Set("X-User-ID", "bia")
		r.AddCookie(&http.Cookie{Name: "user", Value: "bia"})

		run(mw, next, r)

		if next.user != "ana" {
			t.Errorf("o handler enxergou %q, esperado ana (só o cookie assinado manda)", next.user)
		}
	})
}

// O 401 é IDÊNTICO para "sem cookie", "cookie adulterado" e "vencido": quem
// ataca não descobre o que errou.
func TestRequireSession401DoesNotRevealWhy(t *testing.T) {
	m := newManager(t)
	past := time.Now().Add(-time.Hour).Unix()
	mw := RequireSession(m)

	missing := run(mw, &spy{}, httptest.NewRequest(http.MethodGet, "/api/x", nil))
	forged := run(mw, &spy{}, reqWithSession("a.b.c"))
	expired := run(mw, &spy{}, reqWithSession(handSigned(mwSecret, "maria", past)))

	for name, rec := range map[string]*httptest.ResponseRecorder{"adulterado": forged, "vencido": expired} {
		if rec.Code != missing.Code || rec.Body.String() != missing.Body.String() {
			t.Errorf("%s responde diferente de 'sem cookie': %d %q vs %d %q",
				name, rec.Code, rec.Body.String(), missing.Code, missing.Body.String())
		}
	}
}

// Encaixe com o server: o RequireSession serve como Routes.Protect e uma rota
// protegida passa a exigir sessão de verdade.
func TestRequireSessionWorksAsProtect(t *testing.T) {
	m := newManager(t)
	table := []route{
		{"GET /api/secret", true, func(Routes) http.HandlerFunc { return marker("secret") }},
	}
	h, err := newMux(table, Routes{Protect: RequireSession(m)})
	if err != nil {
		t.Fatal(err)
	}

	if rec := serve(h, http.MethodGet, "/api/secret"); rec.Code != http.StatusUnauthorized {
		t.Errorf("sem cookie → %d, esperado 401", rec.Code)
	}
	r := reqWithSession(handSigned(mwSecret, "maria", time.Now().Add(time.Hour).Unix()))
	r.URL.Path = "/api/secret"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != http.StatusOK || rec.Body.String() != "secret" {
		t.Errorf("com cookie → %d %q, esperado 200 secret", rec.Code, rec.Body.String())
	}
}
