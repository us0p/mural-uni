# college-api: Java → Go migration plan

Status: Phases 0–2 implemented in `college-api-go/`. Phases 3–6 are planned below.


> **Status (2026-12-10): migration complete.** Every route is served natively by Go and the Java service
> (`college-api/`) has been deleted. This document is kept as the record of the migration: module specs,
> preserved quirks and the decisions below. For how the service works today, read `college-api-go/README.md`.
>
> Decisions made during the final phase, which override the phase descriptions below:
> - **Ollama was dropped.** Embeddings come from Google Gemini (`gemini-embedding-001`, 768 dimensions, normalised)
>   behind the `Indexer`/embedder ports. Migration `00029` tags every vector with its model; run `api reindex`
>   after deploy to re-embed documents that only have `nomic-embed-text` vectors.
> - **Apache Tika was dropped** (no sidecar). File-type detection and text extraction are pure Go
>   (`internal/infrastructure/extract`). Legacy DOC/XLS are best effort; images have no OCR, as before.
> - **The strangler-fig proxy was removed**: `LEGACY_API_URL` no longer exists and unknown routes are 404 problems.
> - **Fixed legacy bugs**: the text splitter can no longer loop forever, and anonymous chat only reads public documents.
> - Modules were ported in parallel (identity, notices, documents, knowledge) against contracts written first
>   (`internal/usecase/document/ports.go`, `postgres.TxManager`, the shared email client).

## 1. What the system is today

`college-api` is a single Spring Boot 3.3 app (Java 21, about 4.2k lines). It is layered:
`domain` → `application` → `infrastructure` → `presentation`.
The Next.js frontend (`college-front`) calls it through a same-origin `/api/*` rewrite (`next.config.mjs`).

### 1.1 Modules

| Module | Java packages | Endpoints | Depends on |
|---|---|---|---|
| **Security (cross-cutting)** | `infrastructure/security`, `infrastructure/config` | none (filters) | `users`, `route_access_rules` |
| **Identity & Access** | `auth`, `user`, `role`, `passwordreset`, `email`, `bootstrap` | `/api/auth/*`, `/api/users*`, `/api/roles` | Security, Email (Resend) |
| **Notices** | `notice` | `/api/notices*`, `/api/notice-categories*` | Users, Email |
| **Aluno portal** | `aluno` | `/api/aluno/*` | Notices, Users |
| **Stats** | `stats` | `/api/stats` | Notices, Users |
| **Documents** | `document`, `storage` | `/api/documents*` | Users, Storage, Text extraction, Embedding |
| **Chat (retrieval)** | `chat`, `embedding` | `/api/chat` | Embedding (Ollama), pgvector |

### 1.2 How they communicate

- **In process only.** Modules call each other through Java interfaces ("ports"), such as `UserRepository`, `EmailPort`, `StoragePort`, `EmbeddingPort` and `TextExtractorPort`. There is no queue, no event bus and no async work. Everything is synchronous inside the HTTP request.
- **Through the database.** All modules share one Postgres schema. Foreign-key cascades do part of the business logic: deleting a user removes their notices, documents, embeddings, tokens, subscriptions and presences.
- **Authorization is data.** The `route_access_rules` table is loaded once at startup:
  - rules are checked in priority order (highest first), and the first match wins;
  - path patterns are Ant-style;
  - `PUBLIC` and `AUTHENTICATED` are keywords; anything else is a list of roles;
  - a request that matches no rule is denied.
  
  `@PreAuthorize` checks are layered on top.
- **Frontend ↔ API.**
  - Auth uses an HttpOnly cookie named `token` (`SameSite=Strict`, `Secure`). The login response body never contains the token.
  - The Next.js middleware decodes the JWT's `role` and `exp` claims without verifying the signature.
  - Every call to `GET /api/auth/me` issues a fresh token (sliding session).
  - Errors are RFC 7807 ProblemDetail. The UI shows the `detail` field.
  - Empty successful responses **must be 204**, because the client only skips JSON parsing on 204.

### 1.3 External services

| Service | Used for | How it is called |
|---|---|---|
| PostgreSQL 16 + pgvector | all data, `vector(768)` embeddings | JPA, and JdbcTemplate for the vector search. Flyway runs V1–V28. |
| Ollama (`nomic-embed-text`) | embeddings **only**; no LLM generation | `POST {OLLAMA_BASE_URL}/api/embed` with `{model,input}`, returns `{embeddings:[[…]]}`. No timeout. |
| Resend | 3 plain-text emails: set password, reset password, new notice | resend-java. If `RESEND_API_KEY` is empty, a no-op adapter logs the email instead. |
| Local volume `/app/documents` | uploaded files, stored flat as `<uuid>_<name>` | `java.nio.file` |
| Apache Tika (in process) | MIME detection and text extraction for PDF, DOC(X), XLS(X), PPTX and TXT | library. **Go has no equivalent; see Phase 5.** |

