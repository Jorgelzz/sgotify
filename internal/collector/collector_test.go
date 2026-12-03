package collector

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jorgelzz/sgotify/internal/spotify"
	"github.com/jorgelzz/sgotify/internal/storage"
)

var t0 = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

var errBoom = errors.New("boom")

// ------------------------------------------------------------------ fakes

// fakeHistory é o spotify.Client de brinquedo: devolve o histórico programado POR
// USUÁRIO e, como o Spotify de verdade, só o que veio DEPOIS do `after`
// (ignoreAfter liga o modo "relê tudo", para provar a idempotência do coletor).
type fakeHistory struct {
	mu          sync.Mutex
	items       map[string][]spotify.PlayedItem
	errs        map[string]error
	ignoreAfter bool
	onCall      func(userID string) // gancho (ex.: cancelar o ctx no meio da rodada)
	calls       []string            // usuários consultados, em ordem
	afters      map[string][]time.Time
}

func newHistory() *fakeHistory {
	return &fakeHistory{
		items:  map[string][]spotify.PlayedItem{},
		errs:   map[string]error{},
		afters: map[string][]time.Time{},
	}
}

func (f *fakeHistory) RecentlyPlayed(ctx context.Context, userID string, after time.Time) ([]spotify.PlayedItem, error) {
	f.mu.Lock()
	f.calls = append(f.calls, userID)
	f.afters[userID] = append(f.afters[userID], after)
	hook, err, items, ignore := f.onCall, f.errs[userID], f.items[userID], f.ignoreAfter
	f.mu.Unlock()

	if hook != nil {
		hook(userID)
	}
	if err != nil {
		return nil, err
	}
	var out []spotify.PlayedItem
	for _, it := range items {
		if ignore || after.IsZero() || it.PlayedAt.After(after) {
			out = append(out, it)
		}
	}
	return out, nil
}

func (f *fakeHistory) setItems(user string, items ...spotify.PlayedItem) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.items[user] = items
}

func (f *fakeHistory) calledUsers() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func (f *fakeHistory) callCount() int { return len(f.calledUsers()) }

func (f *fakeHistory) afterValues(user string) []time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.afters[user])
}

// fakeUsers é a lista de quem já entrou (o TokenStore de verdade, no programa).
type fakeUsers struct {
	mu        sync.Mutex
	ids       []string
	err       error
	panicWith any // se não for nil, a listagem entra em pânico com este valor
	calls     int
}

func (f *fakeUsers) Users(ctx context.Context) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.panicWith != nil {
		panic(f.panicWith)
	}
	if f.err != nil {
		return nil, f.err
	}
	return slices.Clone(f.ids), nil
}

func (f *fakeUsers) add(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ids = append(f.ids, id)
}

func (f *fakeUsers) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// memPlays é um storage.Store em memória: uma "gaveta" por usuário, chave
// (instante, faixa), como o banco de verdade.
type memPlays struct {
	mu      sync.Mutex
	byUser  map[string]map[string]storage.Play
	lastErr error
	addErr  error
	addUser []string // dono de cada chamada ao Add
}

func newPlays() *memPlays { return &memPlays{byUser: map[string]map[string]storage.Play{}} }

func (m *memPlays) Add(ctx context.Context, userID string, plays []storage.Play) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.addUser = append(m.addUser, userID)
	if m.addErr != nil {
		return 0, m.addErr
	}
	if m.byUser[userID] == nil {
		m.byUser[userID] = map[string]storage.Play{}
	}
	added := 0
	for _, p := range plays {
		key := p.PlayedAt.UTC().Format(time.RFC3339Nano) + "|" + p.TrackID
		if _, dup := m.byUser[userID][key]; !dup {
			m.byUser[userID][key] = p
			added++
		}
	}
	return added, nil
}

func (m *memPlays) Between(ctx context.Context, userID string, from, to time.Time) ([]storage.Play, error) {
	return m.all(userID), nil
}

func (m *memPlays) LastPlayedAt(ctx context.Context, userID string) (time.Time, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.lastErr != nil {
		return time.Time{}, m.lastErr
	}
	var last time.Time
	for _, p := range m.byUser[userID] {
		if p.PlayedAt.After(last) {
			last = p.PlayedAt
		}
	}
	return last, nil
}

// all devolve os plays do usuário, do mais antigo ao mais novo.
func (m *memPlays) all(userID string) []storage.Play {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []storage.Play
	for _, p := range m.byUser[userID] {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PlayedAt.Before(out[j].PlayedAt) })
	return out
}

func (m *memPlays) addCalls() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.addUser)
}

