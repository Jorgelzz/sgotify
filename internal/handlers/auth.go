// ORDEM DE CRIAÇÃO: 4ª (Etapa 4: login e identidade), depois do json.go.
//
// POR QUE EXISTE:
//
//	É a ponta HTTP do login: /login manda a pessoa ao Spotify e /callback recebe
//	a volta, descobre QUEM ela é, guarda o token DELA e a manda de volta ao
//	front-end. Exceção consciente à regra das camadas: chama o pacote spotify
//	direto, sem service, porque o login é protocolo OAuth e não regra de negócio.
//
//	As respostas de erro daqui são TEXTO SIMPLES (e não JSON): quem chama é o
//	browser, no meio de um redirecionamento, não o JavaScript do front.
package handlers

import (
	"context"
	"crypto/subtle"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/jorgelzz/sgotify/internal/spotify"
)

// Interfaces declaradas AQUI, do lado de quem consome: o handler declara só o
// que usa do pacote spotify e do storage. Assim os testes usam fakes, e os
// tipos reais satisfazem as interfaces sozinhos.

type authAPI interface {
	AuthURL(state, challenge string) string
	ExchangeCode(ctx context.Context, code, verifier string) (spotify.Token, error)
}

type identityAPI interface {
	UserID(ctx context.Context, accessToken string) (string, error)
}

type tokenSaver interface {
	Save(ctx context.Context, userID string, t spotify.Token) error
}

// sessionClearer é o que o logout precisa da sessão: mandar o navegador apagar o
// cookie. Interface separada da do login: cada handler declara SÓ o que usa.
type sessionClearer interface {
	Clear(w http.ResponseWriter)
}

// sessionIssuer é o que o login precisa da sessão: dar ao browser o cookie que
// diz QUEM ele é. O *session.Manager satisfaz sozinho.
type sessionIssuer interface {
	Issue(w http.ResponseWriter, userID string) error
}

const (
	stateCookie    = "sgotify_state"
	verifierCookie = "sgotify_verifier"

	// Os cookies do login só interessam ao /callback, então só viajam para lá.
	loginCookiePath = "/callback"
	loginCookieTTL  = 10 * time.Minute
)

// AuthHandler reúne o /login e o /callback. Não guarda estado de login em
// memória: o state e o verifier ficam em cookies do próprio browser. Assim,
// reiniciar o servidor no meio de um login não quebra nada, e o state fica
// amarrado ao browser que iniciou o login.
type AuthHandler struct {
	auth        authAPI
	identity    identityAPI
	tokens      tokenSaver
	sessions    sessionIssuer
	frontendURL string // destino FIXO do fim do login: nunca vem do browser
	secure      bool   // atributo Secure dos cookies (cfg.SecureCookies)

	// Sorteios. São campos só para o teste simular falha; em produção são as
	// funções do pacote spotify (crypto/rand).
	newVerifier func() (string, error)
	newState    func() (string, error)
}

// NewAuthHandler monta o handler. frontendURL é para onde o browser vai quando o
// login termina; secure vem de cfg.SecureCookies (e vale para os cookies do
// login; o do cookie de sessão é decidido pelo próprio sessions).
func NewAuthHandler(auth authAPI, identity identityAPI, tokens tokenSaver, sessions sessionIssuer, frontendURL string, secure bool) *AuthHandler {
	return &AuthHandler{
		auth:        auth,
		identity:    identity,
		tokens:      tokens,
		sessions:    sessions,
		frontendURL: frontendURL,
		secure:      secure,
		newVerifier: spotify.NewVerifier,
		newState:    spotify.NewState,
	}
}

// Login inicia o OAuth: sorteia o verifier (segredo do PKCE) e o state
// (anti-CSRF), guarda os dois em cookies e manda o browser (302) para a tela de
// login do Spotify, levando só o state e o CHALLENGE (o hash do verifier). O
// verifier em si nunca sai do browser até a troca do code.
func (h *AuthHandler) Login(w http.ResponseWriter, r *http.Request) {
	verifier, err := h.newVerifier()
	if err != nil {
		plainError(w, http.StatusInternalServerError, "internal error", err)
		return
	}
	state, err := h.newState()
	if err != nil {
		plainError(w, http.StatusInternalServerError, "internal error", err)
		return
	}

	h.setLoginCookie(w, stateCookie, state)
	h.setLoginCookie(w, verifierCookie, verifier)
	http.Redirect(w, r, h.auth.AuthURL(state, spotify.ChallengeFor(verifier)), http.StatusFound)
}