## 2. Migration strategy: strangler fig behind a Go edge

The Go service becomes the HTTP front door on `:8080`. A route that Go does not implement yet is **reverse-proxied to the Java app**, through `LEGACY_API_URL`. Each phase moves a set of routes from Java to Go. The frontend never changes, and every phase can be rolled back on its own by deleting the Go registration.

```
browser ─► Next.js (/api/* rewrite) ─► Go edge :8080 ──► Go handlers (migrated modules)
                                             └──────────► Java legacy :8080 (everything else)
                                both ─► Postgres (shared schema, Flyway still owns migrations)
```

Rules that keep both apps compatible while they run side by side:

1. **One shared JWT format.** Go signs and verifies the way jjwt does:
   - The HMAC algorithm depends on the length of `JWT_SECRET`: 64 bytes or more → HS512, 48 or more → HS384, 32 or more → HS256.
   - The token carries the same claims: `sub`, integer `userId`, `role`, integer `tokenVersion`, `iat` and `exp`.
   - A token issued by either app is accepted by the other.
2. **The Go edge owns cross-cutting HTTP concerns for every route:**
   - CORS
   - security headers
   - rate limiting
   - route-rule authorization
   
   It removes `Access-Control-*` headers from Java responses, so the browser never receives them twice. Java still enforces its own rules, which is harmless.
3. **Flyway keeps ownership of the schema until Phase 6.** Go only reads and writes data. Every schema change still goes through a Flyway migration plus `college-api/DATABASE.md`, as `CLAUDE.md` requires.
4. **Parity first, fixes later.** Quirks are reproduced unless they are security bugs. Behaviour fixes go in a "post-cutover" list (section 5), so parity tests stay meaningful.

## 3. Phases

Every phase is done only when:

- unit tests cover the service and the handler (JSON shapes and status codes are asserted exactly);
- `golangci-lint`, `gosec` and `gitleaks` pass;
- the routes are registered in Go and so stop being proxied.

### Phase 0: Foundation ✅
- `college-api-go/` module, Huma v2 on the stdlib `http.ServeMux`, with generated OpenAPI 3.1. Docs are served at `/docs`, `/openapi.json` and `/openapi.yaml` when `API_DOCS_ENABLED=true`.
- Config loaded from the same environment variables as Java. It reuses `POSTGRES_*` and converts `SPRING_DATASOURCE_URL` (a `jdbc:` URL) to a pgx DSN.
- An error model that is byte-compatible with Spring ProblemDetail (`type,title,status,detail,instance`, `application/problem+json`). Huma's default 422 for validation errors is remapped to **400** with `field: message, …`.
- Reverse proxy to the legacy app, and `GET /healthz`.
- Root tooling: husky and lint-staged; golangci-lint v2 with gosec, gofumpt and goimports; gitleaks; govulncheck on pre-push; `.editorconfig`.

### Phase 1: Security edge ✅
- JWT service compatible with jjwt (see above).
- Token taken from `Authorization: Bearer` first, then from the `token` cookie. If the bearer token is invalid, the cookie is **not** tried.
- `tokenVersion` is checked against `users.token_version`. An invalid token is treated as anonymous.
- Route-rule authorizer over `route_access_rules`:
  - Ant-style matcher; `NULL` method means any method;
  - `PUBLIC` and `AUTHENTICATED` keywords;
  - deny by default;
  - if the rules cannot be loaded, fall back to `/** → admin`.
- Denial returns 403 for both anonymous users and wrong roles, the same as Spring with no entry point.
- Rate limiter with the same buckets as Java:
  - `/api/auth/login`: 5 requests per minute
  - `/api/auth/set-password`: 10 per minute
  - `/api/auth/forgot-password`: 3 per hour
  
  Buckets are keyed by path and the first `X-Forwarded-For` value. A limited request gets 429 with `Retry-After: 60` and `{"status":429,"detail":…}`.
- CORS: allowed origins from `CORS_ALLOWED_ORIGINS`, credentials allowed, `Authorization` and `Content-Type` headers, max age 3600.
- Security headers: `nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy`, and HSTS on TLS requests.

### Phase 2: Read-mostly catalog ✅
- `GET /api/roles`
- `/api/notice-categories` (list, get, create, update, delete). A unique or foreign-key violation returns 409 with the legacy message.
- `GET /api/stats`:
  - snake_case fields; `latest_news` is omitted when null;
  - "last 6 months" uses Java's `minusMonths` day clamping.

