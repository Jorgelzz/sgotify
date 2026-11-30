// ORDEM DE CRIAÇÃO: 0º (Etapa 0), reescrito na etapa 4 (ligação provisória) e
// completado na etapa 13.
//
// POR QUE EXISTE:
//
//	É o ponto de entrada do programa: o `go run .` começa aqui. Fica PEQUENO de
//	propósito: só "monta as peças e liga" (injeção de dependências). Nenhuma lógica
//	mora aqui; ela fica em internal/.
//
//	VERSÃO FINAL (etapa 13): liga configuração, banco, sessão, login, CORS, log, as
//	três rotas de dados (música atual com cache, top da semana e calendário) atrás
//	da sessão e do limite por usuário, e o coletor do histórico, com desligamento
//	educado (Ctrl+C espera o servidor e o coletor antes de fechar o banco).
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
	"sync"
	"syscall"
	"time"

	"github.com/jorgelzz/sgotify/internal/collector"
	"github.com/jorgelzz/sgotify/internal/config"
	"github.com/jorgelzz/sgotify/internal/docs"
	"github.com/jorgelzz/sgotify/internal/handlers"
	"github.com/jorgelzz/sgotify/internal/ratelimit"
	"github.com/jorgelzz/sgotify/internal/server"
	"github.com/jorgelzz/sgotify/internal/service"
	"github.com/jorgelzz/sgotify/internal/session"
	"github.com/jorgelzz/sgotify/internal/spotify"
	"github.com/jorgelzz/sgotify/internal/storage"
)

// sessionTTL é a validade do cookie de sessão. Passado esse prazo, a pessoa
// precisa passar de novo pelo /login.
const sessionTTL = 7 * 24 * time.Hour

// nowPlayingCacheTTL é por quanto tempo a música atual de cada pessoa fica em
// cache. O limite de uso do Spotify é do APLICATIVO (todos os usuários juntos):
// consultas seguidas viram uma chamada só. O preço é a música aparecer com até
// este atraso.
const nowPlayingCacheTTL = 2 * time.Second

// Limite de pedidos às rotas de dados, POR USUÁRIO: reposição de 5 pedidos por
// segundo e rajada de até 10 de uma vez (abrir a página e disparar alguns pedidos
// não pode ser barrado). Passou disso, 429 com Retry-After. É folgado para uso
// humano e curto para script em loop; o cache acima já limita as chamadas ao
// Spotify, e este limite protege o servidor e a cota do aplicativo do resto.
const (
	rateLimitPerSecond = 5
	rateLimitBurst     = 10
)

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

	// 6. Música atual, com cache curto por usuário (protege a cota do Spotify).
	nowPlaying, err := service.NewCachedNowPlaying(service.NewNowPlayingService(spotifyClient), nowPlayingCacheTTL)
	if err != nil {
		return err
	}

	// 7. Coletor: copia o histórico de cada pessoa que já entrou para o banco, de
	// tempos em tempos (o Spotify só guarda as 50 últimas faixas). Aqui só é
	// MONTADO (se faltar peça ou o intervalo for inválido, a partida falha já);
	// ele só é ligado depois que a porta abrir (veja abaixo).
	playStore := storage.NewPlayStore(db)
	col, err := collector.New(spotifyClient, playStore, tokenStore, cfg.CollectInterval)
	if err != nil {
		return err
	}

	// 8. Limite por usuário (a chave é o usuário da sessão, nunca o IP).
	limiter, err := ratelimit.New(rateLimitPerSecond, rateLimitBurst)
	if err != nil {
		return err
	}

	// 9. Rotas. O server.New recusa subir se faltar algum handler.
	handler, err := server.New(server.Routes{
		Health:   handlers.Health,
		Login:    auth.Login,
		Callback: auth.Callback,
		Logout:   handlers.NewLogoutHandler(sessions),

		NowPlaying: handlers.NowPlaying(nowPlaying),
		// Top da semana: calculado no histórico que o coletor guardou (só banco,
		// nenhuma chamada ao Spotify).
		TopWeek: handlers.TopWeek(service.NewTopService(playStore)),
		// Calendário: o fuso (TIMEZONE) decide "em que dia" cada play aconteceu e
		// qual é "o mês atual".
		Calendar: handlers.Calendar(service.NewCalendarService(playStore, cfg.Timezone), cfg.Timezone),

		// Sessão válida primeiro, depois o limite por usuário (nesta ordem).
		Docs:    docs.UI,
		OpenAPI: docs.Spec,

		Protect: server.Protected(sessions, limiter),
	}, cfg.CORSAllowedOrigin)
	if err != nil {
		return err
	}

	// 10. Servidor próprio (e não http.ListenAndServe solto): com timeout para ler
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

	// 11. Liga o coletor numa goroutine, só agora que a porta abriu.
	//
	// O defer abaixo vale para QUALQUER saída do run (normal ou por erro) e faz duas
	// coisas, nesta ordem: cancela o ctx (senão o Wait esperaria para sempre se o run
	// saísse por erro, com o Ctrl+C nunca apertado) e ESPERA a coleta em andamento
	// terminar. Como o `defer db.Close()` foi registrado ANTES, ele roda DEPOIS: o
	// banco só fecha quando o coletor já parou de usá-lo.
	var background sync.WaitGroup
	defer func() {
		stop()
		background.Wait()
	}()
	background.Go(func() {
		col.Run(ctx)
		log.Print("coletor encerrado")
	})
	log.Printf("coletor ligado: uma rodada a cada %v", cfg.CollectInterval)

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
