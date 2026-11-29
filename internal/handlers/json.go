// ORDEM DE CRIAÇÃO: 4ª (Etapa 4: login e identidade), primeiro passo dos handlers.
//
// POR QUE EXISTE:
//
//	Todo handler termina escrevendo JSON e escolhendo um status. Fazer isso num
//	lugar só garante UM formato de resposta e UMA regra: o detalhe interno de um
//	erro vai para o LOG, nunca para quem chamou.
package handlers

import (
	"bytes"
	"encoding/json"
	"errors"
	"log"
	"net/http"

	"github.com/jorgelzz/sgotify/internal/session"
	"github.com/jorgelzz/sgotify/internal/spotify"
)

// loginPath é para onde o front manda a pessoa quando ela precisa fazer login.
const loginPath = "/login"

// writeJSON responde com o status e o valor v em JSON.
//
// A ORDEM em Go importa: 1º os headers, 2º o WriteHeader (que fixa o status e
// ENVIA os headers), 3º o corpo. Mudar um header depois do WriteHeader não tem
// mais efeito.
//
// O JSON é montado em memória ANTES de enviar qualquer byte. Assim, se v não
// puder virar JSON, o cliente recebe um 500 limpo, e não um "200 OK" com o corpo
// cortado no meio.
func writeJSON(w http.ResponseWriter, status int, v any) {
	var body bytes.Buffer
	if err := json.NewEncoder(&body).Encode(v); err != nil {
		log.Printf("handlers: não foi possível montar o json da resposta: %v", err)
		status = http.StatusInternalServerError
		body.Reset()
		body.WriteString(`{"error":"internal error"}` + "\n")
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	w.Write(body.Bytes()) // se o cliente já foi embora, não há o que fazer com o erro
}

// writeError responde com o formato único de erro: {"error": "mensagem"}.
// A mensagem é para o cliente: texto curto e seguro, nunca o erro interno.
func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// upstreamError responde a uma falha ao falar com o Spotify.
//
//   - ErrNoToken (a pessoa nunca fez login no Spotify): 401 com o caminho do
//     login, para o front mandá-la para lá. É uma situação normal, não vai ao log.
//     errors.Is enxerga o erro mesmo "embrulhado" por outra camada (%w).
//   - qualquer outra coisa: 502 (o problema está do outro lado) com mensagem
//     genérica. O erro real vai SÓ para o log: pode ter endereços e mensagens
//     internas que não são da conta de quem chamou.
func upstreamError(w http.ResponseWriter, err error) {
	if errors.Is(err, spotify.ErrNoToken) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{
			"error":     "not logged in to Spotify",
			"login_url": loginPath,
		})
		return
	}
	log.Printf("handlers: falha ao falar com o Spotify: %v", err)
	writeError(w, http.StatusBadGateway, "could not reach Spotify")
}

// userOrReject devolve o usuário DONO da requisição, lido SÓ do context, onde o
// RequireSession o deixou depois de validar o cookie assinado. É a ÚNICA fonte do
// usuário nos handlers de dados: query string, cabeçalhos e corpo nunca dizem
// "de quem" são os dados.
//
// Sem usuário (ou vazio), já responde 401 com o caminho do login e devolve false:
// o handler que chamou PARA ali (`if !ok { return }`). Isso fecha a porta mesmo se
// alguém montar a rota sem o RequireSession.
func userOrReject(w http.ResponseWriter, r *http.Request) (string, bool) {
	id, ok := session.UserFrom(r.Context())
	if !ok {
		rejectUnauthenticated(w)
		return "", false
	}
	return id, true
}

// rejectUnauthenticated responde o 401 de "sem sessão", com o login_url para o
// front saber para onde mandar a pessoa.
func rejectUnauthenticated(w http.ResponseWriter) {
	writeJSON(w, http.StatusUnauthorized, map[string]string{
		"error":     "authentication required",
		"login_url": loginPath,
	})
}

// internalError responde a uma falha nossa (banco, por exemplo): 500 genérico,
// com o erro real só no log.
func internalError(w http.ResponseWriter, err error) {
	log.Printf("handlers: erro interno: %v", err)
	writeError(w, http.StatusInternalServerError, "internal error")
}
