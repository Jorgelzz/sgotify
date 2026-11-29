package spotify

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// base64url sem padding: só letras, dígitos, "-" e "_". É o formato que o PKCE
// exige (RFC 7636): nada de "+", "/" ou "=", que quebrariam a URL.
var base64URLChars = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// O verifier do PKCE precisa ter entre 43 e 128 caracteres (RFC 7636, seção 4.1)
// e só caracteres "seguros para URL". Chamar duas vezes tem que dar valores
// diferentes: um verifier previsível anularia a proteção do PKCE.
func TestNewVerifier(t *testing.T) {
	v, err := NewVerifier()
	if err != nil {
		t.Fatalf("NewVerifier() devolveu erro: %v", err)
	}

	if len(v) < 43 || len(v) > 128 {
		t.Errorf("verifier com %d caracteres, o RFC exige entre 43 e 128: %q", len(v), v)
	}
	if !base64URLChars.MatchString(v) {
		t.Errorf("verifier com caracteres fora de base64url: %q", v)
	}

	other, err := NewVerifier()
	if err != nil {
		t.Fatal(err)
	}
	if v == other {
		t.Errorf("dois verifiers iguais (%q): não está sendo aleatório", v)
	}
}

// O vetor de teste oficial do RFC 7636, apêndice B: para ESTE verifier, o
// challenge S256 TEM que ser ESTE. Se bater, o cálculo (SHA-256 + base64url sem
// padding) está certo, e podemos provar isso sem falar com o Spotify.
func TestChallengeForRFCVector(t *testing.T) {
	const (
		verifier  = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
		challenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	)

	if got := ChallengeFor(verifier); got != challenge {
		t.Errorf("ChallengeFor(%q) = %q, esperado %q", verifier, got, challenge)
	}
}

// Verifiers diferentes dão challenges diferentes, e o mesmo verifier dá sempre
// o mesmo challenge (é uma função, não tem sorteio dentro).
func TestChallengeForIsDeterministicAndDistinct(t *testing.T) {
	a1, a2 := ChallengeFor("verifier-a"), ChallengeFor("verifier-a")
	b := ChallengeFor("verifier-b")

	if a1 != a2 {
		t.Errorf("o mesmo verifier deu dois challenges: %q e %q", a1, a2)
	}
	if a1 == b {
		t.Errorf("verifiers diferentes deram o mesmo challenge: %q", a1)
	}
	if !base64URLChars.MatchString(a1) {
		t.Errorf("challenge com caracteres fora de base64url: %q", a1)
	}
}

// O state protege contra CSRF no login: o /callback só aceita a volta do Spotify
// se o state devolvido for o mesmo que nós geramos. Por isso precisa ser
// imprevisível e seguro para URL.
func TestNewState(t *testing.T) {
	s, err := NewState()
	if err != nil {
		t.Fatalf("NewState() devolveu erro: %v", err)
	}

	if len(s) < 16 {
		t.Errorf("state curto demais (%d caracteres), fácil de adivinhar: %q", len(s), s)
	}
	if !base64URLChars.MatchString(s) {
		t.Errorf("state com caracteres fora de base64url: %q", s)
	}

	other, err := NewState()
	if err != nil {
		t.Fatal(err)
	}
	if s == other {
		t.Errorf("dois states iguais (%q): não está sendo aleatório", s)
	}
}

// ------------------------------------------------------------------- AuthURL

// parseAuthURL quebra a URL de login em partes para o teste conferir cada uma.
// Compara-se a URL PARSEADA, e não o texto: a ordem dos parâmetros não importa,
// mas o valor de cada um (depois de desfeito o escape) importa muito.
func parseAuthURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("AuthURL devolveu uma URL inválida %q: %v", raw, err)
	}
	return u
}

