# Full-Stack React + Go GraphQL Microservices

A full-stack blogging app in one [monorepo](https://monorepo.tools/): a [React](https://react.dev/) web app, a [GraphQL](https://graphql.org/) API gateway and [gRPC](https://grpc.io/) microservices, with the back end written in [Go](https://go.dev/). It is meant for learning and as a starting point for new projects.

## Features

- **Web app**: a React single-page app built with [Vite](https://vite.dev/): sign up, log in, reset a forgotten password, manage the account, and write, edit and comment on posts, with new posts and comments appearing live.
- **GraphQL API gateway**: a schema-first API built with [gqlgen](https://gqlgen.com/), with subscriptions over WebSocket, DataLoader-style batching, Prisma-style filtering and sorting, and Relay-style pagination.
- **gRPC microservices**: users, posts, comments and mail, each a Go gRPC server with its own PostgreSQL database and [Protocol Buffers](https://protobuf.dev/) contracts, and search, which keeps an [OpenSearch](https://opensearch.org/) index of them.
- **Search**: one `search` query over posts, comments and people by name, with typos forgiven, phrases, filters, two orders and the matching words marked; drafts are found by their author only, and no change is lost on its way to the index.
- **Security**: HTTP-only cookie auth with rotating refresh tokens, CSRF and CORS protection, Redis-backed rate limits, operation limits and error masking.
- **Operations**: distributed tracing with [OpenTelemetry](https://opentelemetry.io/) from the gateway through every microservice, its database and Redis, structured JSON logs with request and trace ids across services, gRPC and HTTP health checks, PgBouncer connection pooling and a Redis read cache.
- **Delivery**: Go unit tests and an end-to-end suite, [Vitest](https://vitest.dev/) for the web app, [GitHub Actions](https://github.com/features/actions) CI, Docker Compose for local runs, and [Kustomize](https://kustomize.io/) manifests deployed to dev, staging and prod.

## Tech Stack

| Layer | Technologies |
| --- | --- |
| Web app | React, Vite, [TanStack Query](https://tanstack.com/query), [React Router](https://reactrouter.com/), [GraphQL Code Generator](https://the-guild.dev/graphql/codegen), nginx |
| API gateway | Go, [gqlgen](https://gqlgen.com/) on [Gin](https://gin-gonic.com/), the [`graphql-ws`](https://github.com/enisdenjo/graphql-ws) protocol, [dataloadgen](https://github.com/vikstrous/dataloadgen), [golang-jwt](https://github.com/golang-jwt/jwt) |
| Microservices | Go, [grpc-go](https://github.com/grpc/grpc-go), Protocol Buffers, [pgx](https://github.com/jackc/pgx), [go-redis](https://github.com/redis/go-redis), `html/template` and [go-mail](https://github.com/wneessen/go-mail) (mail), [opensearch-go](https://github.com/opensearch-project/opensearch-go) (search) |
| Data | [PostgreSQL](https://www.postgresql.org/), [PgBouncer](https://www.pgbouncer.org/), [Redis](https://redis.io/), [OpenSearch](https://opensearch.org/) |
| Tooling | Go 1.26, `protoc` with `protoc-gen-go` and `protoc-gen-go-grpc`, `log/slog`, TypeScript, ESLint, Vitest, GNU Make |
| Observability | `log/slog`, [OpenTelemetry](https://opentelemetry.io/docs/languages/go/) (SDK, OTLP, `otelgin`, `otelgrpc`, `otelpgx`, `redisotel`), the [OpenTelemetry Collector](https://opentelemetry.io/docs/collector/), [Jaeger](https://www.jaegertracing.io/) |
| Delivery | Docker (distroless images), Docker Compose, [Mailpit](https://mailpit.axllent.org), GitHub Actions, GitHub Container Registry, Kubernetes with Kustomize |

## Contents

- [Getting Started](#getting-started)
- [Project Structure](#project-structure)
- [Architecture](#architecture)
- [Layers](#layers)
- [Logging and Errors](#logging-and-errors)
- [Distributed Tracing](#distributed-tracing)
- [Health Checks](#health-checks)
- [Testing](#testing)
- [Deployment](#deployment)
- [License](#license)

## Getting Started

### Prerequisites

Install the following on your machine:

1. [Go](https://go.dev/dl/) 1.26 or later
2. [Node.js](https://nodejs.org/) 26 or later, for the web app
3. [Docker](https://www.docker.com/) with Docker Compose
4. GNU Make (preinstalled on macOS and most Linux distributions; on Windows, use WSL)
5. Only to change the `.proto` files: [`protoc`](https://protobuf.dev/installation/) (29.3, which the committed code was generated with), and the Go plugins, which `make tools` installs

### Running

1. In a terminal, go to the project's root folder and run `make start`. It downloads the Go modules and the web app's npm dependencies, lints and tests the code, builds the Docker images and starts everything with Docker Compose.

2. Once it is done, the web app runs on [http://localhost:8080](http://localhost:8080), the GraphQL API on [http://localhost:3000](http://localhost:3000) and GraphiQL on [http://localhost:3000/graphiql](http://localhost:3000/graphiql). Subscriptions use the `graphql-ws` protocol on the same endpoint. Sample operations to paste into GraphiQL are in [`api-gateway/graph/examples.graphql`](api-gateway/graph/examples.graphql).

   Mailpit catches every email the app sends: read them on [http://localhost:8025](http://localhost:8025). Password reset links lead to the web app.

   Jaeger shows the trace of every request, from the gateway through the microservices: [http://localhost:16686](http://localhost:16686) (see [Distributed Tracing](#distributed-tracing)).

3. To work on the web app with hot reload, keep the stack running and run `make web-dev`: the Vite dev server on [http://localhost:5173](http://localhost:5173) forwards `/graphql` to the gateway on port 3000 (or `GATEWAY_URL`). The gateway's `PASSWORD_RESET_URL` still points at port 8080.

4. To call the API from another client, send JSON (`content-type: application/json`) or add an `x-graphql-yoga-csrf` header (see [Security](#security)).

5. With the stack running, `make e2e` runs the end-to-end suite against it (see [Testing](#testing)).

6. Run `make docker-teardown` to stop and remove the containers.

### Make Targets

The root `Makefile` holds the project-wide tasks. Run `make help` to list them.

| Target | What it does |
| --- | --- |
| `make install` | Downloads the Go modules and installs the web app's npm dependencies |
| `make tools` | Installs `protoc-gen-go` and `protoc-gen-go-grpc` |
| `make generate` | Generates the gRPC code (`make proto`, into `gen/proto`) and the gateway's GraphQL code (`make gqlgen`) |
| `make schema` | After changing `api-gateway/schema.graphql`: regenerates the gateway's code and the web app's GraphQL types |
| `make fmt` | Formats the Go code |
| `make lint` | Vets the Go code, checks its formatting, and lints the web app |
| `make build` | Compiles the gateway and the microservices into `bin/`, and builds the web app |
| `make test` | Runs the Go unit tests (with the race detector) and the web app's tests |
| `make e2e` | Runs the end-to-end suite against a running stack (`GATEWAY_URL`, `http://localhost:3000` by default) |
| `make web-dev` | Runs the web app's dev server on port 5173, forwarding `/graphql` to the gateway |
| `make docker-build` | Builds the Docker images |
| `make docker-start` | Starts all containers with Docker Compose |
| `make docker-teardown` | Stops and removes the containers |
| `make start` | Runs install, lint, test, docker-build and docker-start in order |
| `make proto-docs` | Generates `docs/proto/docs.md` from the `.proto` files |
| `make jwt-secret` | Prints a random secret for the `JWT_*_SECRET` variables |

## Project Structure

```text
.
├── _proto/                  # Shared .proto files: the gRPC contracts
├── gen/proto/               # Go code generated from them (`make proto`), committed
├── internal/                # Libraries the services share: config, logging, tracing (telemetry), gRPC server,
│                            # health, database and migrations, Prisma-style query translation, record store and
│                            # Redis read cache
├── api-gateway/             # GraphQL API gateway
│   ├── schema.graphql       # The schema, which gqlgen generates the gateway's code from (`make gqlgen`)
│   ├── graph/               # Resolvers, models and the generated executor
│   ├── internal/            # Auth, gRPC clients, loaders, pub/sub, mailer, limits, GraphQL tracing and the HTTP
│                            # server
│   └── e2e/                 # End-to-end suite against a running stack
├── microservices/
│   ├── users-svc/           # Users and authentication data (PostgreSQL)
│   ├── posts-svc/           # Posts (PostgreSQL)
│   ├── comments-svc/        # Comments (PostgreSQL)
│   ├── mailer-svc/          # Renders and sends account emails over SMTP
│   └── search-svc/          # Indexes the users, posts and comments in OpenSearch, and searches them
├── web-app/                 # React + Vite single-page app, served by nginx
├── k8s/                     # Kustomize base and dev, staging and prod overlays
├── otel-collector/          # The OpenTelemetry Collector's configuration in Docker Compose
├── docs/                    # Diagrams and the generated gRPC API docs
├── .github/workflows/       # CI, Kubernetes manifest checks and deployment
├── go.mod                   # One Go module for the gateway, the microservices and the shared code
├── Dockerfile               # One image definition for every Go command (PACKAGE build argument)
├── docker-compose.yaml      # Runs the whole stack locally
└── Makefile                 # Project-wide tasks (`make help` lists them)
```

## Architecture

The web app talks only to the GraphQL API gateway, which exposes the microservices behind it as one graph. The gateway's resolvers call the gRPC microservices, whose services and messages are defined with [Protocol Buffers](https://protobuf.dev/) in `_proto/`. Each microservice fulfills its requests, whether they are database operations or calls to other systems such as an SMTP server. The gRPC API reference is generated into [`docs/proto/docs.md`](docs/proto/docs.md).

### Architecture Diagram

![Architecture Diagram](docs/img/archi-diagram.png)

This architecture implements the following microservice design patterns:

1. [Microservice Architecture](https://microservices.io/patterns/microservices.html)
2. [Subdomain Decomposition](https://microservices.io/patterns/decomposition/decompose-by-subdomain.html)
3. [Externalized Configuration](https://microservices.io/patterns/externalized-configuration.html)
4. [Remote Procedure Invocation](https://microservices.io/patterns/communication-style/rpi.html)
5. [API Gateway](https://microservices.io/patterns/apigateway.html)
6. [Database per Service](https://microservices.io/patterns/data/database-per-service.html)

### Graph Model

Designing a GraphQL API starts with [graph theory](https://en.wikipedia.org/wiki/Graph_theory) and graph data modeling: as the GraphQL documentation recommends, [think in graphs](https://graphql.org/learn/thinking-in-graphs/). The graph data model of this project is shown below.

![Graph Model](docs/img/graph-model.png)

1. Users write both posts and comments, so a user is the author of posts and comments.
2. A post is authored by a user, and comments can be submitted on it.
3. A comment is authored by a user and belongs to a post.

## Layers

### Web Layer

`web-app/` is a single-page blog built with [React](https://react.dev/) and [Vite](https://vite.dev/): sign up, log in and out, forgot and reset password, the account (profile, email, password, deletion), the feed of published posts with title search, a post with its comments, writing, editing, drafting and deleting posts, editing and deleting comments, and each author's page. New posts and comments appear live, through the `postAdded` and `commentAdded` subscriptions.

- **Same origin.** The app calls the API at `/graphql` on its own origin, so the `SameSite=Strict` auth cookies go with every request and no CORS is needed. The Vite dev server, nginx (Docker Compose) and the Kubernetes HTTPRoute forward `/graphql` to the gateway's `/`, over HTTP and WebSocket alike, keeping the `Host` header (the gateway accepts a subscription's WebSocket only from a page on its own host).
- **Sessions.** An operation refused with `UNAUTHENTICATED` triggers one `refreshToken` call, however many failed together (a refresh token works only once), and is sent again; if the refresh fails, the app shows the user as logged out.
- **Typed operations.** The gateway is generated from its schema, [`api-gateway/schema.graphql`](api-gateway/schema.graphql). [GraphQL Code Generator](https://the-guild.dev/graphql/codegen) types every operation in `web-app/src` against it into `web-app/src/graphql/generated/`, which is committed; CI fails when either is out of date. After changing the schema or an operation, run `make schema`.
- **Data.** [TanStack Query](https://tanstack.com/query) caches the results; lists load a page at a time with the connections' cursors. Routing is [React Router](https://reactrouter.com/).
- **Serving.** The image is [nginx-unprivileged](https://github.com/nginx/docker-nginx-unprivileged): non-root, read-only root filesystem, a Content-Security-Policy that allows only the app's own origin, hashed assets cached for a year and `index.html` revalidated on every visit.

### API Layer

`api-gateway/` is a Go GraphQL API. It listens for client requests and calls the right microservices to fulfill them.

The gateway is schema first: [`schema.graphql`](api-gateway/schema.graphql) is the source of truth, and [gqlgen](https://gqlgen.com/) generates the executor and the models from it (`make gqlgen`, configured by `api-gateway/gqlgen.yml`), while the resolvers in `api-gateway/graph/*.resolvers.go` are written by hand. It is served by a [Gin](https://gin-gonic.com/) router (the middleware for request ids, logs, security headers, CORS, CSRF and the body limit are Gin handlers), with subscriptions over WebSocket on the same endpoint (the [`graphql-ws`](https://github.com/enisdenjo/graphql-ws) protocol), fanned out through Redis pub/sub so that any replica can serve them.

#### Batching (DataLoader)

Related records are loaded with DataLoaders ([dataloadgen](https://github.com/vikstrous/dataloadgen)), so a field nested in a list costs one call to a microservice, not one per item (the N+1 problem):

- `Post.author`, `Comment.author` and `Comment.post` load by id: the authors of a page of 100 posts take one `findMany` (`id in [...]`) to users-svc.
- `User.posts`, `User.comments` and `Post.comments` load a page per parent: the posts of a page of users take one `findManyBatch` to posts-svc, which runs the same query (search, filter, order and page size) for each user. Fields with different arguments are batched apart.

At most 100 keys go in one call. The loaders belong to one operation (its context), never to the gateway, so nothing one user loads is served to another. Each root field of a mutation, and each event of a subscription, gets loaders of its own, so it never sees a record as it was before a change. The code is in `api-gateway/internal/loaders/`.

#### Security

The gateway authenticates with HTTP-only cookies, so it guards against other sites using them:

- **CSRF**: a GraphQL request must be JSON (`content-type: application/json`) or carry an `x-graphql-yoga-csrf` header. Browsers send neither cross-site without a CORS preflight.
- **CORS**: only the origins in `CORS_ORIGINS` (comma-separated, e.g. `https://app.example.com`) may call the API from a browser, with credentials. None by default: GraphiQL, on the gateway's own origin, needs none. The cookies are `SameSite=Strict`, so a front end on another origin must be on the same site (e.g. `app.example.com` for `api.example.com`).
- **WebSockets**: a subscription socket opened from a page on another origin that is not allowed is refused.
- **Cookies**: `HttpOnly`, `SameSite=Strict`, and `Secure` when `APP_ENV=production`.
- **Refresh tokens**: each login starts a session in Redis that holds its one valid refresh token. Refreshing replaces the token, so each works once; a token used a second time (a copy, possibly stolen) revokes its session. Logging out revokes the session, so the refresh cookie stops working even if it was copied. Logging out does not revoke the access token, which stays valid until it expires (30 minutes).
- **Forgotten password**: `forgotPassword` emails a link to reset the password, and always answers `true`, before the account is even looked up, so that neither the answer nor its timing tells whether an email has an account. The link carries a 256-bit random token that Redis keeps only as a SHA-256 hash; it works once, for 30 minutes, and a newer link, a password change or an email change revokes it. `resetPassword` sets the new password with the token and revokes every session and access token of the account, and clears its failed-login count. If the password cannot be written (users-svc down, say), the link works again for the time it had left, so the user can retry. The link leads to `PASSWORD_RESET_URL`, the web app's page that reads the `token` query parameter and calls `resetPassword`.
- **Email or password change**: revokes every session and every access token of the account at once, on every device, through a per-account token version in Redis that each token carries (`ver` claim) and that every authenticated request checks. The session that made the change gets new cookies and stays signed in.
- **Rate limits** (in Redis, so shared by every gateway replica): `login` 50 attempts per client address and 10 per account per 15 minutes, `signup` 10 per address per hour, `refreshToken` 120 per address per 15 minutes, `updateEmail` and `updatePassword` together 10 per account per 15 minutes (both check the current password), `forgotPassword` 10 per address and 3 per account (email as typed) per hour, so that no inbox gets flooded, `resetPassword` 20 per address per 15 minutes, and `search` 120 per address per minute. The per-account count is for the email as typed, existing or not, so the limit does not reveal which accounts exist, and a successful login clears it. Over a limit, the API answers HTTP 429 with `Retry-After` and `extensions.code` `TOO_MANY_REQUESTS`. Behind a proxy, set `TRUST_PROXY` (a hop count such as `1`, or the proxies' addresses or CIDRs) so that the client's address is taken from `X-Forwarded-For`; otherwise every client shares the proxy's address. Limits are in `api-gateway/internal/auth/state.go`.
- **Limits**: request bodies and WebSocket messages up to 1 MiB; operations up to 1000 tokens, depth 10, 15 aliases and 50 directives; connection pages of 1 to 100 records (25 by default). The operation limits are in `api-gateway/internal/limits`, and are checked before an operation is validated.
- **Drafts**: a visitor sees only published posts, and a signed-in user sees published posts and their own drafts, whatever filter they send: `posts`, `postCount`, `post`, a user's `posts` and a comment's `post` all apply it in the gateway (another user's draft is `NOT_FOUND`, as if it did not exist), and nobody can comment on, or subscribe to the comments of, a post they cannot see. `myPosts` lists the signed-in user's posts, drafts included. The comments of a draft are its author's alone too: comments-svc keeps, on each comment, whether its post is a draft and who wrote it (`setPostVisibility`), and the gateway brings comments written before it did in line with their posts, in the background each time it starts, which takes one query once none is left.
- **Emails**: a user's email is theirs alone. `User.email` is `null` for everyone else, so that the authors of posts and comments, and the people a search finds, come without it.
- **Accounts**: one per email address, enforced by a unique index, so that two signups (or email changes) at the same time cannot both take an address; the second gets `Email taken`, as a sequential one would. The password hash never leaves users-svc unless a caller asks for it with `select` (login and the current-password checks do): not from `create`, `update` or `findFirst` by default.
- **Errors**: errors the client caused (bad input, 401/403, records not found or not theirs) are shown with an `extensions.code`; anything else is replaced with `Unexpected error.` and the request's id (`extensions.requestId`), and logged in full (see [Logging and errors](#logging-and-errors)).
- **Production** (`APP_ENV=production`, which the images set): no introspection, no field suggestions in errors, no GraphiQL.
- Security headers on every response (those of [helmet](https://helmetjs.github.io/)'s defaults, without a Content-Security-Policy).

### Microservice Layer

The microservices in `microservices/` are Go programs that serve [gRPC](https://grpc.io/) with [grpc-go](https://github.com/grpc/grpc-go), sharing the code in `internal/` (startup, logging, interceptors, health, database, query translation and caching). [Protocol Buffers](https://protobuf.dev/) are the data interchange format between the client (the GraphQL API gateway) and the servers (the microservices). `users-svc`, `posts-svc` and `comments-svc` each own one part of the graph model and its database; `mailer-svc` sends email; `search-svc` keeps an OpenSearch index of the other three and searches it.

#### Mail

The gateway emails users about what happens to their account, through `mailer-svc`, which renders an `html/template` template (in `microservices/mailer-svc/templates`) and sends it over SMTP with [go-mail](https://github.com/wneessen/go-mail):

| Action | Template | To |
| --- | --- | --- |
| `signup` | `welcome` | the new account |
| `forgotPassword` | `password-reset` (the reset link) | the account, if the email has one |
| `resetPassword`, `updatePassword` | `password-changed` | the account |
| `updateEmail` | `email-changed` and `email-changed-previous` | the new address and the previous one, so that its owner learns of a change they did not make |
| `updateProfile` | `profile-updated` (the fields that changed) | the account |

Emails never hold up or fail the user's action: the gateway sends them after answering, and an email that cannot be sent (the mailer or the SMTP server is down, slow or refuses it) is logged with its template and the reason, never with the address or the data. `mailer-svc` sends only its known templates, to a single address, with the fields each template declares (anything else is dropped), and escapes what users typed. SMTP is configured with `SMTP_HOST`, `SMTP_PORT`, `SMTP_SECURE` (`true` for TLS from the start, usually port 465; otherwise STARTTLS, port 587), `SMTP_USER` and `SMTP_PASS` (leave unset for a server that needs no login) and `MAIL_FROM`. Docker Compose runs [Mailpit](https://mailpit.axllent.org), which catches every email: read them on [http://localhost:8025](http://localhost:8025).

#### Search

The `search` query searches posts, comments and users with [OpenSearch](https://opensearch.org/), through `search-svc`:

| Argument | Meaning | Default |
| --- | --- | --- |
| `q` | What to look for, 1 to 200 characters: words (each must match, misspellings forgiven, the last one as a prefix while typing), `"exact phrases"`, `-excluded` words, `this \| that` for either, and `prefix*` | required |
| `types` | `post`, `comment` and `user` | all three |
| `author` | Only what this user wrote (a user id) | anyone |
| `from`, `to` | Only what was created from this time, and before that one | any time |
| `sort` | `relevance`, or `newest` first | `relevance` |
| `first`, `after` | Page size (1 to 50) and the cursor of the last result already read | 20 |

It answers a `SearchConnection`: each edge has its `cursor`, its `score`, its `highlights` (the matching parts of the title, body, text or name, as a list of parts with `match` set on the matches, so a client never has to render HTML) and its `node`, a `Post`, `Comment` or `User` (the `SearchResult` union), whose fields resolve as anywhere else in the graph; the connection has `totalCount` and `pageInfo`. Users are found by name only: emails are never indexed. Over 120 searches per minute from one client address, the API answers `TOO_MANY_REQUESTS`; while OpenSearch is unreachable, `SERVICE_UNAVAILABLE`, and every other operation keeps working.

- **Visibility.** Every indexed record carries whether it is a draft and who may see it: a post its author, a comment the author of its post. Searches match drafts only for that user, and the gateway checks again each record it returns, as it does for every read.
- **Never losing a change.** users-svc, posts-svc and comments-svc record each change to a searchable field in a `search_outbox` table, from a database trigger, in the transaction of the change itself. Each serves its outbox as a change feed (`SearchFeedService`); search-svc reads the feeds every second (`SEARCH_POLL_INTERVAL_MS`), loads each changed record from the database, indexes it with its change number as an external version (so an older change never overwrites a newer one, and indexing twice is harmless), and only then acknowledges the changes, which deletes them. A change made while search-svc or OpenSearch is down waits in the outbox. Every replica of search-svc can follow the feeds at once.
- **Reindexing.** The index is versioned (`blog-search-v1`), behind a read alias (`blog-search`) and a write alias. When search-svc starts with a mapping version the cluster does not have yet, it creates the new index, points the write alias at it, has every service queue all its records again, and swaps the read alias over in one step once they are indexed, so searches use the old index until the new one is full. The same happens when the index is missing, such as on a new cluster. A version is marked filled (in its mapping's `_meta`) only once every record is in, so a fill cut short, by a service that was down or a restart, starts over at the next start.
- **Configuration.** `OPENSEARCH_URL` (`http://localhost:9200`), `OPENSEARCH_USERNAME`, `OPENSEARCH_PASSWORD`, `SEARCH_INDEX` (`blog-search`), and `USERS_SVC_URL`, `POSTS_SVC_URL` and `COMMENTS_SVC_URL` for the feeds; the gateway finds search-svc at `SEARCH_SVC_URL`.

### Persistence Layer

[PostgreSQL](https://www.postgresql.org/) is the database, reached with [pgx](https://github.com/jackc/pgx). Each database-backed microservice (users, posts, comments) owns its own database, and keeps its schema as SQL migrations in its `migrations/` folder, which are built into its binary. [Redis](https://redis.io/) backs GraphQL subscriptions and the gateway's security state, and a second Redis caches records for the services (see [Caching](#caching)).

#### Filtering and Sorting

List fields (`users`, `posts`, `myPosts`, `comments`, and the `posts` and `comments` of a user or post) and the `*Count` queries take a `where` argument, and list fields also take `orderBy`. Both mirror Prisma Client's inputs, so the gateway passes them to the microservices unchanged, as JSON in the `commons.Query` gRPC message:

```graphql
{
  users(
    where: { OR: [{ name: { contains: "jane", mode: insensitive } }, { age: { gte: 30 } }] }
    orderBy: [{ createdAt: desc }]
    first: 10
  ) {
    edges { node { id name } }
    pageInfo { endCursor hasNextPage }
  }
}
```

Each model has its own `*WhereInput` (`AND`, `OR`, `NOT` and a filter per field: `StringFilter`, `UuidFilter`, `IntFilter`, `BoolFilter` or `DateTimeFilter`) and `*OrderByInput`. The `q` argument is shorthand for a case-insensitive `contains` on the model's main text field (`name`, `title` or `text`). Scoping that the gateway adds, such as the author in `myPosts`, is combined with the client's `where` using `AND`. Pagination is Relay-style: forward with `first`/`after`, or backward with `last`/`before` (`last` alone is the end of the list); mixing the two directions is refused with `BAD_USER_INPUT` rather than answered with an argument ignored. It is keyset pagination on the requested order and the id underneath, so that pages stay stable.

The microservices expose Prisma-style RPCs (`findMany`, `findUnique`, `findFirst`, `count`, `create`, `update`, `deleteMany`). `internal/query` checks every `where` and `orderBy` against the service's model (fields, filters and value types) and turns them into parameterized SQL; invalid ones are answered with `INVALID_ARGUMENT`. Fields that may be absent or explicitly false, zero or null (a post's `published`, a user's `age`) are `optional` in the `.proto` files, so that an explicit `false` reaches the service.

#### Migrations

Each service applies its pending migrations (the `.sql` files of its `migrations/` folder, in name order, each in a transaction, recorded in a `schema_migrations` table) when it starts, holding a Postgres advisory lock so that replicas don't race. Set `DB_MIGRATE=false` to run them separately instead, for example from a Kubernetes Job, by running the image with the argument `migrate`. To change a schema, add a new `.sql` file with a later timestamp.

The services read the connection from `DATABASE_URL`, or build it from `DB_HOST`, `DB_PORT`, `DB_USERNAME`, `DB_PASSWORD`, `DB_DATABASE` and `DB_SCHEMA`.

#### Connection Pooling

[PgBouncer](https://www.pgbouncer.org/) sits between the services and PostgreSQL, in transaction pooling mode: a Postgres connection is lent to a client only for the length of a transaction, so many service replicas share a small, capped number of server connections. Services keep their connections to PgBouncer when Postgres restarts or fails over; PgBouncer reconnects behind them, and queued queries wait up to `QUERY_WAIT_TIMEOUT` instead of failing at once.

- **Docker Compose** runs one pooler per database (`users-pgbouncer`, `posts-pgbouncer`, `comments-pgbouncer`) on that database's private network.
- **Kubernetes** runs a `pgbouncer` Deployment in front of the external database, reachable only from users-svc, posts-svc and comments-svc (see [k8s/README.md](k8s/README.md#connection-pooling)).
- **CI** runs the end-to-end suite against the Docker Compose stack, through PgBouncer.

The services use two addresses:

| Variable | Points at | Used by |
| --- | --- | --- |
| `DB_HOST`/`DB_PORT` (or `DATABASE_URL`) | PgBouncer | Queries at runtime |
| `DB_DIRECT_HOST`/`DB_DIRECT_PORT` (or `DIRECT_DATABASE_URL`) | PostgreSQL | Migrations, at startup or with `migrate` |

Migrations bypass the pooler because they hold a session-level advisory lock and need one server session for the whole run. Without `DB_DIRECT_HOST`, migrations use `DB_HOST`, which is right when there is no pooler.

The services send unnamed statements (pgx's `exec` mode, no prepared statement cache) and qualify the schema in each query, which transaction pooling handles as-is. A `pgbouncer=true` or `schema` parameter in the URL, which Prisma used, is accepted and dropped.

#### Caching

users-svc, posts-svc and comments-svc cache their records by id in Redis, for `CACHE_TTL_SECONDS` (300 by default), shared by every replica of a service. These are the reads made most: the gateway looks up the signed-in user on every authenticated request, and the author of each post and comment, and the post of each comment, it returns. Both ways of reading by id go through the cache: `findUnique`, and a `findMany` whose `where` is only `{ id: { in: [...] } }` (no `select`, `orderBy` or cursor, and a page that holds every id), as a batch of lookups by id sends. A batch takes one `MGET`, and one database query for the records the cache does not hold. Each service caches only its own records, next to its database, and uncaches them in the same code that writes them, so no other component has to know when a record changes.

- **Writes.** `update` and `deleteMany` mark the records they change in Redis before writing (for 60 seconds, longer than a database call can take, renewed after the write), and a marked record is neither served from the cache nor cached again. So a read that started before a write cannot cache what it read once the write is done, on any replica (unless that read took longer than the 60 seconds), and a record is not served older than its last write. `deleteMany` works in batches of 1,000: it looks up the ids that its `where` matches, marks them, and deletes exactly those, until a batch is not full. `create` needs nothing: no miss is cached.
- **Failures.** Reads fail open: while Redis is down or slow (500 ms), they read the database, and one warning is logged when the cache goes away and one line when it is back. Writes that change cached records fail closed: if they cannot mark the records, they do not happen, and answer `UNAVAILABLE`, so that Redis coming back can never serve a record from before them. Creating records and every read keep working without Redis.
- **Not cached, on purpose:**
  - The password hash. `findUnique` and `findMany` of users-svc leave it out, cached or not (`findMany` returns it only when its `select` asks for it); login and the current-password checks of `updateEmail` and `updatePassword` ask for it with `findFirst` and a `select` that names it, from the database; `create`, `update` and `findFirst` without `select` leave it out. The signed-in user that the gateway keeps for a request no longer carries it either.
  - Revocation state: the per-account token versions, refresh sessions and password reset tokens stay in the gateway's Redis and are read on every request, so a cached user can never outlive a sign-out, a password change or a revoked token. A deleted account is uncached when it is deleted, so its tokens stop working at once.
  - Lists and counts (any other `findMany`, `findFirst`, `count`): their keys would be every possible `where`, `orderBy` and cursor, and any write could change any of them. Their indexes in Postgres serve them.
- **Separate Redis.** The cache uses a Redis of its own (`entity-cache` in Docker Compose and Kubernetes), bounded with `maxmemory` and `allkeys-lru`, without persistence. The gateway's Redis must never evict (`noeviction`): an evicted token version would make revoked tokens valid again. Keys are prefixed with the service (`users-svc:user:v1:<id>`), and the `v1` changes with what is cached, so that two versions of a service never read each other's records during a rollout.

## Logging and Errors

Every service logs with Go's [`log/slog`](https://pkg.go.dev/log/slog): one JSON object per line on stdout, for Docker or the cluster's log collector, with the level as a word, a timestamp, the service's name, the host and the request id.

| Variable | Values | Default |
| --- | --- | --- |
| `LOG_LEVEL` | `fatal`, `error`, `warn`, `info`, `debug`, `trace`, `silent` | `info` |
| `LOG_FORMAT` | `json`, or `pretty` for a terminal (`key=value` lines) | `pretty` when `APP_ENV=development`, `json` otherwise |
| `APP_ENV` | `production`, `development` or `test` | `production` in the images |
| `GRPC_TIMEOUT_MS` (gateway) | Deadline of each call to a microservice, in milliseconds | `10000` |

- **Trace ids**: a line logged while handling a traced request also has its `trace_id`, `span_id` and `trace_flags` (the names OpenTelemetry gives them in logs), so a log line leads to its trace, and a trace to every line of its request, in every service (see [Distributed Tracing](#distributed-tracing)).
- **Request ids**: the gateway takes the id from an `X-Request-Id` header (from a proxy in front of it, or the client) when it is usable (up to 128 letters, digits and `._:-`), or makes one, and answers it in the `X-Request-Id` response header. It sends it to the microservices in the `x-request-id` gRPC metadata of every call, so every log line of a request, in every service, carries the same `requestId`. Each subscription operation over WebSocket gets one of its own.
- **Gateway**: one line per HTTP request once it is answered (method, path without the query string, client address, user agent, status, duration), at `warn` for 4xx and `error` for 5xx; the health probes are not logged. Failed logins (with a hash of the email, never the email), exceeded rate limits (`rateLimit`, `limit`, `windowMs`), reused refresh tokens and failed readiness checks are logged as warnings.
- **Microservices**: one line per gRPC call (method, status, duration), at `debug` for health checks. Requests and responses are never logged, since they hold personal data.
- **Redaction**: passwords, tokens, cookies and authorization headers are replaced with `[Redacted]` wherever they appear in a logged object.
- **Errors**: the microservices answer every error with a gRPC status: query mistakes are `INVALID_ARGUMENT`, and database errors get their own (a missing record `NOT_FOUND`, a duplicate `ALREADY_EXISTS`, a missing related record `FAILED_PRECONDITION`, a write conflict `ABORTED`, an unreachable or overloaded database `UNAVAILABLE`); anything else is `INTERNAL`. Their messages are the services' own, never the database's. The caller's mistakes are logged as warnings, anything else as errors with the stack. The gateway shows the client errors to the client (`BAD_USER_INPUT`, `NOT_FOUND`, `FORBIDDEN`, `CONFLICT`) and masks anything else (see [Security](#security)), logging the original error with its stack and the GraphQL path. A microservice that is down or times out is never mistaken for a wrong password or an invalid token.
- **Crashes**: a panic in a resolver or an RPC handler is recovered, logged and answered as an internal error; a failure to start is logged at `fatal`, and the process exits with status 1 for Docker or Kubernetes to restart it. On `SIGTERM` the services close their servers and connections before exiting.

## Distributed Tracing

Every request is traced with [OpenTelemetry](https://opentelemetry.io/), from the gateway through each microservice it calls, down to their SQL queries and Redis commands. The services export their spans over OTLP to an [OpenTelemetry Collector](https://opentelemetry.io/docs/collector/), which forwards them to a trace backend: [Jaeger](https://www.jaegertracing.io/) in Docker Compose, on [http://localhost:16686](http://localhost:16686).

A trace of a GraphQL request looks like this:

```text
api-gateway   POST /                                   HTTP server span (otelgin)
api-gateway     query PostFeed                         the GraphQL operation (graphql.operation.type and .name)
api-gateway       Query.posts                          a field with a resolver of its own
api-gateway         post.PostsService/findMany         gRPC client span (otelgrpc)
posts-svc             post.PostsService/findMany       gRPC server span, in the gateway's trace
posts-svc               SELECT                         SQL query (otelpgx), with placeholders, never the values
api-gateway       Post.author ...
api-gateway         user.UsersService/findMany         one batched call for every author (the loaders)
users-svc             user.UsersService/findMany
users-svc               mget                           Redis read cache (redisotel), without keys or values
```

What is traced, and how:

- **Context propagation**: [W3C Trace Context](https://www.w3.org/TR/trace-context/) and Baggage, in the gRPC metadata of every call. The gateway is the edge of the system, so it starts a new trace for every request and ignores a client's `traceparent`: a client must not choose the trace ids or force sampling. Behind a proxy that traces and sets `traceparent` itself, set `TRUST_TRACE_CONTEXT=true` on the gateway to continue its traces.
- **Gateway**: a server span for each HTTP request (not for the health probes), a span for each GraphQL operation, named `<type> <name>` as the [GraphQL semantic conventions](https://opentelemetry.io/docs/specs/semconv/graphql/graphql-spans/) say, and one for each field that has a resolver of its own. Errors mark the operation and field spans. The loaders batch the calls of sibling fields into one, which runs in the trace under the field that asked first. Each operation over a WebSocket is a trace of its own (the connection is not traced, as it lasts as long as the browser keeps it); a subscription's trace is its start, then the calls it makes to deliver each event.
- **Subscription events**: an event that a mutation publishes carries the mutation's trace context through Redis, so the mutation's trace shows its delivery on every gateway replica (a `process <topic>` consumer span, linked to the subscriber's trace).
- **Mail**: the gateway sends mail after answering, so the `mailer.MailerService/send` call and mailer-svc's `smtp send` span end after the request's span, in the same trace.
- **Search**: search-svc's `search.SearchService/search` call, and each request it makes to OpenSearch as a client span named after its operation and index (`search blog-search`), never with the query's text. Indexing is traced the same way, but the feeds' polls, which run every second whether or not anything changed, are not.
- **Microservices**: a server span for each gRPC call (not for health checks), its SQL queries and its Redis commands. The interceptors log with the call's trace id.
- **Sensitive data**: no span records an operation's document, variables or error messages (only their codes and paths), SQL parameters, Redis arguments, a mail's recipient or the query string of a request (the gateway replaces it with `REDACTED`, and the collector drops `url.query` from any span). The client's address is the one `TRUST_PROXY` says, and the request's id is `request.id`, which leads from an `X-Request-Id` to its trace.
- **Resource**: each service reports `service.name`, `service.version` (the commit the image was built from, the `VERSION` build argument), `service.instance.id`, `deployment.environment.name` (`APP_ENV`, overridden by `OTEL_RESOURCE_ATTRIBUTES`), the host and the Go runtime, and in Kubernetes its pod, node, deployment and namespace.

The services are configured with the standard [OpenTelemetry environment variables](https://opentelemetry.io/docs/specs/otel/configuration/sdk-environment-variables/):

| Variable | Meaning | Default |
| --- | --- | --- |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | Where to send the spans: the collector (`http://otel-collector:4317` in Docker Compose and Kubernetes) | unset: nothing is exported |
| `OTEL_EXPORTER_OTLP_PROTOCOL` | `grpc` or `http/protobuf` | `http/protobuf` |
| `OTEL_TRACES_SAMPLER`, `OTEL_TRACES_SAMPLER_ARG` | Which traces to keep. With `parentbased_traceidratio` and a ratio, the gateway keeps that share of the requests and the microservices follow its decision, so that a trace is kept whole or not at all | `parentbased_always_on` |
| `OTEL_SERVICE_NAME`, `OTEL_RESOURCE_ATTRIBUTES` | Override the service's name, add or override resource attributes | |
| `OTEL_PROPAGATORS` | The propagators | `tracecontext,baggage` |
| `OTEL_BSP_*` | How spans are batched before export | 5 s, 512 spans a batch |
| `OTEL_SDK_DISABLED=true`, or `OTEL_TRACES_EXPORTER=none` | No tracing | |
| `TRUST_TRACE_CONTEXT` (gateway) | Continue the trace a request's `traceparent` names | `false` |

Unlike the specification's default, a service without an OTLP endpoint exports nothing (set `OTEL_TRACES_EXPORTER=otlp` to export to the SDK's default endpoint on `localhost`), so unit tests and local runs need no collector. It still passes on the trace context of its callers. A collector or backend that is down never fails a request: the spans are dropped, and the SDK logs why. On `SIGTERM`, each service flushes its last spans before it exits.

Docker Compose keeps every trace and sends them within a second (`OTEL_BSP_SCHEDULE_DELAY=1000`). In Kubernetes, the services send to a collector in their namespace (`k8s/base/otel-collector`), which forwards to the backend each overlay names: the dev overlay runs Jaeger in memory (`k8s/addons/jaeger`; `kubectl -n dev port-forward svc/jaeger 16686`), staging and prod point at a lasting backend (Grafana Tempo, Jaeger with storage, or a vendor's OTLP endpoint) through `OTLP_TRACES_ENDPOINT`. Dev keeps every trace, staging half and prod one in ten (`OTEL_TRACES_SAMPLER_ARG`). To keep every failed or slow trace while sampling the rest, run tail sampling in the collector instead (it needs the load-balancing exporter in front of it, so that each trace reaches one collector).

## Health Checks

Every microservice implements the standard [gRPC health checking protocol](https://github.com/grpc/grpc/blob/master/doc/health-checking.md) (`grpc.health.v1.Health`):

- The empty service name, or the service's own name (such as `user.UsersService`), reports readiness: `SERVING` only when its database answers.
- The `liveness` service name reports that the process is up without touching the database.

Docker Compose checks them with the service's own binary (`/app healthcheck`: the distroless images have no shell or probe binary), and the Kubernetes manifests use native gRPC probes (`liveness` for the liveness probe, the default for readiness).

search-svc is ready when OpenSearch answers. The API gateway serves `GET /healthz` (liveness) and `GET /readyz`, which returns 200 only when every microservice reports `SERVING` and 503 with each service's status otherwise. It leaves search-svc out: while search is down, only searches fail. Its image's health check is `/app healthcheck`, which asks `/readyz`.

## Testing

The Go code has unit tests, run with the race detector:

```bash
make test        # or: go test -race ./...
```

They cover the translation of Prisma-style `where` and `orderBy` inputs into SQL and the cursors (`internal/query`), the operation limits against every sample operation in [`api-gateway/graph/examples.graphql`](api-gateway/graph/examples.graphql) and the schema (`api-gateway/internal/limits`), the HTTP layer of the gateway (CSRF prevention, CORS, the body limit, `TRUST_PROXY`, security headers and request ids, introspection in production), passwords and tokens (`api-gateway/internal/auth`), every mail template and the mailer's input checks (`microservices/mailer-svc`), the OpenSearch queries, highlights and cursors (`microservices/search-svc`) and the gateway's `search` (`api-gateway/graph`), and the tracing: the OpenTelemetry setup (`internal/telemetry`), trace ids in the logs, the GraphQL spans (`api-gateway/internal/gqltrace`), the trace context of subscription events, and that the gateway starts its own traces and keeps query strings out of them.

The end-to-end suite ([`api-gateway/e2e`](api-gateway/e2e/e2e_test.go)) runs against a running stack, through the gateway and every microservice, PostgreSQL, PgBouncer and Redis: signup, login, refresh, logout, profile and password changes, account deletion, posts and comments with their authors and nested connections (through the loaders), ownership checks, unpublishing, draft privacy (visitors, other users and the author), cursor pagination both ways, concurrent signups with one email, a `commentAdded` subscription over WebSocket, search (posts, comments and people, drafts for their author only, never by email, a deleted post forgotten), the health endpoints, CSRF, security headers, the body limit and the operation limits. With `JAEGER_URL` (`http://localhost:16686` by default; empty skips them), it also checks that every service's spans reach Jaeger and that a request's trace goes from the gateway into the microservice it calls.

```bash
make docker-start   # in another terminal, or with the stack running some other way
make e2e
```

search-svc also has integration tests against a real OpenSearch, with in-memory feeds: indexing, every filter and order, drafts, paging, deletes, the swap to a new index version, and the answer while OpenSearch is down.

```bash
docker run -d -p 9200:9200 -e discovery.type=single-node -e DISABLE_SECURITY_PLUGIN=true opensearchproject/opensearch:3.10.1
make test-integration TEST_OPENSEARCH_URL=http://localhost:9200
```

The web app's suite renders the whole app in [jsdom](https://github.com/jsdom/jsdom) with [Testing Library](https://testing-library.com/), answering its GraphQL requests with per-operation fakes and publishing subscription events in memory, and covers every page and flow: signup, login, logout, session expiry and refresh, password reset, the account forms, the feed and its search, the search page, paging, live posts and comments, and writing, editing and deleting posts and comments. It fails below 90% coverage (`npm run test:coverage` in `web-app`).

[GitHub Actions](.github/workflows/ci.yml) vets the Go code, checks its formatting and that the generated gRPC and GraphQL code is current, builds it and runs the unit tests and search-svc's integration tests against OpenSearch; lints, type-checks, tests and builds the web app and checks that its generated GraphQL types are current; then builds the Docker Compose stack, waits for every health check to pass and runs the end-to-end suite against it. [Another workflow](.github/workflows/k8s.yml) builds every Kustomize overlay and validates it with kubeconform. All CI/CD runs on GitHub Actions.

## Deployment

Everything runs in containers. The Go commands share one [Dockerfile](Dockerfile) (a static binary on a distroless image, running as a non-root user; the `PACKAGE` build argument picks the command), the web app has its own, and the Docker Compose file runs the whole stack on any machine. For production, [k8s/](k8s/README.md) has Kustomize manifests with dev, staging and prod overlays, horizontal (CPU) and vertical (memory) autoscaling, and hardened pod settings; see its README for prerequisites and sizing. [Istio](https://istio.io/) or another service mesh adds per-request gRPC load balancing, distributed tracing and other observability.

### Continuous Delivery

The [Deploy workflow](.github/workflows/deploy.yml) starts when CI passes on `main` (or by hand from the Actions tab, for the tip of `main`):

1. It builds the seven images and pushes them to GitHub Container Registry as `ghcr.io/benjsicam/react-golang-graphql-microservices/<service>`, tagged with the full commit SHA and `latest`, with signed build provenance (`gh attestation verify oci://<image>:<sha> -R benjsicam/react-golang-graphql-microservices`).
2. It deploys to the `dev`, then `staging`, then `prod` [GitHub Environment](https://docs.github.com/actions/deployment/targeting-different-environments/using-environments-for-deployment): for each it [writes the secret files, pins every image to the commit and applies the Kustomize overlay](.github/workflows/deploy-environment.yml) (namespaces `dev`, `stg` and `prod`), then waits for every Deployment to roll out.

One-time setup in the repository's **Settings**:

- **Environments**: create `dev`, `staging` and `prod`. Limit their deployment branches to `main`, and add required reviewers to `staging` and `prod` so those rollouts wait for an approval. Without reviewers, a green `main` goes all the way to production.
- **Environment secrets**, in each of the three:

  | Secret | Contents |
  | --- | --- |
  | `KUBE_CONFIG` | A kubeconfig (plain YAML) for that cluster, ideally for a service account allowed to manage only that namespace's workloads, config and secrets |
  | `DATABASE_ENV` | The contents of `secrets/database.env` (see `k8s/overlays/<env>/secrets/database.env.example`) |
  | `CACHE_ENV` | The contents of `secrets/cache.env` |
  | `ENTITY_CACHE_ENV` | The contents of `secrets/entity-cache.env` (the read cache's own Redis) |
  | `JWT_ENV` | The contents of `secrets/jwt.env` |
  | `SMTP_ENV` | The contents of `secrets/smtp.env` |
  | `OPENSEARCH_ENV` | The contents of `secrets/opensearch.env` (search-svc's OpenSearch cluster) |

  An optional `APP_URL` environment variable is shown as the deployment's link.
- **Packages**: GitHub Container Registry packages start private. Either make the seven packages public, or give each namespace an image pull secret for `ghcr.io` (a token with `read:packages`) and reference it from the service accounts.

## License

This project is licensed under the [MIT License](LICENSE).
