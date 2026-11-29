# sgotify: guia de construção (arquivo por arquivo)

Este é o **"qual é o próximo arquivo?"** do projeto. Ele diz **em que ordem** criar cada arquivo, **onde** ele fica, **por que**
existe, **o que tem dentro** (só os contratos, o código é seu) e **como saber que ficou pronto**.

- O **porquê** do desenho está no [guide-structure.md](guide-structure.md).
- O **escopo** e o roteiro resumido estão no [README.md](README.md#4-roteiro-de-estudo-do-zero).
- Aqui é o **passo a passo**: abra este arquivo, ache a etapa em que você está, faça o próximo item.

Marque com `[x]` o que for terminando.

---

## 0. A rotina de cada arquivo (use sempre a mesma)

Quando você trava, quase sempre é porque tentou escrever o arquivo inteiro de uma vez. Faça **sempre** nesta ordem:

1. **Cabeçalho primeiro.** Escreva no topo do arquivo: ordem de criação e **por que ele existe**. Se você não consegue escrever
   isso em 3 linhas, ainda não entendeu o arquivo: releia a seção dele neste guia.
2. **Só as assinaturas.** Escreva os tipos e as funções **sem corpo** (ou com `panic("TODO")`), cada uma com o comentário colado
   em cima (sem linha em branco entre o comentário e a função, senão o `go doc` não mostra). Rode `go build ./...`: compilou? O
   desenho está de pé.
3. **O teste antes do corpo.** Escreva o teste mais simples possível da função e rode: ele tem que **falhar**. Um teste que nunca
   falhou não prova nada.
4. **O corpo mínimo.** Faça o teste passar, nada além.
5. **O caso feio.** Entrada vazia, erro, valor inválido. Um teste para cada.
6. **`go vet ./...` e `go test ./...`.** Os dois limpos.
7. **Mutação** (nos arquivos de segurança): estrague o código de propósito e confirme que algum teste falha. Depois desfaça.
8. **Commit pequeno**, um por arquivo ou por etapa: `feat: add config loading`.

### Boas práticas que valem para todos os arquivos

| Prática | Por quê |
|---|---|
| **Um arquivo = uma responsabilidade**, com o nome dizendo qual | achar o código depois sem procurar |
| **Teste ao lado** (`x.go` → `x_test.go`, mesmo pacote) | convenção de Go; o teste enxerga os detalhes internos |
| **Erros: devolva, não esconda.** `return fmt.Errorf("fazendo X: %w", err)` | `%w` preserva o erro original para `errors.Is`/`errors.As` |
| **Nunca ignore um `error`** sem um comentário dizendo por quê | é de onde vêm os bugs silenciosos (o `ListenAndServe` da etapa 0 é o exemplo) |
| **`context.Context` é o 1º parâmetro** de tudo que fala com rede ou banco | permite cancelar e impor prazo |
| **`userID` é o 2º parâmetro** (logo depois do `ctx`) de tudo que tem dono | o compilador te obriga a dizer **de quem** em cada chamada |
| **Interfaces pequenas, declaradas onde são usadas** | o teste passa um falso; o pacote não depende do outro |
| **Segredo nunca no código, nem no log, nem em mensagem de erro** | `.env` fora do Git; logar só o que é seguro |
| **Valor padrão em um lugar só** | evita `.env.example` dizer uma coisa e o código outra |
| **`gofmt` ao salvar** (extensão Go do VS Code) | some a discussão de estilo e o aviso de CRLF |

### Quando travar

1. **Reduza o passo.** Não consegue o arquivo? Faça só o cabeçalho. Não consegue a função? Só a assinatura. Não consegue o corpo? Só o
   teste.
2. **Leia a doc do próprio Go** no terminal: `go doc net/http.ServeMux`, `go doc crypto/hmac`, `go doc database/sql.DB`. É mais curto
   que parece.
3. **Escreva o que você quer em português, em comentário**, e traduza uma linha por vez.
4. **Me mostre o que tem**, mesmo quebrado, e diga **em qual linha** travou. Eu explico e aponto o erro; o código continua sendo seu.

---

## Mapa geral: a ordem dos arquivos

```
Etapa 0   main.go · handlers/health.go · handlers/health_test.go
Etapa 1   config/config.go · config/config_test.go
Etapa 2   spotify/token.go · spotify/auth.go (+ testes)
Etapa 3   storage/postgres.go · storage/tokenstore.go (+ testes de banco)
Etapa 4   spotify/client.go (mínimo) · spotify/me.go · handlers/json.go · handlers/auth.go · server/server.go
Etapa 5   session/session.go · server/middleware.go (RequireSession)
Etapa 6   server/middleware.go (CORS, Logger)
Etapa 7   spotify/client.go (completo: get, refresh, mutex por usuário)
Etapa 8   spotify/types.go · spotify/player.go · service/service.go · service/nowplaying.go · handlers/nowplaying.go
Etapa 9   storage/storage.go · storage/playstore.go
Etapa 10  spotify/history.go · collector/collector.go
Etapa 11  service/top.go · handlers/top.go
Etapa 12  service/calendar.go · handlers/calendar.go
Etapa 13  main.go (versão final)
```

Regra de ouro da ordem: **de dentro para fora**, e cada etapa termina com algo que você **vê funcionando** (um `curl` ou um teste
passando).

---

# ETAPA 0: servidor mínimo (você está aqui)

**Objetivo:** `curl http://127.0.0.1:8080/health` devolve `{"status":"ok"}`, e só para `GET`.

Você já tem `main.go` e `handlers/healthz.go`. Falta fechar:

- [ ] **Alinhar o nome.** Escolha **um** nome e use igual em todo lugar. Recomendo o que os docs já dizem: arquivo `health.go`,
      função `Health`, rota `GET /health`. (Renomear arquivo: `git mv internal/handlers/healthz.go internal/handlers/health.go`.)
- [ ] **Só aceitar `GET`:** troque o padrão da rota para incluir o método (`go doc net/http.ServeMux`, procure "patterns").
- [ ] **Tratar o erro do `ListenAndServe`:** `log.Fatal` imprime e sai com código 1. Sem `println`, sem `resp`.
- [ ] **Usar um `http.Server` próprio com `ReadHeaderTimeout`** (em vez de `http.ListenAndServe` solto): sem timeout, um cliente lento
      segura a conexão para sempre. Algo como `srv := &http.Server{Addr: ":8080", Handler: mux, ReadHeaderTimeout: 5 * time.Second}`
      e `log.Fatal(srv.ListenAndServe())`. Na etapa 13 ele ganha também o `Shutdown`.
- [ ] **Teste:** crie `internal/handlers/health_test.go`.

### `internal/handlers/health_test.go`

- **Por quê:** é o molde de **todo** teste de handler do projeto. Aprenda aqui, copie depois.
- **Dentro:** crie um `httptest.NewRecorder()` (um `ResponseWriter` que grava em memória) e uma requisição com
  `httptest.NewRequest(http.MethodGet, "/health", nil)`. Chame `Health(rec, req)` **direto** (sem servidor). Confira
  `rec.Code == 200`, o header `Content-Type` e o corpo.
- **Pronto quando:** `go test ./internal/handlers/` passa, e se você trocar `"ok"` por `"nok"` no handler o teste **falha**.

**Commit:** `feat: add /health route with test`.

---

# ETAPA 1: configuração

**Objetivo:** o programa lê as variáveis, **recusa subir** se faltar uma obrigatória e nunca mostra um segredo.

**Primeiro passo de 10 minutos:** crie `internal/config/config.go` só com o cabeçalho e a `struct Config` (os campos da tabela da
[seção 8 do guia](guide-structure.md#8-configuração)). Sem função ainda.

### `internal/config/config.go`

- **Por quê:** sem ele, cada pacote chamaria `os.Getenv` por conta própria, e um valor errado só explodiria no meio de uma requisição.
  Aqui lê-se **tudo uma vez**, na partida, valida e entrega uma struct. É o único pacote do qual todos dependem e que não depende de
  ninguém: por isso vem primeiro.
- **Dentro:**
  - `type Config struct { ... }` com: `ClientID`, `RedirectURI`, `Port`, `FrontendURL`, `CORSAllowedOrigin`, `Timezone`
    (`*time.Location`), `CollectInterval` (`time.Duration`), `DBURL`, `SessionSecret` e `SecureCookies` (`bool`).
  - `SecureCookies` é **calculado**, não vem de variável: `true` quando `SPOTIFY_REDIRECT_URI` começa com `https://`. Assim o cookie
    ganha o atributo `Secure` sozinho em produção, e ninguém precisa **lembrar** de ligar (esquecer seria uma falha silenciosa).
    Em HTTP local fica `false`. Use `url.Parse` e compare o `Scheme`, em vez de `strings.HasPrefix`.
  - `func Load() (Config, error)`.
  - a leitura do `.env` com a biblioteca `godotenv` (`go get github.com/joho/godotenv`): `godotenv.Load()` **não sobrescreve**
    variável que já existe no ambiente (variável de ambiente ganha do `.env`). Um `.env` inexistente **não** é erro
    (`errors.Is(err, os.ErrNotExist)`); qualquer outro erro é.
  - uma função `getEnv(chave, padrão)`.
- **Regras de validação:** `SPOTIFY_CLIENT_ID`, `DB_URL` e `SESSION_SECRET` obrigatórias, com erro que cita **o nome** da variável.
  `COLLECT_INTERVAL_MINUTES` precisa ser número **> 0** (o `time.NewTicker` entra em pânico com 0). `TIMEZONE` precisa carregar com
  `time.LoadLocation`.
- **Boas práticas:**
  - **Não** invente variável que diga quem pode usar o sistema: o sistema é aberto.
  - Importe `_ "time/tzdata"`: o Windows não traz o banco de fusos, e sem isso `LoadLocation("America/Sao_Paulo")` falha.
  - Nunca inclua o valor de `SESSION_SECRET` ou `DB_URL` em mensagem de erro.
  - O tamanho mínimo do segredo (32 bytes) é validado depois, no `session.New` (etapa 5), que é quem usa a chave.
- **Armadilhas:** `strconv.Atoi("20")` devolve `int`: converta para `time.Duration(minutos) * time.Minute`.

### `internal/config/config_test.go`

- **Por quê:** configuração errada é a causa nº 1 de "não sobe e não sei por quê".
- **Dentro (um teste por regra):** padrões aplicados; cada obrigatória ausente → erro que cita o nome; intervalo inválido/zero/negativo;
  fuso inválido; `.env` lido; variável de ambiente ganha do `.env`; `.env` ausente não é erro; `SecureCookies` falso com `http://` e
  verdadeiro com `https://`.
- **Isolamento (importante):** use `t.Setenv("X", "")` para zerar variáveis e `t.Chdir(t.TempDir())` para o `Load` **não ler o seu
  `.env` de verdade**. Sem isso, o teste passa na sua máquina e falha na dos outros.
- **Pronto quando:** `go test ./internal/config/` passa e, sem `SESSION_SECRET`, o `go run .` (ligado na etapa 13) não sobe.

**Commit:** `feat: add config loading and validation`.

---

# ETAPA 2: OAuth e PKCE (ainda sem rede, sem banco)

**Objetivo:** gerar a URL de login do Spotify e trocar o `code` por token. Tudo testado **sem falar com o Spotify**.

**Primeiro passo de 10 minutos:** em `spotify/token.go`, escreva só o `type Token struct` (3 campos) e o método `Expired()`.

### `internal/spotify/token.go`

- **Por quê:** o `Token` é o dado que todo o resto manipula. Vem antes do `auth.go` porque o `auth.go` devolve um `Token`.
- **Dentro:**
  - `type Token struct { AccessToken, RefreshToken string; ExpiresAt time.Time }`.
  - `func (t Token) Expired() bool`: devolve `true` **um pouco antes** do vencimento real (margem de ~30 s), para não usar um token
    que expira no meio da chamada.
  - a **interface** `TokenStore` (declarada aqui, do lado de quem consome, e implementada no `storage`):
    `Save(ctx, userID string, t Token) error` e `Load(ctx, userID string) (Token, error)`.
  - `var ErrNoToken = errors.New(...)`: "esta pessoa nunca fez login".
- **Boas práticas:** a interface fica **no `spotify`** (e não no `storage`) para evitar um **ciclo de imports** (o `storage` importa o
  `spotify` para devolver `spotify.Token`). O `userID` já está nas assinaturas desde agora.
- **Teste (`token_test.go`):** `Expired` com token longe, perto (dentro da margem) e já vencido. Use um relógio fixo, não `time.Now()`
  solto, se quiser testes estáveis.

### `internal/spotify/auth.go`

- **Por quê:** é o protocolo OAuth 2.0 + **PKCE**. PKCE é o que permite **não ter client secret** (o app roda onde um segredo
  vazaria).
- **Dentro:**
  - `NewVerifier() (string, error)`: bytes aleatórios de `crypto/rand` (**nunca** `math/rand`), em base64url.
  - `ChallengeFor(verifier string) string`: SHA-256 do verifier, em base64url **sem padding** (`base64.RawURLEncoding`).
  - `NewState() (string, error)`: aleatório, para proteção CSRF.
  - `type Auth struct` com `clientID`, `redirectURI`, `http.Client`, e URLs substituíveis (para o teste apontar para um servidor falso).
  - `AuthURL(state, challenge string) string`: monte com `url.Values` (ele faz o escape certo): `response_type=code`, `client_id`,
    `redirect_uri`, `scope`, `state`, `code_challenge_method=S256`, `code_challenge`.
  - `ExchangeCode(ctx, code, verifier) (Token, error)`: `POST` form em `https://accounts.spotify.com/api/token` com
    `grant_type=authorization_code`, `code`, `redirect_uri`, `client_id`, `code_verifier`. Converta `expires_in` (segundos) em
    `ExpiresAt`.
  - `Refresh(ctx, refreshToken) (Token, error)`: `grant_type=refresh_token`. **Atenção:** a resposta pode **não** trazer um refresh
    token novo; nesse caso, **mantenha o antigo** (confira na documentação do Spotify).
- **Scopes:** `user-read-currently-playing user-read-recently-played user-top-read`.
- **Boas práticas:** use `http.NewRequestWithContext` (respeita o `ctx`); **sempre** `defer resp.Body.Close()`; status ≠ 200 vira erro
  **sem** incluir o corpo inteiro nem o token na mensagem; `http.Client` com `Timeout` (o padrão é **sem** limite).
- **Testes (`auth_test.go`):** com `httptest.NewServer` simulando o endpoint de token. Confira: o `challenge` bate com um valor
  conhecido do RFC 7636; `AuthURL` contém os parâmetros; `ExchangeCode` manda os campos certos no corpo; resposta de erro vira erro;
  `Refresh` mantém o refresh token antigo quando a resposta não traz outro.
- **Pronto quando:** `go test ./internal/spotify/` passa **sem internet**.

**Commit:** `feat: add token and PKCE auth`.

---

# ETAPA 3: banco e tokens por usuário

**Objetivo:** guardar o token de **cada** pessoa numa linha, e provar que o de A nunca aparece para B.

**Primeiro passo de 10 minutos:** crie o banco (`CREATE DATABASE sgotify;` e `sgotify_test`), e escreva só `Open` com o `PingContext`.

**Antes:** apague `database/create_tables.sql`. O desenho tem **uma** fonte da verdade para o schema, que é o `Migrate` em Go (roda a
cada inicialização). Um `.sql` solto vira uma segunda fonte que alguém precisa lembrar de rodar.

**Dependência nova:** `go get github.com/jackc/pgx/v5` (o `godotenv` já entrou na etapa 1).

### `internal/storage/postgres.go`

- **Por quê:** é o **único** lugar que sabe abrir a conexão e criar as tabelas. Os outros arquivos recebem um `*sql.DB` pronto.
- **Dentro:**
  - `import _ "github.com/jackc/pgx/v5/stdlib"`: o `_` só **registra** o driver `"pgx"` (efeito colateral do import).
  - `Open(ctx, dsn) (*sql.DB, error)`: `sql.Open("pgx", dsn)` **não conecta**; só o `PingContext` (com timeout de uns 5 s) revela senha
    errada ou porta fechada. Fecha o pool se o ping falhar. Limites do pool (`SetMaxOpenConns`, etc.).
  - `Migrate(ctx, db) error`: roda os `CREATE TABLE IF NOT EXISTS` (um comando por item de uma lista, para o erro dizer qual falhou).
    Por enquanto **só** `spotify_tokens`; `plays` entra na etapa 9.
- **Schema de `spotify_tokens`:** `spotify_user_id text PRIMARY KEY`, `access_token`, `refresh_token`, `expires_at timestamptz`,
  `updated_at timestamptz DEFAULT now()`. O id do Spotify é **texto**, não UUID.
- **Boas práticas:** a mensagem de erro **não** inclui o `dsn` (tem a senha); `timestamptz` guarda um **instante** sem ambiguidade de
  fuso; idempotente (rodar duas vezes não quebra).

### `internal/storage/tokenstore.go`

- **Por quê:** implementa `spotify.TokenStore` com SQL. É o que deixa o coletor rodar por dias sem novo login.
- **Dentro:**
  - `type TokenStore struct { db *sql.DB }` e `NewTokenStore(db)`.
  - `var _ spotify.TokenStore = (*TokenStore)(nil)`: checagem **em tempo de compilação** de que a interface é satisfeita.
  - `Save(ctx, userID, t)`: **upsert** `INSERT ... ON CONFLICT (spotify_user_id) DO UPDATE SET ...`. Conflito sempre na chave **do
    usuário**: nunca toca na linha de outro.
  - `Load(ctx, userID)`: `sql.ErrNoRows` vira `spotify.ErrNoToken`. Normalize `ExpiresAt` para UTC.
  - `Users(ctx) ([]string, error)`: lista os ids (o coletor usa na etapa 10). `defer rows.Close()` e confira `rows.Err()`.
  - `userID == ""` devolve erro (`ErrEmptyUserID`, que você declara em `storage.go` na etapa 9, ou aqui por ora).
- **Boas práticas:** valores sempre como **`$1, $2...`**, **nunca** concatenados no texto do SQL (é isso que impede SQL injection;
  o `userID` vem do Spotify, trate como entrada externa).

### `internal/storage/storage_test.go` (integração)

- **Por quê:** testa SQL de verdade. **Apaga linhas**, então usa banco **separado**.
- **Dentro:** um helper `testDB(t)` que lê `TEST_DB_URL` (**só** do ambiente, nunca do `.env`); vazio → `t.Skip(...)`; **recusa** rodar se o nome do banco não terminar em `_test`. Limpa as tabelas
  e roda `Migrate`.
- **Testes:** ida e volta; salvar de novo **substitui** (não duplica); `Load` de quem nunca logou → `ErrNoToken`; **isolamento**: salvar
  A e B, `Load(A)` ≠ `Load(B)`; `Users` lista os dois; `userID` vazio → erro; `Open` com porta inalcançável → erro rápido.
- **Pronto quando:** com `TEST_DB_URL` definida, passa; sem ela, `go test ./...` continua passando (pulado).
- **Mutação:** apague o `ON CONFLICT` ou mude a chave do upsert e veja um teste falhar.

**Commit:** `feat: add postgres connection and per-user token store`.

---

# ETAPA 4: login real e identidade

**Objetivo:** abrir `/login` no browser, aprovar no Spotify e ver **uma linha por conta** em `spotify_tokens`.

**Primeiro passo de 10 minutos:** `handlers/json.go` com `writeJSON` e `writeError` (são pequenos e todos os handlers usam).

### `internal/spotify/client.go` (versão mínima)

- **Por quê:** o `/callback` precisa perguntar `GET /v1/me` com um token que **ainda não está no banco**. Então o núcleo do client é
  uma função que recebe o **token pronto**.
- **Dentro (por agora):** `type Client struct`, `NewClient(...)`, `type APIError struct { Status int; ... }` (com método `Error()`),
  e **`getWithToken(ctx, token, path, query, out) (found bool, err error)`**: monta a requisição para `https://api.spotify.com/v1`,
  header `Authorization: Bearer <token>`, `204` → `found=false`, status ≥ 400 → `*APIError`, senão decodifica o JSON em `out`.
- **Boas práticas:** `defer resp.Body.Close()`; **não** embrulhe o `*APIError` com texto que esconda o tipo (quem chama usa
  `errors.As` para olhar o status); `http.Client` com `Timeout`.
- **Atenção à direção da dependência:** `getWithToken` é a função **geral** (recebe o token). Na etapa 7 você cria o `get`, que busca o
  token do usuário e **delega** para ela. **Nunca** o contrário.

### `internal/spotify/me.go`

- **Por quê:** o login só prova que **alguém** tem conta Spotify. O `id` dessa pessoa é o **dono** de tudo no sistema.
- **Dentro:** `func (c *Client) UserID(ctx, accessToken string) (string, error)`: chama `getWithToken(ctx, accessToken, "/me", ...)`
  com uma struct só com `ID`. `204` → erro; **`id` vazio → erro** (um usuário sem dono nunca entra).
- **Teste (em `client_test.go`):** servidor falso confere o caminho `/me` e o header `Bearer`; use um `TokenStore` **vazio** para provar
  que a função usa o token do **parâmetro** e não o do banco; `403` → `*APIError` com `Status == 403`; corpo `{}` → erro; JSON
  inválido → erro.

### `internal/handlers/json.go`

- **Por quê:** todo handler termina escrevendo JSON e escolhendo um status. Fazer num lugar só garante formato único de erro.
- **Dentro:** `writeJSON(w, status, v)` (**ordem:** header → `WriteHeader` → corpo); `writeError(w, status, msg)` com
  `{"error": "..."}`; `upstreamError` (`ErrNoToken` → `401` com `login_url`; resto → `502`, erro real **só no log**);
  `internalError` (`500`, erro real só no log).
- **Boas práticas:** o detalhe interno **vai para o log, não para a resposta** (teste isso: o corpo não pode conter o texto do erro).

### `internal/handlers/auth.go`

- **Por quê:** a ponta HTTP do login. Exceção consciente: chama o `spotify` direto, sem `service` (é protocolo, não regra de negócio).
- **Dentro:**
  - interfaces **locais**: `authAPI` (`AuthURL`, `ExchangeCode`) e `identityAPI` (`UserID`).
  - `Login`: gera verifier e state, guarda os **dois em cookies** (`HttpOnly`, `SameSite=Lax`, `Path=/callback`, 10 min, e `Secure` conforme `cfg.SecureCookies`), `302` para o
    Spotify. Guardar em cookie (e não na memória do servidor) mantém o servidor **sem estado** e amarra o `state` ao browser.
  - `Callback`, nesta ordem: (1) lê os cookies e **apaga os dois já**, antes de qualquer verificação (valem para uma tentativa só: um
    `/callback` repetido, sem cookies, é recusado); (2) `?error=` → `400`; cookies ausentes → `400`;
    (3) confere o `state` com `subtle.ConstantTimeCompare`; (4) exige `code`; (5) `ExchangeCode`; (6) `UserID(token.AccessToken)`;
    (7) `tokens.Save(ctx, id, token)`; (8) redireciona para `FRONTEND_URL`. (A sessão entra no passo da etapa 5.)
  - erros do `/callback` são **texto simples** (`http.Error`), não JSON: quem chama é o browser, no meio de um redirect.
- **Boas práticas:** a identidade (6) vem **antes** do `Save` (7); o `id` vem do **Spotify**, nunca de algo que o browser mandou; sem
  lista de contas permitidas.
- **Destino do redirect fixo:** o passo (8) redireciona **sempre** para `FRONTEND_URL`, que vem da configuração. **Nunca** aceite um
  destino vindo do browser (`?next=`, `?redirect=`, `?return_to=`): seria um *open redirect*, que transforma o seu domínio num trampolim
  de phishing.
- **Testes (`handlers_test.go`):** Login (cookies com os atributos certos; `state` do cookie = `state` enviado; ao Spotify vai o
  **challenge**, nunca o verifier); Callback com sucesso (token salvo **em nome do id**); uma tabela de rejeições (sem cookies, state
  errado, sem code, falha na troca → `502`, falha no `/me` → `502`, `id` vazio → recusa, falha ao salvar → `500`), conferindo que
  **nada foi salvo** e que o erro interno **não vazou**. Mais: o redirect final vai **sempre** para `FRONTEND_URL`, mesmo com
  `?next=https://evil.example`, `?redirect=` ou `?return_to=` na URL.

### `internal/server/server.go`

- **Por quê:** é o **único** lugar que sabe "qual URL vai para qual handler". Tira as rotas do `main.go`.
- **Dentro:** `type Routes struct` com os handlers; `New(routes, corsOrigin) http.Handler` com `http.NewServeMux()` e padrões
  `"GET /health"`, `"GET /login"`, `"GET /callback"`. Outro método → `405` e URL desconhecida → `404`, de graça.
- **Teste (`server_test.go`):** cada rota chega ao handler certo (use handlers "marcadores" que respondem o próprio nome); rota que não
  existe → `404`; método errado → `405`.
- **Uma tabela manda em tudo (proteção contra esquecimento):** declare as rotas numa **única** tabela
  (`padrão`, `protegida bool`) e faça o `New` registrar **a partir dela**. Assim ninguém consegue registrar uma rota sem declarar, na
  mesma linha, se ela exige sessão. O teste percorre **a mesma tabela**: toda rota `protegida` responde `401` sem cookie (e o handler
  não roda); as abertas (`/health`, `/login`, `/callback`) não. Quando a sessão existir (etapa 5), esse teste vira a rede de segurança:
  adicionar uma rota `/api/...` e esquecer a proteção **quebra o teste**.

### Verificação real da etapa

Cadastre o Redirect URI `http://127.0.0.1:8080/callback` no dashboard, rode o servidor, abra `http://127.0.0.1:8080/login`, aprove. Confira
no banco: **uma** linha em `spotify_tokens` com o **seu** id. Se o `/v1/me` responder `403`, acrescente o scope `user-read-private`.

**Commits:** `feat: add spotify client core and identity lookup` · `feat: add login and callback` · `feat: add server routing`.

---

# ETAPA 5: sessão

**Objetivo:** depois do login, o browser recebe um cookie assinado que diz **quem** ele é; cookie falso ou adulterado → `401`.

**Primeiro passo de 10 minutos:** em `session.go`, só `type Manager struct` e `New(secret, ttl, secure)` com as duas validações.

### `internal/session/session.go`

- **Por quê:** é a "prova de identidade" das chamadas a `/api/*`, **sem tabela e sem estado** no servidor.
- **O cookie:** `<usuário>.<validade>.<assinatura>`: usuário em base64url, validade em segundos Unix, assinatura = HMAC-SHA256 de
  `<usuário>.<validade>` (os dois primeiros pedaços, **como aparecem**) em base64url. Assinar o usuário **e** a validade é o que impede
  trocar o dono ou esticar a sessão.
- **Dentro:**
  - `type Manager struct { secret []byte; ttl time.Duration; secure bool; now func() time.Time }`. O `now` existe para o teste fixar o
    relógio; o `secure` vem de `cfg.SecureCookies`.
  - `New(secret, ttl, secure) (*Manager, error)`: segredo **< 32 bytes** → erro; `ttl <= 0` → erro; a mensagem **não** repete o segredo.
  - `sum(payload) []byte`: o HMAC. `sign(userID, expires) string`: monta o valor (função **pura**, fácil de testar).
  - `verify(value) (userID string, ok bool)`, **nesta ordem**: exatamente 3 pedaços e nenhum vazio → decodifica a assinatura (use
    `base64.RawURLEncoding.Strict()`) → compara com **`hmac.Equal`** contra o HMAC **recalculado** → **só depois** lê a validade (tem que
    estar no futuro; exatamente na validade já está vencido) → decodifica o usuário (vazio → inválido). Entrada ruim → `("", false)`,
    **nunca pânico**.
  - `Issue(w, userID) error`: recusa `userID` vazio ou > 256 bytes; `http.SetCookie` com `HttpOnly`, `SameSite=Lax`, `Path=/`, `MaxAge` = ttl e `Secure` = `m.secure`.
  - `UserID(r) (string, bool)`: lê o cookie e chama `verify`.
  - `Clear(w)`: apaga o cookie no browser. Mande um `Set-Cookie` com o **mesmo `Name` e o mesmo `Path`** do `Issue`, `MaxAge: -1` (o
    `http.SetCookie` traduz para `Max-Age=0` e `Expires` no passado) e os mesmos `HttpOnly`/`SameSite`/`Secure`. Se o `Path` ou o nome
    não baterem, o browser trata como **outro** cookie e o original continua lá.
  - `WithUser(ctx, id) context.Context` e `UserFrom(ctx) (string, bool)`, com a chave do `context` sendo um **tipo privado**
    (`type ctxKey struct{}`) para ninguém mais conseguir gravar nela.
- **Armadilhas reais (já aconteceram):**
  - comparar a assinatura recebida **com o segredo** em vez de com o HMAC recalculado;
  - comparar com `==` (vaza informação pelo tempo): use `hmac.Equal`;
  - assinar só a validade (aí dá para trocar o usuário).
- **Testes (`session_test.go`):** ida e volta devolve o **mesmo** usuário (inclusive com `.`, acento, espaço); vencido (inclusive na
  **fronteira exata**); validade adulterada; **usuário trocado mantendo a assinatura → falha**; assinatura adulterada; outro segredo;
  formato antigo de 2 pedaços; usuário vazio; lixo (`""`, `"a.b"`, `"a.b.c.d"`, base64 inválido, número gigante); `New` com configuração fraca
  (e a mensagem não vaza o segredo); atributos do cookie emitido (inclusive `Secure` ligado e desligado); `Clear` (mesmo nome e `Path` do `Issue`, `MaxAge` negativo, mesmos
  atributos); contexto sem usuário.
- **Mutação:** faça o `sign` assinar só a validade: o teste do "usuário trocado" **tem** que falhar.

### `internal/server/middleware.go` (`RequireSession`)

- **Por quê:** é a **única porta** pela qual o usuário entra no sistema. Tudo que vem depois confia no `context` que ele preenche.
- **Dentro:** interface local `sessionChecker { UserID(r) (string, bool) }`; `RequireSession(sessions) func(http.Handler) http.Handler`:
  sem usuário → `401` com `{"error":"authentication required","login_url":"/login"}` e **não** chama o próximo; com usuário →
  `next.ServeHTTP(w, r.WithContext(session.WithUser(r.Context(), id)))`.
- **Padrão a aprender:** `func(http.Handler) http.Handler` é a base de todo middleware em Go.
- **Ligue no `server.go`:** as rotas `/api/*` passam por `protect(...)`; `/health`, `/login`, `/callback` ficam abertas.
- **Também:** no `/callback`, depois do `Save`, chame `sessions.Issue(w, id)` (e trate o erro → `500`) antes do redirect.
- **`POST /logout`** (handler `Logout` em `handlers/auth.go`, com a interface local `sessionClearer { Clear(w) }`): chama `Clear` e
  responde `204` sem corpo. Na tabela de rotas fica **`protegida = false` de propósito**: precisa funcionar com cookie vencido ou
  adulterado (é justamente quando se quer limpar o browser) e é idempotente. Só `POST`: um `GET` seria disparável por qualquer página.
  **Limite honesto:** a sessão é sem estado, então o logout apaga só a cópia **daquele browser**; não revoga um cookie roubado e **não**
  toca nos tokens do Spotify (o coletor continua). Testes: `204` e `Set-Cookie` que apaga a sessão; **sem cookie**, com cookie
  **adulterado** e **chamado duas vezes** continuam `204`; `GET /logout` → `405` e o handler não roda; não escreve corpo; o cookie
  que apaga **é o mesmo** que o `Issue` cria (ida e volta pelo `Manager` real: emitir, apagar, conferir nome e `Path`).
- **Testes:** sem cookie → `401` e o handler **não** roda; cookie adulterado/outro segredo/vencido → `401`; cookie assinado **à mão**
  (só com `crypto/hmac`, sem usar o seu pacote) é aceito: prova que o formato é o documentado; o próximo handler **enxerga o usuário**;
  dois cookies → dois usuários; **query string, headers e outros cookies não escolhem o usuário**.

**Commits:** `feat: add signed session cookie carrying the user` · `feat: protect /api routes with session middleware`.

---

# ETAPA 6: CORS e Logger

**Objetivo:** o front-end (outra origem) consegue chamar a API com cookie, e cada requisição vira uma linha de log.

**Primeiro passo de 10 minutos:** só o `Logger` (é o mais simples), para ver as requisições no terminal.

### `internal/server/middleware.go` (continuação)

- **CORS:**
  - `Access-Control-Allow-Origin` = **a origem configurada**, **nunca `*`**.
  - `Access-Control-Allow-Credentials: true` (sem isso o browser não envia o cookie), `Vary: Origin`, `Allow-Methods: GET, POST, OPTIONS` (o `POST` é do `/logout`),
    `Allow-Headers: Content-Type`.
  - **Preflight** (`OPTIONS`): `204`, sem corpo, **sem chamar o próximo handler**. O CORS é uma regra do **browser** (o `curl` o ignora):
    ele só decide se o JavaScript de **outro site** pode ler a resposta. Quem protege os dados é o `RequireSession`.
- **SecurityHeaders:** middleware simples que põe em **toda** resposta `X-Content-Type-Options: nosniff` (o browser não "adivinha" o
  tipo do conteúdo) e `Cache-Control: no-store` (os dados são pessoais e dinâmicos: nem o browser nem um intermediário devem guardá-los).
  Em **toda** resposta, e não só nas de `/api/*`, para não depender de lembrar rota por rota (inclui `401`, `404`, `405` e o preflight).
  - **Por que envolver o mux inteiro:** o mux só registra `GET`; um `OPTIONS` cairia em `405` antes de chegar a qualquer middleware interno.
  - O `401` também precisa levar os headers (o CORS fica **por fora** da sessão), senão o front não consegue **ler** o `401`.
- **Logger:** `statusRecorder` que embrulha o `ResponseWriter` (`WriteHeader` guarda o status) e uma linha por requisição: método,
  **caminho**, status, duração. **Nunca a query string** (no `/callback` ela traz o `code` do OAuth).
- **Ordem em `server.New`:** `Logger(SecurityHeaders(CORS(origem)(mux)))`, de fora para dentro.
- **Testes:** os dois cabeçalhos de segurança presentes em `200`, `401`, `404`, `405` e no preflight; header de origem correto (e `!= "*"`); credenciais; `Vary`; preflight `204` sem corpo e **sem chegar ao handler**;
  preflight funciona pelo servidor completo e **sem sessão**; `401` com CORS; o log tem método/caminho/status e **não** contém a query
  (troque `log.SetOutput` por um buffer e **restaure** depois com `t.Cleanup`).

**Commit:** `feat: add CORS and request logger`.

---

# ETAPA 7: cliente do Spotify completo (tokens por usuário)

**Objetivo:** chamar a API **como** um usuário, renovando o token dele sozinho, sem nunca usar o de outro.

**Primeiro passo de 10 minutos:** escreva `accessToken(ctx, userID)` só com o caminho feliz: carrega, e se não expirou, devolve.

### `internal/spotify/client.go` (completo)

- **Por quê:** é o que faz o coletor e os handlers falarem com o Spotify **como** cada pessoa, sem novo login.
- **Dentro (acrescente ao que já existe):**
  - campos `auth` (para o `Refresh`), `tokens TokenStore` e o controle de concorrência (abaixo).
  - `accessToken(ctx, userID) (string, error)`: `Load` → se `Expired()`, `Refresh` e `Save` (na linha **deste** usuário) → devolve o access token.
  - `get(ctx, userID, path, query, out)`: `accessToken` e **delega** para `getWithToken`.
- **Mutex por usuário:** dois pedidos do **mesmo** usuário podem tentar renovar ao mesmo tempo (handler + coletor). Um `sync.Mutex` evita
  duas renovações. Mas um mutex **global** faria a renovação lenta de uma pessoa travar todas as outras: use um
  `map[string]*sync.Mutex` (protegido por **outro** mutex que só serve para consultar/criar entradas do map).
  - Dentro do lock, **releia o token** (outra goroutine pode ter acabado de renovar; senão você renova duas vezes).
- **Testes (com `TokenStore` falso em memória, também por usuário):** usa o token **do usuário certo**; token expirado → renova e **grava
  para o usuário certo**; renovar o de A não altera o de B; **10 goroutines do mesmo usuário → 1 só renovação**; renovação lenta de A
  **não trava** B (um handler falso que bloqueia até o teste soltar); sem token → `ErrNoToken`.
- **Mutação:** troque o mapa de locks por um mutex global e veja o teste de "não trava o B" falhar.
- **Nota:** `go test -race` precisa de `cgo` (compilador C). Sem ele, os testes de concorrência valem como estão.

**Commit:** `feat: add token refresh with per-user locking`.

---

# ETAPA 8: música atual (`/api/now-playing`)

**Objetivo:** com a sua sessão, `curl` mostra a **sua** música; com a de outra pessoa, a **dela**.

**Primeiro passo de 10 minutos:** `spotify/types.go` com as structs do formato da resposta (só os campos que você usa).

### `internal/spotify/types.go`

- **Por quê:** o formato da resposta do Spotify, separado do resto. `Track`, `Artist`, `Album`, `Image`.
- **Dentro:** structs com tags `json:"..."`. Métodos úteis: `ArtistNames()` (junta com `", "`) e `ImageURL()` (a imagem do **meio**, se
  houver; vazia se não houver nenhuma).
- **Boas práticas:** só declare os campos que usa; campo ausente no JSON vira valor zero (cuidado com índice em slice vazio).
- **Teste:** `ArtistNames` e `ImageURL` com 0, 1 e 3 itens.

### `internal/spotify/player.go`

- **Dentro:** `func (c *Client) CurrentlyPlaying(ctx, userID) (…, error)` chamando `get(ctx, userID, "/me/player/currently-playing", ...)`.
  **`204` = nada tocando** (não é erro). Campos: `is_playing`, `progress_ms`, `item` (a faixa; pode ser `null` para anúncio/podcast: trate).
- **Teste:** `204`; tocando; pausado; `item` nulo; erro do Spotify → `*APIError`; chega o `userID` certo ao store.

### `internal/service/service.go` e `nowplaying.go`

- **Por quê:** a camada onde mora a **regra** e que não sabe o que é HTTP. `service.go` só tem
  `var ErrNoUser = errors.New("service: no user")`.
- **Dentro de `nowplaying.go`:** interface local `playerAPI { CurrentlyPlaying(ctx, userID) ... }`;
  `type NowPlayingService`; `Get(ctx, userID) (NowPlaying, error)`: **`userID` vazio → `ErrNoUser` antes de qualquer consulta**; traduz
  o formato do Spotify para o seu `NowPlaying` (`Playing`, `Track`, `Artist`, `Image`, `ProgressMS`, `DurationMS`, com tags JSON).
- **Teste (com `fakePlayer` que registra o usuário recebido):** pede **o usuário certo**; pausado → `Playing=false`; usuário vazio →
  `ErrNoUser` e **o falso não é chamado**.

### `internal/handlers/nowplaying.go` (+ `userOrReject` em `json.go`)

- **`userOrReject(w, r) (string, bool)`:** lê `session.UserFrom(r.Context())`; sem usuário → `401` `authentication required` e devolve
  `false` (o handler **para**). É a **única** fonte do usuário nos handlers de dados.
- **`NowPlaying(svc) http.HandlerFunc`:** `userOrReject` → `svc.Get(r.Context(), userID)`. Tocando → `200` com o JSON; **nada tocando
  ou pausado** → só `{"playing": false}` (**não vaze** a faixa pausada); erro → `upstreamError`.
- **Testes:** tocando; pausado só `{"playing":false}`; `ErrNoToken` → `401` com `login_url`; erro genérico → `502` e **sem vazar** o
  texto; o service recebe o usuário **do context**; `?user=mallory` na URL é **ignorado**; **sem usuário no context → `401` e o service
  não é chamado**.
- **Ligue** em `server.New` (protegida por `RequireSession`).

### Limite por usuário e cache curto (proteção da cota compartilhada)

- **Por quê:** cada chamada a `/api/now-playing` vira uma chamada ao Spotify, e, pelo que sei, o limite de uso do Spotify é **por
  aplicativo** (por `client id`), e não por pessoa. Com o sistema aberto, **um** usuário insistente (um front com `setInterval` de 100 ms,
  ou um script) pode esgotar a cota e derrubar o now-playing de **todos**. (Confirme o modelo de limite na documentação do Spotify.)
- **Dentro:** (1) um limitador **por usuário** (um mapa `userID → limiter`; a biblioteca `golang.org/x/time/rate` serve, no espírito de
  "usar lib de apoio"): estourou → `429` com `Retry-After`, **sem chamar o Spotify**. (2) um **cache curto** (2 a 3 s) do resultado por
  usuário: o front consulta de poucos em poucos segundos, e várias consultas seguidas viram uma só chamada ao Spotify.
- **Cuidados:** a chave do limitador e do cache é o `userID` **vindo da sessão** (nunca algo que o cliente manda); o mapa cresce com o
  número de usuários, então apague entradas ociosas; o cache nunca devolve o resultado de **outro** usuário.
- **Testes:** acima do limite → `429` e o Spotify **não** é chamado; o limite de A **não** consome o de B; duas chamadas dentro da janela
  → **uma** chamada ao Spotify; A e B nunca compartilham cache (relógio injetado, sem `time.Sleep`).

### Verificação real

Faça login, ponha música para tocar e `curl` com o cookie da sua sessão (copie do DevTools do browser). Se tiver uma segunda conta
cadastrada no dashboard, faça login com ela e confira que a resposta é **a dela**.

**Commits:** `feat: add spotify types and currently playing` · `feat: add now-playing service and route`.

---

# ETAPA 9: histórico por usuário no banco

**Objetivo:** guardar os plays de cada pessoa, e provar que a consulta de A **nunca** devolve plays de B.

**Primeiro passo de 10 minutos:** `storage/storage.go` com `type Play struct` e a interface `Store` (só os contratos).

### `internal/storage/storage.go`

- **Por quê:** define **o que** guardamos e o **contrato** de guardar, sem dizer **como**. Os services e o coletor só enxergam `Store`, e
  os testes deles usam um falso em memória.
- **Dentro:** `var ErrEmptyUserID`; `type Play struct { PlayedAt time.Time; TrackID, TrackName, Artist, AlbumImageURL string }` com tags
  JSON (o dono **não** está no `Play`: é passado ao `Store`); a interface:
  `Add(ctx, userID, plays) (added int, err error)`, `Between(ctx, userID, from, to) ([]Play, error)` (`from <= PlayedAt < to`, fim
  **exclusivo**), `LastPlayedAt(ctx, userID) (time.Time, error)` (zero se não há).

### `internal/storage/playstore.go` (+ tabela em `Migrate`)

- **Schema:** `plays(spotify_user_id, played_at timestamptz, track_id, track_name, artist, album_image_url DEFAULT '', PRIMARY KEY
  (spotify_user_id, played_at, track_id))`. Acrescente ao `Migrate`.
- **Dentro:** `type PlayStore`, `NewPlayStore(db)`; `var _ Store = (*PlayStore)(nil)`.
  - `Add`: **uma transação** com `INSERT ... ON CONFLICT DO NOTHING`; some `RowsAffected` para devolver quantos eram **novos**. Lista
    vazia → `0, nil` sem tocar no banco. `defer tx.Rollback()` (desfaz se sair por erro antes do `Commit`).
  - `Between`: `WHERE spotify_user_id = $1 AND played_at >= $2 AND played_at < $3 ORDER BY played_at`. Normalize para UTC.
  - `LastPlayedAt`: `SELECT max(played_at) ... WHERE spotify_user_id = $1`; `max` sem linhas devolve `NULL`: use `sql.NullTime`.
  - `userID == ""` → `ErrEmptyUserID` em **todos** os métodos.
- **Boas práticas:** todo valor como `$n`; o filtro por dono em **toda** consulta.
- **Testes de integração:** ignora duplicados (o 2º `Add` do mesmo lote devolve 0); limites de `Between` (início **inclusivo**, fim
  **exclusivo**); **isolamento** (A e B com plays; `Between(A)` só devolve os de A); o **mesmo** play para dois usuários vira duas linhas;
  `LastPlayedAt` por usuário; usuário vazio → erro; **id com SQL injection** (`x' OR '1'='1`) só devolve vazio.
- **Mutação:** tire o `spotify_user_id = $1` do `Between` e veja o teste de isolamento falhar.

**Commit:** `feat: add per-user play store`.

---

# ETAPA 10: coletor

**Objetivo:** com o servidor ligado, o histórico de **cada** pessoa que logou vai sendo copiado para o banco, separado.

**Primeiro passo de 10 minutos:** `spotify/history.go` com `RecentlyPlayed(ctx, userID, after)`, e um `curl`/log para ver 50 faixas chegando.

### `internal/spotify/history.go`

- **Dentro:** `RecentlyPlayed(ctx, userID, after time.Time) ([]PlayedItem, error)` → `GET /me/player/recently-played?limit=50` e, se
  `after` não for zero, `&after=<milissegundos Unix>`. `PlayedItem { PlayedAt time.Time; Track Track }`.
- **Teste:** o servidor falso confere `limit=50`; sem `after` quando zero; `after` em **milissegundos** quando informado.

### `internal/collector/collector.go`

- **Por quê:** resolve a limitação central (só 50 faixas). É o primeiro código que **não** é disparado por uma requisição HTTP.
- **Dentro:**
  - interfaces locais: `historyAPI { RecentlyPlayed(ctx, userID, after) }` e `userLister { Users(ctx) ([]string, error) }`.
  - `type Collector { api, store storage.Store, users, interval }` e `New(api, store, users, interval)`.
  - `Collect(ctx, userID) (int, error)`: `LastPlayedAt` → `RecentlyPlayed(after)` → `toPlays` → `Add`. **Idempotente.**
  - `toPlays`: converte para `storage.Play` (data em UTC); **ignora faixas sem `ID`** (arquivos locais).
  - `collectAllAndLog(ctx)`: `users.Users` → para **cada** usuário, **um por vez**: `Collect`. **A falha de um não para os outros** (só
    vai para o log, com o id). Se **listar** os usuários falhar, a rodada é pulada. Sem ninguém: `no users logged in yet`.
    Se o `ctx` foi cancelado, para sem poluir o log.
  - `Run(ctx)`: coleta **imediatamente** e depois a cada `interval` com `time.NewTicker`; `defer ticker.Stop()`; sai em `<-ctx.Done()`.
- **Boas práticas:** a lista de usuários é **relida a cada rodada** (quem loga com o servidor ligado entra na seguinte); o coletor
  **nunca** derruba o programa.
- **Testes (fakes por usuário):** converte e guarda; usa o último play **do usuário** como `after`; idempotente; ignora faixa sem id;
  erros propagam; **cada usuário com o próprio `after` e plays separados**; **um usuário falhando não impede os outros**; sem usuários →
  nenhuma chamada à API; `Run` coleta na hora e **para ao cancelar** o `ctx`; quem loga depois é coletado.
  - Use um helper `waitFor(t, cond, ...)` em vez de `time.Sleep` fixo: o teste só demora o necessário e não fica instável.
- **Mutação:** faça o coletor dar `return` no primeiro erro e veja o teste de "falha isolada" quebrar.

### Verificação real

Com o servidor ligado e logado, espere uma rodada (use `COLLECT_INTERVAL_MINUTES=1` no `.env`) e confira no banco linhas em `plays` com
o **seu** `spotify_user_id`.

**Commits:** `feat: add recently-played client` · `feat: add multi-user collector`.

---

# ETAPA 11: top da semana

**Objetivo:** `GET /api/top-week?limit=10` devolve o ranking **de quem está logado**, calculado no **seu** histórico.

**Primeiro passo de 10 minutos:** em `service/top.go`, só o tipo `TrackCount` e a assinatura de `Week`.

### `internal/service/top.go`

- **Dentro:** interface local `playLister { Between(ctx, userID, from, to) }`; `TopService`; `Week(ctx, userID, limit) ([]TrackCount, error)`:
  usuário vazio → `ErrNoUser`; janela = **últimos 7 dias**; conta plays por `TrackID`; ordena por mais plays (**empate: o tocado mais
  recentemente**, para o resultado ser **determinístico**); corta em `limit`. `TrackCount` tem `TrackID` (**sem** tag JSON: não vaza),
  `Name`, `Artist`, `ImageURL`, `Plays`.
- **Boas práticas:** injete o relógio (`now func() time.Time`) para o teste fixar "hoje"; o `map` do Go **não tem ordem**: ordene
  sempre explicitamente.
- **Testes:** conta e ordena; empate resolvido; respeita `limit`; só conta **os plays do usuário** (outro usuário com mais plays não
  aparece); usuário vazio → `ErrNoUser`; a janela de 7 dias (um play de 8 dias atrás fica de fora).

### `internal/handlers/top.go`

- **Dentro:** `TopWeek(svc)`: `userOrReject`; `limit` opcional, **padrão 10**, inteiro de **1 a 50**, senão `400` (e o service **não** é
  chamado); erro do service → `internalError` (`500`); lista nula vira `[]` (nunca `null` no JSON); resposta `{"tracks":[...]}`.
- **Testes (tabela de limites):** `""`→10, `1`, `50`, `0`/`51`/`-3`/`abc`→400, `?limit=`→10; o `track_id` **não** aparece; lista vazia sai `[]`;
  usuário do context chega ao service; sem usuário → `401`.

**Commit:** `feat: add top-week service and route`.

---

# ETAPA 12: calendário

**Objetivo:** `GET /api/calendar?month=2026-11` devolve, por dia, a música mais ouvida **de quem está logado**.

**Primeiro passo de 10 minutos:** só o cálculo "primeiro dia do mês e primeiro dia do mês seguinte" no fuso configurado, com teste.

### `internal/service/calendar.go`

- **Por quê:** é a regra mais rica do projeto, e por isso é a que mais se beneficia de ficar **fora do HTTP e do SQL**.
- **Dentro:** `CalendarService` com `store`, `loc *time.Location`; `Month(ctx, userID, year, month) ([]DayTop, error)`:
  - usuário vazio → `ErrNoUser`;
  - intervalo = `[1º dia do mês, 1º dia do mês seguinte)` **no fuso `loc`** (`time.Date(y, m, 1, 0,0,0,0, loc)`), passado ao
    `Between` (o Postgres devolve instantes; o "dia" é decidido **aqui**);
  - agrupa cada play pelo **dia local** (`p.PlayedAt.In(loc).Format("2006-01-02")`);
  - por dia: vence quem tem **mais plays**; **empate → o tocado por último**;
  - saída **ordenada por data**; dias sem plays **não aparecem**.
- **Por que o fuso importa:** `played_at` vem em UTC; uma música às 22h em São Paulo (UTC-3) já é o dia seguinte em UTC. Teste isso de
  propósito.
- **Testes:** vencedor do dia; empate; música das **23h locais** cai no dia certo (e a das 02h UTC do dia seguinte também); mês com
  poucos dias; mês vazio → lista vazia; **só os plays do usuário**; usuário vazio → `ErrNoUser`; fim exclusivo (play exatamente à
  meia-noite do mês seguinte fica de fora).

### `internal/handlers/calendar.go`

- **Dentro:** `Calendar(svc, loc)` que delega a `calendarHandler(svc, loc, now)` (o relógio **injetado**, para o teste fixar "hoje").
  `?month=AAAA-MM` via `time.ParseInLocation("2006-01", raw, loc)` (já recusa mês inexistente); formato inválido → `400` e o service
  **não** é chamado. **Sem `month`:** o mês atual **no fuso configurado**. Resposta `{"month":"2026-11","days":[...]}`; `days` nunca `null`.
- **Testes:** mês válido; formatos inválidos (`2026-13`, `2026-1`, `202611`, `abc`, `2026-11-01`, `2026-00`); **mês padrão usa o fuso** (fixe
  o relógio em 02:00 UTC de 1º/dez, que ainda é 30/nov em São Paulo: o mês tem que ser `2026-11`); usuário do context; sem usuário → `401`.

**Commit:** `feat: add calendar service and route`.

---

# ETAPA 13: `main.go` final

**Objetivo:** tudo ligado, `Ctrl+C` encerra com calma.

**Primeiro passo de 10 minutos:** só o trecho `config.Load()` → `storage.Open` → `Migrate`, com `return err` (veja o `run()` abaixo).

### `main.go`

- **Por quê:** é a **montagem**: não tem lógica, só liga as peças. Por isso fica pequeno.
- **Estrutura:** `main()` chama `run() error` e, se vier erro, `log.Fatal`. Motivo: `log.Fatal` dentro do `main` **pula os `defer`**
  (como o `db.Close()`); com o `run`, os `defer` rodam e o `main` sai por último.
- **Ordem de montagem (de baixo para cima):** `config.Load` → `signal.NotifyContext` (cancela o `ctx` no `Ctrl+C`/`SIGTERM`) → `storage.Open`
  → `Migrate` → `NewTokenStore`/`NewPlayStore` → `spotify.NewAuth`/`NewClient` → services → `session.New` → handlers → `server.New` →
  `http.Server` → coletor → shutdown.
- **`http.Server` próprio** (não `http.ListenAndServe` solto): com `ReadHeaderTimeout` (sem ele, um cliente lento segura a conexão
  para sempre) e `Shutdown(ctx)`.
- **Coletor numa goroutine** com `sync.WaitGroup` (ou o `wg.Go` do Go 1.25+), para o `run` **esperar a coleta em andamento** antes de
  fechar o banco.
- **Shutdown:** outra goroutine espera `<-ctx.Done()` e chama `srv.Shutdown` com timeout (uns 10 s). `ListenAndServe` devolve
  `http.ErrServerClosed` no desligamento pedido: **não é erro**.
- **Se o servidor cair por outro motivo** (porta ocupada), o `ctx` ainda está ativo: chame o `stop()` para parar o coletor e o shutdown.
- **Sem testes** (é só ligação). A prova é o teste real.

### Verificação final (o que "pronto" significa)

1. `go build ./... && go vet ./... && go test ./...` limpos; e com `TEST_DB_URL` os testes de banco também.
2. Duas contas (a segunda cadastrada no *User Management* do dashboard): cada uma faz login, e `/api/top-week` e `/api/calendar` mostram
   **só os próprios** dados.
3. `curl` sem cookie → `401`; com cookie adulterado → `401`; `?user=outra` → ignorado; as respostas trazem `Cache-Control: no-store`
   e `X-Content-Type-Options: nosniff` (`curl -i`).
4. `Ctrl+C` encerra sem erro, e o log mostra o coletor terminando.
5. Mutações de segurança (seção 13 do guia) todas **pegas** pelos testes.
6. `curl -i -X POST http://127.0.0.1:8080/logout` → `204` com `Set-Cookie` apagando a sessão; no browser, depois do logout, `/api/*`
   volta a responder `401`. `GET /logout` → `405`.

**Commit:** `feat: wire everything in main with graceful shutdown`.

---

## Depois que tudo estiver pronto

- Atualize o [README.md](README.md) (status) e o [guide-structure.md](guide-structure.md) se alguma decisão mudou no caminho.
- Itens que ficaram **de fora de propósito** e são bons próximos estudos: revogação de sessão no servidor (o `/logout` só apaga o cookie
  daquele browser) e "sair de todos os dispositivos", proteção CSRF do `/logout` (token ou conferência do `Origin`), apagar a conta e
  revogar o acesso, HTTPS de verdade (o `Secure` do cookie já liga sozinho com um `SPOTIFY_REDIRECT_URI` `https://`), rate limiting em
  `/login`, criptografar o token no banco, coletor em paralelo, ferramenta de migração.