// A URL de login precisa apontar para o endereço certo do Spotify e levar
// EXATAMENTE os 7 parâmetros do fluxo OAuth + PKCE, cada um uma única vez.
func TestAuthURLParameters(t *testing.T) {
	a := NewAuth("client-123", "http://127.0.0.1:8080/callback")

	u := parseAuthURL(t, a.AuthURL("state-abc", "challenge-xyz"))

	if got := u.Scheme + "://" + u.Host + u.Path; got != "https://accounts.spotify.com/authorize" {
		t.Errorf("endereço = %q, esperado https://accounts.spotify.com/authorize", got)
	}

	want := map[string]string{
		"response_type":         "code",
		"client_id":             "client-123",
		"redirect_uri":          "http://127.0.0.1:8080/callback",
		"state":                 "state-abc",
		"code_challenge_method": "S256",
		"code_challenge":        "challenge-xyz",
		"scope":                 authScopes,
	}
	query := u.Query()
	for key, value := range want {
		values := query[key]
		if len(values) != 1 {
			t.Errorf("parâmetro %q aparece %d vezes, esperado 1", key, len(values))
			continue
		}
		if values[0] != value {
			t.Errorf("%s = %q, esperado %q", key, values[0], value)
		}
	}
	if len(query) != len(want) {
		t.Errorf("a URL tem %d parâmetros, esperado %d: %v", len(query), len(want), query)
	}
}

// Os 3 scopes que o sistema usa, e SÓ eles: pedir permissão a mais assusta o
// usuário na tela de consentimento, e a menos quebra as chamadas depois.
func TestAuthURLScopes(t *testing.T) {
	a := NewAuth("c", "http://127.0.0.1:8080/callback")

	u := parseAuthURL(t, a.AuthURL("s", "c"))
	got := strings.Fields(u.Query().Get("scope"))
	sort.Strings(got)

	want := []string{"user-read-currently-playing", "user-read-recently-played", "user-top-read"}
	if !slices.Equal(got, want) {
		t.Errorf("scopes = %v, esperado %v", got, want)
	}
}

// Valores com caracteres especiais (&, =, espaço, ?, #) precisam voltar
// IGUAIS depois de parseados, e não podem criar parâmetros novos. É para isso
// que a URL é montada com url.Values (que faz o escape), e não concatenando texto:
// com concatenação, um state "a&scope=tudo" injetaria um parâmetro.
func TestAuthURLEscapesValues(t *testing.T) {
	a := NewAuth("id com espaço", "http://127.0.0.1:8080/callback?x=1&y=2")

	u := parseAuthURL(t, a.AuthURL("a b&scope=tudo=#?", "c&d"))
	q := u.Query()

	checks := map[string]string{
		"client_id":      "id com espaço",
		"redirect_uri":   "http://127.0.0.1:8080/callback?x=1&y=2",
		"state":          "a b&scope=tudo=#?",
		"code_challenge": "c&d",
	}
	for key, want := range checks {
		if got := q.Get(key); got != want {
			t.Errorf("%s = %q, esperado %q (o escape quebrou o valor)", key, got, want)
		}
	}
	if len(q) != 7 {
		t.Errorf("a URL tem %d parâmetros, esperado 7: um valor injetou parâmetros novos? %v", len(q), q)
	}
	if got := q.Get("scope"); got != authScopes {
		t.Errorf("scope = %q: o state conseguiu sobrescrever o scope", got)
	}
}

// -------------------------------------------------- troca de code e refresh
//
// Estes testes NÃO falam com o Spotify: apontam o Auth para um servidor falso
// (httptest) que devolve a resposta que o teste quiser e anota o que recebeu.

// fixedNow é o "agora" de mentira do Auth nos testes: o ExpiresAt sai EXATO
// (fixedNow + expires_in), em vez de "mais ou menos agora".
var fixedNow = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

// received guarda o que o servidor falso recebeu. O handler roda em outra
// goroutine, então o acesso passa por um mutex.
type received struct {
	mu          sync.Mutex
	calls       int
	method      string
	contentType string
	form        url.Values
}

// newTokenServer sobe um servidor falso do endpoint de token que responde
// sempre com (status, body), e devolve um Auth já apontado para ele.
func newTokenServer(t *testing.T, status int, body string) (*Auth, *received) {
	t.Helper()
	got := &received{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm() // lê o corpo "chave=valor&..." para r.PostForm
		got.mu.Lock()
		got.calls++
		got.method = r.Method
		got.contentType = r.Header.Get("Content-Type")
		got.form = r.PostForm
		got.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)

	a := NewAuth("client-123", "http://127.0.0.1:8080/callback")
	a.tokenURL = srv.URL
	a.now = func() time.Time { return fixedNow }
	return a, got
}

