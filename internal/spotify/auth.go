// ORDEM DE CRIAÇÃO: 2ª (Etapa 2: OAuth e PKCE), depois do token.go.
//
// POR QUE EXISTE:
//
//	É o protocolo OAuth 2.0 com PKCE: o jeito de uma pessoa "entrar com o
//	Spotify" SEM o programa guardar nenhum segredo fixo (client secret). O PKCE
//	troca esse segredo por um valor sorteado a cada login (o verifier), que só
//	quem iniciou o login conhece.
package spotify

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// NewVerifier sorteia o "code verifier" do PKCE: 32 bytes aleatórios em base64url
// (43 caracteres, o mínimo que o RFC 7636 aceita). Fica guardado no servidor
// durante o login e só é revelado ao Spotify na troca do code por token.
func NewVerifier() (string, error) {
	return randomString(32)
}

// ChallengeFor calcula o "code challenge" (método S256) de um verifier: o
// SHA-256 dele em base64url SEM padding. É o challenge que vai na URL de login;
// o Spotify guarda, e depois confere se o verifier enviado na troca gera o mesmo.
// Assim, quem roubar o code no caminho não consegue trocá-lo por token.
func ChallengeFor(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// NewState sorteia o valor "state" que protege o login contra CSRF: 16 bytes
// aleatórios em base64url. O /callback só aceita a resposta do Spotify se o
// state que voltou for o mesmo que enviamos.
func NewState() (string, error) {
	return randomString(16)
}

// randomString devolve n bytes aleatórios, codificados em base64url sem padding
// (só letras, dígitos, "-" e "_": seguro para URL). Usa crypto/rand, o gerador
// criptográfico do sistema: o math/rand seria PREVISÍVEL e quebraria a
// segurança tanto do verifier quanto do state.
func randomString(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("sorteando %d bytes: %w", n, err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// ------------------------------------------------------------- URL de login

// Endereço da tela de login do Spotify, onde o usuário autoriza o app.
const defaultAuthorizeURL = "https://accounts.spotify.com/authorize"

// authScopes são as permissões pedidas ao usuário, separadas por espaço (o
// formato do OAuth). São só as 3 que o sistema usa:
//   - user-read-currently-playing: o que está tocando agora;
//   - user-read-recently-played: o histórico que o coletor copia;
//   - user-top-read: as músicas mais ouvidas.
const authScopes = "user-read-currently-playing user-read-recently-played user-top-read"

// Endereço onde o code (e depois o refresh token) é trocado por um token.
const defaultTokenURL = "https://accounts.spotify.com/api/token"

// Tempo máximo de UMA chamada ao Spotify. O http.Client padrão do Go não tem
// limite nenhum: um servidor que não responde travaria a goroutine para sempre.
const defaultHTTPTimeout = 10 * time.Second

// ErrInvalidGrant diz que o Spotify recusou a "concessão" (o code ou o refresh
// token) com o erro "invalid_grant". No refresh, o caso típico é a pessoa ter
// REMOVIDO o acesso do app na conta dela: o refresh token nunca mais vale e só um
// novo login resolve. É um erro à parte (errors.Is) porque pede essa ação, ao
// contrário de uma falha passageira (rede, 503).
var ErrInvalidGrant = errors.New("concessão inválida ou revogada")

// Auth fala o OAuth com o Spotify: monta a URL de login, troca o code por token
// e renova o token. Cada campo é guardado uma vez, na criação, e só lido depois.
//
// Os endereços e o relógio são CAMPOS (e não só constantes e time.Now) para o
// teste poder apontá-los para um servidor falso e para uma hora fixa.
type Auth struct {
	clientID     string
	redirectURI  string // idêntico ao cadastrado no dashboard do Spotify
	authorizeURL string // tela de login
	tokenURL     string // troca de code e refresh
	httpClient   *http.Client
	now          func() time.Time
}

// NewAuth cria o Auth com os endereços reais do Spotify, o relógio real e um
// http.Client com Timeout.
func NewAuth(clientID, redirectURI string) *Auth {
	return &Auth{
		clientID:     clientID,
		redirectURI:  redirectURI,
		authorizeURL: defaultAuthorizeURL,
		tokenURL:     defaultTokenURL,
		httpClient:   &http.Client{Timeout: defaultHTTPTimeout},
		now:          time.Now,
	}
}

// AuthURL monta a URL para onde o browser do usuário é mandado no login. Leva o
// state (anti-CSRF) e o challenge (PKCE) gerados para ESTE login.
//
// A query é montada com url.Values e NÃO com concatenação de texto: o
// Encode() faz o escape certo de cada valor (espaço, &, =, ?, #...). Com
// concatenação, um valor com "&" criaria parâmetros novos na URL.
func (a *Auth) AuthURL(state, challenge string) string {
	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", a.clientID)
	q.Set("redirect_uri", a.redirectURI)
	q.Set("scope", authScopes)
	q.Set("state", state)
	q.Set("code_challenge_method", "S256")
	q.Set("code_challenge", challenge)
	return a.authorizeURL + "?" + q.Encode()
}

// -------------------------------------------------- troca de code e refresh

// ExchangeCode troca o code (recebido no /callback) por um Token. O verifier é o
// MESMO sorteado no início do login: é ele que prova ao Spotify que quem troca é
// quem começou o login. Não há client_secret: o PKCE o dispensa.
//
// Devolve erro se a resposta não trouxer um token completo; sem refresh token,
// o usuário teria que fazer login de novo a cada hora.
func (a *Auth) ExchangeCode(ctx context.Context, code, verifier string) (Token, error) {
	resp, err := a.requestToken(ctx, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {a.redirectURI},
		"client_id":     {a.clientID},
		"code_verifier": {verifier},
	})
	if err != nil {
		return Token{}, fmt.Errorf("trocando o code por token: %w", err)
	}
	if resp.RefreshToken == "" {
		return Token{}, errors.New("trocando o code por token: a resposta não trouxe refresh_token")
	}
	return a.newToken(resp, resp.RefreshToken), nil
}

// Refresh pede um access token novo usando o refresh token guardado.
//
// ATENÇÃO: a resposta pode NÃO trazer um refresh token novo (o Spotify costuma
// omiti-lo). Nesse caso o antigo continua valendo e é MANTIDO no Token devolvido;
// sem isso, o usuário perderia a sessão na primeira renovação.
func (a *Auth) Refresh(ctx context.Context, refreshToken string) (Token, error) {
	resp, err := a.requestToken(ctx, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshToken},
		"client_id":     {a.clientID},
	})
	if err != nil {
		return Token{}, fmt.Errorf("renovando o token: %w", err)
	}
	if resp.RefreshToken != "" {
		refreshToken = resp.RefreshToken // o Spotify mandou um novo: usamos o novo
	}
	return a.newToken(resp, refreshToken), nil
}

