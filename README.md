# sgotify - SISTEMA PARA ESTUDOS

**API backend em Go** que conversa com o Spotify e expõe rotas JSON para um front-end (que fica em outro projeto).
**Qualquer pessoa** com conta Spotify faz login e vê **os próprios** números:

1. **O que estou ouvindo agora.**
2. **Meus mais ouvidos da semana.**
3. **Calendário:** para cada dia do mês, a música que eu mais ouvi naquele dia (com a capa).

> Este é um **projeto de estudo**: o objetivo é aprender Go construindo uma API de verdade, **entendendo cada peça**,
> e não entregar um produto. Cada arquivo começa explicando **por que existe** e **em que ordem foi criado**, cada função
> tem comentário, e quase tudo tem teste. <- This was hell, but without a doubt the most fun thing to do
>
> Aqui está o **escopo** (o que é e o que não é este projeto), o **roteiro** de construção e como rodar.
> O **como funciona por dentro** (arquitetura, fluxos, dados, decisões) está em **[guide-structure.md](guide-structure.md)**.

---

## 0. Status

**Etapas 0 a 13 concluídas** (novembro de 2026): login, sessão, música atual (com cache e limite por usuário), coletor do histórico,
top da semana e calendário, com desligamento educado, e a documentação interativa em `/docs` (Swagger UI). Falta só a verificação com uma **segunda conta** (veja a etapa 13 do
[build-guide.md](build-guide.md)) e os estudos listados como "fora de propósito".

### Recomeço do zero

O projeto teve uma primeira versão completa, que foi **apagada de propósito** para ser reescrita do zero, à mão, etapa por etapa.
O código dela não foi guardado (o histórico do Git também recomeçou do zero).