// assertForm confere que o corpo enviado tem EXATAMENTE estes campos (nem a
// mais, nem a menos): um campo a mais, como um client_secret, seria vazamento.
func assertForm(t *testing.T, got *received, want map[string]string) {
	t.Helper()
	got.mu.Lock()
	defer got.mu.Unlock()

	if got.calls != 1 {
		t.Fatalf("o servidor recebeu %d chamadas, esperado 1", got.calls)
	}
	if got.method != http.MethodPost {
		t.Errorf("método = %s, esperado POST", got.method)
	}
	if got.contentType != "application/x-www-form-urlencoded" {
		t.Errorf("Content-Type = %q, esperado application/x-www-form-urlencoded", got.contentType)
	}
	for key, value := range want {
		if g := got.form.Get(key); g != value {
			t.Errorf("campo %s = %q, esperado %q", key, g, value)
		}
	}
	if len(got.form) != len(want) {
		t.Errorf("corpo com %d campos, esperado %d: %v", len(got.form), len(want), got.form)
	}
}

const okTokenBody = `{"access_token":"AT-1","token_type":"Bearer","expires_in":3600,"refresh_token":"RT-1","scope":"user-top-read"}`

// A troca do code manda os 5 campos do PKCE, e SÓ eles. Repare: não existe
// client_secret, é justamente o que o PKCE dispensa.
func TestExchangeCodeSendsCorrectRequest(t *testing.T) {
	a, got := newTokenServer(t, 200, okTokenBody)

	if _, err := a.ExchangeCode(context.Background(), "the-code", "the-verifier"); err != nil {
		t.Fatalf("ExchangeCode() devolveu erro: %v", err)
	}

	assertForm(t, got, map[string]string{
		"grant_type":    "authorization_code",
		"code":          "the-code",
		"redirect_uri":  "http://127.0.0.1:8080/callback",
		"client_id":     "client-123",
		"code_verifier": "the-verifier",
	})
}

// A resposta vira Token: expires_in (segundos, "daqui a quanto tempo") é
// convertido em ExpiresAt (um instante), contando a partir de "agora".
func TestExchangeCodeReturnsToken(t *testing.T) {
	a, _ := newTokenServer(t, 200, okTokenBody)

	tok, err := a.ExchangeCode(context.Background(), "c", "v")
	if err != nil {
		t.Fatal(err)
	}

	want := Token{AccessToken: "AT-1", RefreshToken: "RT-1", ExpiresAt: fixedNow.Add(time.Hour)}
	if tok != want {
		t.Errorf("token = %+v, esperado %+v", tok, want)
	}
}

// Casos de resposta ruim, compartilhados pelos testes de erro abaixo.
type badResponse struct {
	name    string
	status  int
	body    string
	mention string   // texto que a mensagem de erro DEVE conter
	leak    []string // textos que a mensagem de erro NÃO pode conter
}

// checkBadResponse confere o contrato de erro: o Token vem zerado, a mensagem
// menciona o motivo e NUNCA carrega o corpo da resposta nem token (ela vai
// parar em log).
func checkBadResponse(t *testing.T, tok Token, err error, tt badResponse, sent ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("deveria dar erro, mas devolveu o token %+v", tok)
	}
	if tok != (Token{}) {
		t.Errorf("com erro, o Token deveria vir zerado, veio %+v", tok)
	}
	if !strings.Contains(err.Error(), tt.mention) {
		t.Errorf("o erro deveria mencionar %q, veio: %v", tt.mention, err)
	}
	for _, secret := range append(tt.leak, sent...) {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("o erro vazou %q: %v", secret, err)
		}
	}
}

func TestExchangeCodeErrors(t *testing.T) {
	tests := []badResponse{
		{"status 400 (code inválido)", 400, `{"error":"invalid_grant","error_description":"Invalid authorization code"}`, "status 400 (invalid_grant)", []string{"Invalid authorization code"}},
		{"status 400 com código de erro gigante", 400, `{"error":"` + strings.Repeat("X", 200) + `"}`, "status 400", []string{"XXXXXXXXXX"}},
		{"status 500 com corpo qualquer", 500, `CORPO-SECRETO-DO-SERVIDOR`, "500", []string{"CORPO-SECRETO-DO-SERVIDOR"}},
		{"status 200 com JSON quebrado", 200, `{"access_token": "AT-VAZADO"`, "", []string{"AT-VAZADO"}},
		{"status 200 sem access_token", 200, `{"refresh_token":"RT-VAZADO","expires_in":3600}`, "access_token", []string{"RT-VAZADO"}},
		{"status 200 sem refresh_token", 200, `{"access_token":"AT-VAZADO","expires_in":3600}`, "refresh_token", []string{"AT-VAZADO"}},
		{"status 200 com expires_in zero", 200, `{"access_token":"AT-VAZADO","refresh_token":"RT-VAZADO","expires_in":0}`, "expires_in", []string{"AT-VAZADO", "RT-VAZADO"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a, _ := newTokenServer(t, tt.status, tt.body)

			tok, err := a.ExchangeCode(context.Background(), "the-code", "the-verifier")

			checkBadResponse(t, tok, err, tt, "the-verifier")
		})
	}
}

