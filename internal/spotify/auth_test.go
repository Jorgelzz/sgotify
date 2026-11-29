package spotify

import (
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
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
