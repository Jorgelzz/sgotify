package handlers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jorgelzz/sgotify/internal/session"
	"github.com/jorgelzz/sgotify/internal/spotify"
)

const testFrontendURL = "http://127.0.0.1:5173"

// ------------------------------------------------------------------- fakes
// Cada fake guarda o que recebeu e devolve o que o teste mandar. Assim o teste
// prova NÃO só o resultado, mas também "o que foi pedido a quem".

type fakeAuth struct {
	authURLState, authURLChallenge string // o que o AuthURL recebeu
	exchangeCalls                  int
	exchangeCode, exchangeVerifier string
	token                          spotify.Token
	exchangeErr                    error
}

func (f *fakeAuth) AuthURL(state, challenge string) string {
	f.authURLState, f.authURLChallenge = state, challenge
	return "https://accounts.spotify.test/authorize?state=" + state + "&code_challenge=" + challenge
}

func (f *fakeAuth) ExchangeCode(_ context.Context, code, verifier string) (spotify.Token, error) {
	f.exchangeCalls++
	f.exchangeCode, f.exchangeVerifier = code, verifier
	return f.token, f.exchangeErr
}

type fakeIdentity struct {
	calls          int
	gotAccessToken string
	id             string
	err            error
}

func (f *fakeIdentity) UserID(_ context.Context, accessToken string) (string, error) {
	f.calls++
	f.gotAccessToken = accessToken
	return f.id, f.err
}

type savedToken struct {
	userID string
	token  spotify.Token
}

type fakeTokens struct {
	saved []savedToken
	err   error
}

func (f *fakeTokens) Save(_ context.Context, userID string, t spotify.Token) error {
	if f.err != nil {
		return f.err
	}
	f.saved = append(f.saved, savedToken{userID, t})
	return nil
}

// fakeSessions é o "emissor de sessão" de brinquedo: registra para QUEM foi
// emitida a sessão e manda um cookie reconhecível.
type fakeSessions struct {
	issued      []string
	err         error
	beforeIssue func() // gancho: roda no instante do Issue (para provar a ordem)
}

func (f *fakeSessions) Issue(w http.ResponseWriter, userID string) error {
	if f.beforeIssue != nil {
		f.beforeIssue()
	}
	if f.err != nil {
		return f.err
	}
	f.issued = append(f.issued, userID)
	http.SetCookie(w, &http.Cookie{Name: "sgotify_session", Value: "fake-session-of-" + userID})
	return nil
}

var exchanged = spotify.Token{AccessToken: "access-123", RefreshToken: "refresh-123", ExpiresAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}

// newTestAuthHandler monta o handler com fakes que, por padrão, dão tudo certo
// (a conta logada é "jorge.silva").
func newTestAuthHandler(secure bool) (*AuthHandler, *fakeAuth, *fakeIdentity, *fakeTokens, *fakeSessions) {
	auth := &fakeAuth{token: exchanged}
	identity := &fakeIdentity{id: "jorge.silva"}
	tokens := &fakeTokens{}
	sessions := &fakeSessions{}
	return NewAuthHandler(auth, identity, tokens, sessions, testFrontendURL, secure), auth, identity, tokens, sessions
}

// cookieByName procura um cookie na resposta (os que o servidor mandou com Set-Cookie).
func cookieByName(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// ------------------------------------------------------------------- /login

func doLogin(h *AuthHandler) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.Login(rec, httptest.NewRequest(http.MethodGet, "/login", nil))
	return rec
}