// O refresh manda 3 campos: sem code, sem verifier, sem redirect.
func TestRefreshSendsCorrectRequest(t *testing.T) {
	a, got := newTokenServer(t, 200, okTokenBody)

	if _, err := a.Refresh(context.Background(), "old-refresh"); err != nil {
		t.Fatalf("Refresh() devolveu erro: %v", err)
	}

	assertForm(t, got, map[string]string{
		"grant_type":    "refresh_token",
		"refresh_token": "old-refresh",
		"client_id":     "client-123",
	})
}

// Quando o Spotify manda um refresh token novo, usamos o novo.
func TestRefreshUsesNewRefreshTokenWhenProvided(t *testing.T) {
	a, _ := newTokenServer(t, 200, okTokenBody) // traz refresh_token "RT-1"

	tok, err := a.Refresh(context.Background(), "old-refresh")
	if err != nil {
		t.Fatal(err)
	}

	want := Token{AccessToken: "AT-1", RefreshToken: "RT-1", ExpiresAt: fixedNow.Add(time.Hour)}
	if tok != want {
		t.Errorf("token = %+v, esperado %+v", tok, want)
	}
}

// Quando a resposta NÃO traz refresh token (o Spotify costuma omitir), o antigo
// continua valendo e PRECISA ser mantido: se o Token voltasse com RefreshToken
// vazio, o usuário perderia a sessão na primeira renovação.
func TestRefreshKeepsOldRefreshTokenWhenOmitted(t *testing.T) {
	a, _ := newTokenServer(t, 200, `{"access_token":"AT-2","token_type":"Bearer","expires_in":1800}`)

	tok, err := a.Refresh(context.Background(), "old-refresh")
	if err != nil {
		t.Fatal(err)
	}

	want := Token{AccessToken: "AT-2", RefreshToken: "old-refresh", ExpiresAt: fixedNow.Add(30 * time.Minute)}
	if tok != want {
		t.Errorf("token = %+v, esperado %+v", tok, want)
	}
}

func TestRefreshErrors(t *testing.T) {
	tests := []badResponse{
		{"refresh token revogado (400)", 400, `{"error":"invalid_grant","error_description":"Refresh token revoked"}`, "status 400 (invalid_grant)", []string{"Refresh token revoked"}},
		{"status 503", 503, `CORPO-SECRETO-DO-SERVIDOR`, "503", []string{"CORPO-SECRETO-DO-SERVIDOR"}},
		{"status 200 sem access_token", 200, `{"expires_in":3600,"refresh_token":"RT-VAZADO"}`, "access_token", []string{"RT-VAZADO"}},
		{"status 200 com expires_in negativo", 200, `{"access_token":"AT-VAZADO","expires_in":-1}`, "expires_in", []string{"AT-VAZADO"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a, _ := newTokenServer(t, tt.status, tt.body)

			tok, err := a.Refresh(context.Background(), "old-refresh")

			// O refresh token que ENVIAMOS também não pode aparecer no erro.
			checkBadResponse(t, tok, err, tt, "old-refresh")
		})
	}
}

// O Spotify diz "invalid_grant" quando o refresh token não vale mais (a pessoa
// removeu o acesso do app, por exemplo). Esse caso tem um erro PRÓPRIO
// (errors.Is(err, ErrInvalidGrant)), porque pede uma ação diferente das outras
// falhas: entrar de novo. Os demais erros NÃO podem ser confundidos com ele.
func TestRefreshInvalidGrantIsATypedError(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   bool
	}{
		{"invalid_grant", 400, `{"error":"invalid_grant","error_description":"Refresh token revoked"}`, true},
		{"invalid_client não é invalid_grant", 400, `{"error":"invalid_client"}`, false},
		{"erro do servidor", 503, `{"error":"server_error"}`, false},
		{"corpo que só cita invalid_grant", 400, `{"error":"x","error_description":"invalid_grant"}`, false},
		{"sem corpo", 400, ``, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a, _ := newTokenServer(t, tt.status, tt.body)

			_, err := a.Refresh(context.Background(), "old-refresh")

			if err == nil {
				t.Fatal("deveria dar erro")
			}
			if got := errors.Is(err, ErrInvalidGrant); got != tt.want {
				t.Errorf("errors.Is(err, ErrInvalidGrant) = %v, esperado %v; erro: %v", got, tt.want, err)
			}
		})
	}
}

