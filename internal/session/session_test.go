package session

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
)

const (
	testSecret = "0123456789abcdef0123456789abcdef" // 32 bytes, o mínimo aceito
	testTTL    = 24 * time.Hour
)

// fixedNow é o "agora" dos testes: o relógio do Manager fica congelado nele.
var fixedNow = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

// newTestManager cria um Manager com o relógio congelado em fixedNow.
func newTestManager(t *testing.T, secret string, secure bool) *Manager {
	t.Helper()
	m, err := New([]byte(secret), testTTL, secure)
	if err != nil {
		t.Fatalf("New() devolveu erro: %v", err)
	}
	m.now = func() time.Time { return fixedNow }
	return m
}

// validValue assina um usuário com validade 1 hora à frente do relógio de teste.
func validValue(m *Manager, userID string) string {
	return m.sign(userID, fixedNow.Add(time.Hour).Unix())
}

// ---------------------------------------------------------------- New

func TestNewRejectsWeakConfiguration(t *testing.T) {
	tests := []struct {
		name   string
		secret string
		ttl    time.Duration
	}{
		{"segredo vazio", "", testTTL},
		{"segredo com 31 bytes", strings.Repeat("s", 31), testTTL},
		{"ttl zero", testSecret, 0},
		{"ttl negativo", testSecret, -time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, err := New([]byte(tt.secret), tt.ttl, false)

			if err == nil {
				t.Fatal("New deveria recusar a configuração fraca")
			}
			if m != nil {
				t.Errorf("com erro, o Manager deveria vir nil")
			}
			if tt.secret != "" && strings.Contains(err.Error(), tt.secret) {
				t.Errorf("a mensagem de erro vazou o segredo: %v", err)
			}
		})
	}
}

// O Manager guarda uma CÓPIA do segredo: se quem chamou mexer no próprio slice
// depois, as sessões já emitidas continuam valendo.
func TestNewCopiesTheSecret(t *testing.T) {
	secret := []byte(testSecret)
	m, err := New(secret, testTTL, false)
	if err != nil {
		t.Fatal(err)
	}
	m.now = func() time.Time { return fixedNow }
	value := validValue(m, "maria")

	for i := range secret {
		secret[i] = 'X' // quem chamou "limpa" o próprio slice
	}

	if id, ok := m.verify(value); !ok || id != "maria" {
		t.Errorf("mexer no slice original quebrou o Manager: (%q, %v)", id, ok)
	}
}

func TestNewAcceptsMinimumSecret(t *testing.T) {
	if _, err := New([]byte(strings.Repeat("s", 32)), time.Second, false); err != nil {
		t.Errorf("segredo de 32 bytes e ttl de 1s deveriam ser aceitos: %v", err)
	}
}

// ------------------------------------------------- sign / verify (a parte crítica)

// Ida e volta devolve o MESMO usuário, mesmo com pontos (o separador do cookie),
// acento, espaço e símbolos: o usuário vai em base64url justamente para isso.
func TestSignVerifyRoundTrip(t *testing.T) {
	m := newTestManager(t, testSecret, false)
	for _, id := range []string{
		"pgm87lc4ejt0jgwmpqtvkx3we",
		"user.with.dots",
		"joão",
		"com espaço",
		"a/b+c=d",
		"日本語",
		strings.Repeat("x", 256),
	} {
		t.Run(id, func(t *testing.T) {
			got, ok := m.verify(validValue(m, id))

			if !ok || got != id {
				t.Errorf("verify() = (%q, %v), esperado (%q, true)", got, ok, id)
			}
		})
	}
}

// Validade: vale se estiver no FUTURO. Exatamente na validade já está vencido.
func TestVerifyExpiry(t *testing.T) {
	m := newTestManager(t, testSecret, false)
	now := fixedNow.Unix()
	tests := []struct {
		name    string
		expires int64
		want    bool
	}{
		{"1s no futuro", now + 1, true},
		{"exatamente agora (fronteira)", now, false},
		{"1s no passado", now - 1, false},
		{"muito no passado", 1, false},
		{"zero", 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, ok := m.verify(m.sign("maria", tt.expires))

			if ok != tt.want {
				t.Errorf("verify(expira em %d) ok = %v, esperado %v", tt.expires, ok, tt.want)
			}
		})
	}
}