// O login manda o browser ao Spotify (302), com o state e o CHALLENGE (nunca o
// verifier, que é o segredo do PKCE e só vai na troca do code).
func TestLoginRedirectsToSpotify(t *testing.T) {
	h, auth, _, _, _ := newTestAuthHandler(false)

	rec := doLogin(h)

	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, esperado 302", rec.Code)
	}
	state := cookieByName(rec, "sgotify_state")
	verifier := cookieByName(rec, "sgotify_verifier")
	if state == nil || verifier == nil || state.Value == "" || verifier.Value == "" {
		t.Fatalf("o login deveria gravar os cookies sgotify_state e sgotify_verifier, veio %+v / %+v", state, verifier)
	}

	if auth.authURLState != state.Value {
		t.Errorf("o state enviado ao Spotify (%q) deveria ser o do cookie (%q)", auth.authURLState, state.Value)
	}
	if want := spotify.ChallengeFor(verifier.Value); auth.authURLChallenge != want {
		t.Errorf("o challenge enviado ao Spotify = %q, esperado o SHA-256 do verifier (%q)", auth.authURLChallenge, want)
	}
	location := rec.Header().Get("Location")
	if !strings.HasPrefix(location, "https://accounts.spotify.test/authorize") {
		t.Errorf("Location = %q, esperado o endereço devolvido pelo AuthURL", location)
	}
	if strings.Contains(location, verifier.Value) {
		t.Errorf("o VERIFIER foi para a URL do Spotify (só o challenge pode ir): %s", location)
	}
}

// Os cookies do login valem para o /callback e só: HttpOnly (o JavaScript não
// lê), SameSite=Lax (precisa ser Lax e não Strict: o Spotify devolve o browser
// de OUTRO site, e um cookie Strict não viajaria nessa volta), Path=/callback e
// 10 minutos. O Secure segue a configuração.
func TestLoginCookieAttributes(t *testing.T) {
	for _, secure := range []bool{false, true} {
		t.Run("secure="+map[bool]string{false: "false", true: "true"}[secure], func(t *testing.T) {
			h, _, _, _, _ := newTestAuthHandler(secure)

			rec := doLogin(h)

			for _, name := range []string{"sgotify_state", "sgotify_verifier"} {
				c := cookieByName(rec, name)
				if c == nil {
					t.Fatalf("cookie %s ausente", name)
				}
				if !c.HttpOnly {
					t.Errorf("%s: deveria ser HttpOnly", name)
				}
				if c.SameSite != http.SameSiteLaxMode {
					t.Errorf("%s: SameSite = %v, esperado Lax", name, c.SameSite)
				}
				if c.Path != "/callback" {
					t.Errorf("%s: Path = %q, esperado /callback", name, c.Path)
				}
				if c.MaxAge != 600 {
					t.Errorf("%s: MaxAge = %d, esperado 600 (10 minutos)", name, c.MaxAge)
				}
				if c.Secure != secure {
					t.Errorf("%s: Secure = %v, esperado %v", name, c.Secure, secure)
				}
			}
		})
	}
}

// Cada login sorteia valores NOVOS (um valor fixo permitiria repetir um login
// interceptado).
func TestLoginUsesFreshValuesEachTime(t *testing.T) {
	h, _, _, _, _ := newTestAuthHandler(false)

	first, second := doLogin(h), doLogin(h)

	for _, name := range []string{"sgotify_state", "sgotify_verifier"} {
		if a, b := cookieByName(first, name), cookieByName(second, name); a.Value == b.Value {
			t.Errorf("%s repetido entre dois logins: %q", name, a.Value)
		}
	}
}

// Se não for possível sortear (o sistema não tem aleatoriedade), o login falha
// com 500 em texto simples, sem cookies e sem mandar ninguém ao Spotify, e o
// motivo vai só ao log.
func TestLoginRandomnessFailure(t *testing.T) {
	failing := func() (string, error) { return "", errors.New("DETALHE-INTERNO sem entropia") }
	tests := []struct {
		name   string
		break_ func(*AuthHandler)
	}{
		{"falha ao sortear o state", func(h *AuthHandler) { h.newState = failing }},
		{"falha ao sortear o verifier", func(h *AuthHandler) { h.newVerifier = failing }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := captureLog(t)
			h, _, _, _, _ := newTestAuthHandler(false)
			tt.break_(h)

			rec := doLogin(h)

			if rec.Code != http.StatusInternalServerError {
				t.Errorf("status = %d, esperado 500", rec.Code)
			}
			if len(rec.Result().Cookies()) != 0 {
				t.Errorf("não deveria gravar cookies, gravou %v", rec.Result().Cookies())
			}
			if loc := rec.Header().Get("Location"); loc != "" {
				t.Errorf("não deveria redirecionar, Location = %q", loc)
			}
			if strings.Contains(rec.Body.String(), "DETALHE-INTERNO") {
				t.Errorf("o corpo vazou o detalhe interno: %q", rec.Body.String())
			}
			if !strings.Contains(logs.String(), "DETALHE-INTERNO") {
				t.Errorf("o motivo deveria ir ao log, log: %q", logs.String())
			}
		})
	}
}

