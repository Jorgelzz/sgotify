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
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/url"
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

// Auth fala o OAuth com o Spotify: monta a URL de login e (nos próximos passos)
// troca o code por token. Cada campo é guardado uma vez, na criação, e só lido
// depois. O endereço da tela de login é um CAMPO (e não só a constante) para o
// teste poder apontá-lo para outro lugar quando for preciso.
type Auth struct {
	clientID     string
	redirectURI  string // idêntico ao cadastrado no dashboard do Spotify
	authorizeURL string
}

// NewAuth cria o Auth com os endereços reais do Spotify.
func NewAuth(clientID, redirectURI string) *Auth {
	return &Auth{
		clientID:     clientID,
		redirectURI:  redirectURI,
		authorizeURL: defaultAuthorizeURL,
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