func TestVerifyRejectsTampering(t *testing.T) {
	m := newTestManager(t, testSecret, false)
	valid := validValue(m, "maria")
	parts := strings.Split(valid, ".")
	if len(parts) != 3 {
		t.Fatalf("o cookie válido deveria ter 3 pedaços, veio %q", valid)
	}
	uid, exp, sig := parts[0], parts[1], parts[2]
	enc := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }

	// "Trocar o dono mantendo a assinatura": o ataque que assinar só a validade permitiria.
	swappedUser := enc("outra-pessoa") + "." + exp + "." + sig
	// "Esticar a sessão mantendo a assinatura".
	extended := uid + "." + strconv.FormatInt(fixedNow.Add(1000*time.Hour).Unix(), 10) + "." + sig
	// Assinatura de verdade, mas feita com OUTRO segredo.
	other := newTestManager(t, "ffffffffffffffffffffffffffffffff", false)
	otherSecret := validValue(other, "maria")
	// Assinatura trocada por uma de outro usuário.
	otherSig := strings.Split(validValue(m, "outra-pessoa"), ".")[2]
	signatureSwapped := uid + "." + exp + "." + otherSig
	// Formato antigo/curto: só 2 pedaços.
	twoParts := uid + "." + exp
	// Sem assinatura.
	emptySig := uid + "." + exp + "."

	for name, value := range map[string]string{
		"4º pedaço depois de um válido": valid + ".extra",
		"usuário trocado":               swappedUser,
		"validade esticada":             extended,
		"outro segredo":                 otherSecret,
		"assinatura de outro":           signatureSwapped,
		"2 pedaços":                     twoParts,
		"assinatura vazia":              emptySig,
		"assinatura truncada":           valid[:len(valid)-1],
		"assinatura com lixo":           valid + "x",
		"o próprio segredo no fim":      uid + "." + exp + "." + enc(testSecret),
	} {
		t.Run(name, func(t *testing.T) {
			if id, ok := m.verify(value); ok {
				t.Errorf("verify(%q) aceitou (usuário %q), deveria rejeitar", value, id)
			}
		})
	}
}

// O base64 "frouxo" aceita mais de uma escrita para os MESMOS bytes (os bits
// sobrando do último caractere são ignorados). Com o Strict, só a escrita
// canônica vale: ninguém fabrica um segundo cookie válido a partir de um válido.
func TestVerifyRejectsNonCanonicalSignature(t *testing.T) {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	m := newTestManager(t, testSecret, false)
	valid := validValue(m, "maria")
	last := valid[len(valid)-1]
	idx := strings.IndexByte(alphabet, last)
	if idx < 0 {
		t.Fatalf("último caractere inesperado: %q", last)
	}
	// Muda só o bit menos significativo: um dos 2 bits que o base64 ignora aqui.
	variant := valid[:len(valid)-1] + string(alphabet[idx^1])

	// Garante que a premissa vale: o decodificador frouxo leria os mesmos bytes.
	sigOf := func(v string) string { return v[strings.LastIndexByte(v, '.')+1:] }
	a, _ := base64.RawURLEncoding.DecodeString(sigOf(valid))
	b, _ := base64.RawURLEncoding.DecodeString(sigOf(variant))
	if string(a) != string(b) {
		t.Fatalf("premissa do teste falhou: as duas escritas deveriam decodificar igual no modo frouxo")
	}

	if _, ok := m.verify(variant); ok {
		t.Error("verify aceitou uma escrita não canônica da assinatura (falta o Strict)")
	}
}

func TestVerifyGarbageNeverPanics(t *testing.T) {
	m := newTestManager(t, testSecret, false)
	huge := strings.Repeat("9", 400)
	for _, value := range []string{
		"",
		".",
		"..",
		"...",
		"a.b",
		"a.b.c",
		"a.b.c.d",
		"!!!.123.???",
		"bWFyaWE.abc.AAAA",
		"bWFyaWE." + huge + ".AAAA",
		"bWFyaWE.-1.AAAA",
		"\x00\x01\x02",
		strings.Repeat(".", 1000),
		strings.Repeat("a", 100000),
	} {
		if id, ok := m.verify(value); ok {
			t.Errorf("verify(%.30q) aceitou (usuário %q)", value, id)
		}
	}
}

// Um usuário vazio, MESMO com assinatura perfeita, é inválido.
func TestVerifyRejectsEmptyUser(t *testing.T) {
	m := newTestManager(t, testSecret, false)

	if id, ok := m.verify(validValue(m, "")); ok {
		t.Errorf("usuário vazio foi aceito: %q", id)
	}
}