// ---------------------------------------------------------------- /callback

// callbackRequest monta o que o browser mandaria na volta do Spotify: a URL com
// ?code=...&state=... e os cookies gravados no /login. Passe cookieState ou
// cookieVerifier vazios para simular cookie ausente.
func callbackRequest(query url.Values, cookieState, cookieVerifier string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/callback?"+query.Encode(), nil)
	if cookieState != "" {
		req.AddCookie(&http.Cookie{Name: "sgotify_state", Value: cookieState})
	}
	if cookieVerifier != "" {
		req.AddCookie(&http.Cookie{Name: "sgotify_verifier", Value: cookieVerifier})
	}
	return req
}

func validQuery() url.Values {
	return url.Values{"code": {"the-code"}, "state": {"the-state"}}
}

func doCallback(h *AuthHandler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.Callback(rec, req)
	return rec
}

// assertLoginCookiesCleared confere que os DOIS cookies do login foram apagados
// (mesmo nome e Path, MaxAge negativo): valem para uma tentativa só.
func assertLoginCookiesCleared(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	for _, name := range []string{"sgotify_state", "sgotify_verifier"} {
		c := cookieByName(rec, name)
		if c == nil {
			t.Errorf("cookie %s deveria ser apagado (valem para uma tentativa só)", name)
			continue
		}
		if c.MaxAge >= 0 || c.Path != "/callback" || c.Value != "" {
			t.Errorf("cookie %s não foi apagado direito: %+v", name, c)
		}
	}
}

// O caminho feliz, passo a passo.
func TestCallbackSuccess(t *testing.T) {
	h, auth, identity, tokens, sessions := newTestAuthHandler(false)

	rec := doCallback(h, callbackRequest(validQuery(), "the-state", "the-verifier"))

	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, esperado 302; corpo: %q", rec.Code, rec.Body.String())
	}
	// A sessão é emitida EM NOME do id que o Spotify devolveu, e o cookie vai na
	// MESMA resposta do redirect.
	if len(sessions.issued) != 1 || sessions.issued[0] != "jorge.silva" {
		t.Errorf("sessões emitidas = %v, esperado uma só, de jorge.silva", sessions.issued)
	}
	if c := cookieByName(rec, "sgotify_session"); c == nil || c.Value != "fake-session-of-jorge.silva" {
		t.Errorf("a resposta deveria levar o cookie de sessão, veio %+v", c)
	}
	if loc := rec.Header().Get("Location"); loc != testFrontendURL {
		t.Errorf("Location = %q, esperado %q", loc, testFrontendURL)
	}
	// A troca usa o code da URL e o verifier DO COOKIE.
	if auth.exchangeCode != "the-code" || auth.exchangeVerifier != "the-verifier" {
		t.Errorf("ExchangeCode recebeu (%q, %q), esperado (the-code, the-verifier)", auth.exchangeCode, auth.exchangeVerifier)
	}
	// A identidade é descoberta com o token que ACABOU de chegar.
	if identity.gotAccessToken != exchanged.AccessToken {
		t.Errorf("UserID recebeu o token %q, esperado %q", identity.gotAccessToken, exchanged.AccessToken)
	}
	// E o token é gravado EM NOME do id que o Spotify devolveu.
	if len(tokens.saved) != 1 || tokens.saved[0].userID != "jorge.silva" || tokens.saved[0].token != exchanged {
		t.Errorf("tokens gravados = %+v, esperado um só: jorge.silva com o token trocado", tokens.saved)
	}
	assertLoginCookiesCleared(t, rec)
}