### Phase 3: Identity & Access ✅
Routes: `/api/auth/{login,me,logout,set-password,forgot-password}`, `/api/users*`, the email port (Resend over HTTPS, `net/http`, no SDK needed), and the admin bootstrap.

Things that must keep working exactly as today:
- **Cookie:** `token=…; HttpOnly; Secure; SameSite=Strict; Path=/; Max-Age=JWT_EXPIRATION_MS/1000`. Logout sends `Max-Age=0`.
- **Status codes:**
  - logout returns 200 with an empty body;
  - set-password and forgot-password return 204;
  - forgot-password never reveals whether the email exists.
- **Passwords:** bcrypt cost 12. Passwords are 8–72 characters; Java silently truncates at 72 **bytes**, so Go must truncate the same way before calling `bcrypt`.
- **Password-reset tokens:** a SHA-256 hex hash is stored, and the email link uses `/criar-senha?token=` or `/redefinir-senha?token=`. Forgot-password marks earlier unused tokens as used.
- **User search:**
  - `/api/users` searches email, phone and role name (not username);
  - `/api/users/students` searches username, email and RA;
  - default page sizes are 10 and 20.
- **Deleting a user:** deleting yourself returns 403. If a foreign-key violation (the user is a document recipient) surfaces, it returns 409.
- **Order of the create-user email:** the user is created first and the email sent afterwards, outside the transaction; email errors are swallowed.

Tests:
- AuthService with fake repositories, a fake clock and a fake mailer;
- rate-limit and cookie assertions in the handlers;
- a round trip in which Go issues a token that the legacy Java app accepts, run against staging.

### Phase 4: Notices + Aluno portal ✅
Routes: `/api/notices*`, `/api/aluno/*`.

- The page envelope is `{content,page,size,totalElements,totalPages}`; the search parameter is named `search_param`. The search runs `ILIKE` over the title, the category name and the author's username.
- Delete is a soft delete. `GET` by id still returns soft-deleted notices.
- Creating a notice emails the category's subscribers synchronously; errors are swallowed.
  
  Planned improvement: send the emails after the commit, in a goroutine with a bounded worker.
- `PUT /api/aluno/subscriptions` replaces all subscriptions in one transaction.
- Presences are recorded only for notices in the `evento` category (case-insensitive). Marking or unmarking a presence returns 204 and is idempotent.
- `daysOnPlatform` is the number of whole days since `first_login_at`.
- Add `ORDER BY created_at DESC` to the list query, because Java currently has none and the order is undefined. Keep this change documented.

### Phase 5: Documents, storage, retrieval ✅
Routes: `/api/documents*`, `/api/chat`.

- **Upload:**
  - multipart `file` with query parameters `description`, `knowledgeBase`, `isPublic` and `recipientId`;
  - 50 MB limit, enforced with `http.MaxBytesReader`;
  - filename sanitised with `["\\/:*?<>|\r\n]→_`;
  - stored under a `<uuid>_<name>` key;
  - setting a recipient forces `knowledge_base=false`.
- **Download:** `application/octet-stream` with an RFC 2047 + RFC 5987 `Content-Disposition`. Stream the file with `http.ServeContent` instead of loading it into memory.
- **Text extraction** (the one real technology gap):
  - Run **Apache Tika Server** as a sidecar container (`apache/tika`): `PUT /tika` returns text and `PUT /meta` returns the MIME type. Output is identical, including the 100,000-character truncation, which Go applies itself.
  - Pure-Go libraries would cover only some formats (PDF and OOXML, but not legacy DOC or XLS), and their output would differ.
  - Add a `TIKA_URL` environment variable. Without it, knowledge-base uploads behave like `OLLAMA_ENABLED=false`.
- **Chunking:** a port of `FixedSizeTextSplitter` (1000/200, counted in UTF-16 code units). **Fix the infinite-loop bug** by guaranteeing forward progress, and pin it with property tests.
- **Embedding:** an Ollama client with a timeout. Keep calling once per chunk, or batch with `input: []`, which gives the same vectors.
- **Chat:**
  - same SQL: cosine distance `<=> ≤ CHAT_SIMILARITY_THRESHOLD`, `LIMIT contextChunks` (between 1 and 10, default 5);
  - the answer is the chunks joined with `\n\n`; the fallback text is in Portuguese;
  - sources are deduplicated by document.
  
  Pass vectors with `pgvector-go`.

### Phase 6: Cutover and decommission ✅
1. Every route is native in Go. Unset `LEGACY_API_URL` and the proxy is disabled.
2. Hand migrations over to Go with **goose**:
   - copy V1–V28 into `college-api-go/migrations` as frozen history;
   - on existing databases, mark versions 1–28 as applied once (`goose_db_version`);
   - at startup, refuse to run unless `flyway_schema_history` reaches version 28.