O que foi aproveitado dela são as **decisões** e as **lições**, que estão neste README e no
[guide-structure.md](guide-structure.md) (em especial a seção [15. Lições da primeira versão](guide-structure.md#15-lições-da-primeira-versão)).

A principal mudança em relação à primeira versão: **o sistema nasce multiusuário**. Na primeira, ele começou com uma conta só e
depois teve uma lista de contas permitidas no `.env`; isso não faz sentido para um sistema em que qualquer pessoa deve poder entrar,
e não existe mais.

---

## 1. Por que este projeto existe

- **Aprender Go** em um caso real: `net/http`, interfaces, `context`, `database/sql`, goroutines, testes, tratamento de erros.
- **Aprender a integrar com uma API externa**: OAuth 2.0 com PKCE, renovação de token, limites da API do Spotify.
- **Aprender a organizar um backend em camadas** (`handlers → service → spotify/storage`) sem frameworks.
- **Aprender a separar os dados de cada usuário** em todas as camadas, do cookie ao SQL.

Regras de estudo:

- **Sem framework web** (nada de Gin, Echo etc.): rotas, handlers e middlewares com o `net/http` para aprender como funciona por baixo.
- Bibliotecas que só **facilitam tarefas de apoio** (ler `.env`, falar com o PostgreSQL) são bem-vindas e devem ser usadas, em vez de
  reescrever o que já existe. Hoje: `github.com/jackc/pgx/v5` (driver do PostgreSQL), `github.com/joho/godotenv` (leitura do `.env`) e
  `golang.org/x/time/rate` (o balde de fichas do limite por usuário).
- Cada arquivo tem, no topo, a ordem de criação e o motivo de existir. Cada função tem comentário **colado** nela (sem linha em
  branco entre os dois), para o `go doc` mostrar a descrição.
- O código é escrito **por mim**, etapa por etapa. Ajuda externa (pessoas, IA) serve para **explicar, revisar e apontar erros**,
  não para escrever etapas inteiras.
- Testes ficam ao lado do código (`_test.go`) e rodam **sem internet e sem login** (com falsos), exceto os de banco, que são opcionais.
- Toda etapa termina com algo que **dá para ver funcionando** (um `curl`, um teste passando).

---

## 2. Escopo

### Dentro do escopo

| O quê | Resumo |
|---|---|
| Vários usuários | Qualquer pessoa entra com a própria conta Spotify; cada uma vê **só os seus** dados |
| Login com Spotify | Autoriza o app a ler os dados da pessoa **e** é a identidade dela no sistema (não há senha própria) |
| Música atual | O que a pessoa está ouvindo agora (ou que nada toca) |
| Top da semana | Ranking dos últimos 7 dias da pessoa, calculado no **nosso** histórico |
| Calendário | Para cada dia do mês, a música mais ouvida pela pessoa e a capa |
| Coletor | Em segundo plano, copia o histórico de **cada** usuário do Spotify para o PostgreSQL |
| Proteção das rotas `/api/*` | Sessão em cookie assinado que diz **quem** está chamando |
| CORS | Só a origem do front-end pode ler as respostas |

### Fora do escopo

- **Front-end** (outro projeto).
- **Escolher pelo `.env` quem pode usar.** Não há lista de contas permitidas: o sistema é aberto a qualquer conta Spotify.
  (Quem limita, enquanto o app estiver em modo de desenvolvimento, é o **próprio Spotify**: veja as limitações abaixo.)
- **Ver os dados de outra pessoa.** Não existe rota, parâmetro ou perfil público para isso.
- **Usuário e senha próprios.** A identidade vem do login do Spotify.
- **Apagar a conta ou revogar o acesso pela API.** O `POST /logout` só encerra a sessão **daquele browser** (apaga o cookie); os tokens
  e o histórico continuam no banco.
- **Controlar o player** (pausar, pular).
- **Deploy público.** O servidor roda na sua máquina, em HTTP. Expor na internet exige HTTPS e o que está nos limites do guia.
- **Ferramenta de migração de schema.** `CREATE TABLE IF NOT EXISTS` basta para 2 tabelas.
- **Criptografar o token no banco.**

### Limitações que você precisa saber

- O Spotify **não** guarda "o que ouvi em cada dia", só as **últimas 50 faixas**. Por isso existe o coletor: o calendário de cada
  pessoa só tem dados **a partir do login dela** (na prática, da primeira coleta depois do login).
- **O coletor só funciona com o servidor ligado.** Se ficar desligado e alguém ouvir mais de 50 faixas, as mais antigas se perdem.
- **Quem pode logar, na prática, é decidido pelo Spotify.** Um app em *modo de desenvolvimento* só aceita as contas cadastradas
  no dashboard do Spotify (*User Management*), até um número máximo que o Spotify define e que já mudou ao longo do tempo:
  **confira o valor atual na documentação do Spotify**. Para abrir a qualquer pessoa, é preciso pedir ao Spotify a extensão de cota.
  Isso é configuração do Spotify, **não** do nosso código: o sgotify aceita qualquer conta que o Spotify autorizar.

---

## 3. Rotas

Só existem estas 9 (não há `GET /`: a API não serve front-end).

| Rota | O que faz | Precisa de sessão? |
|---|---|---|
| `GET /health` | Servidor vivo | não |
| `GET /login` | Inicia o login com o Spotify | não (é como se consegue a sessão) |
| `GET /callback` | Conclui o login e leva de volta ao front-end | não (idem) |
| `POST /logout` | Encerra a sessão **deste browser** (apaga o cookie) | não (precisa limpar até cookie vencido) |
| `GET /api/now-playing` | Música atual **de quem está logado** | **sim** |
| `GET /api/top-week?limit=10` | Top músicas dos últimos 7 dias **de quem está logado** | **sim** |
| `GET /api/calendar?month=2026-11` | Música mais ouvida de cada dia do mês **de quem está logado** | **sim** |
| `GET /docs` | Documentação interativa (Swagger UI) de todas as rotas | não (não carrega dado de ninguém) |
| `GET /openapi.json` | A especificação OpenAPI que alimenta o `/docs` | não (idem) |

Sem sessão válida, as rotas `/api/*` respondem `401` com o caminho do login. Formatos de resposta e regras (como o "dia" é calculado,
o que é empate) estão no [guide-structure.md](guide-structure.md#7-rotas-e-formatos).

---

## 4. Roteiro de estudo (do zero)

Cada etapa tem **um conceito novo** e um jeito de saber que funcionou. O sistema é multiusuário **desde a etapa em que existe usuário**
(etapa 4): nada é escrito "para um usuário só" para depois ser refeito.

| Etapa | O que construir | O que se aprende | Pronto quando |
|---|---|---|---|
| 0 | `go mod init`, `main.go` com `GET /health` | módulo Go, `net/http`, `ServeMux` | `curl /health` → `{"status":"ok"}` |
| 1 | `config` | variáveis de ambiente, `.env`, validar na partida | o programa recusa subir sem as obrigatórias (teste) |
| 2 | `spotify/auth.go`, `token.go` | OAuth, PKCE, SHA-256, base64url | testes de `ChallengeFor` e `Expired` |
| 3 | `storage`: `Open`, `Migrate`, tokens **por usuário** | `database/sql`, `pgx`, upsert, chave primária | teste de integração: o token de A não aparece para B |
| 4 | `/login`, `/callback`, `spotify/me.go` | redirects, `state`, cookies, identidade via `/v1/me` | login real grava **uma linha por conta** |
| 5 | `session` + middleware `RequireSession` | HMAC, `hmac.Equal`, `context` | cookie adulterado (inclusive trocando o usuário) dá `401` |
| 6 | CORS + Logger | middleware, preflight, credenciais | `OPTIONS` → `204` com os headers |
| 7 | `spotify/client.go` | `http.Client`, Bearer, refresh, mutex **por usuário** | teste: renovar o token de A não trava B |
| 8 | `/api/now-playing` | decodificar JSON, tratar `204`, primeiro service | `curl` com a sua sessão mostra a sua música |
| 9 | `storage`: plays **por usuário** | `ON CONFLICT DO NOTHING`, filtro por dono | teste: `Between` de A nunca devolve plays de B |
| 10 | `spotify/history.go` + `collector` | goroutines, `time.Ticker`, idempotência, falha isolada | plays de duas contas aparecem separados no banco |
| 11 | `/api/top-week` | query params, contagem | o top de cada conta só conta os próprios plays |
| 12 | `/api/calendar` | agrupamento por dia, fuso horário | música das 23h (horário local) cai no dia certo |
| 13 | `main.go` final | injeção de dependências, shutdown limpo | `Ctrl+C` espera a coleta e fecha o banco |

A ordem de dentro para fora segue o guia: [guide-structure.md](guide-structure.md#9-estrutura-de-pastas-e-ordem-de-construção).

---

## 5. Como rodar (à medida que as etapas ficarem prontas)

**Pré-requisitos:** Go, um PostgreSQL acessível, e um app criado no
[dashboard do Spotify](https://developer.spotify.com/dashboard).

**1. Spotify.** Crie um app, anote o **Client ID** e cadastre o *Redirect URI* exatamente como
`http://127.0.0.1:8080/callback` (o Spotify **não aceita** `localhost`, use `127.0.0.1`). Enquanto o app estiver em modo de
desenvolvimento, cadastre em *User Management* as contas que vão testar (a sua e as de quem mais for usar).

**2. Bancos.** Crie uma vez:

```sql
CREATE DATABASE sgotify;        -- app
CREATE DATABASE sgotify_test;   -- testes de integração (opcional)
```

**3. Configuração.** Copie o modelo e preencha. O `.env` está no `.gitignore`.

```bash
cp .env.example .env
```

São **3 variáveis obrigatórias**:

| Variável | O que é |
|---|---|
| `SPOTIFY_CLIENT_ID` | Client ID do app no Spotify |
| `DB_URL` | Conexão do PostgreSQL (com a senha real) |
| `SESSION_SECRET` | Segredo (≥ 32 caracteres) que assina as sessões. Gere com `openssl rand -base64 32` |

As opcionais (porta, fuso, intervalo do coletor, CORS) estão no `.env.example` e no
[guide-structure.md](guide-structure.md#8-configuração). **Nenhuma** delas define quem pode usar o sistema.

> Se o seu `.env` veio da primeira versão, apague `ALLOWED_SPOTIFY_USER_ID` / `ALLOWED_SPOTIFY_USER_IDS`: não existem mais.

**4. Subir e logar.**

```bash
go run .
curl http://127.0.0.1:8080/health
# abra http://127.0.0.1:8080/login no browser e aprove no Spotify
```

Cada pessoa faz o próprio login. O browser dela recebe um cookie de sessão, e o front-end consome `/api/*` vendo só os dados dela.
O coletor passa por todos que já logaram, a cada `COLLECT_INTERVAL_MINUTES`.

**5. Testes.**

```bash
go test ./...
```

Os testes de banco são **de integração**: apagam linhas, então usam o banco **separado** e só rodam com a variável de ambiente
`TEST_DB_URL` (senão são pulados). Detalhes em [guide-structure.md](guide-structure.md#13-testes).

---

## 6. Segurança em uma olhada

- **Cada pessoa vê só os próprios dados.** Quem é o usuário vem **só** do cookie de sessão **assinado**, nunca da URL, de header ou do
  corpo, e toda consulta ao banco filtra pelo dono.
- O token do Spotify de cada pessoa fica **só no backend**. O front-end nunca o vê.
- `SESSION_SECRET` e `DB_URL` são segredos: ficam no `.env`, nunca em arquivos versionados. Quem tiver o `SESSION_SECRET` consegue
  se passar por **qualquer** usuário.
- O login é aberto: qualquer um que alcance o servidor pode iniciar o fluxo. Por isso o servidor roda local; antes de expor, veja os
  [limites conhecidos](guide-structure.md#14-decisões-e-limites-conhecidos).

---

## 7. Onde continuar

- **[build-guide.md](build-guide.md)**: o passo a passo de construção, **arquivo por arquivo e em ordem**, com o porquê de cada um.
  É o que abrir quando a pergunta for "qual é o próximo passo?".
- **[guide-structure.md](guide-structure.md)**: arquitetura em camadas, fluxo de login e sessão, CORS, rotas e formatos, configuração,
  estrutura de pastas, modelo de dados, coletor, testes, limites conhecidos e lições da primeira versão.