// O dono do token vem do SPOTIFY, nunca de algo que o browser mandou: parâmetros
// como ?user= ou ?id= (ou um redirecionamento ?next=) são ignorados.
func TestCallbackIgnoresWhatTheBrowserClaims(t *testing.T) {
	h, _, _, tokens, sessions := newTestAuthHandler(false)
	q := validQuery()
	q.Set("user", "mallory")
	q.Set("id", "mallory")
	q.Set("user_id", "mallory")
	q.Set("next", "https://evil.example/phish")
	q.Set("redirect", "https://evil.example/phish")
	q.Set("return_to", "https://evil.example/phish")

	rec := doCallback(h, callbackRequest(q, "the-state", "the-verifier"))

	if len(tokens.saved) != 1 || tokens.saved[0].userID != "jorge.silva" {
		t.Errorf("o token deveria ser gravado para jorge.silva (do Spotify), gravado: %+v", tokens.saved)
	}
	if len(sessions.issued) != 1 || sessions.issued[0] != "jorge.silva" {
		t.Errorf("a sessão deveria ser de jorge.silva (do Spotify), emitidas: %v", sessions.issued)
	}
	if loc := rec.Header().Get("Location"); loc != testFrontendURL {
		t.Errorf("Location = %q: o destino é SEMPRE o FRONTEND_URL, nunca um parâmetro da URL", loc)
	}
}

