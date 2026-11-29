// ORDEM DE CRIAÇÃO: 4ª (Etapa 4: login e identidade), versão MÍNIMA do client.
//
// POR QUE EXISTE:
//
//	O /callback precisa perguntar ao Spotify "quem é esta pessoa?" (GET /v1/me)
//	com um token que AINDA NÃO está no banco. Por isso o núcleo do client é uma
//	função que recebe o token pronto (getWithToken). Na etapa 7 ele ganha o
//	"get", que busca o token do usuário no banco e DELEGA para esta função:
//	nunca o contrário.
package spotify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

const (
	// defaultAPIBaseURL é o endereço da API do Spotify. É um CAMPO do Client (baseURL)
	// para o teste poder apontá-lo para um servidor falso.
	defaultAPIBaseURL = "https://api.spotify.com/v1"

	// maxResponseBytes limita quanto lemos de uma resposta: um servidor
	// defeituoso não pode encher a memória.
	maxResponseBytes = 1 << 20 // 1 MiB

	// maxErrorMessage limita a mensagem de erro do Spotify que guardamos (ela vai
	// para o log).
	maxErrorMessage = 200
)

// Client fala com a API do Spotify (não com o login: isso é o Auth).
type Client struct {
	baseURL    string
	httpClient *http.Client
}

// NewClient cria o Client com o endereço real do Spotify e um http.Client com
// Timeout (o padrão do Go não tem limite de tempo).
func NewClient() *Client {
	return &Client{
		baseURL:    defaultAPIBaseURL,
		httpClient: &http.Client{Timeout: defaultHTTPTimeout},
	}
}

// APIError é o erro devolvido quando o Spotify RESPONDE com status de erro.
//
// É um tipo próprio (e não só texto) para quem chama olhar o status com
// errors.As: 401 → o token não vale, 403 → sem permissão, 429 → esperar...
// Por isso ninguém deve "embrulhar" este erro num texto que esconda o tipo; use
// %w, que preserva.
type APIError struct {
	Status  int    // status HTTP da resposta
	Message string // mensagem do Spotify (curta); vazia se ele não mandou uma
}

// Error mostra o status e, se houver, a mensagem do Spotify. Vai para o log:
// é o que revela, por exemplo, "User not registered in the Developer Dashboard".
func (e *APIError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("o Spotify respondeu status %d", e.Status)
	}
	return fmt.Sprintf("o Spotify respondeu status %d: %s", e.Status, e.Message)
}

// getWithToken faz um GET na API com o token que RECEBE como parâmetro e
// decodifica a resposta JSON em out.
//
//   - 204 (sem conteúdo): devolve found=false e erro nil; o out fica intacto.
//     Não é erro: é, por exemplo, "nenhuma música tocando agora".
//   - status fora de 2xx: devolve um *APIError.
//   - sucesso: decodifica em out e devolve found=true.
//
// O token vai só no cabeçalho Authorization, nunca na URL (URLs vão para logs),
// e nunca aparece nas mensagens de erro.
func (c *Client) getWithToken(ctx context.Context, token, path string, query url.Values, out any) (found bool, err error) {
	if token == "" {
		return false, errors.New("access token vazio")
	}

	target := c.baseURL + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return false, fmt.Errorf("montando a requisição: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return false, fmt.Errorf("chamando o Spotify: %w", err)
	}
	defer resp.Body.Close() // sempre fechar o corpo, senão a conexão vaza

	body := io.LimitReader(resp.Body, maxResponseBytes)

	if resp.StatusCode == http.StatusNoContent {
		return false, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return false, newAPIError(resp.StatusCode, body)
	}

	if err := json.NewDecoder(body).Decode(out); err != nil {
		// O erro do decoder pode citar pedaços do JSON: não é repassado.
		return false, errors.New("resposta do Spotify não é um JSON válido")
	}
	return true, nil
}

// newAPIError monta o *APIError a partir do corpo de erro do Spotify, que tem o
// formato {"error":{"status":403,"message":"..."}}. Se o corpo não for assim
// (HTML de um proxy, por exemplo), fica só o status.
func newAPIError(status int, body io.Reader) *APIError {
	var parsed struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	msg := ""
	if json.NewDecoder(body).Decode(&parsed) == nil {
		msg = strings.TrimSpace(parsed.Error.Message)
	}
	if len(msg) > maxErrorMessage {
		msg = msg[:maxErrorMessage]
	}
	return &APIError{Status: status, Message: msg}
}
