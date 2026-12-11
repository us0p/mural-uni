# college-api (Go)

The backend of Mural Uni: a JSON API on [Huma v2](https://huma.rocks) and the standard library `net/http` router,
PostgreSQL 16 + pgvector, local file storage, Resend for email and Google Gemini for embeddings.
It replaced the Spring Boot service; the history of that migration is in
[`docs/go-migration/PLAN.md`](../docs/go-migration/PLAN.md).

- Schema: [`DATABASE.md`](DATABASE.md) (migrations in `migrations/`, applied at startup with goose).
- Access rules: [`AUTHORIZATION.md`](AUTHORIZATION.md).
- Configuration: [`.env.example`](.env.example).

## Request pipeline

Every request passes, in order:

1. security headers
2. CORS
3. rate limiting (login, set-password, forgot-password)
4. JWT authentication (`Authorization: Bearer` header, then the `token` cookie)
5. `route_access_rules` authorization (403 when denied)
6. the Huma operation, or a 404 problem for unknown routes

| Module | Routes |
|---|---|
| identity | `/api/auth/{login,me,logout,set-password,forgot-password}`, `/api/users*`, `GET /api/roles` |
| notices | `/api/notices*`, `/api/notice-categories*`, `/api/aluno/*`, `GET /api/stats` |
| documents | `/api/documents*` (multipart upload, streamed downloads) |
| knowledge | `POST /api/chat`; text extraction and embeddings for knowledge-base uploads |
| — | `GET /healthz`. With `API_DOCS_ENABLED=true` also `/docs`, `/openapi.json` and `/openapi.yaml`. |

## Commands

The binary has three commands:

| Command | What it does |
|---|---|
| `api` | applies migrations, bootstraps the admin user, serves HTTP |
| `api healthcheck` | exits 0 when the local `/healthz` answers 200 (used by the compose healthcheck) |
| `api reindex` | re-embeds knowledge-base documents for the active `EMBEDDING_MODEL` and deletes vectors from other models. Run it once after the first deploy (rows from the old Ollama model are ignored until then) and after every model change: `docker compose run --rm app reindex` |

## Knowledge base

- **File types** are detected from the bytes (`internal/infrastructure/extract`, pure Go). Uploads must be PDF, DOC/DOCX, XLS/XLSX, PPTX, TXT, PNG or JPEG.
- **Text extraction** is pure Go too: PDF, OOXML (DOCX/XLSX/PPTX), legacy DOC and XLS (best effort) and plain text. Images have no OCR. Output stops at 100,000 characters. Decompression is capped because uploads are untrusted.
- **Embeddings** come from Gemini (`gemini-embedding-001`, 768 dimensions, normalised). Without `GEMINI_API_KEY` uploads still work but are not indexed, and chat returns 500, as the Java service did with Ollama disabled.
- **Chat** returns the most similar chunks of the active model. Anonymous callers only see chunks from public documents.

## Architecture

The code follows Clean Architecture: source dependencies point **inwards only**.

```
cmd/api/                          composition root; one wire_<module>.go per module
migrations/                       goose SQL migrations, embedded in the binary
internal/
  domain/                         entities, value rules and domain errors       → standard library only
  usecase/<name>/                 application services + the ports they need     → domain
    access/ authn/ auth/ user/ role/ bootstrap/     identity
    notice/ aluno/ category/ stats/                 notices
    document/                                       documents (ports.go: contract with knowledge)
    knowledge/ chat/                                knowledge base
  adapter/                        → usecase, domain, third-party libraries (never infrastructure)
    rest/                         Huma config, mapping domain errors to HTTP
      handler/<module>api/        Huma operations + JSON DTOs (no business rules)
      middleware/                 headers, CORS, rate limit, authentication, authorization
      problem/                    RFC 7807 bodies compatible with Spring ProblemDetail
      router/                     middleware chain + Huma API + fallback
    postgres/                     Classify, TxManager (transactions via context)
      <module>db/                 repository implementations of the use-case ports (pgx)
  infrastructure/                 → usecase, domain, third-party libraries (never adapters)
    config/ database/ migrate/ jwt/ password/ email/ storage/ extract/ embedding/gemini/
  architecture/                   test that enforces the dependency rule
```

How the layers fit together:

- **Ports are declared by the consumer.**
  - Each use case defines the `Repository`, `TokenVerifier` or other interface it needs. Adapters and infrastructure implement them, and a compile-time assertion such as `var _ category.Repository = (*CategoryRepository)(nil)` keeps each implementation in sync.
  - Handlers depend on small interfaces for the use case they drive, such as `handler.CategoryUseCase`.
- **Errors are domain types.**
  - Use cases return `domain.NotFoundError`, `ValidationError`, `ForbiddenError`, `ErrConflict` and similar.
  - `rest.MapError` turns them into HTTP problems. Use cases never import HTTP or Huma.
- **JSON lives only in DTOs.** Domain entities carry no `json` tags. The wire format is owned by `adapter/rest/handler`.
- **The dependency rule is enforced twice:**
  - by `internal/architecture/architecture_test.go`, which runs in `go test` and therefore in CI;
  - by `depguard` in golangci-lint, which flags violations in the editor and in the pre-commit hook.

Tests by layer:

| Layer | Tests use |
|---|---|
| domain | pure functions |
| use cases | in-memory fakes of their ports |
| handlers | `humatest`, with fakes of the use-case interfaces |
| router | the whole middleware chain with the real access-rule use case |

## Develop

Run these from the repository root:

```bash
pnpm install                    # installs the husky hooks
./scripts/install-go-tools.sh   # pinned golangci-lint, gitleaks, govulncheck and actionlint in ./.bin

pnpm test:go                    # go test -race ./...
pnpm lint:go                    # golangci-lint (includes the gosec security scanner)
pnpm fmt:go                     # gofumpt + goimports
pnpm check:go                   # everything the pre-push hook runs, plus govulncheck

# Repository integration tests against a real PostgreSQL 16 + pgvector (needs Docker):
cd college-api-go && go test -tags integration ./internal/adapter/postgres/... ./internal/infrastructure/migrate/...
```

To run the service against the docker-compose database:

```bash
cd college-api-go
set -a; source .env; set +a
DATABASE_URL=postgres://$POSTGRES_USER:$POSTGRES_PASSWORD@localhost:5432/$POSTGRES_DB \
DOCUMENTS_STORAGE_PATH=./.documents API_DOCS_ENABLED=true PORT=8080 \
go run ./cmd/api
# open http://localhost:8080/docs
```

## Deploy

Every green CI run on `main` triggers `.github/workflows/cd.yml`; `gh workflow run cd.yml --ref main`
deploys `main` by hand. The workflow SSHes to `deploy.muraluni.com.br` through the server's Cloudflare
Tunnel with the Access service token `mural-uni-github-deploy`, which expires 2027-12-11. The
token, key, host key and hostname are secrets of the `production` GitHub environment.

On the server:

- **Checkout:** `/opt/mural-uni`, owned by the `deploy` user, with the gitignored `.env` and
  `college-api-go/.env`. Compose names volumes after the folder (`mural-uni_*`), so keep that name.
- **Deploy key:** pinned in `~deploy/.ssh/authorized_keys` to `scripts/remote-deploy.sh`. The script
  accepts only a commit that is on `origin/main`, checks it out and runs `deploy.sh`. It prints a
  rollback command if the deploy fails.
- **Tunnel route:** `deploy.muraluni.com.br` → `ssh://localhost:22`, in `/etc/cloudflared/config.yml`.

**When the token expires:** create a new service token, add it to the Access application
`mural-uni deploy`, and update `CF_ACCESS_CLIENT_ID` and `CF_ACCESS_CLIENT_SECRET` in the
`production` environment.

## Adding a feature

1. **Domain.** Put entities and value rules in `internal/domain`, for example field validation.
2. **Use case.** Create `internal/usecase/<name>`. Declare the ports it needs, put the business rules in the service, and test them against fakes.
3. **Postgres adapter.** Implement the port in `internal/adapter/postgres/<module>db`. Resolve the connection with `postgres.Conn(ctx, r.db)` so it joins transactions, add a compile-time interface assertion, map driver errors with `postgres.Classify`, and add an integration test (`//go:build integration`, `pgtest.Pool(t)`).
4. **Handler.** Write it in `internal/adapter/rest/handler/<module>api`, with DTOs and a consumer interface. Register it with `huma.Register`, and set `OperationID`, `Tags`, `Errors` and `Security`, because these drive the generated docs. Test it with `humatest` and assert the **exact** JSON fields and status codes. For example:
   - every endpoint that returns no content must return 204;
   - pages use `content`, `page`, `size`, `totalElements` and `totalPages`.
5. **Wiring.** Connect everything in `cmd/api/wire_<module>.go`.
6. **Schema.** Add a goose migration in `migrations/` (never edit `00001`–`00028`) and update `DATABASE.md` in the same change (see `CLAUDE.md`).
