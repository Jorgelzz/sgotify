// ORDEM DE CRIAÇÃO: 0º (Etapa 0 — servidor mínimo com /status)
//
// POR QUE EXISTE:
//
//	É o ponto de entrada do programa: o `go run .` começa aqui. Fica PEQUENO
//	de propósito: só "monta as peças e liga". Toda a lógica mora em internal/.
//	Nesta etapa ele só sobe um servidor HTTP com uma rota, para provar que o
//	ambiente Go funciona. Nas próximas etapas ele passa a montar config, banco,
//	services e handlers (injeção de dependências).
//
// "package main" é o que diz ao Go que isto é um PROGRAMA executável (e não uma
// biblioteca): só o pacote main, com uma função main(), vira um binário.
package main

import (
	"log"
	"net/http"

	// Caminho completo do pacote: <nome do módulo no go.mod>/<pasta>.
	// A pasta é internal/, então SÓ este módulo pode importá-la (regra do compilador).
	"github.com/jorgelzz/sgotify/internal/handlers"
)

// main é a primeira função que o Go executa. Se ela retornar, o programa termina:
// por isso o servidor precisa ficar "preso" aqui dentro (ListenAndServe só
// volta quando o servidor PARA).
func main() {
	// Registra "quando chegar uma requisição em /status, chame handlers.Status".
	// Note que passamos a função SEM parênteses: estamos entregando a função,
	// não chamando ela agora.
	//
	// PARA CORRIGIR (1): este padrão aceita QUALQUER método (GET, POST, DELETE...).
	// A API só lê dados. Desde o Go 1.22, o padrão pode começar pelo método,
	// no formato "MÉTODO /caminho": aí os outros métodos recebem 405
	// automaticamente. Procure "patterns" na doc de http.ServeMux (go doc http.ServeMux).
	//
	// ATENÇÃO (2): HandleFunc usa o "mux padrão" do pacote http, que é uma
	// variável GLOBAL. Para esta etapa está ok; mais adiante o guia usa
	// http.NewServeMux() para o servidor não depender de estado global.
	http.HandleFunc("/health", handlers.Health)

	// O log vai para a saída de erro com data e hora.
	//
	// PARA CORRIGIR (3): esta mensagem é impressa ANTES de a porta abrir. Se a
	// porta estiver ocupada, ela mente ("rodando") e logo depois o programa
	// falha. Considere avisar depois de saber que deu certo, ou aceite a
	// imprecisão e garanta que a falha apareça logo em seguida.
	log.Println("Server is running on port 8080")

	// ListenAndServe abre a porta e fica atendendo requisições PARA SEMPRE.
	// O segundo argumento (nil) significa "use o mux padrão", o mesmo em que
	// registramos o /status acima.
	//
	// O valor devolvido é um `error`, e só chega aqui quando o servidor PAROU
	// (porta ocupada, por exemplo). Aqui ele é guardado em resp.
	resp := http.ListenAndServe(":8080", nil)

	// PARA CORRIGIR (4): println (minúsculo) é uma função antiga embutida na
	// linguagem, feita para depuração. Ela escreve na saída de erro, mas NÃO sabe
	// formatar um `error`: imprime algo como "(0x7ff6...,0xc000...)" em vez do
	// texto do erro. Use o pacote log, que sabe imprimir erros.
	//
	// PARA CORRIGIR (5): depois da falha, o programa termina com código de saída 0,
	// que significa "tudo certo". Para o sistema operacional (e qualquer script)
	// saber que deu errado, o código precisa ser DIFERENTE de zero. O log.Fatal
	// imprime a mensagem E encerra com código 1 numa tacada só.
	println(resp)
}
