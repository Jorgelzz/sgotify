package storage

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"testing"
	"time"
)

// Instante fixo e SEM fração de microssegundo (o timestamptz guarda microssegundos,
// então o que sai é igual ao que entrou).
var t0 = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

const (
	ana = "ana"
	bia = "bia"
)

// O PlayStore tem que satisfazer o contrato que os services e o coletor vão usar.
var _ Store = (*PlayStore)(nil)

func play(at time.Time, trackID string) Play {
	return Play{
		PlayedAt:      at,
		TrackID:       trackID,
		TrackName:     "Nome " + trackID,
		Artist:        "Artista " + trackID,
		AlbumImageURL: "https://img.example/" + trackID,
	}
}

func mustAdd(t *testing.T, s *PlayStore, user string, plays ...Play) int {
	t.Helper()
	n, err := s.Add(context.Background(), user, plays)
	if err != nil {
		t.Fatalf("Add(%s): %v", user, err)
	}
	return n
}

func mustBetween(t *testing.T, s *PlayStore, user string, from, to time.Time) []Play {
	t.Helper()
	got, err := s.Between(context.Background(), user, from, to)
	if err != nil {
		t.Fatalf("Between(%s): %v", user, err)
	}
	return got
}

func trackIDs(plays []Play) []string {
	ids := make([]string, 0, len(plays))
	for _, p := range plays {
		ids = append(ids, p.TrackID)
	}
	return ids
}

// A janela larga o bastante para pegar tudo o que os testes guardam.
var (
	wideFrom = t0.Add(-24 * time.Hour)
	wideTo   = t0.Add(24 * time.Hour)
)

// ------------------------------------------------- sem banco (rodam sempre)

// Usuário vazio é recusado em TODOS os métodos, e ANTES de qualquer consulta: o
// store com db nil prova isso (se tocasse no banco, daria pânico). Uma linha com
// dono "" seria um histórico sem dono, aberto a qualquer sessão mal montada.
func TestPlayStoreRejectsEmptyUserID(t *testing.T) {
	ctx := context.Background()
	s := NewPlayStore(nil)

	if _, err := s.Add(ctx, "", []Play{play(t0, "t1")}); !errors.Is(err, ErrEmptyUserID) {
		t.Errorf("Add: err = %v, esperado ErrEmptyUserID", err)
	}
	// Mesmo com a lista vazia: a validação do dono vem primeiro.
	if _, err := s.Add(ctx, "", nil); !errors.Is(err, ErrEmptyUserID) {
		t.Errorf("Add com lista vazia: err = %v, esperado ErrEmptyUserID", err)
	}
	if _, err := s.Between(ctx, "", wideFrom, wideTo); !errors.Is(err, ErrEmptyUserID) {
		t.Errorf("Between: err = %v, esperado ErrEmptyUserID", err)
	}
	if _, err := s.LastPlayedAt(ctx, ""); !errors.Is(err, ErrEmptyUserID) {
		t.Errorf("LastPlayedAt: err = %v, esperado ErrEmptyUserID", err)
	}
}

// Lista vazia: (0, nil) sem abrir transação nem tocar no banco (db nil provaria).
func TestAddWithEmptyListDoesNotTouchTheDatabase(t *testing.T) {
	s := NewPlayStore(nil)

	for name, plays := range map[string][]Play{"nil": nil, "vazia": {}} {
		n, err := s.Add(context.Background(), ana, plays)

		if n != 0 || err != nil {
			t.Errorf("lista %s: (%d, %v), esperado (0, nil)", name, n, err)
		}
	}
}

// -------------------------------------------------------- com banco (TEST_DB_URL)

