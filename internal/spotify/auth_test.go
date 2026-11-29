package spotify

import (
	"regexp"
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
