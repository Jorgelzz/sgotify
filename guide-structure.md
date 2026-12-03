# sgotify: guia técnico (fluxos e estrutura)

Este documento explica **como o sgotify funciona por dentro**: arquitetura, fluxos, rotas, configuração, estrutura de pastas,
dados, testes e limites. O **escopo** (o que é, para que serve, o que fica de fora), o roteiro de estudo e como rodar estão no
[README.md](README.md).

> O código está sendo **reescrito do zero**. Este guia descreve o **desenho-alvo**: é a referência para construir cada etapa, e
> deve ser atualizado se uma decisão mudar durante a construção. As decisões vêm de uma primeira versão, que foi apagada
> junto com o histórico do Git; o que deu errado nela está na [seção 15](#15-lições-da-primeira-versão).

Índice:
1. [A pegadinha que define a arquitetura](#1-a-pegadinha-que-define-a-arquitetura)
2. [Arquitetura em camadas e a regra do dono](#2-arquitetura-em-camadas-e-a-regra-do-dono)
3. [A pasta `internal/`](#3-a-pasta-internal)
4. [Fluxo de login e identidade](#4-fluxo-de-login-e-identidade)
5. [Sessão: autenticação das rotas `/api/*`](#5-sessão-autenticação-das-rotas-api)
6. [CORS](#6-cors)
7. [Rotas e formatos](#7-rotas-e-formatos)
8. [Configuração](#8-configuração)
9. [Estrutura de pastas e ordem de construção](#9-estrutura-de-pastas-e-ordem-de-construção)
10. [Modelo de dados e PostgreSQL](#10-modelo-de-dados-e-postgresql)
11. [Cliente do Spotify e tokens](#11-cliente-do-spotify-e-tokens)
12. [Coletor](#12-coletor)
13. [Testes](#13-testes)
14. [Decisões e limites conhecidos](#14-decisões-e-limites-conhecidos)
15. [Lições da primeira versão](#15-lições-da-primeira-versão)

---

## 1. A pegadinha que define a arquitetura

A API do Spotify **não tem** uma rota "o que ouvi em cada dia". O que existe:

| O que eu quero | Rota do Spotify | Limitação |
|---|---|---|
| Música atual | `GET /v1/me/player/currently-playing` | Só o instante atual. Devolve `204` (sem corpo) se nada toca. |
| Histórico | `GET /v1/me/player/recently-played` | **Só as últimas 50 faixas.** Aceita `after` (ms Unix) para pedir só o que é novo. |
| Mais ouvidas | `GET /v1/me/top/tracks` | Períodos fixos (`short_term` ≈ 4 semanas). Não existe "esta semana". |
| Quem sou eu | `GET /v1/me` | Devolve o `id` da conta dona do token. |

Consequência: para ter calendário e top da semana, o sgotify precisa **guardar o histórico por conta própria**, copiando o
`recently-played` de **cada usuário** para o PostgreSQL antes que as faixas saiam da janela de 50. Esse é o papel do **coletor**, e é
por isso que existe um banco.

---

## 2. Arquitetura em camadas e a regra do dono

```
 Front-end (outro projeto)
        │  HTTP/JSON + cookie de sessão  (CORS, seção 6)
        ▼
 ┌───────────────────────────── Servidor Go ──────────────────────────────┐
 │                                                                        │
 │  server ──► handlers ──────► service ──────┬──► spotify (client)  ──► Spotify
 │  (rotas,    (HTTP ⇄ Go:      (regras de    │
 │  CORS,      lê request,      negócio)      └──► storage ◄── collector (goroutine)
 │  sessão)    escreve JSON)                          │
 │      │                                             └─ PostgreSQL (tokens + plays, por usuário)
 │      └─ session (cookie assinado com o usuário)                        │
 └────────────────────────────────────────────────────────────────────────┘
```

Regra: **cada camada só conhece a de baixo**.

| Camada | Responsabilidade | NÃO deve |
|---|---|---|
| `server` | Registrar as rotas, CORS, log, exigir sessão em `/api/*` e pôr o usuário no `context` | ter regra de negócio |
| `handlers` | Ler a requisição, pegar o usuário do `context`, chamar um service, escrever status + JSON | ter regra de negócio, falar com o Spotify, aceitar usuário vindo do cliente |
| `service` | Regras: "top da semana = contar plays de 7 dias", "música do dia = mais plays, empate = mais recente" | saber o que é `http.Request` |
| `spotify` | Falar com a API do Spotify (URLs, token de cada usuário, formatos) | saber de calendário ou do nosso HTTP |
| `storage` | Guardar/ler tokens e plays de cada usuário | saber de HTTP |
| `session` | Emitir e validar o cookie de sessão; carregar o usuário no `context` | saber de rotas ou de Spotify |
| `collector` | Em segundo plano, copiar o histórico de cada usuário para o storage | — |

Por que separar `service` de `handlers`? Porque a regra do calendário não pode depender de HTTP: assim ela é testada com `go test`,
sem servidor, sem internet e sem login.

### A regra do dono (multiusuário)

O sistema é multiusuário **desde o início**. Tudo que é de alguém tem dono, e o dono é o **id da conta Spotify**.

1. **Uma única porta de entrada.** O usuário entra no sistema por um lugar só: o middleware `RequireSession`, que o lê do cookie
   **assinado** e o coloca no `context`. Nada que o cliente escreva (query string, header, corpo, outro cookie) escolhe de quem são
   os dados.
2. **Parâmetro explícito.** Do handler para baixo, o usuário viaja como parâmetro `userID string`, logo depois do `ctx`:
   `Week(ctx, userID, limit)`, `Between(ctx, userID, from, to)`, `CurrentlyPlaying(ctx, userID)`. Explícito na assinatura, e não
   escondido no `context`, para o compilador obrigar cada chamada a dizer **de quem**.
3. **Vazio é erro.** Um `userID` vazio nunca significa "todos": service, storage e sessão devolvem erro
   (`service.ErrNoUser`, `storage.ErrEmptyUserID`).
4. **Todo SQL filtra pelo dono.** Toda consulta tem `WHERE spotify_user_id = $1` (ou o usa na chave do upsert).

**Duas exceções conscientes à regra das camadas:**

1. `storage/tokenstore.go` importa `spotify`, porque implementa a interface `spotify.TokenStore` e devolve `spotify.Token` /
   `spotify.ErrNoToken`. A interface fica declarada no `spotify` (do lado de quem **consome**), o que evita um ciclo de imports.
2. `handlers/auth.go` chama o `spotify` direto, sem `service`: o login é protocolo OAuth, não há regra de negócio.

**Interfaces do lado de quem consome.** Cada pacote declara só o que precisa dos outros (ex.: `handlers` define `weekRanker`,
`identityAPI`, `sessionIssuer`; `collector` define `historyAPI` e `userLister`). Os tipos reais satisfazem as interfaces sozinhos, e
os testes passam falsos em memória.

Dois fluxos independentes:

- **Leitura** (front chama a API): `server` (sessão → quem é) → handler → service → (client Spotify **ou** storage) → JSON.
- **Coleta** (segundo plano): `collector` acorda a cada N min → lista quem já logou → para cada um: `spotify.RecentlyPlayed` →
  `storage.Add` (ignorando duplicados).

---

## 3. A pasta `internal/`

Não é um arquivo nem algo obrigatório: é uma **regra do compilador Go**. Um pacote dentro de `X/internal/...` **só pode ser
importado por código que esteja dentro de `X`**.

Com o módulo `github.com/jorgelzz/sgotify`:

- `main.go` e qualquer pacote nosso podem importar `github.com/jorgelzz/sgotify/internal/spotify`. ✅
- Outro projeto que tente importar recebe erro de compilação (`use of internal package ... not allowed`). ❌

Serve para dizer "isto é detalhe interno": pode ser renomeado ou refatorado sem quebrar ninguém de fora. Para uma aplicação (não uma
biblioteca) é a convenção padrão. O ponto de entrada fica na raiz (`main.go`).

---

## 4. Fluxo de login e identidade

O login do Spotify (OAuth 2.0 Authorization Code + **PKCE**) faz **duas coisas** ao mesmo tempo:

1. **Autorização:** o Spotify deixa o sgotify ler os dados **daquela pessoa** (gera o token dela).
2. **Identidade:** descobrimos **qual** conta logou (o `id`), guardamos o token **dela** e damos ao browser uma sessão com esse `id`.

**Qualquer conta** que o Spotify autorizar entra. Não existe lista de contas permitidas no nosso código nem no `.env`.

```
Browser                    sgotify                          Spotify
  │  GET /login               │                                │
  │──────────────────────────►│ gera verifier + state          │
  │                           │ guarda os dois em cookies      │
  │◄──────────────────────────│ 302 → accounts.spotify.com     │
  │  aprova a permissão ─────────────────────────────────────►│
  │◄───────────────────────────────────────── 302 /callback?code=...&state=...
  │  GET /callback            │                                │
  │──────────────────────────►│ 1. confere o state (cookie)    │
  │                           │ 2. troca code+verifier ───────►│ → access + refresh token
  │                           │ 3. GET /v1/me (com o token) ──►│ → {"id": "..."}
  │                           │ 4. id vazio? → erro, NADA gravado
  │                           │ 5. grava o token NA LINHA DESSE id
  │                           │ 6. emite o cookie de sessão com esse id
  │◄──────────────────────────│ 302 → FRONTEND_URL
```

Detalhes importantes:

- **PKCE:** o servidor gera um `code_verifier` aleatório e envia ao Spotify só o `code_challenge` (SHA-256 em base64url). Por isso
  **não existe client secret**. O `state` (aleatório) protege contra CSRF.
- **`state` e `verifier` ficam em cookies** (`sgotify_state`, `sgotify_verifier`): `HttpOnly`, `SameSite=Lax`, 10 minutos,
  `Path=/callback`. Assim o servidor **não guarda estado em memória** (reiniciar no meio do login não quebra) e o `state` fica amarrado
  ao browser que iniciou o login. São apagados no primeiro uso, **antes** de qualquer verificação. A comparação do `state` é em tempo
  constante (`subtle.ConstantTimeCompare`).
- **O `id` vem do Spotify, nunca do browser:** é a resposta do `/v1/me` ao token que acabou de chegar. O `/v1/me` é chamado com esse
  token **recebido por parâmetro** (ele ainda não está no banco), por isso o client tem uma função que recebe o token pronto
  (`getWithToken`, seção 11).
- **Um `id` vazio nunca passa:** `spotify.UserID` devolve erro se o `id` vier vazio, e o handler, a sessão e o storage recusam de novo.
  Seria um usuário sem dono.
- **Um usuário nunca sobrescreve outro:** o token é gravado com upsert **na chave do `id`**. Logar de novo com a mesma conta só
  atualiza a própria linha.
- **Erros do `/callback`** são texto simples (não JSON): quem chama é o browser, no meio de um redirecionamento. Detalhes internos vão
  só para o log.
- **Scopes:** `user-read-currently-playing`, `user-read-recently-played`, `user-top-read`. O `id` do `/v1/me` parece não exigir scope;
  se o Spotify responder `403` no `/v1/me` no primeiro login real, acrescentar `user-read-private`. (Não confirmado na documentação.)
- **Redirect URI:** o Spotify exige o IP de loopback `http://127.0.0.1:8080/callback`; **não aceita** `localhost`.

---

## 5. Sessão: autenticação das rotas `/api/*`

Depois do login, o browser recebe o cookie de sessão. O middleware `RequireSession` (em `internal/server`):

1. lê e valida o cookie; inválido ou ausente → `401` e **não chama o handler**;
2. válido → coloca o usuário no `context` (`session.WithUser(ctx, id)`) e chama o handler com `r.WithContext(...)`.

Os handlers leem o usuário com `session.UserFrom(r.Context())`. Se não houver usuário (uma rota ligada sem o middleware, por engano),
respondem `401` e **não chamam o service**: falham fechados.

**Uma tabela declara todas as rotas.** Cada rota é uma linha `(padrão, protegida?)` e o `server.New` registra **a partir da tabela**:
não existe como adicionar uma rota sem dizer, na mesma linha, se ela exige sessão. O teste percorre a mesma tabela (toda rota protegida
responde `401` sem cookie), então esquecer a proteção de uma nova rota `/api/...` **quebra o teste**.

**O CORS não é autenticação.** É uma regra do **browser**; o `curl` e qualquer script a ignoram. Ele só decide se o JavaScript de outro
site consegue **ler** uma resposta. Quem protege os dados é a sessão.

A chave do `context` é um **tipo privado** do pacote `session` (`type ctxKey struct{}`): nenhum outro código consegue gravar ou
sobrescrever o usuário com a mesma chave.

### O cookie

`sgotify_session` vale `<usuário>.<validade>.<assinatura>`:

| Pedaço | Conteúdo |
|---|---|
| `usuário` | o id do Spotify em **base64url** (impede que `.` ou outros caracteres do id quebrem o formato) |
| `validade` | instante de expiração, em segundos Unix |
| `assinatura` | **HMAC-SHA256** de `<usuário>.<validade>` (os dois primeiros pedaços, como aparecem), com o `SESSION_SECRET`, em base64url |

Só quem conhece o segredo gera uma assinatura que bate. Logo, ninguém forja um cookie, estica a validade **nem troca o usuário** de um
cookie verdadeiro: mudar qualquer pedaço invalida a assinatura. Por isso o id lido do cookie é **confiável**. Não há tabela de sessões
nem estado no servidor.

### Validação (`session.verify`), nesta ordem

1. Exatamente **3 pedaços**, nenhum vazio.
2. Recalcular o HMAC esperado de `<usuário>.<validade>` e comparar com a assinatura recebida (decodificada) usando **`hmac.Equal`**
   (tempo constante; nunca `==`, que para no primeiro byte diferente e vaza informação pelo tempo).
3. **Só depois** ler a validade, que tem que estar no futuro (exatamente na validade já é vencido).
4. Decodificar o usuário; vazio → inválido.

Qualquer entrada ruim devolve "inválido", **nunca pânico**. `Issue` recusa id vazio ou absurdamente grande (> 256 bytes).

Atributos do cookie: `HttpOnly` (o JavaScript da página não o lê), `SameSite=Lax`, `Path=/`, validade de **7 dias** e `Secure`
**ligado automaticamente** quando `SPOTIFY_REDIRECT_URI` começa com `https://` (campo calculado `SecureCookies`, seção 8). Com HTTP
local fica desligado. Ligar sozinho evita a falha silenciosa de esquecer o `Secure` em produção. O mesmo vale para os cookies do login
(`sgotify_state`, `sgotify_verifier`).

| Rota | Sessão |
|---|---|
| `/health`, `/login`, `/callback` | **não exigem** (`/login` e `/callback` são como se ganha a sessão) |
| `POST /logout` | **não exige** (precisa limpar também um cookie vencido ou adulterado) |
| `/docs`, `/openapi.json` | **não exigem** (documentação, sem dado de usuário) |
| `/api/now-playing`, `/api/top-week`, `/api/calendar` | **exigem** |
| Preflight `OPTIONS` | **não exige** (o browser o envia sem cookies) |

Os dois `401` que o front pode receber, ambos com `login_url`:

- `{"error":"authentication required","login_url":"/login"}`: **sem sessão** (middleware).
- `{"error":"not logged in to Spotify","login_url":"/login"}`: sessão ok, mas **não há token do Spotify** daquele usuário.

Sobre o `SESSION_SECRET`: **≥ 32 bytes**, aleatório (`openssl rand -base64 32`). Quem o conhecer se passa por **qualquer** usuário.
Trocar o valor invalida todas as sessões (deslogar **todo mundo** de uma vez).

### Logout

`POST /logout` encerra a sessão **deste browser**: responde `204` (sem corpo) com um `Set-Cookie` que apaga o `sgotify_session`
(mesmo nome e mesmo `Path`, `MaxAge` negativo, e os mesmos `HttpOnly`/`SameSite`/`Secure` do cookie original, porque o browser só
reconhece como "o mesmo cookie" se nome e `Path` baterem).

- **Só `POST`.** Um `GET` poderia ser disparado por qualquer página (uma imagem ou um link bastam) e deslogar a pessoa sem ela pedir.
  Um `POST` de outro site ainda poderia deslogar alguém (impacto baixo: a pessoa só precisa entrar de novo); evitar isso por completo
  exigiria um token anti-CSRF ou conferir o header `Origin`, e fica como estudo futuro.
- **Não exige sessão** (`protegida = false` na tabela de rotas, de propósito): precisa funcionar também com um cookie vencido ou
  adulterado, que é justamente quando a pessoa quer limpar o browser. É idempotente: chamar duas vezes dá `204` nas duas.
- **Limite honesto:** a sessão é **sem estado** (não há tabela de sessões), então o logout só **apaga a cópia do cookie naquele
  browser**. Um cookie roubado antes continuaria valendo até vencer (7 dias). Revogar de verdade exigiria estado no servidor (por
  exemplo, um instante "sessões válidas a partir de", por usuário, conferido a cada requisição): fica como estudo futuro.
- **Não apaga os tokens do Spotify** nem para o coletor: o histórico dessa pessoa continua sendo copiado, e logar de novo devolve a
  sessão. Apagar a conta ou revogar o acesso é outra coisa (continua fora do escopo).

---

## 6. CORS

O front-end roda em **outra origem** (ex.: `http://127.0.0.1:5173` falando com `http://127.0.0.1:8080`), então o browser **bloqueia**
as respostas a não ser que o backend envie os headers de CORS. Fica em um middleware que **envolve o mux inteiro**.

- `Access-Control-Allow-Origin` = a origem configurada (`CORS_ALLOWED_ORIGIN`). **Nunca `*`.**
- `Access-Control-Allow-Credentials: true`: necessário para o browser enviar o cookie de sessão. Só funciona com origem **explícita**.
- `Vary: Origin`, `Allow-Methods: GET, POST, OPTIONS` (o `POST` é do `/logout`), `Allow-Headers: Content-Type`.
- **Preflight** (`OPTIONS`): `204`, sem corpo, **sem chamar o handler**. O CORS envolve o mux porque o mux só registra `GET` (um
  `OPTIONS` cairia em `405`).
- O `401` também leva os headers de CORS: sem isso, o front não conseguiria **ler** o `401` para mandar o usuário ao `/login`.

No front: `fetch(url, { credentials: "include" })`.

`localhost` e `127.0.0.1` são origens (e sites) **diferentes** para o browser: use o mesmo nome no front, no `CORS_ALLOWED_ORIGIN` e no
`FRONTEND_URL`.

Ordem das camadas, de fora para dentro: `Logger → SecurityHeaders → CORS → mux → (sessão, só em /api/*) → handler`. O `Logger`
registra método, caminho, status e duração, e **nunca a query string** (no `/callback` ela traz o `code` do OAuth).

`SecurityHeaders` põe em **toda** resposta (inclusive `401`, `404`, `405` e o preflight) `X-Content-Type-Options: nosniff` e
`Cache-Control: no-store`: os dados são pessoais e dinâmicos, e nem o browser nem um intermediário devem guardá-los.

**Destino de redirect fixo:** o `/callback` redireciona sempre para `FRONTEND_URL` (da configuração). Nenhum parâmetro do browser
(`?next=`, `?redirect=`...) escolhe o destino, para o sistema não virar um *open redirect*.

---

## 7. Rotas e formatos

Só existem estas 9 rotas. Não há `GET /`; outro método na mesma URL dá `405` (a sintaxe `"GET /caminho"` do Go 1.22+ cuida disso).

| Rota | O que faz | Camadas |
|---|---|---|
| `GET /health` | Servidor vivo | handlers/health |
| `GET /login` | Inicia o OAuth | handlers/auth → spotify/auth |
| `GET /callback` | Conclui o login, descobre a conta, grava o token dela, emite a sessão, redireciona ao front | handlers/auth → spotify (auth, me), storage, session |
| `POST /logout` | Encerra a sessão **deste browser** (apaga o cookie); não toca nos tokens do Spotify | handlers/auth → session |
| `GET /api/now-playing` | Música atual (ou `{"playing": false}`) | handler → service/nowplaying → spotify/player |
| `GET /api/top-week?limit=10` | Top músicas dos últimos 7 dias | handler → service/top → storage |
| `GET /api/calendar?month=2026-11` | Para cada dia do mês: música mais ouvida + capa | handler → service/calendar → storage |
| `GET /docs`, `GET /openapi.json` | Swagger UI e a especificação OpenAPI (escrita à mão, embutida com `go:embed`; o teste do pacote `server` garante que ela documenta exatamente a `routeTable`, inclusive quem exige sessão) | internal/docs |

**As três `/api/*` exigem sessão e respondem só com os dados de quem está logado.** Não existe parâmetro para escolher o usuário; se o
cliente mandar `?user=...`, é ignorado.

| Rota | Sucesso | Erros |
|---|---|---|
| `/api/now-playing` | `{"playing":true,"track","artist","image","progress_ms","duration_ms"}`; nada tocando **ou pausado**: só `{"playing":false}`. Cache de 2 s por usuário | `401` sem sessão ou sem token do Spotify; `502` se o Spotify falhar |
| `/api/top-week?limit=10` | `{"tracks":[{"track","artist","image","plays"}]}`; `limit` padrão 10, máximo 50; empate → a tocada mais recentemente | `400` se `limit` não for inteiro de 1 a 50; `500` se o banco falhar |
| `/api/calendar?month=2026-11` | `{"month":"2026-11","days":[{"date","track","artist","image","plays"}]}`; dias sem plays **não aparecem**; sem `month`, vale o mês atual no fuso configurado | `400` se `month` não for `AAAA-MM`; `500` se o banco falhar |
| `/callback` | `302` para `FRONTEND_URL` | `400` (login cancelado, cookies/state/code inválidos), `502` (Spotify falhou), `500`; texto simples |
| `POST /logout` | `204` sem corpo, com `Set-Cookie` que apaga a sessão (também com cookie vencido ou adulterado) | `405` se não for `POST` |

**Limite por usuário nas `/api/*`:** 5 pedidos por segundo, com rajada de 10. Passou disso: `429` com `{"error":"too many requests"}` e
`Retry-After` (segundos inteiros, arredondado para cima, mínimo 1). A ordem é **sessão primeiro, limite depois** (`server.Protected`):
anônimos e cookies forjados levam `401` sem tocar no limitador. A chave é o usuário do cookie assinado, nunca o IP. O limitador vive em
memória: vale para um processo só.

Corpos de erro da API: `{"error":"..."}`. Detalhes internos vão só para o log. Listas vazias saem como `[]`, nunca `null`. IDs internos
(ex.: `track_id`) não vazam nas respostas.

**Regra do calendário:** por dia, conta os plays do usuário por música; vence quem tem mais; empate → a tocada mais recentemente; empate
total → o id da faixa (para o resultado ser sempre o mesmo). É o mesmo critério do top (`service.byMostListened`). O "dia"
é calculado no **fuso configurado** (`America/Sao_Paulo` por padrão), porque o `played_at` do Spotify vem em UTC e uma música das 22h
cairia no dia seguinte.

**Regra do top da semana:** os últimos 7 dias do histórico do usuário (`[agora − 168 h, agora)`), contando plays por música; nome,
artista e capa vêm do play mais recente da faixa.

---

## 8. Configuração

Lida uma vez por `config.Load()`. As variáveis de ambiente **ganham** do `.env`; um `.env` ausente não é erro. Falta de obrigatória →
o programa **não sobe**, com uma mensagem que cita o nome da variável (e nunca o valor de um segredo).

| Variável | Obrigatória | Padrão | O que é |
|---|---|---|---|
| `SPOTIFY_CLIENT_ID` | **sim** | | Client ID do app no Spotify (com PKCE não há secret) |
| `DB_URL` | **sim** | | Conexão do PostgreSQL |
| `SESSION_SECRET` | **sim** | | Chave do HMAC do cookie de sessão (≥ 32 bytes; validado em `session.New`) |
| `SPOTIFY_REDIRECT_URI` | não | `http://127.0.0.1:8080/callback` | Idêntico ao cadastrado no dashboard |
| `PORT` | não | `8080` | Porta do servidor |
| `FRONTEND_URL` | não | `http://127.0.0.1:5173` | Para onde o `/callback` leva o browser |
| `CORS_ALLOWED_ORIGIN` | não | `http://127.0.0.1:5173` | Origem permitida pelo CORS |
| `TIMEZONE` | não | `America/Sao_Paulo` | Fuso que define "em que dia" uma música foi ouvida |
| `COLLECT_INTERVAL_MINUTES` | não | `20` | Intervalo do coletor (> 0: `time.NewTicker` entra em pânico com 0) |

**Calculado (não é variável):** `Config.SecureCookies` é `true` quando o esquema de `SPOTIFY_REDIRECT_URI` é `https`. É ele que liga o
atributo `Secure` dos cookies (sessão e login), para não depender de alguém lembrar.

**Não existe variável que diga quem pode usar o sistema.** Configuração descreve **o servidor** (onde está o banco, qual porta, qual
segredo), não **as pessoas**. Quem entra é qualquer conta que o Spotify autorizar (seção 14).

`TEST_DB_URL` **não** é lida do `.env`: é uma variável de ambiente só do `go test` (seção 13).

O fuso vem embutido no binário (`import _ "time/tzdata"`), porque o Windows não traz o banco de fusos.

---

## 9. Estrutura de pastas e ordem de construção

```
sgotify/
├── go.mod, go.sum
├── .gitignore                      (.env ignorado)
├── main.go                         monta as peças e liga (fica pequeno)
├── README.md                       escopo, roteiro e como rodar
├── guide-structure.md              este guia
├── .env.example                    modelo das variáveis
│
└── internal/
    ├── config/
    │   └── config.go               lê .env/variáveis e valida
    ├── spotify/                    (tudo que fala com o Spotify)
    │   ├── auth.go                 PKCE, URL de login, troca de code, refresh
    │   ├── token.go                Token, Expired, interface TokenStore (por usuário)
    │   ├── types.go                Track, Artist, Album, Image
    │   ├── client.go               get (token do usuário) / getWithToken (token pronto), refresh com trava por usuário
    │   ├── userlock.go             trava por usuário que respeita o ctx (canal, não sync.Mutex)
    │   ├── me.go                   GET /me: de quem é este token?
    │   ├── player.go               currently-playing
    │   └── history.go              recently-played
    ├── storage/                    (tudo que fala com o PostgreSQL)
    │   ├── postgres.go             Open + Migrate
    │   ├── tokenstore.go           implementa spotify.TokenStore (+ Users, para o coletor)
    │   ├── storage.go              Play, interface Store, ErrEmptyUserID
    │   └── playstore.go            implementa Store
    ├── session/
    │   └── session.go              Issue / UserID / Clear (cookie) + WithUser / UserFrom (context)
    ├── server/
    │   ├── server.go               rotas (mux) + Protect nas /api/*
    │   └── middleware.go           SecurityHeaders, CORS, Logger, RequireSession, LimitPerUser, Protected
    ├── ratelimit/
    │   └── ratelimit.go            balde de fichas por usuário (golang.org/x/time/rate)
    ├── docs/
    │   └── docs.go, openapi.json   Swagger UI (/docs) e especificação OpenAPI embutida
    ├── handlers/                   (HTTP ⇄ Go)
    │   ├── json.go                 writeJSON, erros padronizados, usuário do context
    │   ├── health.go, auth.go, nowplaying.go, top.go, calendar.go
    ├── service/                    (regras de negócio)
    │   ├── service.go              ErrNoUser
    │   ├── nowplaying.go, nowplaying_cache.go (cache curto por usuário), top.go, calendar.go
    └── collector/
        └── collector.go            goroutine que coleta o histórico de cada usuário
```

Cada `.go` tem o seu `_test.go` ao lado, no mesmo pacote (convenção de Go: enxerga os detalhes internos e anda junto com o arquivo).

**Ordem de construção:** de dentro para fora, sempre terminando cada etapa com algo testável. A tabela com as etapas, o que cada uma
ensina e como saber que ficou pronta está no [README.md](README.md#4-roteiro-de-estudo-do-zero). Duas regras de ordem:

- O **dono** (`userID`) entra na assinatura **na primeira vez** que a função é escrita, não depois.
- O `storage` de tokens vem **antes** do login (o `/callback` precisa gravar), e o de plays vem **antes** do coletor.

---

## 10. Modelo de dados e PostgreSQL

Um registro por vez que alguém ouviu uma música (`storage.Play`):

```json
{
  "played_at": "2026-11-24T15:03:11Z",
  "track_id": "4uLU6hMCjMI75M1A2tKUQC",
  "track_name": "Never Gonna Give You Up",
  "artist": "Rick Astley",
  "album_image_url": "https://i.scdn.co/image/..."
}
```

O `Play` **não** carrega o dono: o dono é passado ao `Store` (`userID`) e guardado numa coluna ao lado. Nome, artista e capa ficam junto
para o calendário não chamar o Spotify de novo.

### Schema

```sql
CREATE TABLE IF NOT EXISTS spotify_tokens (
    spotify_user_id text        PRIMARY KEY,          -- uma linha por pessoa
    access_token    text        NOT NULL,
    refresh_token   text        NOT NULL,
    expires_at      timestamptz NOT NULL,
    updated_at      timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS plays (
    spotify_user_id text        NOT NULL,
    played_at       timestamptz NOT NULL,
    track_id        text        NOT NULL,
    track_name      text        NOT NULL,
    artist          text        NOT NULL,
    album_image_url text        NOT NULL DEFAULT '',
    PRIMARY KEY (spotify_user_id, played_at, track_id)
);
```

| Tabela | Conteúdo | Quem usa |
|---|---|---|
| `spotify_tokens` | 1 linha **por usuário** | `/callback` (grava), `spotify/client.go` (lê e renova), `collector` (lista os usuários) |
| `plays` | 1 linha por música ouvida **por usuário** | `collector` (grava), `service/top` e `service/calendar` (leem) |

- **Chave de `plays`:** `spotify_user_id + played_at + track_id`. O coletor sempre revê faixas já salvas (as 50 últimas se sobrepõem);
  a chave evita duplicar, com `INSERT ... ON CONFLICT DO NOTHING`. Duas pessoas ouvindo a mesma música no mesmo segundo são **dois**
  plays. Como a chave começa por `spotify_user_id` e depois `played_at`, as consultas "deste usuário, neste período" usam o índice dela:
  não precisa de outro.
- **Token:** `INSERT ... ON CONFLICT (spotify_user_id) DO UPDATE`: logar de novo atualiza só a própria linha.

### Contratos

```go
// spotify/token.go
type TokenStore interface {
    Save(ctx context.Context, userID string, t Token) error
    Load(ctx context.Context, userID string) (Token, error) // nunca logou → ErrNoToken
}

// storage/storage.go
type Store interface {
    Add(ctx context.Context, userID string, plays []Play) (added int, err error) // devolve quantos eram NOVOS
    Between(ctx context.Context, userID string, from, to time.Time) ([]Play, error) // from <= played_at < to
    LastPlayedAt(ctx context.Context, userID string) (time.Time, error)             // zero se não houver
}
```

`TokenStore` real também tem `Users(ctx) ([]string, error)`, usado pelo coletor.

### Decisões

- **Driver:** `pgx` (`github.com/jackc/pgx/v5/stdlib`) através de `database/sql`, a interface da biblioteca padrão. (A outra
  dependência externa é o `godotenv`, só para ler o `.env`; o projeto não usa framework web.)
- **`sql.Open` não conecta:** `Open` faz `PingContext` com timeout, para falhar na inicialização e não na primeira requisição.
- **Parâmetros, nunca concatenação:** o `userID` (e todo valor) vai como `$1`, `$2`... Um id malicioso (`x' OR '1'='1`) é só um texto
  que não casa com ninguém.
- **Fim exclusivo** em `Between` (`< to`): um play exatamente à meia-noite cai em um dia só.
- **Calendário em Go, não em SQL:** o Postgres guarda e filtra por dono e período; a regra "mais plays, empate pela mais recente, no fuso
  local" fica em `service/calendar`, fácil de testar sem banco.
- **Criação das tabelas:** `Migrate` roda `CREATE TABLE IF NOT EXISTS` a cada inicialização (idempotente).
- A mensagem de erro de conexão **não** inclui a `DB_URL` (ela tem a senha).

---

## 11. Cliente do Spotify e tokens

- **Token só no backend.** O front nunca o vê.
- **Duas formas de chamar a API:**
  - `getWithToken(ctx, token, path, query, out)`: recebe o access token **pronto** e faz o resto (requisição, `Authorization: Bearer`,
    `204`, erros como `*APIError`, JSON). É a função **geral**, usada pelo `/v1/me` no `/callback`, quando o token ainda não está no banco.
  - `get(ctx, userID, path, query, out)`: busca o token **daquele usuário** (renovando se preciso) e delega para `getWithToken`.
- **Renovação:** o access token vale ~1h. Quando expira, o client usa o refresh token **daquele usuário** e grava o novo **na linha
  dele**, sem novo login. É isso que deixa o coletor rodar sozinho.
- **Trava por usuário:** handler e coletor podem precisar renovar o token da **mesma** pessoa ao mesmo tempo; uma trava evita duas
  renovações. Ela é **por usuário**, para que a renovação lenta de uma pessoa não trave as outras, e é feita com **canal** (não
  `sync.Mutex`) para quem espera poder **desistir quando o `ctx` acaba** (`userlock.go`).
- **Releitura dentro da trava:** quem consegue a vez relê o token; se outro pedido acabou de renovar, usa o novo (sem renovar duas vezes).
- **Renovação solta do `ctx` de quem pediu**, com prazo próprio (15 s): se o pedido HTTP for cancelado no meio, abandonar a renovação
  poderia perder o refresh token novo que o Spotify já emitiu.
- **Erros:** "nunca logou" é `spotify.ErrNoToken` (reconhecido com `errors.Is`). Refresh token recusado pelo Spotify (`invalid_grant`:
  a pessoa revogou o acesso) também vira `ErrNoToken` (precisa entrar de novo), preservando a causa. Falha da API é `*APIError` com o
  status (reconhecido com `errors.As`). Não embrulhe um `*APIError` com texto que esconda o tipo.

---

## 12. Coletor

`recently-played` devolve no máximo 50 faixas. Com músicas de ~3 min, 50 faixas ≈ 2h30. Coletando a cada **15–30 min** não se perde
nada. O parâmetro `after` (ms Unix do último play salvo **daquele usuário**) pede só o que é novo.

- Roda numa **goroutine** iniciada no `main`; coleta **ao iniciar** e depois a cada `COLLECT_INTERVAL_MINUTES` (`time.Ticker`).
- A cada rodada: `TokenStore.Users` → para **cada** usuário, **um por vez**: `LastPlayedAt(ctx, id)` → `RecentlyPlayed(ctx, id, after)`
  → `Add(ctx, id, plays)`.
- A lista de usuários é **relida a cada rodada**: quem loga com o servidor ligado entra na rodada seguinte.
- **A falha de um não para os outros:** `429` ou erro de rede de um usuário vai para o log (`coletor: falha com "<id>": ...`) e o
  coletor segue para o próximo. Quem está **sem login válido** (`ErrNoToken`: nunca voltou ou revogou o acesso) é pulado e contado à
  parte (`coletor: "<id>" precisa entrar de novo`). Se **listar** os usuários falhar, a rodada é pulada (nunca coleta "de ninguém").
  Sem ninguém logado: `coletor: no users logged in yet`.
- **Uma linha-resumo por rodada** (`coletor: N usuário(s), N play(s) novo(s), N falha(s), N sem login válido`), e não uma por usuário.
- **Nunca derruba o programa**, nem com **pânico**: um pânico numa goroutine derrubaria o processo inteiro (o `net/http` só protege as
  requisições). `recoverToError` recupera, registra **com a pilha** e conta como falha daquele usuário (ou pula a rodada, se for na
  listagem). Seguro porque o que a coleta segura (trava, transação) é liberado por `defer`.
- **Idempotente:** só pede ao Spotify o que veio depois do último play **daquele usuário**, e mesmo que o Spotify repita faixas a chave
  primária impede a duplicata.
- **Dados insuficientes** (`insufficientData`, o lugar único dessa decisão): item **sem id** (arquivo local, faixa nula) ou **sem data**
  é ignorado. Nome, artista e capa não são obrigatórios.
- Os ids vão ao log com `%q`: um id com quebra de linha não forja uma linha falsa.
- Liga **depois** que a porta abre (um servidor que não subiu não fica coletando). Para quando o `context` é cancelado
  (`Ctrl+C`/`SIGTERM`), inclusive no meio da lista, sem poluir o log; o `main` cancela e **espera** a coleta em andamento
  (`sync.WaitGroup`) antes de fechar o banco, e registra `coletor encerrado`.
- **Limite:** mais de 50 faixas entre duas rodadas → as mais antigas se perdem (teto do Spotify por chamada).

---

## 13. Testes

```bash
go test ./...
```

- **Unitários, com falsos:** `spotify` (servidor HTTP falso via `httptest`), `service`, `collector`, `handlers`, `server`, `session` e
  `config` rodam **sem internet, sem banco e sem login**.
- **Handlers:** `httptest.NewRecorder` grava a resposta em memória; os services entram como falsos que **registram com qual usuário
  foram chamados**.
- **Sessão:** o relógio é injetado (`m.now`) para testar vencimento e a fronteira exata. Um teste monta o cookie **à mão**, só com
  `crypto/hmac`, para provar que o formato é o documentado.
- **Config:** cada teste isola o ambiente (`t.Setenv`, `t.Chdir(t.TempDir())`) para não ler o seu `.env` de verdade.
- **`storage` é de integração:** precisa de um PostgreSQL real e **apaga linhas**:
  - usa um banco **separado** (`sgotify_test`), da variável de ambiente `TEST_DB_URL`;
  - `TEST_DB_URL` **não** é lida do `.env` (o `.env` do dia a dia nunca aponta para um teste que apaga linhas);
  - sem ela, os testes de banco são **pulados** (`t.Skip`).

```bash
# bash
TEST_DB_URL='postgres://USUARIO:SENHA@localhost:5432/sgotify_test?sslmode=disable' go test ./...
```
```powershell
# PowerShell
$env:TEST_DB_URL = "postgres://USUARIO:SENHA@localhost:5432/sgotify_test?sslmode=disable"
go test ./...
```

### Testes de isolamento (os mais importantes)

Em **cada camada**, pelo menos um teste com **dois usuários** que prova que um não vê o outro:

| Camada | O que provar |
|---|---|
| `session` | o usuário volta igual (inclusive com `.`, acento, espaço); **trocar o usuário** mantendo a assinatura falha; formato errado falha |
| `server` | dois cookies, dois usuários, mesma instância; query string, headers e outros cookies **não** escolhem o usuário |
| `handlers` | o usuário do `context` chega ao service; sem usuário → `401` e o service **não** é chamado; `?user=` é ignorado |
| `service` | só conta os plays do usuário pedido; `userID` vazio → erro |
| `collector` | cada usuário com o **próprio** `after`; a falha de um não impede os outros; quem loga depois é coletado |
| `spotify` | cada usuário usa o **próprio** token; renovar o de um não toca nem trava o outro |
| `storage` | plays e tokens isolados; o mesmo play para dois usuários; `LastPlayedAt` por usuário; id com SQL injection é só texto |

### Como saber se um teste presta: mutação

Quebre o código **de propósito** e confira que algum teste **falha**. Se nada falhar, o teste não protege aquilo. Mutações que valem a
pena fazer neste projeto:

- tirar o `WHERE spotify_user_id = $1` de uma consulta;
- o middleware não colocar o usuário no `context`;
- um handler aceitar `?user=` da URL;
- a assinatura do cookie cobrir só a validade (permitindo trocar o usuário);
- comparar a assinatura com `==` ou com o segredo em vez do HMAC recalculado;
- o coletor parar no primeiro usuário que falhar;
- aceitar `id` vazio no `/callback`.

`go test -race` (detector de corrida) precisa de `cgo` (um compilador C instalado); sem ele, não roda nesta máquina.

O **login real** no Spotify não é automatizável (precisa do browser e de uma conta): é exercitado à mão em `/login`. O `/callback` é
testado com um Spotify falso.

---

## 14. Decisões e limites conhecidos

| Tema | Decisão / limite |
|---|---|
| Quem pode usar | **Qualquer conta Spotify.** Não há lista no código nem no `.env` |
| Limite do Spotify | Em modo de desenvolvimento, o Spotify só deixa autorizar contas cadastradas no dashboard (*User Management*), até um máximo que ele define e muda com o tempo: **confira na documentação do Spotify**. Abrir a todos exige pedir extensão de cota ao Spotify |
| Sem senha própria | A identidade é o login do Spotify |
| Logout só do browser | `POST /logout` apaga o cookie **daquele browser**. Como a sessão é sem estado, um cookie roubado antes continua valendo até vencer (7 dias); revogar de verdade exige estado no servidor. Trocar o `SESSION_SECRET` desloga todos |
| Sem apagar conta | Não há rota para alguém apagar os próprios dados ou revogar o token pelo sgotify; só manualmente no banco (`DELETE ... WHERE spotify_user_id = ...`) |
| `/login` aberto | Qualquer um que alcance o servidor pode iniciar o fluxo. Não há limite de requisições em `/login` e `/callback` (o `/callback` só chama o Spotify se o `state` do cookie bater, o que limita o custo) |
| Cota do Spotify compartilhada | Pelo que sei, o limite de uso do Spotify é **por aplicativo**, não por pessoa: um usuário abusivo pode esgotar a cota de todos. Mitigação (feita na etapa 8): limite por usuário nas rotas `/api` (`429`) e cache de 2 s do now-playing. Um `429` vindo do **próprio Spotify** ainda aparece como `502` no now-playing. **Confirme o modelo de limite na documentação do Spotify** |
| Cookie `Secure` | Liga **sozinho** quando `SPOTIFY_REDIRECT_URI` é `https://`; com HTTP local fica desligado. Front e API em domínios **diferentes** exigiriam `SameSite=None; Secure` |
| Rede | Não exponha o servidor na internet sem HTTPS, rate limiting e revisar esta lista |
| Token em texto no banco | Aceitável com banco local; criptografar é trabalho futuro |
| Token revogado | Se alguém revoga o app no Spotify, o coletor registra o erro desse usuário a cada rodada (sem afetar os outros) até ele logar de novo |
| Primeira coleta | Quem acaba de logar só é coletado na rodada seguinte (até `COLLECT_INTERVAL_MINUTES`) |
| Coletor sequencial | Um usuário por vez. Para poucos usuários basta; com muitos, uma rodada pode passar do intervalo (o `Ticker` descarta ticks perdidos) |
| Coletor desligado | Só coleta com o servidor ligado; o calendário só tem dados a partir da primeira coleta de cada pessoa |
| Crescimento do banco | Os plays crescem por usuário e nunca são apagados |
| Migrações | `CREATE TABLE IF NOT EXISTS`; uma ferramenta de migração só vale se o schema começar a mudar |

---

## 15. Lições da primeira versão

A primeira versão foi construída e depois apagada. Ficam aqui os erros reais que apareceram nela, para não se repetirem.

**Desenho**

- **Começar com um usuário e "virar multiusuário depois" custa caro.** Foi preciso mudar a assinatura de quase toda função, o schema
  (com migração para não perder dados) e o formato do cookie. Por isso agora o `userID` existe desde a primeira função que tem dono.
- **"Quem pode usar" não é configuração do servidor.** Uma lista de contas no `.env` limita um sistema que deveria ser aberto, e
  esconder a mudança dessa lista é perigoso (ignorar uma variável antiga em silêncio abriria o login sem aviso). Quem limita contas,
  enquanto houver limite, é o Spotify.
- **A dependência certa entre `get` e `getWithToken`:** a função **geral** recebe o token pronto; a **específica** busca o token e
  delega. Na primeira tentativa foi ao contrário (`getWithToken` chamando `get`), e o token passado por parâmetro era ignorado.

**Bugs que os testes pegaram (ou deveriam ter pegado)**

- **`verify` comparava a assinatura com o próprio segredo**, e não com o HMAC recalculado. A comparação certa é
  `hmac.Equal(assinaturaRecebida, HMAC(segredo, payload))`.
- **Uma linha sobrando** (`token, err := c.accessToken(ctx)`) dentro de `getWithToken` sobrescrevia o token recebido. Só um teste de
  mutação ("passe um store vazio e veja se ainda funciona") revelou.
- **`t.Fatalf` dentro do handler de um `httptest.Server`** roda em outra goroutine e não pode ser usado ali: use `t.Errorf` ou mande o
  erro por um canal.
- **Teste com a lógica invertida** (esperava erro onde não devia): todo teste novo deve **falhar** pelo menos uma vez antes de passar.
- **Fake criado e não passado** ao código testado: o teste "passava" testando outra coisa.

**Go**

- **Comentário de documentação colado na função**, sem linha em branco, senão o `go doc` não o mostra.
- `fmt.Errorf("texto fixo")` sem argumentos → `errors.New("texto fixo")`.
- Valores padrão em **um lugar só**: o padrão de `FRONTEND_URL` estava diferente no código e no `.env.example`.
- Ao editar vários arquivos em sequência, o editor mostra erros "fantasmas" (ex.: `undefined: X`) até a última edição: compile
  (`go build ./...`) antes de concluir que algo está errado.