// Callback recebe a volta do Spotify (?code=...&state=...), nesta ordem:
//
//  1. lê os cookies do login e os APAGA já, antes de qualquer verificação: valem
//     para UMA tentativa só (o /callback repetido, sem cookies, é recusado);
//  2. ?error= (a pessoa cancelou no Spotify) → 400;
//  3. cookies ausentes → 400;
//  4. o state da URL tem que ser igual ao do cookie (comparação em tempo
//     constante) → senão 400: é a defesa contra CSRF no login;
//  5. exige o code → 400;
//  6. troca code+verifier por token → 502 se falhar;
//  7. pergunta ao Spotify QUEM é a conta dona do token (o id vem do Spotify,
//     nunca do browser) → 502 se falhar ou vier vazio;
//  8. grava o token EM NOME desse id → 500 se falhar;
//  9. emite o cookie de sessão desse mesmo id → 500 se falhar;
//  10. redireciona (302) para o FRONTEND_URL, que vem da configuração.
//
// A identidade (7) vem ANTES de gravar (8): um token nunca é guardado sem dono.
// O token (8) vem ANTES da sessão (9): ninguém fica "logado" sem token guardado.
// A sessão só nasce no caminho feliz; nenhuma rejeição acima emite cookie.
func (h *AuthHandler) Callback(w http.ResponseWriter, r *http.Request) {
	stateFromCookie := readCookie(r, stateCookie)
	verifier := readCookie(r, verifierCookie)
	h.clearLoginCookie(w, stateCookie)
	h.clearLoginCookie(w, verifierCookie)

	q := r.URL.Query()
	if q.Get("error") != "" {
		plainError(w, http.StatusBadRequest, "login was not completed", nil)
		return
	}
	if stateFromCookie == "" || verifier == "" {
		plainError(w, http.StatusBadRequest, "login session expired, start again at /login", nil)
		return
	}
	if subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(stateFromCookie)) != 1 {
		plainError(w, http.StatusBadRequest, "invalid login state, start again at /login", nil)
		return
	}
	code := q.Get("code")
	if code == "" {
		plainError(w, http.StatusBadRequest, "missing authorization code", nil)
		return
	}

	token, err := h.auth.ExchangeCode(r.Context(), code, verifier)
	if err != nil {
		plainError(w, http.StatusBadGateway, "could not complete the login with Spotify", err)
		return
	}
	userID, err := h.identity.UserID(r.Context(), token.AccessToken)
	if err != nil {
		plainError(w, http.StatusBadGateway, "could not identify the Spotify account", err)
		return
	}
	if userID == "" { // defesa em profundidade: um usuário sem dono nunca entra
		// O UserID já recusa id vazio; chegar aqui é uma anomalia, e vai ao log.
		plainError(w, http.StatusBadGateway, "could not identify the Spotify account", errors.New("o Spotify devolveu um id de conta vazio"))
		return
	}
	if err := h.tokens.Save(r.Context(), userID, token); err != nil {
		plainError(w, http.StatusInternalServerError, "internal error", err)
		return
	}

	// O id da sessão é o MESMO que o Spotify devolveu no passo 7: nunca algo que
	// o browser mandou.
	if err := h.sessions.Issue(w, userID); err != nil {
		plainError(w, http.StatusInternalServerError, "internal error", err)
		return
	}

	http.Redirect(w, r, h.frontendURL, http.StatusFound)
}

// NewLogoutHandler devolve o handler do POST /logout: manda o navegador apagar o
// cookie de sessão e responde 204, sem corpo.
//
// Não lê o cookie que veio: sem cookie, adulterado ou vencido, o resultado é o
// mesmo (é nesses casos que se quer limpar o navegador), e repetir dá o mesmo
// resultado (idempotente). Quem garante o "só POST" é a tabela de rotas do server.
//
// LIMITE HONESTO: a sessão não tem estado no servidor, então o logout apaga só a
// cópia DAQUELE navegador. Não revoga um cookie roubado (vale até vencer) e não
// toca nos tokens do Spotify (o coletor continua).
func NewLogoutHandler(sessions sessionClearer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sessions.Clear(w)
		w.WriteHeader(http.StatusNoContent)
	}
}

// setLoginCookie grava um cookie do login (state ou verifier).
func (h *AuthHandler) setLoginCookie(w http.ResponseWriter, name, value string) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     loginCookiePath,
		MaxAge:   int(loginCookieTTL.Seconds()),
		HttpOnly: true,
		// Lax (e não Strict): o Spotify devolve o browser vindo de OUTRO site, e um
		// cookie Strict não viajaria nessa volta.
		SameSite: http.SameSiteLaxMode,
		Secure:   h.secure,
	})
}

// clearLoginCookie apaga um cookie do login. Precisa do MESMO nome e Path com que
// foi criado, senão o browser trata como outro cookie e o original continua lá.
func (h *AuthHandler) clearLoginCookie(w http.ResponseWriter, name string) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    "",
		Path:     loginCookiePath,
		MaxAge:   -1, // o http.SetCookie traduz para Max-Age=0 + Expires no passado
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   h.secure,
	})
}

// readCookie devolve o valor do cookie, ou "" se ele não existe.
func readCookie(r *http.Request, name string) string {
	c, err := r.Cookie(name)
	if err != nil {
		return ""
	}
	return c.Value
}

// plainError responde em TEXTO SIMPLES com uma mensagem fixa e segura. O erro
// real (se houver) vai só para o log, nunca para quem chamou.
func plainError(w http.ResponseWriter, status int, msg string, err error) {
	if err != nil {
		log.Printf("handlers: %s: %v", msg, err)
	}
	http.Error(w, msg, status)
}