// O erro tipado continua sem vazar o corpo da resposta nem o refresh token.
func TestInvalidGrantErrorDoesNotLeak(t *testing.T) {
	a, _ := newTokenServer(t, 400, `{"error":"invalid_grant","error_description":"CORPO-SECRETO"}`)

	_, err := a.Refresh(context.Background(), "refresh-secreto")

	for _, leak := range []string{"CORPO-SECRETO", "refresh-secreto"} {
		if err != nil && strings.Contains(err.Error(), leak) {
			t.Errorf("o erro vazou %q: %v", leak, err)
		}
	}
}

// O ctx comanda a chamada: se já foi cancelado, a requisição nem sai, e o erro
// "embrulha" context.Canceled (errors.Is reconhece), para quem chama saber o motivo.
func TestExchangeCodeAndRefreshRespectContext(t *testing.T) {
	a, got := newTokenServer(t, 200, okTokenBody)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := a.ExchangeCode(ctx, "c", "v"); !errors.Is(err, context.Canceled) {
		t.Errorf("ExchangeCode com ctx cancelado: err = %v, esperado context.Canceled", err)
	}
	if _, err := a.Refresh(ctx, "r"); !errors.Is(err, context.Canceled) {
		t.Errorf("Refresh com ctx cancelado: err = %v, esperado context.Canceled", err)
	}

	got.mu.Lock()
	defer got.mu.Unlock()
	if got.calls != 0 {
		t.Errorf("o servidor recebeu %d chamadas com o ctx já cancelado, esperado 0", got.calls)
	}
}

// Servidor fora do ar vira erro (e não pânico nem token vazio "com sucesso").
func TestExchangeCodeAndRefreshServerDown(t *testing.T) {
	a, _ := newTokenServer(t, 200, okTokenBody)
	// Sobe e derruba um servidor: o endereço dele passa a não ter ninguém.
	down := httptest.NewServer(http.NotFoundHandler())
	a.tokenURL = down.URL
	down.Close()

	if _, err := a.ExchangeCode(context.Background(), "c", "v"); err == nil {
		t.Error("com o servidor fora do ar, ExchangeCode deveria devolver erro")
	}
	if _, err := a.Refresh(context.Background(), "r"); err == nil {
		t.Error("com o servidor fora do ar, Refresh deveria devolver erro")
	}
}

// O http.Client padrão do Go NÃO tem limite de tempo: um Spotify que não
// responde travaria a goroutine para sempre. O Auth de verdade precisa de Timeout.
func TestNewAuthDefaults(t *testing.T) {
	a := NewAuth("c", "http://127.0.0.1:8080/callback")

	if a.httpClient == nil || a.httpClient.Timeout <= 0 {
		t.Error("o http.Client do Auth precisa ter Timeout maior que zero")
	}
	if a.tokenURL != "https://accounts.spotify.com/api/token" {
		t.Errorf("tokenURL = %q", a.tokenURL)
	}
	if a.now == nil {
		t.Error("o Auth precisa de um relógio (now) preenchido")
	}
}

// Uma resposta absurdamente grande é recusada: o Auth lê no máximo 1 MiB, para
// um servidor defeituoso (ou malicioso) não conseguir encher a memória. Aqui o
// JSON seria VÁLIDO se lido por inteiro (2 MiB num campo); só o limite o derruba.
func TestExchangeCodeRejectsHugeResponse(t *testing.T) {
	huge := `{"access_token":"` + strings.Repeat("A", 2<<20) + `","refresh_token":"r","expires_in":3600}`
	a, _ := newTokenServer(t, 200, huge)

	if _, err := a.ExchangeCode(context.Background(), "c", "v"); err == nil {
		t.Error("uma resposta de 2 MiB deveria ser recusada")
	}
}
