package spotify

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// ------------------------------------------------------------------- fakes

type savedToken struct {
	userID string
	token  Token
}

// memStore é um TokenStore em memória, POR USUÁRIO (como o de verdade). Conta o
// que aconteceu para o teste provar "quem foi lido/gravado".
type memStore struct {
	mu         sync.Mutex
	tokens     map[string]Token
	loads      map[string]int
	saves      []savedToken
	saveCtxErr []error // ctx.Err() no instante de cada Save
	loadErr    error
	saveErr    error
}

func newMemStore(initial map[string]Token) *memStore {
	s := &memStore{tokens: map[string]Token{}, loads: map[string]int{}}
	for k, v := range initial {
		s.tokens[k] = v
	}
	return s
}

func (s *memStore) Load(_ context.Context, userID string) (Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loads[userID]++
	if s.loadErr != nil {
		return Token{}, s.loadErr
	}
	t, ok := s.tokens[userID]
	if !ok {
		return Token{}, ErrNoToken
	}
	return t, nil
}

func (s *memStore) Save(ctx context.Context, userID string, t Token) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.saveCtxErr = append(s.saveCtxErr, ctx.Err())
	if s.saveErr != nil {
		return s.saveErr
	}
	s.tokens[userID] = t
	s.saves = append(s.saves, savedToken{userID, t})
	return nil
}

func (s *memStore) token(userID string) Token {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tokens[userID]
}

func (s *memStore) saveCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.saves)
}

func (s *memStore) loadCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, c := range s.loads {
		n += c
	}
	return n
}

// fakeRefresher registra os refresh tokens recebidos. Por padrão devolve um token
// novo cujo access token é "new-<refresh token>", válido por 1 hora.
type fakeRefresher struct {
	mu    sync.Mutex
	calls []string
	fn    func(ctx context.Context, refreshToken string) (Token, error)
}

func (f *fakeRefresher) Refresh(ctx context.Context, refreshToken string) (Token, error) {
	f.mu.Lock()
	f.calls = append(f.calls, refreshToken)
	fn := f.fn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, refreshToken)
	}
	return renewed(refreshToken), nil
}

func (f *fakeRefresher) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *fakeRefresher) received() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func renewed(refreshToken string) Token {
	return Token{AccessToken: "new-" + refreshToken, RefreshToken: refreshToken, ExpiresAt: fixedNow.Add(time.Hour)}
}

func validTok(user string) Token {
	return Token{AccessToken: "at-" + user, RefreshToken: "rt-" + user, ExpiresAt: fixedNow.Add(time.Hour)}
}

func expiredTok(user string) Token {
	return Token{AccessToken: "old-at-" + user, RefreshToken: "rt-" + user, ExpiresAt: fixedNow.Add(-time.Hour)}
}

// newTestClient monta o Client com o relógio congelado em fixedNow.
func newTestClient(store *memStore, ref *fakeRefresher) *Client {
	c := NewClient(ref, store)
	c.now = func() time.Time { return fixedNow }
	return c
}

// ------------------------------------------------------------------- accessToken

func TestAccessTokenReturnsTheValidTokenWithoutRefreshing(t *testing.T) {
	store := newMemStore(map[string]Token{"ana": validTok("ana")})
	ref := &fakeRefresher{}

	got, err := newTestClient(store, ref).accessToken(context.Background(), "ana")

	if err != nil || got != "at-ana" {
		t.Fatalf("accessToken = (%q, %v), esperado (at-ana, nil)", got, err)
	}
	if ref.count() != 0 || store.saveCount() != 0 {
		t.Errorf("token válido: renovações = %d, gravações = %d; esperado 0 e 0", ref.count(), store.saveCount())
	}
}