3. Replace `Dockerfile.api` with `Dockerfile.api-go`, set `DATABASE_URL` in compose, add an `app` healthcheck on `/healthz`, then remove the Java service, `checkstyle.xml` and `college-api/` (keep `DATABASE.md`; move it to `college-api-go/`).
4. Update `CLAUDE.md` so the schema-documentation rule points at the new paths.

## 4. Architecture of the Go service

The Go service follows Clean Architecture, with these layers:

- `domain`
- `usecase`
- `adapter/{rest,postgres}`
- `infrastructure`
- `cmd/api`, the composition root

Dependencies point only inwards. Two things enforce this rule:

- an architecture test, which runs with `go test`;
- `depguard`, inside golangci-lint.

Phases 3–6 add each module in the same order:

1. domain entities and rules;
2. the use case and its ports;
3. the Postgres adapter;
4. the Huma handler;
5. wiring in `main.go`.

`college-api-go/README.md` describes this in detail.

## 5. Testing strategy

| Layer | Tooling | What it locks in |
|---|---|---|
| Domain and services | `go test`, hand-written fakes behind small interfaces | business rules and quirks |
| Architecture | `internal/architecture` test, plus depguard | the dependency rule (domain ← usecase ← adapter/infrastructure) |
| HTTP handlers | `humatest` | exact JSON field names, status codes, ProblemDetail bodies, validation-to-400 mapping |
| Middleware | `httptest` | rule precedence, 403 for anonymous users, rate-limit buckets, CORS, cookie and bearer precedence |
| JWT compatibility | fixture tokens built the way jjwt builds them | coexistence with Java |
| Repositories (Phase 3+) | `testcontainers-go` with `pgvector/pgvector:pg16`, build tag `integration` | SQL, cascades, vector search; the Java suite has **no** database tests |
| Contract | compare the Go `/openapi.json` with `college-api/openapi.json` for migrated paths | nothing drifts while running side by side |

## 6. Known legacy bugs (fix after cutover, not during)

- Public `/api/chat` can return chunks from **non-public** knowledge-base documents.
- The splitter can loop forever on text with no spaces. **This one is fixed in Phase 5, because it is a denial-of-service risk.**
- Rate-limit buckets are keyed by `X-Forwarded-For`, which a client can spoof, and buckets are never evicted. Go evicts idle buckets.
- Malformed JSON, bad query parameter types and size violations return 500. Go returns 400 for these, which is a safe improvement.
- Every integrity violation returns a 409 with a message about *documents*, even when a user or category caused it.
- `application-test.yml` ships with test secrets in `src/main`.
- `application-prod.yml` is never activated, because nothing sets `SPRING_PROFILES_ACTIVE`.
- There is no vector index and no index on foreign keys.
- `DATABASE.md` is missing V28 and several `ON DELETE CASCADE` clauses.

## 7. Contributor tooling and CI

| Concern | Tool | Where |
|---|---|---|
| Hooks | husky | `.husky/pre-commit`, `.husky/pre-push` |
| Staged-file runner | lint-staged | `.lintstagedrc.mjs` |
| Go formatting | gofumpt and goimports (through `golangci-lint fmt`) | `.golangci.yml` |
| Go linting | golangci-lint v2 (errcheck, govet, staticcheck, revive, bodyclose, sqlclosecheck, …) | `.golangci.yml` |
| Go security scanning (the bandit equivalent) | **gosec** (inside golangci-lint), **govulncheck** for dependency CVEs | `.golangci.yml`, pre-push |
| Secret leakage | **gitleaks** on staged changes | `.gitleaks.toml` |
| Frontend | ESLint (existing config) | lint-staged |
| Editor | EditorConfig | `.editorconfig` |

| Workflow lint | actionlint | lint-staged, CI |

To set up a machine, run `pnpm install` at the repo root (this installs the hooks), then `./scripts/install-go-tools.sh` (this puts pinned tool versions in `./.bin`).

**CI.** `.github/workflows/ci.yml` runs on pull requests, on pushes to `main` and in the merge queue. It has these jobs:

| Job | What it checks |
|---|---|
| `go` | `go mod tidy`; formatting; lint (with gosec and depguard); tests with the race detector, including the architecture test; PostgreSQL integration tests (testcontainers); govulncheck |
| `repo-hygiene` | gitleaks over the full history; actionlint |
| `frontend` | ESLint, `tsc`, Vitest |
| `docker` | `Dockerfile.api-go` builds |

The `CI passed` job fails if any other job failed, was cancelled or was skipped. A ruleset on `main` makes `CI passed` the single required status check, so a pull request can only merge when every job passes.