// Prova de que o formato é o DOCUMENTADO: um cookie montado à mão, só com
// crypto/hmac (sem chamar sign), é aceito.
func TestVerifyAcceptsHandSignedValue(t *testing.T) {
	m := newTestManager(t, testSecret, false)
	expires := strconv.FormatInt(fixedNow.Add(time.Hour).Unix(), 10)
	payload := base64.RawURLEncoding.EncodeToString([]byte("maria")) + "." + expires
	mac := hmac.New(sha256.New, []byte(testSecret))
	mac.Write([]byte(payload))
	value := payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))

	id, ok := m.verify(value)

	if !ok || id != "maria" {
		t.Errorf("verify(cookie feito à mão) = (%q, %v), esperado (maria, true)", id, ok)
	}
}

// ---------------------------------------------------------------- Issue

// issued emite o cookie e devolve o que o navegador receberia.
func issued(t *testing.T, m *Manager, userID string) *http.Cookie {
	t.Helper()
	rec := httptest.NewRecorder()
	if err := m.Issue(rec, userID); err != nil {
		t.Fatalf("Issue(%q) devolveu erro: %v", userID, err)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("Issue deveria mandar 1 cookie, mandou %d", len(cookies))
	}
	return cookies[0]
}

func TestIssueSetsHardenedCookie(t *testing.T) {
	for _, secure := range []bool{false, true} {
		t.Run("secure="+strconv.FormatBool(secure), func(t *testing.T) {
			m := newTestManager(t, testSecret, secure)

			c := issued(t, m, "maria")

			if c.Name != cookieName {
				t.Errorf("nome = %q, esperado %q", c.Name, cookieName)
			}
			if !c.HttpOnly {
				t.Error("o cookie deveria ser HttpOnly (JavaScript não lê)")
			}
			if c.SameSite != http.SameSiteLaxMode {
				t.Errorf("SameSite = %v, esperado Lax", c.SameSite)
			}
			if c.Path != "/" {
				t.Errorf("Path = %q, esperado /", c.Path)
			}
			if c.MaxAge != int(testTTL.Seconds()) {
				t.Errorf("MaxAge = %d, esperado %d", c.MaxAge, int(testTTL.Seconds()))
			}
			if c.Secure != secure {
				t.Errorf("Secure = %v, esperado %v", c.Secure, secure)
			}
		})
	}
}

