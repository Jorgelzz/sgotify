package storage

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

// testDSN devolve a URL do banco de TESTE (de TEST_DB_URL) depois de aplicar as
// travas de segurança abaixo. Sem a variável, pula o teste.
func testDSN(t *testing.T) string {
	t.Helper()

	dsn := os.Getenv("TEST_DB_URL")
	if dsn == "" {
		t.Skip("TEST_DB_URL não definida: teste de banco pulado (veja o .env.example)")
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal("TEST_DB_URL inválida") // sem imprimir o valor: tem senha
	}
	if name := strings.TrimPrefix(u.Path, "/"); !strings.HasSuffix(name, "_test") {
		t.Fatalf("TEST_DB_URL aponta para o banco %q, que não termina em \"_test\": recusando rodar, os testes apagam dados", name)
	}
	return dsn
}

// testDB abre o banco de TESTE e o deixa limpo e migrado, pronto para um teste.
//
// SEGURANÇA: estes testes APAGAM linhas. Por isso:
//   - a URL vem SÓ de TEST_DB_URL, no ambiente (nunca do .env, que aponta para o
//     banco de verdade);
//   - o teste RECUSA rodar se o nome do banco não terminar em "_test": assim um
//     TEST_DB_URL copiado errado nunca apaga dados de verdade.
//
// Sem TEST_DB_URL, o teste é PULADO (go test ./... continua passando).
func testDB(t *testing.T) *sql.DB {
	t.Helper()

	dsn := testDSN(t)
	ctx := context.Background()
	db, err := Open(ctx, dsn)
	if err != nil {
		t.Fatalf("abrindo o banco de teste: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("Migrate no banco de teste: %v", err)
	}
	if _, err := db.ExecContext(ctx, "TRUNCATE spotify_tokens, plays"); err != nil {
		t.Fatalf("limpando as tabelas: %v", err)
	}
	return db
}

// ------------------------------------------------------------------- Open
// Estes dois testes NÃO precisam de banco: provam o que acontece quando ele não existe.

// Servidor inalcançável vira erro RÁPIDO (o Ping tem timeout), e não um
// programa que fica pendurado na partida. A porta 1 não tem ninguém escutando.
func TestOpenUnreachableServerFailsFast(t *testing.T) {
	start := time.Now()

	db, err := Open(context.Background(), "postgres://u:p@127.0.0.1:1/db?sslmode=disable")

	if err == nil {
		db.Close()
		t.Fatal("Open com a porta fechada deveria devolver erro")
	}
	if db != nil {
		t.Errorf("com erro, Open deveria devolver db nil, veio %v", db)
	}
	if elapsed := time.Since(start); elapsed > 8*time.Second {
		t.Errorf("Open demorou %v para falhar; o Ping precisa de timeout", elapsed)
	}
}

// Servidor que ACEITA a conexão mas nunca responde (rede travada, banco
// congelado) é o caso em que só o timeout salva o programa de ficar pendurado:
// "porta fechada" recusa na hora e não exercita o timeout.
func TestOpenGivesUpOnSilentServer(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() { // aceita e segura as conexões, sem dizer nada
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
		}
	}()

	old := pingTimeout
	pingTimeout = 300 * time.Millisecond
	t.Cleanup(func() { pingTimeout = old })

	start := time.Now()
	db, err := Open(context.Background(), "postgres://u:p@"+ln.Addr().String()+"/db?sslmode=disable")

	if err == nil {
		db.Close()
		t.Fatal("Open num servidor mudo deveria devolver erro")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, esperado context.DeadlineExceeded (estourou o timeout)", err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Errorf("Open demorou %v; o timeout era de 300ms", elapsed)
	}
}

// A senha mora na URL de conexão, então NENHUMA mensagem de erro do Open pode
// carregá-la (erros vão para o log): nem URL ruim, nem servidor inalcançável.
func TestOpenErrorsNeverLeakThePassword(t *testing.T) {
	tests := []struct {
		name string
		dsn  string
	}{
		{"servidor inalcançável", "postgres://user:SENHA-SECRETA@127.0.0.1:1/db?sslmode=disable"},
		{"porta inválida", "postgres://user:SENHA-SECRETA@127.0.0.1:porta/db"},
		{"parâmetro desconhecido", "postgres://user:SENHA-SECRETA@127.0.0.1:1/db?sslmode=nao-existe"},
		{"texto qualquer", "user:SENHA-SECRETA@@@%%%"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, err := Open(context.Background(), tt.dsn)
			if err == nil {
				db.Close()
				t.Fatal("deveria devolver erro")
			}
			if strings.Contains(err.Error(), "SENHA-SECRETA") {
				t.Errorf("o erro vazou a senha: %v", err)
			}
		})
	}
}

// O ctx comanda a conexão: cancelado, o Open desiste e o erro reconhece o motivo.
func TestOpenRespectsContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := Open(ctx, "postgres://u:p@127.0.0.1:1/db?sslmode=disable")

	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, esperado context.Canceled", err)
	}
}