// seed põe um play já guardado (o histórico que o coletor deve continuar).
func (m *memPlays) seed(userID string, at time.Time, trackID string) {
	if _, err := m.Add(context.Background(), userID, []storage.Play{{PlayedAt: at, TrackID: trackID}}); err != nil {
		panic(err)
	}
	m.mu.Lock()
	m.addUser = nil // o seed não conta como chamada do coletor
	m.mu.Unlock()
}

// ------------------------------------------------------------------ helpers

// item monta um item de histórico simples.
func item(at time.Time, id string) spotify.PlayedItem {
	return spotify.PlayedItem{
		PlayedAt: at,
		Track: spotify.Track{
			ID:      id,
			Name:    "Nome " + id,
			Artists: []spotify.Artist{{Name: "Artista " + id}},
			Album:   spotify.Album{Images: []spotify.Image{{URL: "img-" + id}}},
		},
	}
}

func ids(plays []storage.Play) []string {
	out := make([]string, 0, len(plays))
	for _, p := range plays {
		out = append(out, p.TrackID)
	}
	return out
}

// syncBuffer é um bytes.Buffer seguro para o teste LER enquanto o Run ESCREVE.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// captureLog desvia o log para um buffer (o coletor registra o que faz).
func captureLog(t *testing.T) *syncBuffer {
	t.Helper()
	buf := &syncBuffer{}
	oldOut, oldFlags := log.Writer(), log.Flags()
	log.SetOutput(buf)
	log.SetFlags(0)
	t.Cleanup(func() { log.SetOutput(oldOut); log.SetFlags(oldFlags) })
	return buf
}

// waitFor espera a condição ficar verdadeira, sem sleep fixo: o teste só demora o
// necessário e não fica instável.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("passaram 3s e não aconteceu: %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

func newCollector(t *testing.T, api *fakeHistory, store *memPlays, users *fakeUsers, interval time.Duration) *Collector {
	t.Helper()
	c, err := New(api, store, users, interval)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return c
}

// ------------------------------------------------------------------ New

func TestNewValidates(t *testing.T) {
	api, store, users := newHistory(), newPlays(), &fakeUsers{}
	tests := []struct {
		name     string
		api      historyAPI
		store    storage.Store
		users    userLister
		interval time.Duration
	}{
		{"sem api", nil, store, users, time.Minute},
		{"sem store", api, nil, users, time.Minute},
		{"sem lista de usuários", api, store, nil, time.Minute},
		{"intervalo zero", api, store, users, 0},
		{"intervalo negativo", api, store, users, -time.Minute},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := New(tt.api, tt.store, tt.users, tt.interval)

			if err == nil || c != nil {
				t.Errorf("deveria recusar (erro e nil), veio (%v, %v)", c, err)
			}
		})
	}
	if c, err := New(api, store, users, time.Minute); err != nil || c == nil {
		t.Errorf("configuração válida recusada: (%v, %v)", c, err)
	}
}

// ------------------------------------------------------- dados insuficientes

// insufficientData decide se um item NÃO TEM o que é preciso para ser guardado.
// Sem ID não há como contar "a mesma faixa"; sem data o play não tem lugar na
// linha do tempo. Nome, artista e capa NÃO são obrigatórios: o item ainda serve.
func TestInsufficientData(t *testing.T) {
	tests := []struct {
		name string
		it   spotify.PlayedItem
		want bool
	}{
		{"completo", item(t0, "t1"), false},
		{"sem id (arquivo local)", item(t0, ""), true},
		{"sem data", item(time.Time{}, "t1"), true},
		{"faixa nula (zerada)", spotify.PlayedItem{PlayedAt: t0}, true},
		{"item todo zerado", spotify.PlayedItem{}, true},
		{"sem nome, artista e capa: ainda serve", spotify.PlayedItem{PlayedAt: t0, Track: spotify.Track{ID: "t1"}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := insufficientData(tt.it); got != tt.want {
				t.Errorf("insufficientData = %v, esperado %v", got, tt.want)
			}
		})
	}
}

// ------------------------------------------------------------------ Collect

