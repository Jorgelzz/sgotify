// ORDEM DE CRIAÇÃO: 5ª (Etapa 5: RequireSession) e 6ª (Etapa 6: SecurityHeaders,
// CORS e Logger).
//
// POR QUE EXISTE:
//
//	Reúne os MIDDLEWARES do servidor. O RequireSession é a ÚNICA PORTA pela qual o
//	usuário entra no sistema: tudo que vem depois (handlers, service, banco)
//	confia no usuário que ELE colocou no context. Se a porta deixar passar alguém
//	sem sessão válida, os dados de uma pessoa ficam abertos a qualquer um.
//	SecurityHeaders, CORS e Logger são as camadas globais (valem para todas as
//	rotas, montadas em server.New).
//
// PADRÃO A APRENDER:
//
//	func(http.Handler) http.Handler é a forma de TODO middleware em Go: recebe o
//	próximo handler e devolve um handler que decide se chama (ou não) o próximo.
package server

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jorgelzz/sgotify/internal/session"
)

// ============================================================ RequireSession

// sessionChecker é o que o middleware precisa saber da sessão: "de quem é esta
// requisição?". Interface declarada AQUI, por quem consome; o *session.Manager a
// satisfaz sozinho, e o teste usa um brinquedo.
type sessionChecker interface {
	UserID(r *http.Request) (string, bool)
}

// Garante, em tempo de compilação, que o Manager de verdade serve.
var _ sessionChecker = (*session.Manager)(nil)

// unauthorizedBody é o corpo do 401. É IGUAL para "sem cookie", "adulterado" e
// "vencido": quem ataca não descobre o que errou. O login_url diz ao front onde
// mandar a pessoa entrar.
const unauthorizedBody = `{"error":"authentication required","login_url":"/login"}` + "\n"

// RequireSession devolve o middleware que exige sessão válida.
//   - sem usuário → 401 e o próximo handler NÃO roda;
//   - com usuário → o próximo roda, com o usuário no context (session.UserFrom).
//
// Entra em pânico se sessions for nil: é erro de programação, e é melhor estourar
// na montagem do servidor do que no meio de uma requisição.
func RequireSession(sessions sessionChecker) func(http.Handler) http.Handler {
	if sessions == nil {
		panic("server: RequireSession precisa de um verificador de sessão")
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// O usuário vem SÓ do cookie assinado. Query string, cabeçalhos e outros
			// cookies não participam. Usuário vazio nunca conta como logado.
			id, ok := sessions.UserID(r)
			if !ok || id == "" {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				w.Write([]byte(unauthorizedBody))
				return
			}
			// r.Context() (e não um context novo): o que já estava lá continua.
			next.ServeHTTP(w, r.WithContext(session.WithUser(r.Context(), id)))
		})
	}
}

// ============================================================ SecurityHeaders

// SecurityHeaders põe em TODA resposta:
//   - X-Content-Type-Options: nosniff: o navegador não "adivinha" o tipo do
//     conteúdo (uma resposta JSON nunca é tratada como página/script);
//   - Cache-Control: no-store: os dados são pessoais e dinâmicos, nem o navegador
//     nem um intermediário devem guardá-los.
//
// Em TODA resposta (401, 404, 405 e o preflight também), e não só nas de /api/*,
// para não depender de lembrar rota por rota. Os cabeçalhos são postos ANTES de
// chamar o próximo: depois do WriteHeader seriam ignorados.
func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// ============================================================ CORS

// CORS libera o front-end (OUTRA origem) a chamar a API COM cookie.
//
// CORS é regra do NAVEGADOR (o curl ignora): decide só se o JavaScript de OUTRO
// site pode LER a resposta. NÃO é autenticação: quem protege os dados é o
// RequireSession. Por isso este middleware fica POR FORA da sessão: o 401 também
// precisa levar os cabeçalhos, senão o front nem consegue ler o 401.
//
//   - Access-Control-Allow-Origin é SEMPRE a origem configurada (a que a
//     requisição diz ter NÃO é ecoada) e nunca "*";
//   - Allow-Credentials: true (sem isso o navegador não manda o cookie);
//   - Vary: Origin;
//   - PREFLIGHT (OPTIONS + Access-Control-Request-Method): responde 204, sem
//     corpo, e NÃO chama o próximo (o mux só registra GET e POST, e daria 405). O
//     navegador não manda cookie no preflight: ele não pode exigir sessão.
//
// A origem é validada na partida (devolve erro): o navegador compara o TEXTO
// exato, e "http://x:5173/" (com barra) nunca bateria, em silêncio.
func CORS(origin string) (func(http.Handler) http.Handler, error) {
	if err := validateOrigin(origin); err != nil {
		return nil, err
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Access-Control-Allow-Credentials", "true")
			h.Add("Vary", "Origin")

			if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
				h.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS") // o POST é do /logout
				h.Set("Access-Control-Allow-Headers", "Content-Type")
				h.Set("Access-Control-Max-Age", "600") // o navegador guarda a resposta por 10 min
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
		})
	}, nil
}

// validateOrigin aceita só uma "origem" pura: esquema http(s) + host[:porta], sem
// caminho, query, fragmento, usuário, curinga nem espaços.
func validateOrigin(origin string) error {
	if origin == "" {
		return errors.New("server: a origem do CORS não pode ser vazia")
	}
	u, err := url.Parse(origin)
	if err != nil {
		return fmt.Errorf("server: origem do CORS inválida: %w", err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("server: a origem do CORS precisa ser http(s)://host[:porta], recebi %q", origin)
	}
	// Reconstruída, a origem tem que ser IDÊNTICA ao texto: assim qualquer
	// caminho, barra final, query, fragmento, usuário ou espaço reprova.
	if u.Scheme+"://"+u.Host != origin || u.Hostname() == "" || strings.Contains(u.Host, "*") {
		return fmt.Errorf("server: a origem do CORS deve ser só esquema+host[:porta] (sem barra final, caminho, usuário ou *), recebi %q", origin)
	}
	return nil
}

// ============================================================ Logger

// statusRecorder embrulha o ResponseWriter só para descobrir o status que o
// handler respondeu (o http.ResponseWriter não permite perguntar depois).
type statusRecorder struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

// WriteHeader guarda o PRIMEIRO status, como o net/http faz.
func (s *statusRecorder) WriteHeader(code int) {
	if !s.wroteHeader {
		s.status, s.wroteHeader = code, true
	}
	s.ResponseWriter.WriteHeader(code)
}

// Write sem WriteHeader antes significa 200.
func (s *statusRecorder) Write(b []byte) (int, error) {
	if !s.wroteHeader {
		s.status, s.wroteHeader = http.StatusOK, true
	}
	return s.ResponseWriter.Write(b)
}

// Unwrap deixa o http.ResponseController chegar ao ResponseWriter de verdade
// (Flush, SetWriteDeadline...), que o embrulho esconderia.
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// Logger escreve UMA linha por requisição: método, caminho, status e duração.
//
// NUNCA a query string: no /callback ela traz o code do OAuth. Nem cabeçalhos,
// cookies ou corpo. O caminho vai ESCAPADO (EscapedPath): um %0a no caminho não
// pode forjar uma linha falsa no log.
func Logger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}

		next.ServeHTTP(rec, r)

		log.Printf("%s %s %d %s", r.Method, r.URL.EscapedPath(), rec.status, time.Since(start))
	})
}
