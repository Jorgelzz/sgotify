package docs

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func get(h http.HandlerFunc, method string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(method, "/", nil))
	return rec
}

// A especificação embutida é um JSON válido e do tipo OpenAPI 3.
func TestSpecIsValidOpenAPIDocument(t *testing.T) {
	var doc struct {
		OpenAPI string                    `json:"openapi"`
		Paths   map[string]map[string]any `json:"paths"`
	}
	if err := json.Unmarshal(SpecJSON(), &doc); err != nil {
		t.Fatalf("openapi.json não é JSON válido: %v", err)
	}
	if !strings.HasPrefix(doc.OpenAPI, "3.") {
		t.Errorf("openapi = %q, quero versão 3.x", doc.OpenAPI)
	}
	if len(doc.Paths) == 0 {
		t.Error("a especificação não documenta nenhum caminho")
	}
}

// Toda operação documentada diz o que faz (summary) e o que responde (responses):
// uma rota "muda" no Swagger não ajuda quem lê.
func TestEveryOperationHasSummaryAndResponses(t *testing.T) {
	var doc struct {
		Paths map[string]map[string]struct {
			Summary   string         `json:"summary"`
			Responses map[string]any `json:"responses"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(SpecJSON(), &doc); err != nil {
		t.Fatal(err)
	}
	for path, ops := range doc.Paths {
		for method, op := range ops {
			if op.Summary == "" {
				t.Errorf("%s %s: sem summary", strings.ToUpper(method), path)
			}
			if len(op.Responses) == 0 {
				t.Errorf("%s %s: sem responses", strings.ToUpper(method), path)
			}
		}
	}
}

// Quem recebe o slice não consegue alterar a especificação que o servidor serve.
func TestSpecJSONReturnsACopy(t *testing.T) {
	first := SpecJSON()
	first[0] = 'X'

	if SpecJSON()[0] == 'X' {
		t.Error("alterar o resultado de SpecJSON() mudou a especificação embutida")
	}
	if get(Spec, http.MethodGet).Body.Bytes()[0] == 'X' {
		t.Error("alterar o resultado de SpecJSON() mudou o que o /openapi.json serve")
	}
}

func TestSpecHandlerServesTheEmbeddedJSON(t *testing.T) {
	rec := get(Spec, http.MethodGet)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, quero 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q, quero application/json", ct)
	}
	if rec.Body.String() != string(SpecJSON()) {
		t.Error("o corpo não é a especificação embutida")
	}
}

func TestUIHandlerServesAPageThatLoadsTheSpec(t *testing.T) {
	rec := get(UI, http.MethodGet)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, quero 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("Content-Type = %q, quero text/html", ct)
	}
	body := rec.Body.String()
	for _, want := range []string{"/openapi.json", "swagger-ui-bundle.js", "swagger-ui.css"} {
		if !strings.Contains(body, want) {
			t.Errorf("a página não menciona %q", want)
		}
	}
}

// Os arquivos vindos do CDN levam a versão FIXA e o hash de integridade: se o CDN
// for adulterado, o navegador recusa executar o script.
func TestUIPinsCDNAssetsWithIntegrity(t *testing.T) {
	body := get(UI, http.MethodGet).Body.String()

	if !strings.Contains(body, "swagger-ui-dist@5.") {
		t.Error("a versão do swagger-ui-dist não está fixada")
	}
	if n := strings.Count(body, `integrity="sha384-`); n != 2 {
		t.Errorf("encontrei %d atributos integrity, quero 2 (css e js)", n)
	}
	if n := strings.Count(body, `crossorigin="anonymous"`); n != 2 {
		t.Errorf("encontrei %d crossorigin=anonymous, quero 2 (o SRI exige)", n)
	}
}

// Só leitura: as duas rotas respondem a GET, e o mux já barra os outros métodos.
// O handler, sozinho, também recusa (mesmo padrão do Health).
func TestHandlersRejectOtherMethods(t *testing.T) {
	for name, h := range map[string]http.HandlerFunc{"Spec": Spec, "UI": UI} {
		rec := get(h, http.MethodPost)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s com POST: status = %d, quero 405", name, rec.Code)
		}
	}
}
