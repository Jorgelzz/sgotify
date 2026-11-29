package handlers

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jorgelzz/sgotify/internal/session"
)

// fakeClearer conta quantas vezes o Clear foi chamado e manda um cookie
// reconhecível, para provar que o que o Clear escreve chega ao navegador.
type fakeClearer struct{ calls int }

func (f *fakeClearer) Clear(w http.ResponseWriter) {
	f.calls++
	http.SetCookie(w, &http.Cookie{Name: "sgotify_session", Value: "", Path: "/", MaxAge: -1})
}

func doLogout(h http.HandlerFunc, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}

// O logout apaga o cookie de sessão e responde 204 (sem corpo, sem redirect).
func TestLogoutClearsTheSession(t *testing.T) {
	clearer := &fakeClearer{}

	rec := doLogout(NewLogoutHandler(clearer), httptest.NewRequest(http.MethodPost, "/logout", nil))

	if rec.Code != http.StatusNoContent {
		t.Errorf("status = %d, esperado 204", rec.Code)
	}
	if clearer.calls != 1 {
		t.Errorf("Clear chamado %d vez(es), esperado 1", clearer.calls)
	}
	if c := cookieByName(rec, "sgotify_session"); c == nil || c.MaxAge >= 0 {
		t.Errorf("a resposta deveria mandar apagar o cookie de sessão, veio %+v", c)
	}
	if rec.Body.Len() != 0 {
		t.Errorf("o 204 não pode ter corpo, veio %q", rec.Body.String())
	}
	if loc := rec.Header().Get("Location"); loc != "" {
		t.Errorf("o logout não redireciona (quem decide a próxima tela é o front), Location = %q", loc)
	}
}

// O logout NÃO depende do cookie que veio: sem cookie, com cookie adulterado ou
// vencido, o resultado é o mesmo 204 que apaga. É justamente nesses casos que se
// quer limpar o navegador.
func TestLogoutWorksWhateverCookieArrived(t *testing.T) {
	tests := []struct {
		name   string
		cookie *http.Cookie
	}{
		{"sem cookie", nil},
		{"cookie adulterado", &http.Cookie{Name: "sgotify_session", Value: "a.b.c"}},
		{"cookie com lixo", &http.Cookie{Name: "sgotify_session", Value: "\x00!!??"}},
		{"cookie vencido", &http.Cookie{Name: "sgotify_session", Value: "bWFyaWE.1.AAAA"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearer := &fakeClearer{}
			req := httptest.NewRequest(http.MethodPost, "/logout", nil)
			if tt.cookie != nil {
				req.AddCookie(tt.cookie)
			}

			rec := doLogout(NewLogoutHandler(clearer), req)

			if rec.Code != http.StatusNoContent || clearer.calls != 1 {
				t.Errorf("status = %d, Clear = %d vez(es); esperado 204 e 1", rec.Code, clearer.calls)
			}
		})
	}
}

// É idempotente: chamar duas vezes seguidas dá o mesmo resultado, sem erro.
func TestLogoutIsIdempotent(t *testing.T) {
	h := NewLogoutHandler(&fakeClearer{})

	first := doLogout(h, httptest.NewRequest(http.MethodPost, "/logout", nil))
	second := doLogout(h, httptest.NewRequest(http.MethodPost, "/logout", nil))

	if first.Code != http.StatusNoContent || second.Code != http.StatusNoContent {
		t.Errorf("status = %d e %d, esperado 204 e 204", first.Code, second.Code)
	}
}

// Ida e volta com o Manager DE VERDADE: o cookie que o logout manda apagar é o
// MESMO que o Issue cria (mesmo nome e Path). Se não fosse, o navegador trataria
// como outro cookie e a sessão continuaria lá.
func TestLogoutDeletesTheCookieIssueCreates(t *testing.T) {
	for _, secure := range []bool{false, true} {
		manager, err := session.New([]byte("0123456789abcdef0123456789abcdef"), time.Hour, secure)
		if err != nil {
			t.Fatal(err)
		}
		issueRec := httptest.NewRecorder()
		if err := manager.Issue(issueRec, "maria"); err != nil {
			t.Fatal(err)
		}
		created := issueRec.Result().Cookies()[0]

		rec := doLogout(NewLogoutHandler(manager), httptest.NewRequest(http.MethodPost, "/logout", nil))

		deleted := cookieByName(rec, created.Name)
		if deleted == nil {
			t.Fatalf("secure=%v: o logout não mandou apagar o cookie %q", secure, created.Name)
		}
		if deleted.Path != created.Path || deleted.MaxAge >= 0 || deleted.Secure != created.Secure {
			t.Errorf("secure=%v: apaga %+v mas o Issue cria %+v (nome, Path e Secure têm que bater; MaxAge negativo)", secure, deleted, created)
		}
	}
}