// Cada pessoa recebe o token DELA: nunca o de outra.
func TestAccessTokenUsesTheRightUsersToken(t *testing.T) {
	store := newMemStore(map[string]Token{"ana": validTok("ana"), "bia": validTok("bia")})
	c := newTestClient(store, &fakeRefresher{})

	a, _ := c.accessToken(context.Background(), "ana")
	b, _ := c.accessToken(context.Background(), "bia")

	if a != "at-ana" || b != "at-bia" {
		t.Errorf("tokens = (%q, %q), esperado (at-ana, at-bia)", a, b)
	}
}

// Vencido: renova com o refresh token DESTE usuário, grava na linha DELE, devolve o novo.
// E o token da outra pessoa não é tocado.
func TestAccessTokenRefreshesAndSavesForTheRightUser(t *testing.T) {
	store := newMemStore(map[string]Token{"ana": expiredTok("ana"), "bia": validTok("bia")})
	ref := &fakeRefresher{}

	got, err := newTestClient(store, ref).accessToken(context.Background(), "ana")

	if err != nil || got != "new-rt-ana" {
		t.Fatalf("accessToken = (%q, %v), esperado (new-rt-ana, nil)", got, err)
	}
	if calls := ref.received(); len(calls) != 1 || calls[0] != "rt-ana" {
		t.Errorf("a renovação deveria usar o refresh token da Ana, usou %v", calls)
	}
	if store.saveCount() != 1 || store.saves[0].userID != "ana" || store.saves[0].token != renewed("rt-ana") {
		t.Errorf("gravações = %+v, esperado uma só, da Ana, com o token renovado", store.saves)
	}
	if store.token("bia") != validTok("bia") {
		t.Errorf("o token da Bia foi alterado: %+v", store.token("bia"))
	}
}

// Perto de vencer (dentro da margem de 30 s) já conta como vencido.
func TestAccessTokenRefreshesInsideTheExpiryMargin(t *testing.T) {
	almost := validTok("ana")
	almost.ExpiresAt = fixedNow.Add(10 * time.Second)
	store := newMemStore(map[string]Token{"ana": almost})
	ref := &fakeRefresher{}

	got, err := newTestClient(store, ref).accessToken(context.Background(), "ana")

	if err != nil || got != "new-rt-ana" || ref.count() != 1 {
		t.Errorf("accessToken = (%q, %v), renovações = %d; esperado renovar", got, err, ref.count())
	}
}

// Sem token guardado: ErrNoToken (quem chama responde 401) e ninguém é renovado.
func TestAccessTokenWithoutTokenIsErrNoToken(t *testing.T) {
	store := newMemStore(nil)
	ref := &fakeRefresher{}

	got, err := newTestClient(store, ref).accessToken(context.Background(), "ninguem")

	if !errors.Is(err, ErrNoToken) || got != "" {
		t.Errorf("accessToken = (%q, %v), esperado ('', ErrNoToken)", got, err)
	}
	if ref.count() != 0 {
		t.Error("sem token, não há o que renovar")
	}
}

// Falha do banco (diferente de "não existe") volta como erro que preserva a causa e
// NÃO é confundida com ErrNoToken.
func TestAccessTokenStoreFailure(t *testing.T) {
	boom := errors.New("banco fora do ar")
	store := newMemStore(map[string]Token{"ana": validTok("ana")})
	store.loadErr = boom

	_, err := newTestClient(store, &fakeRefresher{}).accessToken(context.Background(), "ana")

	if !errors.Is(err, boom) {
		t.Errorf("o erro deveria preservar a causa (errors.Is): %v", err)
	}
	if errors.Is(err, ErrNoToken) {
		t.Error("falha do banco não é 'sem token': a pessoa não precisa entrar de novo")
	}
}

func TestAccessTokenRejectsEmptyUserID(t *testing.T) {
	store := newMemStore(map[string]Token{"": validTok("x")})
	ref := &fakeRefresher{}

	_, err := newTestClient(store, ref).accessToken(context.Background(), "")

	if err == nil {
		t.Fatal("usuário vazio deveria dar erro")
	}
	if store.loadCount() != 0 || ref.count() != 0 {
		t.Error("com usuário vazio, nem o banco nem o Spotify podem ser consultados")
	}
}