// Converte do formato do Spotify para o do banco e guarda: faixa, nome, artistas
// juntos, a capa do MEIO, instante em UTC. Devolve quantos eram novos.
func TestCollectConvertsAndStores(t *testing.T) {
	api, store := newHistory(), newPlays()
	saoPaulo := time.FixedZone("BRT", -3*60*60)
	rich := spotify.PlayedItem{
		PlayedAt: t0.In(saoPaulo), // chega em outro fuso: o instante é o mesmo
		Track: spotify.Track{
			ID: "t1", Name: "Song One",
			Artists: []spotify.Artist{{Name: "Artist A"}, {Name: "Artist B"}},
			Album:   spotify.Album{Images: []spotify.Image{{URL: "u0"}, {URL: "u1"}, {URL: "u2"}}},
		},
	}
	api.setItems(ana, rich)
	c := newCollector(t, api, store, &fakeUsers{}, time.Hour)

	n, err := c.Collect(context.Background(), ana)

	if err != nil || n != 1 {
		t.Fatalf("Collect = (%d, %v), esperado (1, nil)", n, err)
	}
	got := store.all(ana)
	if len(got) != 1 {
		t.Fatalf("%d plays guardados, esperado 1", len(got))
	}
	p := got[0]
	if p.TrackID != "t1" || p.TrackName != "Song One" || p.Artist != "Artist A, Artist B" || p.AlbumImageURL != "u1" {
		t.Errorf("play guardado = %+v", p)
	}
	if !p.PlayedAt.Equal(t0) || p.PlayedAt.Location() != time.UTC {
		t.Errorf("PlayedAt = %v (%v), esperado o instante %v em UTC", p.PlayedAt, p.PlayedAt.Location(), t0)
	}
}

// O `after` é o ÚLTIMO play DO USUÁRIO (o que o coletor já tem), e cada usuário
// tem o seu: o da Ana nunca vira filtro da Bia.
func TestCollectUsesTheUsersOwnLastPlayAsAfter(t *testing.T) {
	api, store := newHistory(), newPlays()
	store.seed(ana, t0, "velha-da-ana")
	store.seed(bia, t0.Add(5*time.Hour), "velha-da-bia")
	// "quem nunca coletou" é o carlos.
	c := newCollector(t, api, store, &fakeUsers{}, time.Hour)

	for _, u := range []string{ana, bia, "carlos"} {
		if _, err := c.Collect(context.Background(), u); err != nil {
			t.Fatal(err)
		}
	}

	if got := api.afterValues(ana); len(got) != 1 || !got[0].Equal(t0) {
		t.Errorf("after da Ana = %v, esperado [%v]", got, t0)
	}
	if got, want := api.afterValues(bia), t0.Add(5*time.Hour); len(got) != 1 || !got[0].Equal(want) {
		t.Errorf("after da Bia = %v, esperado [%v]", got, want)
	}
	if got := api.afterValues("carlos"); len(got) != 1 || !got[0].IsZero() {
		t.Errorf("após do Carlos (nunca coletou) = %v, esperado o tempo zero (sem filtro)", got)
	}
}

// IDEMPOTENTE: coletar de novo as mesmas faixas não duplica e devolve 0. Aqui o
// Spotify de brinquedo IGNORA o after e devolve tudo de novo, então quem impede a
// duplicata é só a gravação (o caso real, se o after falhar por qualquer motivo).
func TestCollectIsIdempotent(t *testing.T) {
	api, store := newHistory(), newPlays()
	api.ignoreAfter = true
	api.setItems(ana, item(t0, "t1"), item(t0.Add(time.Minute), "t2"))
	c := newCollector(t, api, store, &fakeUsers{}, time.Hour)

	first, err1 := c.Collect(context.Background(), ana)
	second, err2 := c.Collect(context.Background(), ana)

	if err1 != nil || err2 != nil {
		t.Fatalf("erros: %v / %v", err1, err2)
	}
	if first != 2 || second != 0 {
		t.Errorf("novos = (%d, %d), esperado (2, 0)", first, second)
	}
	if got := store.all(ana); len(got) != 2 {
		t.Errorf("%d plays guardados, esperado 2 (sem duplicata)", len(got))
	}
}

// Só o que veio DEPOIS do último play entra: rodada 2 pega só o novo.
func TestCollectOnlyAddsWhatIsNew(t *testing.T) {
	api, store := newHistory(), newPlays()
	api.setItems(ana, item(t0, "t1"))
	c := newCollector(t, api, store, &fakeUsers{}, time.Hour)
	if _, err := c.Collect(context.Background(), ana); err != nil {
		t.Fatal(err)
	}

	api.setItems(ana, item(t0, "t1"), item(t0.Add(10*time.Minute), "t2")) // o Spotify repete o t1
	n, err := c.Collect(context.Background(), ana)

	if err != nil || n != 1 {
		t.Errorf("2ª coleta = (%d, %v), esperado (1, nil)", n, err)
	}
	if got := ids(store.all(ana)); !slices.Equal(got, []string{"t1", "t2"}) {
		t.Errorf("guardados = %v, esperado [t1 t2]", got)
	}
}

