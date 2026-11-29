// ORDEM DE CRIAÇÃO: 5ª (Etapa 5: sessão).
//
// POR QUE EXISTE:
//
//	É a "prova de identidade" das chamadas a /api/*: depois do login, o navegador
//	recebe um cookie ASSINADO que diz QUEM ele é. Não há tabela de sessões nem
//	estado no servidor: quem valida só precisa do segredo.
//
// O COOKIE:
//
//	<usuário>.<validade>.<assinatura>
//
//	usuário    = ID do Spotify em base64url (assim um "." dentro do ID não confunde
//	             o separador)
//	validade   = segundos Unix em que a sessão acaba
//	assinatura = HMAC-SHA256 de "<usuário>.<validade>" (os dois primeiros pedaços,
//	             COMO aparecem) em base64url
//
//	Assinar o usuário E a validade é o que impede trocar o dono ou esticar a sessão.
//	Atenção: assinado NÃO é criptografado. Qualquer um pode LER o ID dentro do
//	cookie; ninguém consegue ALTERAR sem o segredo.
package session

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	cookieName   = "sgotify_session"
	minSecretLen = 32  // bytes
	maxUserIDLen = 256 // bytes
)

// b64 é o base64url SEM padding e ESTRITO: só a escrita canônica é aceita. No modo
// frouxo, os bits sobrando do último caractere são ignorados, e existiriam várias
// assinaturas "diferentes" para os mesmos bytes.
var b64 = base64.RawURLEncoding.Strict()

// Manager emite e valida cookies de sessão. Todos os campos são fixados na
// criação; o Manager é seguro para uso concorrente (só lê).
type Manager struct {
	secret []byte
	ttl    time.Duration
	secure bool
	// now existe para o teste congelar o relógio.
	now func() time.Time
}

// New cria o Manager. Recusa configuração fraca na PARTIDA: segredo curto (chave
// fácil de adivinhar) ou ttl que não é positivo. A mensagem NUNCA repete o segredo.
func New(secret []byte, ttl time.Duration, secure bool) (*Manager, error) {
	if len(secret) < minSecretLen {
		return nil, fmt.Errorf("session: o segredo precisa ter ao menos %d bytes (tem %d)", minSecretLen, len(secret))
	}
	if ttl <= 0 {
		return nil, errors.New("session: o ttl precisa ser positivo")
	}
	return &Manager{
		// Cópia: quem chamou pode mexer no próprio slice depois.
		secret: append([]byte(nil), secret...),
		ttl:    ttl,
		secure: secure,
		now:    time.Now,
	}, nil
}

// sum calcula o HMAC-SHA256 do payload com o segredo.
func (m *Manager) sum(payload string) []byte {
	mac := hmac.New(sha256.New, m.secret)
	mac.Write([]byte(payload))
	return mac.Sum(nil)
}

// sign monta o valor do cookie. É PURA: não lê relógio nem muda estado, o que a
// deixa fácil de testar.
func (m *Manager) sign(userID string, expires int64) string {
	payload := b64.EncodeToString([]byte(userID)) + "." + strconv.FormatInt(expires, 10)
	return payload + "." + b64.EncodeToString(m.sum(payload))
}

// verify valida o valor de um cookie e devolve o usuário. Entrada ruim devolve
// ("", false); nunca entra em pânico.
//
// A ORDEM importa: primeiro a assinatura, e SÓ DEPOIS lemos a validade e o
// usuário. Assim nada vindo de um cookie forjado é interpretado.
func (m *Manager) verify(value string) (string, bool) {
	parts := strings.Split(value, ".")
	if len(parts) != 3 {
		return "", false
	}
	for _, p := range parts {
		if p == "" {
			return "", false
		}
	}

	got, err := b64.DecodeString(parts[2])
	if err != nil {
		return "", false
	}
	// Compara com o HMAC RECALCULADO (nunca com o segredo) e em tempo constante
	// (hmac.Equal): um == vazaria, pelo tempo de resposta, quantos bytes batem.
	if !hmac.Equal(got, m.sum(parts[0]+"."+parts[1])) {
		return "", false
	}

	expires, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return "", false
	}
	// Tem que estar no futuro: exatamente na validade já está vencido.
	if expires <= m.now().Unix() {
		return "", false
	}

	user, err := b64.DecodeString(parts[0])
	if err != nil || len(user) == 0 {
		return "", false
	}
	return string(user), true
}

// Issue manda o cookie de sessão para o navegador.
func (m *Manager) Issue(w http.ResponseWriter, userID string) error {
	if userID == "" {
		return errors.New("session: o usuário da sessão não pode ser vazio")
	}
	if len(userID) > maxUserIDLen {
		return fmt.Errorf("session: o usuário da sessão passa de %d bytes", maxUserIDLen)
	}

	expires := m.now().Add(m.ttl).Unix()
	http.SetCookie(w, m.cookie(m.sign(userID, expires), int(m.ttl.Seconds())))
	return nil
}

// Clear apaga o cookie no navegador. Precisa do MESMO nome e do MESMO Path do
// Issue (e dos mesmos atributos): se não baterem, o navegador trata como OUTRO
// cookie e o original continua lá. Por isso os dois usam o m.cookie.
func (m *Manager) Clear(w http.ResponseWriter) {
	// MaxAge negativo: o http.SetCookie manda "Max-Age=0", que manda apagar.
	http.SetCookie(w, m.cookie("", -1))
}

// cookie é o ÚNICO lugar que define os atributos do cookie de sessão.
func (m *Manager) cookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     cookieName,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true, // JavaScript não lê (limita o estrago de um XSS)
		Secure:   m.secure,
		SameSite: http.SameSiteLaxMode,
	}
}

// UserID devolve o usuário dono da requisição, lendo SÓ o cookie de sessão.
// Query string, cabeçalhos e outros cookies jamais escolhem o usuário.
func (m *Manager) UserID(r *http.Request) (string, bool) {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return "", false
	}
	return m.verify(c.Value)
}

// ctxKey é um tipo PRIVADO: nenhum outro pacote consegue criar uma chave igual,
// então ninguém grava nem lê esse valor do contexto sem passar por aqui.
type ctxKey struct{}

// WithUser devolve um contexto que carrega o usuário autenticado.
func WithUser(ctx context.Context, userID string) context.Context {
	return context.WithValue(ctx, ctxKey{}, userID)
}

// UserFrom lê o usuário do contexto. Um usuário vazio NÃO conta como logado.
func UserFrom(ctx context.Context) (string, bool) {
	id, ok := ctx.Value(ctxKey{}).(string)
	if !ok || id == "" {
		return "", false
	}
	return id, true
}