// Com um banco de verdade: o db devolvido funciona e o pool tem limite (o padrão
// do database/sql é SEM limite de conexões abertas).
func TestOpenReturnsWorkingDB(t *testing.T) {
	db := testDB(t)

	var one int
	if err := db.QueryRowContext(context.Background(), "SELECT 1").Scan(&one); err != nil || one != 1 {
		t.Errorf("SELECT 1 = %d, err = %v", one, err)
	}
	if db.Stats().MaxOpenConnections <= 0 {
		t.Error("o pool precisa de limite de conexões abertas (SetMaxOpenConns)")
	}
}

// ---------------------------------------------------------------- Migrate

// Rodar o Migrate de novo NÃO pode falhar nem apagar dados: ele roda a cada
// inicialização do programa.
func TestMigrateIsIdempotentAndKeepsData(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)

	if _, err := db.ExecContext(ctx,
		`INSERT INTO spotify_tokens (spotify_user_id, access_token, refresh_token, expires_at)
		 VALUES ('keep-me', 'a', 'r', now())`); err != nil {
		t.Fatal(err)
	}

	for i := 1; i <= 2; i++ {
		if err := Migrate(ctx, db); err != nil {
			t.Fatalf("Migrate (rodada %d) devolveu erro: %v", i, err)
		}
	}

	var n int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM spotify_tokens WHERE spotify_user_id = 'keep-me'").Scan(&n); err != nil || n != 1 {
		t.Errorf("a linha existente sumiu depois do Migrate: n = %d, err = %v", n, err)
	}
}

// A tabela criada tem a chave primária no usuário: é ELA que faz o upsert
// (ON CONFLICT) funcionar e que impede duas linhas para a mesma pessoa.
func TestMigrateCreatesTokensTableWithPrimaryKey(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	if _, err := db.ExecContext(ctx, "DROP TABLE spotify_tokens"); err != nil {
		t.Fatal(err)
	}

	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("Migrate devolveu erro: %v", err)
	}

	insert := `INSERT INTO spotify_tokens (spotify_user_id, access_token, refresh_token, expires_at) VALUES ($1, 'a', 'r', now())`
	if _, err := db.ExecContext(ctx, insert, "u1"); err != nil {
		t.Fatalf("primeiro insert falhou: %v", err)
	}
	if _, err := db.ExecContext(ctx, insert, "u1"); err == nil {
		t.Error("o segundo insert do MESMO usuário deveria violar a chave primária")
	}
	if _, err := db.ExecContext(ctx, insert, "u2"); err != nil {
		t.Errorf("outro usuário deveria poder inserir: %v", err)
	}

	// updated_at tem valor padrão (agora): o upsert depende disso no primeiro insert.
	var updatedAt time.Time
	if err := db.QueryRowContext(ctx, "SELECT updated_at FROM spotify_tokens WHERE spotify_user_id = 'u1'").Scan(&updatedAt); err != nil {
		t.Fatal(err)
	}
	if time.Since(updatedAt) > time.Minute || time.Until(updatedAt) > time.Minute {
		t.Errorf("updated_at = %v, esperado algo próximo de agora", updatedAt)
	}
}

// A tabela plays: a chave primária é (usuário, instante, faixa). É ELA que faz o
// ON CONFLICT DO NOTHING ignorar repetições, e o dono dentro dela é o que deixa
// duas pessoas terem o mesmo play. A capa tem valor padrão vazio.
func TestMigrateCreatesPlaysTableWithPrimaryKey(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	if _, err := db.ExecContext(ctx, "DROP TABLE plays"); err != nil {
		t.Fatal(err)
	}

	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("Migrate devolveu erro: %v", err)
	}

	insert := `INSERT INTO plays (spotify_user_id, played_at, track_id, track_name, artist) VALUES ($1, $2, $3, 'n', 'a')`
	at := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	if _, err := db.ExecContext(ctx, insert, "u1", at, "t1"); err != nil {
		t.Fatalf("primeiro insert falhou: %v", err)
	}
	if _, err := db.ExecContext(ctx, insert, "u1", at, "t1"); err == nil {
		t.Error("o MESMO (usuário, instante, faixa) deveria violar a chave primária")
	}
	for name, args := range map[string][]any{
		"outro usuário":  {"u2", at, "t1"},
		"outra faixa":    {"u1", at, "t2"},
		"outro instante": {"u1", at.Add(time.Second), "t1"},
	} {
		if _, err := db.ExecContext(ctx, insert, args...); err != nil {
			t.Errorf("%s deveria poder inserir: %v", name, err)
		}
	}

	var image string
	if err := db.QueryRowContext(ctx, "SELECT album_image_url FROM plays WHERE spotify_user_id = 'u1' AND track_id = 't1' AND played_at = $1", at).Scan(&image); err != nil {
		t.Fatal(err)
	}
	if image != "" {
		t.Errorf("album_image_url = %q, esperado vazio por padrão", image)
	}
}

// Quando o banco falha, o erro diz QUAL passo do schema falhou (por isso o
// Migrate roda um comando por item de uma lista, e não um bloco gigante).
func TestMigrateErrorNamesTheFailingStep(t *testing.T) {
	db := testDB(t)
	db.Close() // o banco "cai": qualquer comando falha

	err := Migrate(context.Background(), db)

	if err == nil {
		t.Fatal("Migrate com o banco fechado deveria devolver erro")
	}
	if !strings.Contains(err.Error(), "spotify_tokens") {
		t.Errorf("o erro deveria dizer qual tabela falhou, veio: %v", err)
	}
}
