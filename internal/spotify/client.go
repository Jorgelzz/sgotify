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
	"time"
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

// refreshTimeout é o prazo da renovação do token (a chamada ao Spotify + a
// gravação no banco). A renovação roda SOLTA do ctx de quem pediu (veja
// accessToken), então precisa de um prazo próprio, senão poderia travar para sempre.
const refreshTimeout = 15 * time.Second

// refresher é o que o Client precisa do login: trocar um refresh token por um
// token novo. O *Auth satisfaz sozinho; o teste usa um falso.
type refresher interface {
	Refresh(ctx context.Context, refreshToken string) (Token, error)
}

// Client fala com a API do Spotify (não com o login: isso é o Auth), COMO cada
// usuário: busca o token DA PESSOA no banco e o renova sozinho quando vence.
type Client struct {
	baseURL    string
	httpClient *http.Client

	auth   refresher
	tokens TokenStore
	locks  userLocks // um cadeado por usuário (veja userlock.go)
	// now existe para o teste congelar o relógio.
	now func() time.Time
}

// NewClient cria o Client com o endereço real do Spotify e um http.Client com
// Timeout (o padrão do Go não tem limite de tempo). auth renova tokens e tokens
// os guarda, um por usuário. O UserID (o /me do login) não usa nenhum dos dois.
func NewClient(auth refresher, tokens TokenStore) *Client {
	return &Client{
		baseURL:    defaultAPIBaseURL,
		httpClient: &http.Client{Timeout: defaultHTTPTimeout},
		auth:       auth,
		tokens:     tokens,
		now:        time.Now,
	}
}

// accessToken devolve um access token VÁLIDO do usuário, renovando se preciso.
//
//  1. Lê o token do usuário. Se ainda vale, devolve (o caminho comum: sem cadeado,
//     sem chamar o Spotify). Sem token guardado: ErrNoToken.
//  2. Vencido (ou perto de vencer): espera a vez DESTE usuário (userLocks).
//  3. Já com a vez, RELÊ o token: outro pedido pode ter acabado de renovar, e sem
//     essa releitura renovaríamos duas vezes (o segundo refresh poderia até
//     invalidar o token que o primeiro acabou de gravar).
//  4. Renova, grava na linha DESTE usuário e devolve.
//
// A renovação roda solta do ctx de quem pediu: se esse pedido for cancelado no
// meio, abandonar a renovação poderia perder um refresh token novo que o Spotify
// já emitiu. O prazo dela é o refreshTimeout. Quem só ESPERA na fila, ao
// contrário, desiste quando o ctx acaba.
//
// Se o Spotify recusa o refresh token (invalid_grant: a pessoa removeu o acesso),
// o erro é ErrNoToken (precisa entrar de novo) e preserva a causa. Os erros nunca
// carregam tokens.
func (c *Client) accessToken(ctx context.Context, userID string) (string, error) {
	if userID == "" {
		return "", errors.New("usuário vazio")
	}
	if c.tokens == nil || c.auth == nil {
		return "", errors.New("o Client não foi montado com TokenStore e renovador")
	}

	tok, err := c.tokens.Load(ctx, userID)
	if err != nil {
		return "", fmt.Errorf("lendo o token do usuário: %w", err)
	}
	if !tok.expiredAt(c.now()) {
		return tok.AccessToken, nil
	}

	unlock, err := c.locks.lock(ctx, userID)
	if err != nil {
		return "", fmt.Errorf("esperando a vez de renovar o token: %w", err)
	}
	defer unlock()

	tok, err = c.tokens.Load(ctx, userID)
	if err != nil {
		return "", fmt.Errorf("lendo o token do usuário: %w", err)
	}
	if !tok.expiredAt(c.now()) {
		return tok.AccessToken, nil // outro pedido renovou enquanto esperávamos
	}
	if tok.RefreshToken == "" {
		return "", fmt.Errorf("%w (não há refresh token guardado)", ErrNoToken)
	}

	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), refreshTimeout)
	defer cancel()

	fresh, err := c.auth.Refresh(rctx, tok.RefreshToken)
	if err != nil {
		if errors.Is(err, ErrInvalidGrant) {
			return "", fmt.Errorf("%w (o Spotify recusou o refresh token, a pessoa precisa entrar de novo: %w)", ErrNoToken, err)
		}
		return "", fmt.Errorf("renovando o token do usuário: %w", err)
	}
	if err := c.tokens.Save(rctx, userID, fresh); err != nil {
		return "", fmt.Errorf("guardando o token renovado: %w", err)
	}
	return fresh.AccessToken, nil
}

// get faz um GET na API COMO o usuário: pega o token dele (renovando se preciso) e
// DELEGA a chamada para o getWithToken. Mesmas regras: 204 → found=false sem erro;
// status de erro → *APIError.
func (c *Client) get(ctx context.Context, userID, path string, query url.Values, out any) (found bool, err error) {
	token, err := c.accessToken(ctx, userID)
	if err != nil {
		return false, err
	}
	return c.getWithToken(ctx, token, path, query, out)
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