// Faixa sem ID (arquivo local) não vai para o banco: sem ID não dá para contar
// "quantas vezes ouviu a mesma faixa". Item sem data também não (viraria o ano 1).
func TestCollectIgnoresUnusableItems(t *testing.T) {
	api, store := newHistory(), newPlays()
	api.setItems(ana,
		item(t0, "t1"),
		item(t0.Add(time.Minute), ""), // arquivo local: sem id
		item(time.Time{}, "sem-data"), // sem played_at
		item(t0.Add(2*time.Minute), "t2"),
	)
	c := newCollector(t, api, store, &fakeUsers{}, time.Hour)

	n, err := c.Collect(context.Background(), ana)

	if err != nil || n != 2 {
		t.Fatalf("Collect = (%d, %v), esperado (2, nil)", n, err)
	}
	if got := ids(store.all(ana)); !slices.Equal(got, []string{"t1", "t2"}) {
		t.Errorf("guardados = %v, esperado [t1 t2]", got)
	}
}

// Cada usuário com os seus plays: a coleta da Ana grava SÓ na gaveta da Ana.
func TestCollectKeepsEachUsersPlaysSeparate(t *testing.T) {
	api, store := newHistory(), newPlays()
	api.setItems(ana, item(t0, "da-ana"))
	api.setItems(bia, item(t0, "da-bia-1"), item(t0.Add(time.Minute), "da-bia-2"))
	c := newCollector(t, api, store, &fakeUsers{}, time.Hour)

	if _, err := c.Collect(context.Background(), ana); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Collect(context.Background(), bia); err != nil {
		t.Fatal(err)
	}

	if got := ids(store.all(ana)); !slices.Equal(got, []string{"da-ana"}) {
		t.Errorf("plays da Ana = %v", got)
	}
	if got := ids(store.all(bia)); !slices.Equal(got, []string{"da-bia-1", "da-bia-2"}) {
		t.Errorf("plays da Bia = %v", got)
	}
}

// Erros SOBEM (e com o motivo, para quem chama olhar com errors.Is).
func TestCollectPropagatesErrors(t *testing.T) {
	t.Run("erro do Spotify", func(t *testing.T) {
		api, store := newHistory(), newPlays()
		api.errs[ana] = errBoom
		c := newCollector(t, api, store, &fakeUsers{}, time.Hour)

		n, err := c.Collect(context.Background(), ana)

		if !errors.Is(err, errBoom) || n != 0 {
			t.Errorf("Collect = (%d, %v), esperado (0, errBoom)", n, err)
		}
		if store.addCalls() != 0 {
			t.Error("não deveria gravar nada quando o Spotify falha")
		}
	})
	t.Run("sem login (ErrNoToken)", func(t *testing.T) {
		api, store := newHistory(), newPlays()
		api.errs[ana] = fmt.Errorf("lendo o token: %w", spotify.ErrNoToken)
		c := newCollector(t, api, store, &fakeUsers{}, time.Hour)

		_, err := c.Collect(context.Background(), ana)

		if !errors.Is(err, spotify.ErrNoToken) {
			t.Errorf("erro = %v, esperado que preserve ErrNoToken (o coletor usa para pular a pessoa)", err)
		}
	})
	t.Run("falha ao ler o último play", func(t *testing.T) {
		api, store := newHistory(), newPlays()
		store.lastErr = errBoom
		c := newCollector(t, api, store, &fakeUsers{}, time.Hour)

		_, err := c.Collect(context.Background(), ana)

		if !errors.Is(err, errBoom) {
			t.Errorf("erro = %v, esperado errBoom", err)
		}
		if api.callCount() != 0 {
			t.Error("sem saber o último play, o Spotify nem deve ser chamado")
		}
	})
	t.Run("falha ao gravar", func(t *testing.T) {
		api, store := newHistory(), newPlays()
		api.setItems(ana, item(t0, "t1"))
		store.addErr = errBoom
		c := newCollector(t, api, store, &fakeUsers{}, time.Hour)

		n, err := c.Collect(context.Background(), ana)

		if !errors.Is(err, errBoom) || n != 0 {
			t.Errorf("Collect = (%d, %v), esperado (0, errBoom)", n, err)
		}
	})
}

func TestCollectRejectsEmptyUserID(t *testing.T) {
	api, store := newHistory(), newPlays()
	c := newCollector(t, api, store, &fakeUsers{}, time.Hour)

	_, err := c.Collect(context.Background(), "")

	if !errors.Is(err, storage.ErrEmptyUserID) {
		t.Errorf("erro = %v, esperado storage.ErrEmptyUserID", err)
	}
	if api.callCount() != 0 || store.addCalls() != 0 {
		t.Error("usuário vazio não pode chegar ao Spotify nem ao banco")
	}
}

