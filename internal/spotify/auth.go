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
