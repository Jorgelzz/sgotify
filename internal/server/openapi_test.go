package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jorgelzz/sgotify/internal/docs"
)

// operation é o pedaço de cada operação do openapi.json que interessa aqui.
type operation struct {
	Security []map[string][]string `json:"security"`
}

// specOperations lê o openapi.json embutido e devolve "MÉTODO /caminho" → operação.
func specOperations(t *testing.T) map[string]operation {
	t.Helper()
	var doc struct {
		Paths map[string]map[string]operation `json:"paths"`
	}
	if err := json.Unmarshal(docs.SpecJSON(), &doc); err != nil {
		t.Fatalf("openapi.json inválido: %v", err)
	}
	ops := map[string]operation{}
	for path, methods := range doc.Paths {
		for method, op := range methods {
			ops[strings.ToUpper(method)+" "+path] = op
		}
	}
	return ops
}

// A documentação não pode MENTIR: toda rota da tabela está no openapi.json e toda
// operação do openapi.json existe na tabela. Rota nova sem documentação (ou
// documentação de rota que não existe mais) quebra o teste.
func TestOpenAPIDocumentsExactlyTheRouteTable(t *testing.T) {
	ops := specOperations(t)

	inTable := map[string]bool{}
	for _, rt := range routeTable {
		inTable[rt.pattern] = true
		if _, ok := ops[rt.pattern]; !ok {
			t.Errorf("a rota %q não está documentada no openapi.json", rt.pattern)
		}
	}
	for key := range ops {
		if !inTable[key] {
			t.Errorf("o openapi.json documenta %q, que não existe na tabela de rotas", key)
		}
	}
}

// A documentação diz a MESMA coisa que o servidor sobre quem exige sessão: rota
// protegida declara `security`, rota aberta não declara.
func TestOpenAPISecurityMatchesProtection(t *testing.T) {
	ops := specOperations(t)

	for _, rt := range routeTable {
		op, ok := ops[rt.pattern]
		if !ok {
			continue // já reportado pelo teste acima
		}
		documented := len(op.Security) > 0
		if documented != rt.protected {
			t.Errorf("%q: protegida = %v na tabela, mas o openapi.json declara security = %v", rt.pattern, rt.protected, documented)
		}
	}
}