// ------------------------------------------------------------------ rodada

const (
	ana = "ana"
	bia = "bia"
	cai = "cai"
)

// A falha de UM usuário não impede os outros: o segundo falha e o terceiro ainda
// é coletado. O erro vai para o log, com o id de quem falhou.
func TestRoundContinuesAfterOneUserFails(t *testing.T) {
	logs := captureLog(t)
	api, store := newHistory(), newPlays()
	api.setItems(ana, item(t0, "da-ana"))
	api.errs[bia] = errBoom
	api.setItems(cai, item(t0, "do-cai-1"), item(t0.Add(time.Minute), "do-cai-2"))
	c := newCollector(t, api, store, &fakeUsers{ids: []string{ana, bia, cai}}, time.Hour)

	c.collectAllAndLog(context.Background())

	if got := api.calledUsers(); !slices.Equal(got, []string{ana, bia, cai}) {
		t.Errorf("usuários consultados = %v, esperado os três, em ordem", got)
	}
	if got := ids(store.all(ana)); !slices.Equal(got, []string{"da-ana"}) {
		t.Errorf("a Ana (antes da falha) = %v", got)
	}
	if got := ids(store.all(cai)); !slices.Equal(got, []string{"do-cai-1", "do-cai-2"}) {
		t.Errorf("o Cai (depois da falha) = %v: a falha da Bia o impediu de ser coletado", got)
	}
	out := logs.String()
	if !strings.Contains(out, bia) || !strings.Contains(out, "boom") {
		t.Errorf("o log deveria dizer QUEM falhou e por quê; veio:\n%s", out)
	}
	if !strings.Contains(out, "3 usuário(s), 3 play(s) novo(s), 1 falha(s)") {
		t.Errorf("faltou o resumo da rodada; veio:\n%s", out)
	}
}

// Quem não tem login válido (nunca entrou de novo, ou revogou o acesso) é PULADO,
// sem contar como falha do sistema, e os outros seguem.
func TestRoundSkipsUsersWithoutValidLogin(t *testing.T) {
	logs := captureLog(t)
	api, store := newHistory(), newPlays()
	api.errs[ana] = fmt.Errorf("x: %w", spotify.ErrNoToken)
	api.setItems(bia, item(t0, "da-bia"))
	c := newCollector(t, api, store, &fakeUsers{ids: []string{ana, bia}}, time.Hour)

	c.collectAllAndLog(context.Background())

	if got := ids(store.all(bia)); !slices.Equal(got, []string{"da-bia"}) {
		t.Errorf("a Bia = %v", got)
	}
	out := logs.String()
	if !strings.Contains(out, ana) || !strings.Contains(out, "entrar de novo") {
		t.Errorf("o log deveria dizer que a Ana precisa entrar de novo; veio:\n%s", out)
	}
	if !strings.Contains(out, "2 usuário(s), 1 play(s) novo(s), 0 falha(s), 1 sem login válido") {
		t.Errorf("o resumo deveria separar 'sem login' de 'falha'; veio:\n%s", out)
	}
}

// PÂNICO na coleta de UM usuário: o coletor recupera, registra com a pilha de
// chamadas (um pânico é um bug, e a pilha mostra onde) e conta como falha DELE; os
// outros seguem. Sem o recover, o pânico numa goroutine derruba o programa inteiro
// (o servidor HTTP junto). É um pânico de verdade (escrita em mapa nulo), não só
// panic("x"): erros de execução também são recuperados.
func TestRoundSurvivesAPanicForOneUser(t *testing.T) {
	logs := captureLog(t)
	api, store := newHistory(), newPlays()
	api.setItems(ana, item(t0, "da-ana"))
	api.setItems(cai, item(t0, "do-cai"))
	api.onCall = func(id string) {
		if id == bia {
			var m map[string]int
			m["x"] = 1
		}
	}
	c := newCollector(t, api, store, &fakeUsers{ids: []string{ana, bia, cai}}, time.Hour)

	c.collectAllAndLog(context.Background()) // se o pânico escapar, o teste inteiro cai aqui

	if got := api.calledUsers(); !slices.Equal(got, []string{ana, bia, cai}) {
		t.Errorf("usuários consultados = %v, esperado os três: o pânico da Bia parou a rodada", got)
	}
	if got := ids(store.all(cai)); !slices.Equal(got, []string{"do-cai"}) {
		t.Errorf("o Cai (depois do pânico) = %v", got)
	}
	out := logs.String()
	for _, want := range []string{"PÂNICO", bia, "assignment to entry in nil map", "goroutine"} {
		if !strings.Contains(out, want) {
			t.Errorf("o log deveria conter %q (o que quebrou, em quem e a pilha); veio:\n%s", want, out)
		}
	}
	if !strings.Contains(out, "3 usuário(s), 2 play(s) novo(s), 1 falha(s)") {
		t.Errorf("o pânico deveria contar como falha no resumo; veio:\n%s", out)
	}
}