// Ida e volta: o que se guarda é o que se lê, em ordem de data, e a data volta em
// UTC mesmo que tenha sido escrita em outro fuso (o instante é o mesmo).
func TestPlayStoreAddAndBetweenRoundTrip(t *testing.T) {
	s := NewPlayStore(testDB(t))
	saoPaulo := time.FixedZone("BRT", -3*60*60)
	later := play(t0.Add(time.Hour).In(saoPaulo), "t2") // escrito em outro fuso
	earlier := play(t0, "t1")

	// Entrada fora de ordem: a saída vem ordenada por data.
	if n := mustAdd(t, s, ana, later, earlier); n != 2 {
		t.Fatalf("Add devolveu %d, esperado 2", n)
	}
	got := mustBetween(t, s, ana, wideFrom, wideTo)

	if len(got) != 2 {
		t.Fatalf("Between devolveu %d plays, esperado 2", len(got))
	}
	if got[0].TrackID != "t1" || got[1].TrackID != "t2" {
		t.Errorf("ordem = %v, esperado [t1 t2] (por data)", trackIDs(got))
	}
	for i, want := range []Play{earlier, later} {
		g := got[i]
		if !g.PlayedAt.Equal(want.PlayedAt) {
			t.Errorf("[%d] PlayedAt = %v, esperado o mesmo instante de %v", i, g.PlayedAt, want.PlayedAt)
		}
		if g.PlayedAt.Location() != time.UTC {
			t.Errorf("[%d] PlayedAt veio no fuso %v, esperado UTC", i, g.PlayedAt.Location())
		}
		if g.TrackID != want.TrackID || g.TrackName != want.TrackName || g.Artist != want.Artist || g.AlbumImageURL != want.AlbumImageURL {
			t.Errorf("[%d] = %+v, esperado %+v", i, g, want)
		}
	}
}

// Capa vazia é válida (nem todo play tem imagem) e volta vazia.
func TestPlayStoreKeepsAnEmptyAlbumImage(t *testing.T) {
	s := NewPlayStore(testDB(t))
	p := play(t0, "t1")
	p.AlbumImageURL = ""

	mustAdd(t, s, ana, p)
	got := mustBetween(t, s, ana, wideFrom, wideTo)

	if len(got) != 1 || got[0].AlbumImageURL != "" {
		t.Errorf("got = %+v, esperado 1 play com capa vazia", got)
	}
}

// Repetir o lote NÃO duplica e devolve só os NOVOS: o coletor roda de novo sobre
// as mesmas faixas o tempo todo, e isso precisa ser inofensivo (idempotente).
func TestAddIgnoresDuplicatesAndCountsOnlyNewPlays(t *testing.T) {
	s := NewPlayStore(testDB(t))
	batch := []Play{play(t0, "t1"), play(t0.Add(time.Minute), "t2"), play(t0.Add(2*time.Minute), "t3")}

	if n := mustAdd(t, s, ana, batch...); n != 3 {
		t.Fatalf("1º Add = %d, esperado 3", n)
	}
	if n := mustAdd(t, s, ana, batch...); n != 0 {
		t.Errorf("2º Add do MESMO lote = %d, esperado 0", n)
	}
	// Lote misto: 2 já guardados e 1 novo.
	mixed := []Play{batch[0], batch[1], play(t0.Add(3*time.Minute), "t4")}
	if n := mustAdd(t, s, ana, mixed...); n != 1 {
		t.Errorf("Add misto = %d, esperado 1 (só o novo)", n)
	}

	if got := mustBetween(t, s, ana, wideFrom, wideTo); len(got) != 4 {
		t.Errorf("há %d plays guardados, esperado 4 (sem duplicatas)", len(got))
	}
}

// A repetição DENTRO do mesmo lote também conta uma vez só.
func TestAddCountsADuplicateInsideTheSameBatchOnce(t *testing.T) {
	s := NewPlayStore(testDB(t))

	n := mustAdd(t, s, ana, play(t0, "t1"), play(t0, "t1"))

	if n != 1 {
		t.Errorf("Add = %d, esperado 1", n)
	}
}

