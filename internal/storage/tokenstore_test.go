package storage

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jorgelzz/sgotify/internal/spotify"
)

// O TokenStore tem que satisfazer a interface que o pacote spotify declarou.
// (A mesma checagem existe no código de produção; aqui ela fica documentada.)
var _ spotify.TokenStore = (*TokenStore)(nil)

// Instantes sem fração de microssegundo: o Postgres guarda timestamptz com
// precisão de microssegundo, então o que sai é igual ao que entrou.
var (
	expiresA = time.Date(2026, 11, 29, 15, 0, 0, 0, time.UTC)
	expiresB = time.Date(2026, 12, 1, 8, 30, 0, 0, time.UTC)
)

func tokenA() spotify.Token {
	return spotify.Token{AccessToken: "access-A", RefreshToken: "refresh-A", ExpiresAt: expiresA}
}

func tokenB() spotify.Token {
	return spotify.Token{AccessToken: "access-B", RefreshToken: "refresh-B", ExpiresAt: expiresB}
}

// assertToken compara dois tokens campo a campo; o ExpiresAt vai por Equal
// (mesmo INSTANTE, mesmo que o fuso do valor seja outro).
func assertToken(t *testing.T, got, want spotify.Token) {
	t.Helper()
	if got.AccessToken != want.AccessToken {
		t.Errorf("AccessToken = %q, esperado %q", got.AccessToken, want.AccessToken)
	}
	if got.RefreshToken != want.RefreshToken {
		t.Errorf("RefreshToken = %q, esperado %q", got.RefreshToken, want.RefreshToken)
	}
	if !got.ExpiresAt.Equal(want.ExpiresAt) {
		t.Errorf("ExpiresAt = %v, esperado %v", got.ExpiresAt, want.ExpiresAt)
	}
}

// Ida e volta: o que se guarda é o que se lê.
func TestTokenStoreSaveAndLoad(t *testing.T) {
	ctx := context.Background()
	store := NewTokenStore(testDB(t))

	if err := store.Save(ctx, "user-a", tokenA()); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := store.Load(ctx, "user-a")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	assertToken(t, got, tokenA())
}

// O Load devolve o ExpiresAt em UTC, mesmo que tenha sido salvo em outro fuso:
// o instante é o mesmo, e o resto do programa não depende do fuso da conexão.
func TestTokenStoreLoadReturnsUTC(t *testing.T) {
	ctx := context.Background()
	store := NewTokenStore(testDB(t))
	saoPaulo := time.FixedZone("BRT", -3*60*60)
	tok := tokenA()
	tok.ExpiresAt = expiresA.In(saoPaulo) // mesmo instante, escrito em outro fuso

	if err := store.Save(ctx, "user-a", tok); err != nil {
		t.Fatal(err)
	}
	got, err := store.Load(ctx, "user-a")
	if err != nil {
		t.Fatal(err)
	}

	if !got.ExpiresAt.Equal(expiresA) {
		t.Errorf("o instante mudou: %v, esperado %v", got.ExpiresAt, expiresA)
	}
	if got.ExpiresAt.Location() != time.UTC {
		t.Errorf("ExpiresAt veio no fuso %v, esperado UTC", got.ExpiresAt.Location())
	}
}