// O id do usuário vem de fora (do Spotify, via banco) e vai para o log: um id com
// quebra de linha NÃO pode forjar uma linha falsa. Vale nos três caminhos que
// logam o id: falha comum, sem login válido e pânico.
func TestLogsNeverLetAUserIDForgeALogLine(t *testing.T) {
	const evil = "x\nFALSA: linha forjada"
	tests := map[string]func(api *fakeHistory){
		"falha comum": func(api *fakeHistory) { api.errs[evil] = errBoom },
		"sem login":   func(api *fakeHistory) { api.errs[evil] = spotify.ErrNoToken },
		"pânico":      func(api *fakeHistory) { api.onCall = func(string) { panic("bug") } },
	}
	for name, arrange := range tests {
		t.Run(name, func(t *testing.T) {
			logs := captureLog(t)
			api, store := newHistory(), newPlays()
			arrange(api)
			c := newCollector(t, api, store, &fakeUsers{ids: []string{evil}}, time.Hour)

			c.collectAllAndLog(context.Background())

			out := logs.String()
			if !strings.Contains(out, "FALSA") {
				t.Fatalf("o log deveria citar o id (escapado); veio:\n%s", out)
			}
			if strings.Contains(out, "\nFALSA") {
				t.Errorf("o id forjou uma linha no log:\n%s", out)
			}
		})
	}
}

// PÂNICO ao listar os usuários: a rodada é pulada, sem derrubar nada.
func TestRoundSurvivesAPanicWhileListingUsers(t *testing.T) {
	logs := captureLog(t)
	api, store := newHistory(), newPlays()
	c := newCollector(t, api, store, &fakeUsers{panicWith: "bug na lista"}, time.Hour)

	c.collectAllAndLog(context.Background())

	if api.callCount() != 0 {
		t.Error("sem a lista de usuários, ninguém deveria ser coletado")
	}
	out := logs.String()
	for _, want := range []string{"PÂNICO", "bug na lista", "listagem"} {
		if !strings.Contains(out, want) {
			t.Errorf("o log deveria conter %q; veio:\n%s", want, out)
		}
	}
	if strings.Contains(out, "no users logged in yet") {
		t.Errorf("pânico na listagem NÃO é 'ninguém entrou'; veio:\n%s", out)
	}
}

// Ninguém entrou ainda: nenhuma chamada ao Spotify, e o log explica.
func TestRoundWithNoUsers(t *testing.T) {
	logs := captureLog(t)
	api, store := newHistory(), newPlays()
	c := newCollector(t, api, store, &fakeUsers{}, time.Hour)

	c.collectAllAndLog(context.Background())

	if api.callCount() != 0 {
		t.Errorf("o Spotify foi chamado %d vez(es) sem ninguém logado", api.callCount())
	}
	if !strings.Contains(logs.String(), "no users logged in yet") {
		t.Errorf("o log deveria dizer que ninguém entrou; veio:\n%s", logs.String())
	}
}

// Falhou LISTAR os usuários: a rodada é pulada (sem pânico, sem chamar o Spotify)
// e o erro vai para o log.
func TestRoundSkippedWhenListingUsersFails(t *testing.T) {
	logs := captureLog(t)
	api, store := newHistory(), newPlays()
	c := newCollector(t, api, store, &fakeUsers{err: errBoom}, time.Hour)

	c.collectAllAndLog(context.Background())

	if api.callCount() != 0 {
		t.Error("sem a lista de usuários, ninguém deveria ser coletado")
	}
	out := logs.String()
	if !strings.Contains(out, "boom") {
		t.Errorf("o log deveria trazer o erro; veio:\n%s", out)
	}
	if strings.Contains(out, "no users logged in yet") {
		t.Errorf("falha ao listar NÃO é 'ninguém entrou'; veio:\n%s", out)
	}
}