// O mesmo instante com FAIXAS diferentes são dois plays (a chave é usuário +
// instante + faixa); e a mesma faixa em instantes diferentes também.
func TestPrimaryKeyIsUserInstantAndTrack(t *testing.T) {
	s := NewPlayStore(testDB(t))

	n := mustAdd(t, s, ana,
		play(t0, "t1"),
		play(t0, "t2"),                  // mesmo instante, outra faixa
		play(t0.Add(time.Second), "t1"), // mesma faixa, outro instante
	)

	if n != 3 {
		t.Errorf("Add = %d, esperado 3", n)
	}
}

// TUDO ou NADA: se uma linha do lote falha, nenhuma é guardada (uma transação).
// O byte NUL é recusado pelo Postgres em texto, e vem DEPOIS de uma linha boa.
func TestAddIsAtomic(t *testing.T) {
	db := testDB(t)
	s := NewPlayStore(db)
	good := play(t0, "t1")
	bad := play(t0.Add(time.Minute), "t2")
	bad.TrackName = "nome\x00invalido"

	n, err := s.Add(context.Background(), ana, []Play{good, bad})

	if err == nil {
		t.Fatal("Add com uma linha inválida deveria devolver erro")
	}
	if n != 0 {
		t.Errorf("n = %d com erro, esperado 0", n)
	}
	if got := mustBetween(t, s, ana, wideFrom, wideTo); len(got) != 0 {
		t.Errorf("sobraram %d plays de um lote que falhou (a transação não desfez): %v", len(got), trackIDs(got))
	}
	// Sem o Rollback, a transação do lote que falhou continuaria aberta: a conexão
	// ficaria presa no pool (e as travas no banco) até o ctx morrer.
	if inUse := db.Stats().InUse; inUse != 0 {
		t.Errorf("%d conexão(ões) ficaram presas depois do Add que falhou (faltou o Rollback)", inUse)
	}
}

// E no caminho de SUCESSO a conexão também volta ao pool (o Commit a libera).
func TestAddReleasesTheConnectionOnSuccess(t *testing.T) {
	db := testDB(t)
	s := NewPlayStore(db)

	mustAdd(t, s, ana, play(t0, "t1"))

	if inUse := db.Stats().InUse; inUse != 0 {
		t.Errorf("%d conexão(ões) presas depois de um Add bem sucedido", inUse)
	}
}

// Início INCLUSIVO, fim EXCLUSIVO: [from, to). Assim janelas vizinhas (dia a dia,
// mês a mês) nunca contam o mesmo play duas vezes nem deixam um escapar.
func TestBetweenBoundaries(t *testing.T) {
	s := NewPlayStore(testDB(t))
	from, to := t0, t0.Add(time.Hour)
	mustAdd(t, s, ana,
		play(from.Add(-time.Microsecond), "antes"), // logo antes do início: fora
		play(from, "no-inicio"),                    // exatamente no início: DENTRO
		play(to.Add(-time.Microsecond), "no-fim"),  // logo antes do fim: dentro
		play(to, "no-limite"),                      // exatamente no fim: FORA
		play(to.Add(time.Minute), "depois"),
	)

	got := trackIDs(mustBetween(t, s, ana, from, to))

	if want := []string{"no-inicio", "no-fim"}; !slices.Equal(got, want) {
		t.Errorf("Between = %v, esperado %v", got, want)
	}
}

