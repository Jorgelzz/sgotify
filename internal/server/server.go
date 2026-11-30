// ORDEM DE CRIAÇÃO: 4ª (Etapa 4: login e identidade), por último.
//
// POR QUE EXISTE:
//
//	É o ÚNICO lugar que sabe "qual URL vai para qual handler" e "qual rota exige
//	sessão". Tira as rotas do main.go. Todas as rotas ficam numa TABELA, e o
//	roteador é montado A PARTIR dela: não existe como registrar uma rota sem
//	declarar, na mesma linha, se ela é protegida.
package server

import (
	"fmt"
	"net/http"
)

// Routes reúne os handlers de cada rota, já montados (com suas dependências) por
// quem chama, que é o main.go. O pacote server só decide o ENCAIXE: não conhece
// Spotify, banco nem regra de negócio.
type Routes struct {
	Health   http.HandlerFunc
	Login    http.HandlerFunc
	Callback http.HandlerFunc
	Logout   http.HandlerFunc

	// Rotas de dados: cada uma devolve informação de UMA pessoa e fica atrás do Protect.
	NowPlaying http.HandlerFunc
	TopWeek    http.HandlerFunc
	Calendar   http.HandlerFunc

	// Documentação (Swagger UI e a especificação OpenAPI). Abertas: não carregam
	// dado de ninguém.
	Docs    http.HandlerFunc
	OpenAPI http.HandlerFunc

	// Protect envolve um handler com as exigências das rotas de dados: sessão
	// válida e limite por usuário (o Protected). É usado SÓ nas rotas marcadas
	// como protegidas. Se alguma rota
	// protegida existir e Protect for nil, o New recusa subir: falha FECHADO.
	Protect func(http.Handler) http.Handler
}

// route é uma linha da tabela de rotas.
type route struct {
	// pattern no formato "MÉTODO /caminho". O método faz parte do padrão: outro
	// método na mesma URL responde 405 sozinho, e URL desconhecida responde 404.
	pattern string
	// protected diz se a rota exige sessão. Sem valor padrão "esquecível": cada
	// linha da tabela precisa dizer, de propósito.
	protected bool
	// handler escolhe, em Routes, o handler desta rota.
	handler func(Routes) http.HandlerFunc
}

// routeTable é a lista de TODAS as rotas do sistema. Para adicionar uma, ponha
// uma linha aqui, um campo em Routes e a declaração em server_test.go
// (TestRouteTableMatchesExpectedProtection, que obriga a decidir "exige sessão?").
var routeTable = []route{
	{"GET /health", false, func(r Routes) http.HandlerFunc { return r.Health }},
	{"GET /login", false, func(r Routes) http.HandlerFunc { return r.Login }},
	{"GET /callback", false, func(r Routes) http.HandlerFunc { return r.Callback }},
	// ABERTO de propósito: precisa funcionar com cookie vencido ou adulterado
	// (justamente quando se quer limpar o navegador) e é idempotente. Só POST: um
	// GET seria disparável por qualquer página (uma imagem, um link).
	{"POST /logout", false, func(r Routes) http.HandlerFunc { return r.Logout }},

	// ---- rotas de dados: PROTEGIDAS (exigem sessão; o usuário vem do cookie assinado)
	{"GET /api/now-playing", true, func(r Routes) http.HandlerFunc { return r.NowPlaying }},
	{"GET /api/top-week", true, func(r Routes) http.HandlerFunc { return r.TopWeek }},
	{"GET /api/calendar", true, func(r Routes) http.HandlerFunc { return r.Calendar }},

	// ---- documentação: ABERTA de propósito (nenhum dado de usuário passa por aqui)
	{"GET /docs", false, func(r Routes) http.HandlerFunc { return r.Docs }},
	{"GET /openapi.json", false, func(r Routes) http.HandlerFunc { return r.OpenAPI }},
}

// New monta o servidor completo: o roteador (de routeTable) embrulhado nas
// camadas globais. A ORDEM, de fora para dentro, é de propósito:
//
//		Logger → SecurityHeaders → CORS → mux (e, só nas rotas protegidas, Protect)
//
//	  - o Logger fica POR FORA para registrar tudo, até o que o CORS e o mux
//	    respondem sozinhos (preflight, 404, 405);
//	  - SecurityHeaders e CORS ficam POR FORA da sessão: o 401 também leva os
//	    cabeçalhos (senão o front nem consegue LER o 401);
//	  - o CORS fica POR FORA do mux: o mux só registra GET e POST, e um OPTIONS
//	    (preflight) cairia em 405 antes de chegar a qualquer middleware interno.
//
// corsOrigin é a origem do front-end (CORS_ALLOWED_ORIGIN). Devolve erro (na
// PARTIDA, e não em plena requisição) se faltar o handler de alguma rota, se uma
// rota protegida não tiver como ser protegida, ou se a origem for inválida.
func New(routes Routes, corsOrigin string) (http.Handler, error) {
	return build(routeTable, routes, corsOrigin)
}

// build é o New com a tabela como parâmetro (para o teste usar uma de brinquedo).
func build(table []route, routes Routes, corsOrigin string) (http.Handler, error) {
	cors, err := CORS(corsOrigin)
	if err != nil {
		return nil, err
	}
	mux, err := newMux(table, routes)
	if err != nil {
		return nil, err
	}
	return Logger(SecurityHeaders(cors(mux))), nil
}

// newMux monta o http.ServeMux a partir de uma tabela. Fica separado do New para
// o teste poder usar uma tabela de brinquedo (com uma rota protegida) mesmo
// antes de a tabela real ter alguma.
func newMux(table []route, routes Routes) (http.Handler, error) {
	// NewServeMux (e não o mux global do pacote http): o servidor não depende de
	// estado global, e cada teste cria o seu.
	mux := http.NewServeMux()
	for _, rt := range table {
		h := rt.handler(routes)
		if h == nil {
			return nil, fmt.Errorf("server: falta o handler da rota %q", rt.pattern)
		}

		var handler http.Handler = h
		if rt.protected {
			if routes.Protect == nil {
				return nil, fmt.Errorf("server: a rota %q exige sessão, mas Routes.Protect não foi informado", rt.pattern)
			}
			handler = routes.Protect(h)
			if handler == nil {
				return nil, fmt.Errorf("server: Routes.Protect devolveu nil para a rota %q", rt.pattern)
			}
		}
		mux.Handle(rt.pattern, handler)
	}
	return mux, nil
}
