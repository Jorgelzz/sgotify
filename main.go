// ORDEM DE CRIAÇÃO: 0º (Etapa 0), reescrito na etapa 4 (ligação provisória) e
// completado na etapa 13.
//
// POR QUE EXISTE:
//
//	É o ponto de entrada do programa: o `go run .` começa aqui. Fica PEQUENO de
//	propósito: só "monta as peças e liga" (injeção de dependências). Nenhuma lógica
//	mora aqui; ela fica em internal/.
//
//	VERSÃO PROVISÓRIA (etapa 5): liga configuração, banco, sessão, login, CORS, log e rotas.
//	Ainda faltam as rotas de dados (8 a 12) e o coletor (10). A etapa 13 fecha
//	a montagem.
//
// "package main" é o que diz ao Go que isto é um PROGRAMA executável (e não uma
// biblioteca): só o pacote main, com uma função main(), vira um binário.
package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jorgelzz/sgotify/internal/config"
	"github.com/jorgelzz/sgotify/internal/handlers"
	"github.com/jorgelzz/sgotify/internal/server"
	"github.com/jorgelzz/sgotify/internal/service"
	"github.com/jorgelzz/sgotify/internal/session"
	"github.com/jorgelzz/sgotify/internal/spotify"
	"github.com/jorgelzz/sgotify/internal/storage"
)

// sessionTTL é a validade do cookie de sessão. Passado esse prazo, a pessoa
// precisa passar de novo pelo /login.
const sessionTTL = 7 * 24 * time.Hour

// main só chama run e, se vier erro, imprime e sai com código 1.
//
// Por que não fazer tudo aqui? O log.Fatal encerra o programa NA HORA e PULA os
// `defer` (como o db.Close()). Com o run, os defer rodam quando ele retorna, e só
// depois o main sai.
func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

// run monta as peças, de baixo para cima, e roda o servidor até receber Ctrl+C.
func run() error {
	// 1. Configuração: lê o .env e o ambiente. Falta de variável obrigatória
	// derruba o programa AQUI, na partida, com uma mensagem que diz qual.
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	// 2. O ctx é cancelado quando chega Ctrl+C (ou SIGTERM). Tudo o que recebe
	// esse ctx para de trabalhar junto.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// 3. Banco: abre, confirma que responde e cria as tabelas que faltam.
	db, err := storage.Open(ctx, cfg.DBURL)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := storage.Migrate(ctx, db); err != nil {
		return err
	}

	// 4. Sessões: valida o segredo (mínimo 32 bytes) e o ttl NA PARTIDA.
	sessions, err := session.New([]byte(cfg.SessionSecret), sessionTTL, cfg.SecureCookies)
	if err != nil {
		return err
	}

	// 5. Peças do login. Os tipos reais satisfazem, sozinhos, as interfaces que o
	// handler declarou (Auth → authAPI, Client → identityAPI, TokenStore → tokenSaver).
	spotifyAuth := spotify.NewAuth(cfg.ClientID, cfg.RedirectURI)
	tokenStore := storage.NewTokenStore(db)
	// O Client busca o token DE CADA PESSOA no banco e o renova sozinho (Auth).
	spotifyClient := spotify.NewClient(spotifyAuth, tokenStore)
	auth := handlers.NewAuthHandler(
		spotifyAuth,
		spotifyClient,
		tokenStore,
		sessions,
		cfg.FrontendURL,
		cfg.SecureCookies,
	)

	// 6. Rotas. O server.New recusa subir se faltar algum handler.
	handler, err := server.New(server.Routes{
		Health:   handlers.Health,
		Login:    auth.Login,
		Callback: auth.Callback,
		Logout:   handlers.NewLogoutHandler(sessions),

		NowPlaying: handlers.NowPlaying(service.NewNowPlayingService(spotifyClient)),

		Protect: server.RequireSession(sessions),
	}, cfg.CORSAllowedOrigin)
	if err != nil {
		return err
	}

	// 7. Servidor próprio (e não http.ListenAndServe solto): com timeout para ler
	// os cabeçalhos (sem ele, um cliente lento segura a conexão para sempre) e com
	// desligamento educado.
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}

	// Abre a porta ANTES de avisar: se ela estiver ocupada, o erro vem aqui e o
	// log nunca diz "ouvindo" mentindo.
	ln, err := net.Listen("tcp", ":"+cfg.Port)
	if err != nil {
		return err
	}
	log.Printf("sgotify ouvindo na porta %s (login: %s)", cfg.Port, cfg.RedirectURI)

	// No Ctrl+C: para de aceitar conexões novas e dá até 10 s para as em andamento
	// terminarem. O canal avisa quando o desligamento acabou, para o run esperar
	// antes de fechar o banco.
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			log.Printf("desligando o servidor: %v", err)
		}
	}()

	// Serve fica "preso" aqui até o servidor parar. No desligamento pedido ele
	// devolve http.ErrServerClosed, que NÃO é erro.
	err = srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		<-shutdownDone
		return nil
	}
	// O servidor caiu por outro motivo: cancela o ctx para a goroutine acima terminar.
	stop()
	<-shutdownDone
	return err
}