// Cancelado NO MEIO da rodada: para ali (os próximos nem são consultados) e não
// enche o log com "context canceled" de um desligamento normal.
func TestRoundStopsQuietlyWhenCancelledMidway(t *testing.T) {
	logs := captureLog(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	api, store := newHistory(), newPlays()
	api.errs[ana] = context.Canceled
	api.onCall = func(string) { cancel() } // o Ctrl+C chega durante a coleta da Ana
	c := newCollector(t, api, store, &fakeUsers{ids: []string{ana, bia, cai}}, time.Hour)

	c.collectAllAndLog(ctx)

	if got := api.calledUsers(); !slices.Equal(got, []string{ana}) {
		t.Errorf("usuários consultados = %v, esperado só [ana]", got)
	}
	if out := logs.String(); out != "" {
		t.Errorf("o cancelamento não deveria poluir o log; veio:\n%s", out)
	}
}

// Cancelado logo DEPOIS de um usuário terminar com sucesso: o próximo nem é
// consultado. (O teste de cima cancela com erro; este cobre o cancelamento que
// chega entre dois usuários sem erro nenhum.)
func TestRoundStopsBetweenUsersWhenCancelled(t *testing.T) {
	captureLog(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	api, store := newHistory(), newPlays()
	api.setItems(ana, item(t0, "da-ana"))
	api.setItems(bia, item(t0, "da-bia"))
	api.onCall = func(string) { cancel() } // chega durante a Ana, que termina bem
	c := newCollector(t, api, store, &fakeUsers{ids: []string{ana, bia}}, time.Hour)

	c.collectAllAndLog(ctx)

	if got := api.calledUsers(); !slices.Equal(got, []string{ana}) {
		t.Errorf("usuários consultados = %v, esperado só [ana]", got)
	}
}

// Já cancelado ANTES de começar: nem lista os usuários.
func TestRoundDoesNothingWithACancelledContext(t *testing.T) {
	logs := captureLog(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	api, store, users := newHistory(), newPlays(), &fakeUsers{ids: []string{ana}}
	c := newCollector(t, api, store, users, time.Hour)

	c.collectAllAndLog(ctx)

	if users.callCount() != 0 || api.callCount() != 0 {
		t.Errorf("com o ctx cancelado, nada deveria rodar (Users=%d, Spotify=%d)", users.callCount(), api.callCount())
	}
	if logs.String() != "" {
		t.Errorf("não deveria logar; veio:\n%s", logs.String())
	}
}

// ------------------------------------------------------------------ Run

// startRun roda o Run numa goroutine e garante que ele TERMINA ao fim do teste.
func startRun(t *testing.T, c *Collector) (cancel context.CancelFunc, done <-chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	d := make(chan struct{})
	go func() { defer close(d); c.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-d:
		case <-time.After(3 * time.Second):
			t.Error("o Run não terminou depois do cancelamento")
		}
	})
	return cancel, d
}

// Coleta NA HORA (e não só depois do primeiro intervalo): com intervalo de 1 hora,
// os plays já aparecem.
func TestRunCollectsImmediately(t *testing.T) {
	captureLog(t)
	api, store := newHistory(), newPlays()
	api.setItems(ana, item(t0, "t1"))
	c := newCollector(t, api, store, &fakeUsers{ids: []string{ana}}, time.Hour)

	startRun(t, c)

	waitFor(t, "a primeira coleta, sem esperar o intervalo", func() bool { return len(store.all(ana)) == 1 })
}

// E continua coletando a cada intervalo.
func TestRunCollectsPeriodically(t *testing.T) {
	captureLog(t)
	api, store := newHistory(), newPlays()
	c := newCollector(t, api, store, &fakeUsers{ids: []string{ana}}, 5*time.Millisecond)

	startRun(t, c)

	waitFor(t, "pelo menos 3 rodadas", func() bool { return api.callCount() >= 3 })
}

// Quem entra com o servidor ligado é coletado na rodada SEGUINTE: a lista é relida
// a cada rodada.
func TestRunPicksUpUsersWhoLogInLater(t *testing.T) {
	captureLog(t)
	api, store := newHistory(), newPlays()
	api.setItems(ana, item(t0, "da-ana"))
	api.setItems(bia, item(t0, "da-bia"))
	users := &fakeUsers{ids: []string{ana}}
	c := newCollector(t, api, store, users, 5*time.Millisecond)

	startRun(t, c)
	waitFor(t, "a Ana ser coletada", func() bool { return len(store.all(ana)) == 1 })
	users.add(bia) // a Bia faz login agora

	waitFor(t, "a Bia ser coletada numa rodada posterior", func() bool { return len(store.all(bia)) == 1 })
}

// O Run continua vivo depois de pânicos, rodada após rodada: a Bia entra em
// pânico SEMPRE e a Ana continua sendo coletada a cada rodada.
func TestRunKeepsRunningAfterPanics(t *testing.T) {
	captureLog(t)
	api, store := newHistory(), newPlays()
	api.onCall = func(id string) {
		if id == bia {
			panic("bug")
		}
	}
	c := newCollector(t, api, store, &fakeUsers{ids: []string{ana, bia}}, 5*time.Millisecond)
	_, done := startRun(t, c)

	waitFor(t, "3 rodadas da Ana, mesmo com a Bia sempre em pânico", func() bool {
		n := 0
		for _, u := range api.calledUsers() {
			if u == ana {
				n++
			}
		}
		return n >= 3
	})

	select {
	case <-done:
		t.Error("o Run terminou sozinho depois de um pânico")
	default:
	}
}

// Cancelar o ctx PARA o Run (e rápido), mesmo com o próximo intervalo muito longe.
func TestRunStopsWhenTheContextIsCancelled(t *testing.T) {
	captureLog(t)
	api, store := newHistory(), newPlays()
	c := newCollector(t, api, store, &fakeUsers{ids: []string{ana}}, time.Hour)
	cancel, done := startRun(t, c)
	waitFor(t, "a primeira rodada", func() bool { return api.callCount() >= 1 })

	cancel()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("o Run não parou ao cancelar o ctx")
	}
}