// Um Client sem as peças (nil) devolve erro, em vez de estourar com pânico no
// meio de uma requisição.
func TestAccessTokenWithMissingDependenciesIsAnError(t *testing.T) {
	store := newMemStore(map[string]Token{"ana": expiredTok("ana")})
	for name, c := range map[string]*Client{
		"sem nada":       NewClient(nil, nil),
		"sem TokenStore": NewClient(&fakeRefresher{}, nil),
		"sem renovador":  NewClient(nil, store),
	} {
		t.Run(name, func(t *testing.T) {
			c.now = func() time.Time { return fixedNow }

			_, err := c.accessToken(context.Background(), "ana")

			if err == nil {
				t.Error("deveria devolver erro")
			}
		})
	}
}

// Refresh token vazio no banco: não adianta nem tentar; a pessoa precisa entrar de novo.
func TestAccessTokenWithEmptyRefreshToken(t *testing.T) {
	tok := expiredTok("ana")
	tok.RefreshToken = ""
	ref := &fakeRefresher{}

	_, err := newTestClient(newMemStore(map[string]Token{"ana": tok}), ref).accessToken(context.Background(), "ana")

	if !errors.Is(err, ErrNoToken) {
		t.Errorf("erro = %v, esperado ErrNoToken", err)
	}
	if ref.count() != 0 {
		t.Error("não deveria chamar o Spotify com refresh token vazio")
	}
}

// Falha ao renovar: erro, nada gravado, e o erro não vaza os tokens.
func TestAccessTokenRefreshFailure(t *testing.T) {
	store := newMemStore(map[string]Token{"ana": expiredTok("ana")})
	ref := &fakeRefresher{fn: func(context.Context, string) (Token, error) {
		return Token{}, errors.New("o Spotify respondeu status 503")
	}}

	got, err := newTestClient(store, ref).accessToken(context.Background(), "ana")

	if err == nil || got != "" {
		t.Fatalf("accessToken = (%q, %v), esperado erro", got, err)
	}
	if store.saveCount() != 0 {
		t.Error("renovação falhou: nada pode ser gravado")
	}
	if errors.Is(err, ErrNoToken) {
		t.Error("uma falha passageira (503) não é 'precisa entrar de novo'")
	}
	for _, leak := range []string{"rt-ana", "old-at-ana"} {
		if strings.Contains(err.Error(), leak) {
			t.Errorf("o erro vazou %q: %v", leak, err)
		}
	}
}

// O refresh token revogado (invalid_grant) vira "precisa entrar de novo"
// (ErrNoToken) e mantém a causa (ErrInvalidGrant) para o log.
func TestAccessTokenRevokedRefreshTokenMeansLoginAgain(t *testing.T) {
	store := newMemStore(map[string]Token{"ana": expiredTok("ana")})
	ref := &fakeRefresher{fn: func(context.Context, string) (Token, error) {
		return Token{}, fmt.Errorf("renovando o token: %w", ErrInvalidGrant)
	}}

	_, err := newTestClient(store, ref).accessToken(context.Background(), "ana")

	if !errors.Is(err, ErrNoToken) || !errors.Is(err, ErrInvalidGrant) {
		t.Errorf("erro = %v, esperado ErrNoToken E ErrInvalidGrant", err)
	}
	if store.saveCount() != 0 {
		t.Error("nada pode ser gravado")
	}
}

// Se não deu para gravar o token renovado, é erro: um refresh token novo perdido
// deixaria a pessoa sem acesso na próxima vez.
func TestAccessTokenSaveFailure(t *testing.T) {
	store := newMemStore(map[string]Token{"ana": expiredTok("ana")})
	boom := errors.New("disco cheio")
	store.saveErr = boom

	got, err := newTestClient(store, &fakeRefresher{}).accessToken(context.Background(), "ana")

	if !errors.Is(err, boom) || got != "" {
		t.Errorf("accessToken = (%q, %v), esperado ('', erro com a causa)", got, err)
	}
}