// Tudo o que pode dar errado no /callback: em CADA caso, nada é gravado, o
// erro interno não vaza (texto simples, mensagem fixa) e os cookies do login
// são apagados (valem uma tentativa só).
func TestCallbackRejections(t *testing.T) {
	tests := []struct {
		name         string
		query        url.Values
		cookieState  string
		cookieVerif  string
		setup        func(*fakeAuth, *fakeIdentity, *fakeTokens)
		wantStatus   int
		wantExchange int    // quantas vezes o ExchangeCode pode ter sido chamado
		wantLog      string // texto que o log DEVE conter ("" = erro do cliente, não precisa de log)
	}{
		{name: "login cancelado no Spotify (?error=)", query: url.Values{"error": {"access_denied"}, "state": {"the-state"}}, cookieState: "the-state", cookieVerif: "the-verifier", wantStatus: 400},
		{name: "?error= mesmo com code e state válidos", query: url.Values{"error": {"access_denied"}, "code": {"c"}, "state": {"the-state"}}, cookieState: "the-state", cookieVerif: "the-verifier", wantStatus: 400},
		{name: "sem nenhum cookie", query: validQuery(), wantStatus: 400},
		{name: "só o cookie do state", query: validQuery(), cookieState: "the-state", wantStatus: 400},
		{name: "só o cookie do verifier", query: validQuery(), cookieVerif: "the-verifier", wantStatus: 400},
		{name: "state da URL diferente do cookie", query: url.Values{"code": {"c"}, "state": {"outro-state"}}, cookieState: "the-state", cookieVerif: "the-verifier", wantStatus: 400},
		{name: "state ausente na URL", query: url.Values{"code": {"c"}}, cookieState: "the-state", cookieVerif: "the-verifier", wantStatus: 400},
		{name: "state vazio na URL", query: url.Values{"code": {"c"}, "state": {""}}, cookieState: "the-state", cookieVerif: "the-verifier", wantStatus: 400},
		{name: "state da URL é prefixo do cookie", query: url.Values{"code": {"c"}, "state": {"the"}}, cookieState: "the-state", cookieVerif: "the-verifier", wantStatus: 400},
		{name: "sem code", query: url.Values{"state": {"the-state"}}, cookieState: "the-state", cookieVerif: "the-verifier", wantStatus: 400},
		{name: "code vazio", query: url.Values{"code": {""}, "state": {"the-state"}}, cookieState: "the-state", cookieVerif: "the-verifier", wantStatus: 400},
		{
			name: "falha na troca do code", query: validQuery(), cookieState: "the-state", cookieVerif: "the-verifier",
			setup:      func(a *fakeAuth, _ *fakeIdentity, _ *fakeTokens) { a.exchangeErr = errors.New("DETALHE-INTERNO troca") },
			wantStatus: 502, wantExchange: 1, wantLog: "DETALHE-INTERNO troca",
		},
		{
			name: "falha no /me", query: validQuery(), cookieState: "the-state", cookieVerif: "the-verifier",
			setup:      func(_ *fakeAuth, i *fakeIdentity, _ *fakeTokens) { i.err = errors.New("DETALHE-INTERNO me") },
			wantStatus: 502, wantExchange: 1, wantLog: "DETALHE-INTERNO me",
		},
		{
			name: "o /me devolve id vazio sem erro", query: validQuery(), cookieState: "the-state", cookieVerif: "the-verifier",
			setup:      func(_ *fakeAuth, i *fakeIdentity, _ *fakeTokens) { i.id = "" },
			wantStatus: 502, wantExchange: 1, wantLog: "id de conta vazio",
		},
		{
			name: "falha ao gravar o token", query: validQuery(), cookieState: "the-state", cookieVerif: "the-verifier",
			setup:      func(_ *fakeAuth, _ *fakeIdentity, tk *fakeTokens) { tk.err = errors.New("DETALHE-INTERNO banco") },
			wantStatus: 500, wantExchange: 1, wantLog: "DETALHE-INTERNO banco",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := captureLog(t)
			h, auth, identity, tokens, sessions := newTestAuthHandler(false)
			if tt.setup != nil {
				tt.setup(auth, identity, tokens)
			}

			rec := doCallback(h, callbackRequest(tt.query, tt.cookieState, tt.cookieVerif))

			if rec.Code != tt.wantStatus {
				t.Errorf("status = %d, esperado %d; corpo: %q", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if len(tokens.saved) != 0 {
				t.Errorf("nada deveria ser gravado, gravou %+v", tokens.saved)
			}
			// Rejeitado = SEM sessão: nem chamada ao Issue, nem cookie de sessão na resposta.
			if len(sessions.issued) != 0 || cookieByName(rec, "sgotify_session") != nil {
				t.Errorf("uma rejeição não pode emitir sessão: emitidas=%v", sessions.issued)
			}
			if auth.exchangeCalls != tt.wantExchange {
				t.Errorf("ExchangeCode chamado %d vez(es), esperado %d (antes das checagens, o Spotify nem é consultado)", auth.exchangeCalls, tt.wantExchange)
			}
			if loc := rec.Header().Get("Location"); loc != "" {
				t.Errorf("uma rejeição não pode redirecionar, Location = %q", loc)
			}
			if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
				t.Errorf("Content-Type = %q, o /callback responde texto simples (quem chama é o browser)", ct)
			}
			if strings.Contains(rec.Body.String(), "DETALHE-INTERNO") {
				t.Errorf("o corpo vazou o detalhe interno: %q", rec.Body.String())
			}
			// Falhas nossas ou do Spotify (502/500) vão ao log com o motivo real; erros
			// do cliente (400) são rotina e não poluem o log.
			if tt.wantLog != "" && !strings.Contains(logs.String(), tt.wantLog) {
				t.Errorf("o log deveria conter %q, log: %q", tt.wantLog, logs.String())
			}
			if tt.wantLog == "" && logs.Len() != 0 {
				t.Errorf("um erro do cliente não deveria ir ao log, log: %q", logs.String())
			}
			assertLoginCookiesCleared(t, rec)
		})
	}
}

// Se a identidade falha, o Save NEM é tentado (a identidade vem ANTES): um
// usuário sem dono nunca entra no banco.
func TestCallbackIdentityComesBeforeSave(t *testing.T) {
	h, _, identity, tokens, _ := newTestAuthHandler(false)
	identity.err = errors.New("falhou")

	doCallback(h, callbackRequest(validQuery(), "the-state", "the-verifier"))

	if identity.calls != 1 {
		t.Errorf("UserID chamado %d vez(es), esperado 1", identity.calls)
	}
	if len(tokens.saved) != 0 {
		t.Errorf("com a identidade falhando, nada pode ser gravado: %+v", tokens.saved)
	}
}

