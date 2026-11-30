// ORDEM DE CRIAÇÃO: 3ª (Etapa 3: banco e tokens por usuário), primeiro arquivo do pacote.
//
// POR QUE EXISTE:
//
//	É o ÚNICO lugar que sabe abrir a conexão com o PostgreSQL e criar as tabelas.
//	Todos os outros arquivos do pacote recebem um *sql.DB já pronto: assim há um
//	só ponto onde a senha do banco é usada e um só lugar onde o schema é definido.
package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	// O "_" importa o pacote só pelo EFEITO COLATERAL: ao ser carregado, o driver
	// se registra no database/sql com o nome "pgx". Não usamos nada dele pelo nome.
	_ "github.com/jackc/pgx/v5/stdlib"
)

// Limites do pool de conexões. O padrão do database/sql é SEM limite de conexões
// abertas, o que, sob carga, esgotaria as conexões do PostgreSQL.
const (
	maxOpenConns    = 10
	maxIdleConns    = 5
	connMaxLifetime = 30 * time.Minute
)

// pingTimeout é quanto o Open espera o banco responder. É uma variável (e não
// constante) só para o teste poder encurtá-la, em vez de esperar 5 s de verdade.
var pingTimeout = 5 * time.Second

// Open abre o pool de conexões e CONFIRMA que o banco responde.
//
// O sql.Open sozinho NÃO conecta: só prepara o pool. Senha errada ou porta
// fechada só apareceriam na primeira consulta, no meio de uma requisição. Por
// isso o PingContext (com timeout) roda já aqui, e o programa falha na partida.
//
// Os erros NUNCA incluem o dsn: ele contém a senha, e erros vão para o log.
func Open(ctx context.Context, dsn string) (*sql.DB, error) {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		// O erro do driver pode citar pedaços da URL: não é repassado.
		return nil, errors.New("abrindo a conexão com o banco: URL de conexão inválida (confira DB_URL)")
	}
	db.SetMaxOpenConns(maxOpenConns)
	db.SetMaxIdleConns(maxIdleConns)
	db.SetConnMaxLifetime(connMaxLifetime)

	ctx, cancel := context.WithTimeout(ctx, pingTimeout)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		db.Close() // não deixa o pool aberto para trás
		// Aqui o erro é repassado (%w, para errors.Is ver context.Canceled): o pgx
		// descreve o destino sem a senha ("host=... user=... database=...").
		return nil, fmt.Errorf("conectando ao banco: %w", err)
	}
	return db, nil
}

// migrations é o schema, na ordem. Cada item é UM comando, para o erro do Migrate
// dizer qual falhou. Tokens (etapa 3) e plays (etapa 9).
//
// O id do Spotify é texto (não UUID): é uma string como "jorge.silva".
// timestamptz guarda um INSTANTE sem ambiguidade de fuso horário.
var migrations = []struct {
	name string
	sql  string
}{
	{
		name: "tabela spotify_tokens",
		sql: `CREATE TABLE IF NOT EXISTS spotify_tokens (
			spotify_user_id text        PRIMARY KEY,
			access_token    text        NOT NULL,
			refresh_token   text        NOT NULL,
			expires_at      timestamptz NOT NULL,
			updated_at      timestamptz NOT NULL DEFAULT now()
		)`,
	},
	{
		// Um play é "usuário X ouviu a faixa Y no instante Z". A chave primária
		// composta é o que impede duplicata (o coletor relê as mesmas faixas) sem
		// impedir que DUAS pessoas tenham o mesmo play. Ela também serve de índice
		// para as consultas por usuário e período (o dono é a primeira coluna).
		name: "tabela plays",
		sql: `CREATE TABLE IF NOT EXISTS plays (
			spotify_user_id text        NOT NULL,
			played_at       timestamptz NOT NULL,
			track_id        text        NOT NULL,
			track_name      text        NOT NULL,
			artist          text        NOT NULL,
			album_image_url text        NOT NULL DEFAULT '',
			PRIMARY KEY (spotify_user_id, played_at, track_id)
		)`,
	},
}

// Migrate cria as tabelas que faltam. É IDEMPOTENTE (CREATE TABLE IF NOT EXISTS):
// roda a cada inicialização e rodar de novo não quebra nem apaga nada.
//
// Esta lista é a ÚNICA fonte da verdade do schema: um .sql solto viraria uma
// segunda fonte que alguém precisaria lembrar de rodar.
func Migrate(ctx context.Context, db *sql.DB) error {
	for _, m := range migrations {
		if _, err := db.ExecContext(ctx, m.sql); err != nil {
			return fmt.Errorf("migração %q: %w", m.name, err)
		}
	}
	return nil
}
