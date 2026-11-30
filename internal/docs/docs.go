// ORDEM DE CRIAÇÃO: 14ª (acabamento, depois da etapa 13).
//
// POR QUE EXISTE:
//
//	Serve a documentação interativa da API: a especificação OpenAPI (openapi.json)
//	e uma página Swagger UI que a lê. Quem abre /docs vê todas as rotas, os
//	parâmetros, as respostas possíveis e pode testar com "Try it out".
//
// DECISÕES:
//
//   - A especificação é ESCRITA À MÃO e embutida no binário (go:embed). A
//     alternativa (swaggo) gera o documento a partir de comentários especiais e
//     exige uma ferramenta de geração; aqui o documento é um arquivo que se lê, e
//     o teste do pacote server garante que ele não esquece nem inventa rota.
//   - O Swagger UI vem de um CDN, com a versão FIXA e hash de integridade (SRI):
//     nada de ~1,5 MB de JavaScript dentro do repositório, e um CDN adulterado
//     não consegue rodar código na página.
package docs

import (
	_ "embed"
	"net/http"
)

//go:embed openapi.json
var specJSON []byte

// SpecJSON devolve uma CÓPIA da especificação embutida (quem recebe o slice
// não consegue alterar a que o servidor serve).
func SpecJSON() []byte {
	return append([]byte(nil), specJSON...)
}

// Spec responde GET /openapi.json.
func Spec(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "metodo nao permitido", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Write(specJSON)
}

// swaggerVersion e os hashes andam JUNTOS: trocar a versão exige recalcular os
// dois (openssl dgst -sha384 -binary ARQUIVO | openssl base64 -A).
const (
	swaggerVersion = "5.17.14"
	cssIntegrity   = "sha384-wxLW6kwyHktdDGr6Pv1zgm/VGJh99lfUbzSn6HNHBENZlCN7W602k9VkGdxuFvPn"
	jsIntegrity    = "sha384-wmyclcVGX/WhUkdkATwhaK1X1JtiNrr2EoYJ+diV3vj4v6OC5yCeSu+yW13SYJep"
)

// page é a página do Swagger UI. Fica numa constante: não tem parte variável.
const page = `<!doctype html>
<html lang="pt-BR">
<head>
  <meta charset="utf-8">
  <title>sgotify - documentação da API</title>
  <link rel="stylesheet" href="https://unpkg.com/swagger-ui-dist@` + swaggerVersion + `/swagger-ui.css"
        integrity="` + cssIntegrity + `" crossorigin="anonymous">
</head>
<body>
  <div id="swagger-ui"></div>
  <script src="https://unpkg.com/swagger-ui-dist@` + swaggerVersion + `/swagger-ui-bundle.js"
          integrity="` + jsIntegrity + `" crossorigin="anonymous"></script>
  <script>
    window.ui = SwaggerUIBundle({
      url: "/openapi.json",
      dom_id: "#swagger-ui",
      // Mesma origem: o navegador já manda o cookie sgotify_session nas chamadas.
      withCredentials: true
    });
  </script>
</body>
</html>
`

// UI responde GET /docs.
func UI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "metodo nao permitido", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write([]byte(page))
}