// ctx já cancelado: o Run volta sem coletar nada.
func TestRunWithACancelledContextCollectsNothing(t *testing.T) {
	captureLog(t)
	api, store, users := newHistory(), newPlays(), &fakeUsers{ids: []string{ana}}
	c := newCollector(t, api, store, users, time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	done := make(chan struct{})
	go func() { defer close(done); c.Run(ctx) }()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("o Run não voltou com o ctx já cancelado")
	}
	if users.callCount() != 0 || api.callCount() != 0 {
		t.Errorf("nada deveria rodar (Users=%d, Spotify=%d)", users.callCount(), api.callCount())
	}
}

func TestHasUsers(t *testing.T) {
	captureLog(t)
	api, store := newHistory(), newPlays()

	t.Run("sem usuários", func(t *testing.T) {
		c := newCollector(t, api, store, &fakeUsers{}, time.Minute)
		if c.hasUsers(context.Background()) {
			t.Error("hasUsers = true, esperado false")
		}
	})
	t.Run("com usuário logado", func(t *testing.T) {
		c := newCollector(t, api, store, &fakeUsers{ids: []string{ana}}, time.Minute)
		if !c.hasUsers(context.Background()) {
			t.Error("hasUsers = false, esperado true")
		}
	})
	t.Run("erro ao listar usuários", func(t *testing.T) {
		c := newCollector(t, api, store, &fakeUsers{err: errBoom}, time.Minute)
		if c.hasUsers(context.Background()) {
			t.Error("hasUsers = true em erro, esperado false")
		}
	})
}

// Se o servidor subir sem ninguém logado, o Run aguarda pelo timer curto
// (idleInterval) e, assim que o primeiro usuário fizer login, ativa o coletor sem
// esperar o intervalo cheio de coleta (ex.: 20 min).
func TestRunWaitsForFirstUserBeforeActivating(t *testing.T) {
	captureLog(t)
	api, store, users := newHistory(), newPlays(), &fakeUsers{}
	api.setItems(ana, item(t0, "t1"))
	c := newCollector(t, api, store, users, time.Hour)
	c.idleInterval = 5 * time.Millisecond

	startRun(t, c)
	waitFor(t, "pelo menos 2 verificações sem usuários", func() bool { return users.callCount() >= 2 })
	if api.callCount() != 0 {
		t.Fatalf("o Spotify não deveria ser chamado sem usuários, foi %d vez(es)", api.callCount())
	}

	users.add(ana)
	waitFor(t, "ativar o coletor após o primeiro login", func() bool { return len(store.all(ana)) == 1 })
}

// Cancelar o ctx enquanto aguarda o timer do primeiro usuário também encerra na hora.
func TestRunStopsWhileWaitingForFirstUser(t *testing.T) {
	captureLog(t)
	api, store, users := newHistory(), newPlays(), &fakeUsers{}
	c := newCollector(t, api, store, users, time.Hour)
	c.idleInterval = time.Hour

	cancel, done := startRun(t, c)
	waitFor(t, "a verificação inicial de usuários", func() bool { return users.callCount() == 1 })

	cancel()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("o Run não parou ao cancelar o ctx durante a espera por usuários")
	}
}