// O token é gravado ANTES de a sessão ser emitida: ninguém fica "logado" sem
// ter o token guardado (o coletor e as rotas dependem dele).
func TestCallbackSavesTokenBeforeIssuingSession(t *testing.T) {
	h, _, _, tokens, sessions := newTestAuthHandler(false)
	savedWhenIssued := -1
	sessions.beforeIssue = func() { savedWhenIssued = len(tokens.saved) }

	doCallback(h, callbackRequest(validQuery(), "the-state", "the-verifier"))

	if savedWhenIssued != 1 {
		t.Errorf("no momento do Issue havia %d token(s) gravado(s), esperado 1 (o Save vem antes)", savedWhenIssued)
	}
}

// Se emitir a sessão falha: 500 em texto simples, sem redirecionar e sem cookie
// de sessão; o motivo vai só ao log e os cookies do login são apagados.
func TestCallbackSessionIssueFailure(t *testing.T) {
	logs := captureLog(t)
	h, _, _, _, sessions := newTestAuthHandler(false)
	sessions.err = errors.New("DETALHE-INTERNO sessao")

	rec := doCallback(h, callbackRequest(validQuery(), "the-state", "the-verifier"))

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, esperado 500", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "" {
		t.Errorf("não pode redirecionar sem sessão, Location = %q", loc)
	}
	if cookieByName(rec, "sgotify_session") != nil {
		t.Error("não pode haver cookie de sessão quando o Issue falhou")
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Errorf("Content-Type = %q, esperado text/plain", ct)
	}
	if strings.Contains(rec.Body.String(), "DETALHE-INTERNO") {
		t.Errorf("o corpo vazou o detalhe interno: %q", rec.Body.String())
	}
	if !strings.Contains(logs.String(), "DETALHE-INTERNO sessao") {
		t.Errorf("o motivo deveria ir ao log, log: %q", logs.String())
	}
	assertLoginCookiesCleared(t, rec)
}

// Ponta a ponta com o Manager DE VERDADE: o cookie que o /callback emite é aceito
// pelo próprio Manager e identifica a conta que o Spotify devolveu.
func TestCallbackIssuesACookieTheRealManagerAccepts(t *testing.T) {
	manager, err := session.New([]byte("0123456789abcdef0123456789abcdef"), time.Hour, false)
	if err != nil {
		t.Fatal(err)
	}
	h := NewAuthHandler(&fakeAuth{token: exchanged}, &fakeIdentity{id: "jorge.silva"}, &fakeTokens{}, manager, testFrontendURL, false)

	rec := doCallback(h, callbackRequest(validQuery(), "the-state", "the-verifier"))

	c := cookieByName(rec, "sgotify_session")
	if c == nil {
		t.Fatal("o /callback deveria emitir o cookie sgotify_session")
	}
	next := httptest.NewRequest(http.MethodGet, "/api/x", nil)
	next.AddCookie(c)
	if id, ok := manager.UserID(next); !ok || id != "jorge.silva" {
		t.Errorf("o Manager leu (%q, %v) do cookie emitido, esperado (jorge.silva, true)", id, ok)
	}
}

// Um /callback repetido (o botão "voltar", ou um atacante reutilizando a URL)
// não funciona: os cookies foram apagados na primeira vez, então o segundo
// pedido, sem cookies, é recusado e o Spotify não é consultado de novo.
func TestCallbackCannotBeReplayedWithoutCookies(t *testing.T) {
	h, auth, _, tokens, _ := newTestAuthHandler(false)

	first := doCallback(h, callbackRequest(validQuery(), "the-state", "the-verifier"))
	second := doCallback(h, callbackRequest(validQuery(), "", "")) // o browser já não tem os cookies

	if first.Code != http.StatusFound || second.Code != http.StatusBadRequest {
		t.Errorf("status = %d e %d, esperado 302 e 400", first.Code, second.Code)
	}
	if auth.exchangeCalls != 1 || len(tokens.saved) != 1 {
		t.Errorf("trocas = %d, gravações = %d; esperado 1 e 1", auth.exchangeCalls, len(tokens.saved))
	}
}