// Salvar de novo SUBSTITUI (upsert): continua uma linha só para a pessoa, com
// os valores novos. Sem o ON CONFLICT, o segundo Save daria erro de chave duplicada.
func TestTokenStoreSaveAgainReplaces(t *testing.T) {
	ctx := context.Background()
	store := NewTokenStore(testDB(t))

	if err := store.Save(ctx, "user-a", tokenA()); err != nil {
		t.Fatal(err)
	}
	renewed := spotify.Token{AccessToken: "access-A2", RefreshToken: "refresh-A2", ExpiresAt: expiresB}
	if err := store.Save(ctx, "user-a", renewed); err != nil {
		t.Fatalf("o segundo Save do mesmo usuário deveria funcionar (upsert): %v", err)
	}

	got, err := store.Load(ctx, "user-a")
	if err != nil {
		t.Fatal(err)
	}
	assertToken(t, got, renewed)

	users, err := store.Users(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(users, []string{"user-a"}) {
		t.Errorf("Users = %v, esperado uma linha só, [user-a]", users)
	}
}

// O upsert também atualiza o updated_at (quando a linha foi renovada pela última vez).
func TestTokenStoreSaveAgainRefreshesUpdatedAt(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	store := NewTokenStore(db)
	readUpdatedAt := func() time.Time {
		var at time.Time
		if err := db.QueryRowContext(ctx, "SELECT updated_at FROM spotify_tokens WHERE spotify_user_id = 'user-a'").Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}

	if err := store.Save(ctx, "user-a", tokenA()); err != nil {
		t.Fatal(err)
	}
	first := readUpdatedAt()
	time.Sleep(20 * time.Millisecond)
	if err := store.Save(ctx, "user-a", tokenA()); err != nil {
		t.Fatal(err)
	}

	if second := readUpdatedAt(); !second.After(first) {
		t.Errorf("updated_at não avançou: %v depois de %v", second, first)
	}
}

// Quem nunca fez login não tem token: o erro é o do pacote spotify, para o
// resto do programa decidir "responder 401" sem conhecer SQL.
func TestTokenStoreLoadUnknownUser(t *testing.T) {
	store := NewTokenStore(testDB(t))

	got, err := store.Load(context.Background(), "nunca-logou")

	if !errors.Is(err, spotify.ErrNoToken) {
		t.Errorf("err = %v, esperado spotify.ErrNoToken", err)
	}
	if got != (spotify.Token{}) {
		t.Errorf("sem token, o Token deveria vir zerado, veio %+v", got)
	}
}

// O CORAÇÃO da etapa: cada pessoa vê SÓ o próprio token, e mexer no de uma
// nunca altera o da outra.
func TestTokenStoreUsersAreIsolated(t *testing.T) {
	ctx := context.Background()
	store := NewTokenStore(testDB(t))
	if err := store.Save(ctx, "user-a", tokenA()); err != nil {
		t.Fatal(err)
	}
	if err := store.Save(ctx, "user-b", tokenB()); err != nil {
		t.Fatal(err)
	}

	gotA, err := store.Load(ctx, "user-a")
	if err != nil {
		t.Fatal(err)
	}
	gotB, err := store.Load(ctx, "user-b")
	if err != nil {
		t.Fatal(err)
	}
	assertToken(t, gotA, tokenA())
	assertToken(t, gotB, tokenB())

	// Renovar o A não pode encostar no B.
	renewed := spotify.Token{AccessToken: "access-A2", RefreshToken: "refresh-A2", ExpiresAt: expiresB}
	if err := store.Save(ctx, "user-a", renewed); err != nil {
		t.Fatal(err)
	}
	gotB, err = store.Load(ctx, "user-b")
	if err != nil {
		t.Fatal(err)
	}
	assertToken(t, gotB, tokenB())
}

// Users lista quem já fez login (o coletor percorre essa lista), em ordem
// estável. Sem ninguém, a lista é vazia e NÃO é erro.
func TestTokenStoreUsers(t *testing.T) {
	ctx := context.Background()
	store := NewTokenStore(testDB(t))

	empty, err := store.Users(ctx)
	if err != nil {
		t.Fatalf("Users numa tabela vazia deu erro: %v", err)
	}
	if len(empty) != 0 {
		t.Errorf("Users = %v, esperado vazio", empty)
	}

	for _, id := range []string{"user-c", "user-a", "user-b"} {
		if err := store.Save(ctx, id, tokenA()); err != nil {
			t.Fatal(err)
		}
	}
	got, err := store.Users(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"user-a", "user-b", "user-c"}; !slices.Equal(got, want) {
		t.Errorf("Users = %v, esperado %v (em ordem)", got, want)
	}
}

// userID vazio é erro em TODAS as operações, e nunca vira uma linha "" no banco
// (que seria um "usuário" sem dono, acessível por qualquer sessão mal montada).
func TestTokenStoreEmptyUserID(t *testing.T) {
	ctx := context.Background()
	store := NewTokenStore(testDB(t))

	if err := store.Save(ctx, "", tokenA()); !errors.Is(err, ErrEmptyUserID) {
		t.Errorf("Save com id vazio: err = %v, esperado ErrEmptyUserID", err)
	}
	if _, err := store.Load(ctx, ""); !errors.Is(err, ErrEmptyUserID) {
		t.Errorf("Load com id vazio: err = %v, esperado ErrEmptyUserID", err)
	}

	users, err := store.Users(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(users) != 0 {
		t.Errorf("o Save com id vazio criou uma linha: %v", users)
	}
}

// O id vem do Spotify, ou seja, de FORA: tem que ser tratado só como texto. Os
// valores vão como parâmetros ($1, $2...), nunca concatenados no SQL; este id
// teria apagado a tabela se fosse.
func TestTokenStoreUserIDIsJustText(t *testing.T) {
	ctx := context.Background()
	store := NewTokenStore(testDB(t))
	evil := "x'; DROP TABLE spotify_tokens; --"

	if err := store.Save(ctx, evil, tokenA()); err != nil {
		t.Fatalf("Save com id estranho: %v", err)
	}
	got, err := store.Load(ctx, evil)
	if err != nil {
		t.Fatalf("Load com id estranho: %v", err)
	}
	assertToken(t, got, tokenA())

	// A tabela continua lá e o id está guardado, literalmente, como texto.
	users, err := store.Users(ctx)
	if err != nil {
		t.Fatalf("a tabela sumiu? %v", err)
	}
	if !slices.Equal(users, []string{evil}) {
		t.Errorf("Users = %v, esperado [%q]", users, evil)
	}
}

// O ctx comanda as chamadas: cancelado, nada é executado e o erro diz o motivo.
func TestTokenStoreRespectsContext(t *testing.T) {
	store := NewTokenStore(testDB(t))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := store.Save(ctx, "user-a", tokenA()); !errors.Is(err, context.Canceled) {
		t.Errorf("Save: err = %v, esperado context.Canceled", err)
	}
	if _, err := store.Load(ctx, "user-a"); !errors.Is(err, context.Canceled) {
		t.Errorf("Load: err = %v, esperado context.Canceled", err)
	}
	if _, err := store.Users(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("Users: err = %v, esperado context.Canceled", err)
	}
}