// tokenResponse é só a parte da resposta do endpoint de token que usamos.
type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"` // segundos até o access token vencer
}

// newToken monta o Token a partir da resposta: expires_in ("daqui a quanto
// tempo") vira ExpiresAt (um instante), contado a partir de "agora".
func (a *Auth) newToken(resp tokenResponse, refreshToken string) Token {
	return Token{
		AccessToken:  resp.AccessToken,
		RefreshToken: refreshToken,
		ExpiresAt:    a.now().Add(time.Duration(resp.ExpiresIn) * time.Second),
	}
}

// requestToken faz o POST (formulário) ao endpoint de token e devolve a resposta
// já validada (tem access_token e expires_in positivo). Serve às duas operações.
//
// As mensagens de erro NUNCA carregam o corpo da resposta nem tokens: vão parar
// em log. Só o status e, quando o Spotify manda, o curto código de erro dele
// (como "invalid_grant").
func (a *Auth) requestToken(ctx context.Context, form url.Values) (tokenResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return tokenResponse{}, fmt.Errorf("montando a requisição: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := a.httpClient.Do(req)
	if err != nil {
		return tokenResponse{}, fmt.Errorf("chamando o Spotify: %w", err)
	}
	defer resp.Body.Close() // sempre fechar o corpo, senão a conexão vaza

	// Lê no máximo 1 MiB: uma resposta enorme não pode encher a memória.
	body := io.LimitReader(resp.Body, 1<<20)

	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
		}
		if json.NewDecoder(body).Decode(&e) == nil && e.Error != "" && len(e.Error) <= 50 {
			if e.Error == "invalid_grant" {
				return tokenResponse{}, fmt.Errorf("o Spotify respondeu status %d (%s): %w", resp.StatusCode, e.Error, ErrInvalidGrant)
			}
			return tokenResponse{}, fmt.Errorf("o Spotify respondeu status %d (%s)", resp.StatusCode, e.Error)
		}
		return tokenResponse{}, fmt.Errorf("o Spotify respondeu status %d", resp.StatusCode)
	}

	var tr tokenResponse
	if err := json.NewDecoder(body).Decode(&tr); err != nil {
		// O erro do decoder pode citar pedaços do JSON, então não é repassado.
		return tokenResponse{}, errors.New("resposta do Spotify não é um JSON válido")
	}
	if tr.AccessToken == "" {
		return tokenResponse{}, errors.New("a resposta não trouxe access_token")
	}
	if tr.ExpiresIn <= 0 {
		return tokenResponse{}, fmt.Errorf("a resposta trouxe expires_in inválido (%d)", tr.ExpiresIn)
	}
	return tr, nil
}
