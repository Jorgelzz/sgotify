// ORDEM DE CRIAÇÃO: 0º (Etapa 0 — servidor mínimo com /status) · junto com main.go
//
// POR QUE EXISTE:
//
//	É a rota de "saúde": responde só "estou vivo". Serve para (1) provar que o
//	servidor subiu e (2) ser o primeiro HANDLER do projeto, o molde dos outros.
//	Um handler é um "tradutor": lê a requisição HTTP, faz o trabalho e escreve
//	a resposta. Aqui não há trabalho nenhum, só a resposta.
//
// "package handlers": todos os arquivos desta pasta fazem parte do mesmo pacote
// e se enxergam sem import. O nome do pacote é o que main.go usa: handlers.Status.
package handlers

import "net/http"

// Status responde "o servidor está vivo": 200 com {"status":"ok"}.
//
// Esta assinatura, func(http.ResponseWriter, *http.Request), é a que o Go exige
// de todo handler. Ela é o que o http.HandleFunc aceita.
//
//   - w (ResponseWriter): onde ESCREVEMOS a resposta;
//   - r (*Request): a requisição recebida (método, URL, headers, corpo). Aqui não
//     usamos, e o Go aceita parâmetro sem uso (diferente de variável local).
//
// NOTA DE NOMES: o README e o guia chamam esta rota de "GET /health", mas o
// código usa Status, /status e o arquivo healthz.go. Escolha UM nome e alinhe
// código e documentação.
func Health(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "metodo nao permitido", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	w.Write([]byte(`{"status":"ok"}`))

}