// O cookie emitido é aceito pelo verify e a validade é agora + ttl.
func TestIssuedValueVerifiesAndExpiresAfterTTL(t *testing.T) {
	m := newTestManager(t, testSecret, false)
	c := issued(t, m, "maria")

	if id, ok := m.verify(c.Value); !ok || id != "maria" {
		t.Fatalf("verify(cookie emitido) = (%q, %v), esperado (maria, true)", id, ok)
	}

	exp, err := strconv.ParseInt(strings.Split(c.Value, ".")[1], 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	if want := fixedNow.Add(testTTL).Unix(); exp != want {
		t.Errorf("validade = %d, esperado %d (agora + ttl)", exp, want)
	}

	// Passado o ttl, o MESMO cookie deixa de valer.
	m.now = func() time.Time { return fixedNow.Add(testTTL) }
	if _, ok := m.verify(c.Value); ok {
		t.Error("o cookie deveria estar vencido depois do ttl")
	}
}

func TestIssueRejectsInvalidUserID(t *testing.T) {
	m := newTestManager(t, testSecret, false)
	for name, id := range map[string]string{
		"vazio":     "",
		"257 bytes": strings.Repeat("x", maxUserIDLen+1),
		"enorme":    strings.Repeat("x", 10000),
	} {
		t.Run(name, func(t *testing.T) {
			rec := httptest.NewRecorder()

			err := m.Issue(rec, id)

			if err == nil {
				t.Fatalf("Issue(%.20q) deveria recusar", id)
			}
			if len(rec.Result().Cookies()) != 0 {
				t.Error("com erro, nenhum cookie deveria ser enviado")
			}
		})
	}
}

func TestIssueAcceptsMaxLengthUserID(t *testing.T) {
	m := newTestManager(t, testSecret, false)
	id := strings.Repeat("x", maxUserIDLen)

	c := issued(t, m, id)

	if got, ok := m.verify(c.Value); !ok || got != id {
		t.Errorf("um id de %d bytes deveria ser aceito e voltar igual", maxUserIDLen)
	}
}

// ---------------------------------------------------------------- UserID(r)

func requestWithCookie(value string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.AddCookie(&http.Cookie{Name: cookieName, Value: value})
	return r
}

func TestUserIDFromRequest(t *testing.T) {
	m := newTestManager(t, testSecret, false)

	t.Run("cookie válido", func(t *testing.T) {
		id, ok := m.UserID(requestWithCookie(validValue(m, "maria")))
		if !ok || id != "maria" {
			t.Errorf("UserID = (%q, %v), esperado (maria, true)", id, ok)
		}
	})
	t.Run("sem cookie", func(t *testing.T) {
		if id, ok := m.UserID(httptest.NewRequest(http.MethodGet, "/", nil)); ok {
			t.Errorf("sem cookie, UserID aceitou %q", id)
		}
	})
	t.Run("cookie adulterado", func(t *testing.T) {
		if id, ok := m.UserID(requestWithCookie(validValue(m, "maria") + "x")); ok {
			t.Errorf("cookie adulterado aceito: %q", id)
		}
	})
	t.Run("cookie vencido", func(t *testing.T) {
		value := m.sign("maria", fixedNow.Add(-time.Second).Unix())
		if id, ok := m.UserID(requestWithCookie(value)); ok {
			t.Errorf("cookie vencido aceito: %q", id)
		}
	})
	// Só o cookie assinado diz quem é o usuário: query, header e cookie de outro
	// nome NÃO escolhem usuário.
	t.Run("query, header e outros cookies não escolhem o usuário", func(t *testing.T) {
		r := httptest.NewRequest(http.MethodGet, "/?user=maria&user_id=maria", nil)
		r.Header.Set("X-User-ID", "maria")
		r.Header.Set("Authorization", "Bearer maria")
		r.AddCookie(&http.Cookie{Name: "user", Value: "maria"})
		r.AddCookie(&http.Cookie{Name: "sgotify_state", Value: validValue(m, "maria")})

		if id, ok := m.UserID(r); ok {
			t.Errorf("algo além do cookie de sessão escolheu o usuário: %q", id)
		}
	})
	t.Run("dois cookies, dois usuários", func(t *testing.T) {
		a, _ := m.UserID(requestWithCookie(validValue(m, "ana")))
		b, _ := m.UserID(requestWithCookie(validValue(m, "bia")))
		if a != "ana" || b != "bia" {
			t.Errorf("usuários = (%q, %q), esperado (ana, bia)", a, b)
		}
	})
}

// ---------------------------------------------------------------- Clear

func TestClearExpiresTheSameCookieIssueCreates(t *testing.T) {
	for _, secure := range []bool{false, true} {
		t.Run("secure="+strconv.FormatBool(secure), func(t *testing.T) {
			m := newTestManager(t, testSecret, secure)
			created := issued(t, m, "maria")

			rec := httptest.NewRecorder()
			m.Clear(rec)
			cookies := rec.Result().Cookies()

			if len(cookies) != 1 {
				t.Fatalf("Clear deveria mandar 1 cookie, mandou %d", len(cookies))
			}
			c := cookies[0]
			// Mesmo nome e mesmo Path: senão o navegador trata como OUTRO cookie
			// e o original continua lá.
			if c.Name != created.Name || c.Path != created.Path {
				t.Errorf("Clear apaga (%q, %q), mas o Issue cria (%q, %q)", c.Name, c.Path, created.Name, created.Path)
			}
			if c.MaxAge >= 0 {
				t.Errorf("MaxAge = %d, deveria ser negativo (Max-Age=0 na rede)", c.MaxAge)
			}
			if c.Value != "" {
				t.Errorf("o cookie apagador não deveria carregar valor, veio %q", c.Value)
			}
			if c.HttpOnly != created.HttpOnly || c.SameSite != created.SameSite || c.Secure != created.Secure {
				t.Errorf("atributos diferentes do Issue: Clear=%+v Issue=%+v", c, created)
			}
		})
	}
}

// ---------------------------------------------------------------- contexto

func TestWithUserAndUserFrom(t *testing.T) {
	t.Run("contexto sem usuário", func(t *testing.T) {
		if id, ok := UserFrom(context.Background()); ok {
			t.Errorf("contexto vazio devolveu %q", id)
		}
	})
	t.Run("ida e volta", func(t *testing.T) {
		ctx := WithUser(context.Background(), "maria")
		if id, ok := UserFrom(ctx); !ok || id != "maria" {
			t.Errorf("UserFrom = (%q, %v), esperado (maria, true)", id, ok)
		}
	})
	t.Run("usuário vazio não conta como usuário", func(t *testing.T) {
		ctx := WithUser(context.Background(), "")
		if id, ok := UserFrom(ctx); ok {
			t.Errorf("usuário vazio foi tratado como logado: %q", id)
		}
	})
	// A chave é um tipo privado: uma string igual, vinda de fora do pacote, não
	// consegue ler nem escrever no mesmo lugar.
	t.Run("chave de string não colide", func(t *testing.T) {
		ctx := context.WithValue(context.Background(), "user", "intruso") //nolint:staticcheck
		if id, ok := UserFrom(ctx); ok {
			t.Errorf("uma chave de string forjou o usuário: %q", id)
		}
	})
}