// A ordem por data é do CONTRATO, não coincidência do índice: com índices
// desligados o Postgres lê na ordem de inserção, e só o ORDER BY põe em ordem. (Com
// os índices ligados, a chave primária devolve ordenado por acaso e o teste
// passaria mesmo sem o ORDER BY.)
func TestBetweenOrdersByDateNotByInsertionOrder(t *testing.T) {
	testDB(t) // limpa e migra o banco de teste
	u, err := url.Parse(testDSN(t))
	if err != nil {
		t.Fatal("TEST_DB_URL inválida")
	}
	q := u.Query()
	for _, param := range []string{"enable_indexscan", "enable_bitmapscan", "enable_indexonlyscan"} {
		q.Set(param, "off") // o pgx envia como parâmetro de sessão
	}
	u.RawQuery = q.Encode()
	db, err := Open(context.Background(), u.String())
	if err != nil {
		t.Fatalf("abrindo o banco de teste: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	var setting string
	if err := db.QueryRow("SHOW enable_indexscan").Scan(&setting); err != nil || setting != "off" {
		t.Fatalf("enable_indexscan = %q (%v): sem isso o teste perderia o poder de pegar a falta do ORDER BY", setting, err)
	}
	s := NewPlayStore(db)

	// Inseridos do mais novo para o mais antigo.
	mustAdd(t, s, ana, play(t0.Add(2*time.Hour), "c"), play(t0.Add(time.Hour), "b"), play(t0, "a"))
	got := trackIDs(mustBetween(t, s, ana, wideFrom, wideTo))

	if want := []string{"a", "b", "c"}; !slices.Equal(got, want) {
		t.Errorf("Between = %v, esperado %v (por data, e não pela ordem de inserção)", got, want)
	}
}

// Janela que dá em nada devolve lista vazia, sem erro.
func TestBetweenWithNoPlaysIsEmpty(t *testing.T) {
	s := NewPlayStore(testDB(t))
	mustAdd(t, s, ana, play(t0, "t1"))

	got := mustBetween(t, s, ana, t0.Add(time.Hour), t0.Add(2*time.Hour))

	if len(got) != 0 {
		t.Errorf("Between = %v, esperado vazio", got)
	}
}

// ISOLAMENTO: a consulta de A NUNCA devolve plays de B (e vice-versa). É a
// garantia central do multiusuário.
func TestBetweenOnlyReturnsTheUsersOwnPlays(t *testing.T) {
	s := NewPlayStore(testDB(t))
	mustAdd(t, s, ana, play(t0, "da-ana-1"), play(t0.Add(time.Minute), "da-ana-2"))
	mustAdd(t, s, bia, play(t0.Add(2*time.Minute), "da-bia-1"), play(t0.Add(3*time.Minute), "da-bia-2"), play(t0.Add(4*time.Minute), "da-bia-3"))

	gotAna := trackIDs(mustBetween(t, s, ana, wideFrom, wideTo))
	gotBia := trackIDs(mustBetween(t, s, bia, wideFrom, wideTo))

	if want := []string{"da-ana-1", "da-ana-2"}; !slices.Equal(gotAna, want) {
		t.Errorf("Between(ana) = %v, esperado %v", gotAna, want)
	}
	if want := []string{"da-bia-1", "da-bia-2", "da-bia-3"}; !slices.Equal(gotBia, want) {
		t.Errorf("Between(bia) = %v, esperado %v", gotBia, want)
	}
}

// O MESMO play (mesmo instante e faixa) para duas pessoas vira duas linhas: o
// dono faz parte da chave. Ouvir a mesma música no mesmo segundo é plausível; um
// não pode "engolir" o play do outro.
func TestSamePlayForTwoUsersIsTwoRows(t *testing.T) {
	s := NewPlayStore(testDB(t))
	p := play(t0, "t1")

	nAna := mustAdd(t, s, ana, p)
	nBia := mustAdd(t, s, bia, p)

	if nAna != 1 || nBia != 1 {
		t.Errorf("Add = (%d, %d), esperado (1, 1)", nAna, nBia)
	}
	for _, u := range []string{ana, bia} {
		if got := mustBetween(t, s, u, wideFrom, wideTo); len(got) != 1 {
			t.Errorf("%s tem %d plays, esperado 1", u, len(got))
		}
	}
}

func TestLastPlayedAt(t *testing.T) {
	ctx := context.Background()
	s := NewPlayStore(testDB(t))
	mustAdd(t, s, ana, play(t0, "t1"), play(t0.Add(3*time.Hour), "t2"), play(t0.Add(time.Hour), "t3"))
	mustAdd(t, s, bia, play(t0.Add(10*time.Hour), "t9")) // mais recente de todos, mas é da Bia

	gotAna, err := s.LastPlayedAt(ctx, ana)
	if err != nil {
		t.Fatal(err)
	}
	gotBia, err := s.LastPlayedAt(ctx, bia)
	if err != nil {
		t.Fatal(err)
	}

	if want := t0.Add(3 * time.Hour); !gotAna.Equal(want) {
		t.Errorf("ana = %v, esperado %v (o play da Bia não conta)", gotAna, want)
	}
	if want := t0.Add(10 * time.Hour); !gotBia.Equal(want) {
		t.Errorf("bia = %v, esperado %v", gotBia, want)
	}
	if gotAna.Location() != time.UTC {
		t.Errorf("veio no fuso %v, esperado UTC", gotAna.Location())
	}
}

// Quem nunca tocou nada: zero (e não erro). O coletor lê isso como "sem filtro".
func TestLastPlayedAtWithoutPlaysIsZero(t *testing.T) {
	s := NewPlayStore(testDB(t))
	mustAdd(t, s, ana, play(t0, "t1")) // só para haver dados de OUTRA pessoa

	got, err := s.LastPlayedAt(context.Background(), "nunca-tocou")

	if err != nil {
		t.Fatalf("err = %v, esperado nil (sem plays não é erro)", err)
	}
	if !got.IsZero() {
		t.Errorf("got = %v, esperado o tempo zero", got)
	}
}

// O id do usuário vem de fora (do Spotify): é DADO, nunca pedaço de SQL. Um id
// malicioso só encontra a si mesmo, nunca os plays dos outros.
func TestUserIDIsNeverTreatedAsSQL(t *testing.T) {
	ctx := context.Background()
	s := NewPlayStore(testDB(t))
	mustAdd(t, s, ana, play(t0, "da-ana"))
	evil := "x' OR '1'='1"

	if got := mustBetween(t, s, evil, wideFrom, wideTo); len(got) != 0 {
		t.Errorf("Between com id malicioso devolveu %v: vazou dados de outro usuário", trackIDs(got))
	}
	last, err := s.LastPlayedAt(ctx, evil)
	if err != nil || !last.IsZero() {
		t.Errorf("LastPlayedAt com id malicioso = (%v, %v), esperado (zero, nil)", last, err)
	}
	// Gravar com esse id cria só a linha DELE; e a Ana continua só com o que é dela.
	if n := mustAdd(t, s, evil, play(t0.Add(time.Minute), "do-evil")); n != 1 {
		t.Errorf("Add com id malicioso = %d, esperado 1", n)
	}
	if got := trackIDs(mustBetween(t, s, ana, wideFrom, wideTo)); !slices.Equal(got, []string{"da-ana"}) {
		t.Errorf("Between(ana) = %v, esperado [da-ana]", got)
	}
	if got := trackIDs(mustBetween(t, s, evil, wideFrom, wideTo)); !slices.Equal(got, []string{"do-evil"}) {
		t.Errorf("Between(evil) = %v, esperado [do-evil]", got)
	}
}

// Banco fora do ar: o erro sobe (e o método diz o que falhou), sem pânico.
func TestPlayStoreReportsDatabaseErrors(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	s := NewPlayStore(db)
	db.Close()

	if _, err := s.Add(ctx, ana, []Play{play(t0, "t1")}); err == nil {
		t.Error("Add com o banco fechado deveria devolver erro")
	}
	if _, err := s.Between(ctx, ana, wideFrom, wideTo); err == nil {
		t.Error("Between com o banco fechado deveria devolver erro")
	}
	if _, err := s.LastPlayedAt(ctx, ana); err == nil {
		t.Error("LastPlayedAt com o banco fechado deveria devolver erro")
	}
}