// ------------------------------------------------------------------- concorrência

// blockingRefresher bloqueia a renovação de certos refresh tokens até o teste soltar.
type blocker struct {
	entered chan string // avisa quem entrou na renovação
	release chan struct{}
	once    sync.Once
}

func newBlocker() *blocker {
	return &blocker{entered: make(chan string, 32), release: make(chan struct{})}
}

func (b *blocker) open() { b.once.Do(func() { close(b.release) }) }

func waitEntered(t *testing.T, b *blocker, want string) {
	t.Helper()
	select {
	case got := <-b.entered:
		if got != want {
			t.Fatalf("entrou na renovação %q, esperado %q", got, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("a renovação de %q não começou", want)
	}
}

// 10 pedidos do MESMO usuário ao mesmo tempo, com o token vencido: UMA renovação só.
// Todos recebem o token novo (os outros 9 esperam e RELEEM o que foi gravado).
func TestAccessTokenConcurrentRequestsRefreshOnce(t *testing.T) {
	store := newMemStore(map[string]Token{"ana": expiredTok("ana")})
	b := newBlocker()
	defer b.open()
	ref := &fakeRefresher{fn: func(_ context.Context, rt string) (Token, error) {
		b.entered <- rt
		<-b.release
		return renewed(rt), nil
	}}
	c := newTestClient(store, ref)

	const n = 10
	results := make(chan string, n)
	for i := 0; i < n; i++ {
		go func() {
			tok, err := c.accessToken(context.Background(), "ana")
			if err != nil {
				tok = "ERRO: " + err.Error()
			}
			results <- tok
		}()
	}
	waitEntered(t, b, "rt-ana")
	time.Sleep(100 * time.Millisecond) // dá tempo de todos chegarem ao cadeado
	b.open()

	for i := 0; i < n; i++ {
		select {
		case tok := <-results:
			if tok != "new-rt-ana" {
				t.Errorf("um pedido recebeu %q, esperado new-rt-ana", tok)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("um pedido não terminou")
		}
	}
	if ref.count() != 1 || store.saveCount() != 1 {
		t.Errorf("renovações = %d, gravações = %d; esperado 1 e 1", ref.count(), store.saveCount())
	}
}

// O caminho comum (token ainda válido) NÃO toma o cadeado: com o cadeado da Ana
// ocupado por uma renovação, um pedido dela com token válido passa direto. Se
// todo pedido passasse pelo cadeado, as chamadas comuns do mesmo usuário ficariam
// em fila, sem nada para renovar.
func TestAccessTokenValidTokenSkipsTheLock(t *testing.T) {
	store := newMemStore(map[string]Token{"ana": validTok("ana")})
	c := newTestClient(store, &fakeRefresher{})
	unlock, err := c.locks.lock(context.Background(), "ana") // simula uma renovação em andamento
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()

	var got string
	within(t, 2*time.Second, "token válido esperando o cadeado", func() {
		got, err = c.accessToken(context.Background(), "ana")
	})

	if err != nil || got != "at-ana" {
		t.Errorf("accessToken = (%q, %v), esperado (at-ana, nil)", got, err)
	}
}

// A renovação LENTA da Ana não trava a Bia: cada pessoa tem o seu cadeado.
func TestAccessTokenSlowRefreshOfOneUserDoesNotBlockAnother(t *testing.T) {
	store := newMemStore(map[string]Token{"ana": expiredTok("ana"), "bia": expiredTok("bia")})
	b := newBlocker()
	defer b.open()
	ref := &fakeRefresher{fn: func(_ context.Context, rt string) (Token, error) {
		if rt == "rt-ana" {
			b.entered <- rt
			<-b.release // a Ana fica presa até o teste soltar
		}
		return renewed(rt), nil
	}}
	c := newTestClient(store, ref)
	anaDone := make(chan error, 1)
	go func() {
		_, err := c.accessToken(context.Background(), "ana")
		anaDone <- err
	}()
	waitEntered(t, b, "rt-ana")

	var got string
	var err error
	within(t, 2*time.Second, "a Bia esperando pela renovação da Ana", func() {
		got, err = c.accessToken(context.Background(), "bia")
	})

	if err != nil || got != "new-rt-bia" {
		t.Errorf("Bia: accessToken = (%q, %v), esperado (new-rt-bia, nil)", got, err)
	}
	b.open()
	if err := <-anaDone; err != nil {
		t.Errorf("Ana: %v", err)
	}
}

// Quem espera na fila pode desistir quando o ctx acaba, sem renovar nada e sem
// ficar preso atrás de uma renovação lenta.
func TestAccessTokenWaiterGivesUpWhenItsContextEnds(t *testing.T) {
	store := newMemStore(map[string]Token{"ana": expiredTok("ana")})
	b := newBlocker()
	defer b.open()
	ref := &fakeRefresher{fn: func(_ context.Context, rt string) (Token, error) {
		b.entered <- rt
		<-b.release
		return renewed(rt), nil
	}}
	c := newTestClient(store, ref)
	firstDone := make(chan error, 1)
	go func() {
		_, err := c.accessToken(context.Background(), "ana")
		firstDone <- err
	}()
	waitEntered(t, b, "rt-ana")

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	var err error
	within(t, 2*time.Second, "o pedido cancelado preso na fila", func() {
		_, err = c.accessToken(ctx, "ana")
	})

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("erro = %v, esperado context.DeadlineExceeded", err)
	}
	b.open()
	if err := <-firstDone; err != nil {
		t.Errorf("o primeiro pedido deveria terminar bem: %v", err)
	}
	if ref.count() != 1 {
		t.Errorf("renovações = %d, esperado 1 (quem desistiu não renova)", ref.count())
	}
}

// A renovação NÃO é abortada se o pedido que a iniciou for cancelado no meio:
// ela roda "solta" do ctx (com um prazo próprio). Abandonar no meio poderia perder
// um refresh token novo que o Spotify já emitiu.
func TestAccessTokenRefreshSurvivesCallerCancellation(t *testing.T) {
	store := newMemStore(map[string]Token{"ana": expiredTok("ana")})
	b := newBlocker()
	defer b.open()
	var seenErr error
	var hasDeadline bool
	ref := &fakeRefresher{fn: func(ctx context.Context, rt string) (Token, error) {
		b.entered <- rt
		<-b.release
		seenErr = ctx.Err()
		_, hasDeadline = ctx.Deadline()
		return renewed(rt), nil
	}}
	c := newTestClient(store, ref)
	ctx, cancel := context.WithCancel(context.Background())
	type result struct {
		tok string
		err error
	}
	done := make(chan result, 1)
	go func() {
		tok, err := c.accessToken(ctx, "ana")
		done <- result{tok, err}
	}()
	waitEntered(t, b, "rt-ana")

	cancel() // o pedido original desiste NO MEIO da renovação
	b.open()

	r := <-done
	if r.err != nil || r.tok != "new-rt-ana" {
		t.Fatalf("accessToken = (%q, %v), esperado terminar a renovação", r.tok, r.err)
	}
	if seenErr != nil {
		t.Errorf("a renovação recebeu um ctx cancelado: %v", seenErr)
	}
	if !hasDeadline {
		t.Error("a renovação solta do ctx precisa de um prazo próprio (senão poderia travar para sempre)")
	}
	if store.token("ana") != renewed("rt-ana") {
		t.Errorf("o token renovado deveria ter sido gravado: %+v", store.token("ana"))
	}
	if len(store.saveCtxErr) != 1 || store.saveCtxErr[0] != nil {
		t.Errorf("o Save recebeu um ctx cancelado: %v", store.saveCtxErr)
	}
}

// ------------------------------------------------------------------- get

// newUserClient sobe o servidor falso da API e liga o Client ao store e ao renovador.
func newUserClient(t *testing.T, status int, body string, store *memStore, ref *fakeRefresher) (*Client, *apiCall) {
	t.Helper()
	c, got := newAPIServer(t, status, body)
	c.auth, c.tokens = ref, store
	c.now = func() time.Time { return fixedNow }
	return c, got
}

func lastAuthorization(got *apiCall) string {
	got.mu.Lock()
	defer got.mu.Unlock()
	return got.header.Get("Authorization")
}

// get chama a API COMO o usuário: o cabeçalho leva o token DELE.
func TestGetSendsTheUsersOwnToken(t *testing.T) {
	store := newMemStore(map[string]Token{"ana": validTok("ana"), "bia": validTok("bia")})
	c, got := newUserClient(t, 200, `{"name":"x"}`, store, &fakeRefresher{})

	var out item
	found, err := c.get(context.Background(), "ana", "/me/player", nil, &out)
	if err != nil || !found || out.Name != "x" {
		t.Fatalf("get(ana) = (%v, %v, %+v)", found, err, out)
	}
	if h := lastAuthorization(got); h != "Bearer at-ana" {
		t.Errorf("para a Ana, Authorization = %q, esperado Bearer at-ana", h)
	}

	if _, err := c.get(context.Background(), "bia", "/me/player", nil, &out); err != nil {
		t.Fatal(err)
	}
	if h := lastAuthorization(got); h != "Bearer at-bia" {
		t.Errorf("para a Bia, Authorization = %q, esperado Bearer at-bia", h)
	}
}

// Token vencido: a chamada já sai com o token RENOVADO.
func TestGetUsesTheRefreshedToken(t *testing.T) {
	store := newMemStore(map[string]Token{"ana": expiredTok("ana")})
	c, got := newUserClient(t, 200, `{"name":"x"}`, store, &fakeRefresher{})

	var out item
	if _, err := c.get(context.Background(), "ana", "/me/player", nil, &out); err != nil {
		t.Fatal(err)
	}

	if h := lastAuthorization(got); h != "Bearer new-rt-ana" {
		t.Errorf("Authorization = %q, esperado Bearer new-rt-ana (o token renovado)", h)
	}
	if store.token("ana") != renewed("rt-ana") {
		t.Errorf("o token renovado deveria estar gravado: %+v", store.token("ana"))
	}
}

// Sem token do usuário: ErrNoToken e o Spotify NEM é chamado.
func TestGetWithoutTokenNeverCallsSpotify(t *testing.T) {
	c, got := newUserClient(t, 200, `{}`, newMemStore(nil), &fakeRefresher{})

	var out item
	found, err := c.get(context.Background(), "ninguem", "/me/player", nil, &out)

	if !errors.Is(err, ErrNoToken) || found {
		t.Errorf("get = (%v, %v), esperado (false, ErrNoToken)", found, err)
	}
	if got.calls != 0 {
		t.Errorf("o Spotify foi chamado %d vez(es) sem haver token", got.calls)
	}
}

// O get só ACRESCENTA o token: 204 e erros do Spotify continuam como no getWithToken.
func TestGetKeepsGetWithTokenSemantics(t *testing.T) {
	store := newMemStore(map[string]Token{"ana": validTok("ana")})

	t.Run("204 não é erro", func(t *testing.T) {
		c, _ := newUserClient(t, 204, ``, store, &fakeRefresher{})
		var out item
		found, err := c.get(context.Background(), "ana", "/x", nil, &out)
		if err != nil || found {
			t.Errorf("get = (%v, %v), esperado (false, nil)", found, err)
		}
	})
	t.Run("erro do Spotify continua *APIError", func(t *testing.T) {
		c, _ := newUserClient(t, 429, `{"error":{"message":"rate limit"}}`, store, &fakeRefresher{})
		var out item
		_, err := c.get(context.Background(), "ana", "/x", nil, &out)
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Status != 429 {
			t.Errorf("erro = %v, esperado *APIError com status 429", err)
		}
	})
}
