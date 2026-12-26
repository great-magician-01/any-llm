# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

any-llm is a single-binary LLM API gateway. It exposes OpenAI-compatible (`/v1/chat/completions`) and Anthropic-compatible (`/v1/messages`) endpoints, routes to multiple upstream providers (also OpenAI/Anthropic/Responses format), and translates between any inbound/upstream format pair through a normalized intermediate representation (IR). It embeds a Vue 3 admin SPA and records per-request token usage. Backend is stdlib `net/http` only — no framework. `AGENTS.md` holds the full env-var table, route list, and operational details; read it for anything not covered here.

## Git workflow

- **Documentation-only changes** (`CLAUDE.md`, `AGENTS.md`, `readme.md`, `docs/**`) are committed **directly on `master`** — no branch, no PR needed.
- **Anything that changes code** (`bugfix` / `feat` / `refactor`, i.e. any `.go`, `web/`, migration, Dockerfile, or CI change, tests included) must be done on a **new branch** — never commit it straight to `master`.
- Branch names follow `<type>/<slug>` (see recent history: `fix/log-daily-rotation`, `feat/upstream-concurrency-limit`), then merged back to `master` by PR.

## Commands

```bash
# Backend tests
go test ./...                          # all
go test ./internal/translate/cross_test.go -run Cross -v   # single package/file tests
go vet ./...                           # lint is gofmt + go vet only (checked in CI)

# Frontend
cd web && npm run dev                  # Vite dev server, proxies /api, /v1 and /health to :6718
cd web && npm run test                 # vitest: utils/composables + 组件测试 + 路由/axios 契约 + 主题与 CSS 同步契约
cd web && npm run test:coverage        # 同上并打印覆盖率（v8，测试与 src/test/ 辅助不计入）
cd web && npm run build                # vue-tsc typecheck + vite build + copy dist to ../cmd/any-llm/web/dist

# Build the binary (frontend dist MUST exist first — it is embedded)
go build -o any-llm ./cmd/any-llm/
go run ./cmd/any-llm/                  # dev server on :6718
```

## Architecture

### The IR translation core (the heart of the project)

`internal/translate/ir.go` defines format-agnostic types: `Request`, `Response`, `StreamEvent`, `ContentBlock` (a discriminated union: text / image / tool_use / tool_result / thinking / redacted_thinking), `Tool`, `ToolChoice`, `Usage`. `StopReason` uses a canonical IR vocabulary (`stop` / `max_tokens` / `tool_calls` / `content_filter`).

Each format is a sibling package (`internal/translate/openai`, `.../anthropic`, `.../responses`) exposing the same shape: `DecodeRequest`/`EncodeRequest`, `DecodeResponse`/`EncodeResponse`, and stream decoders/encoders. A request round-trips as:

```
inbound format → DecodeRequest → IR Request → EncodeRequest(upstream format) → upstream
upstream response → DecodeResponse → IR Response → EncodeResponse(inbound format) → client
```

**Streaming normalizes everything to Anthropic-style fine-grained `StreamEvent`s** (`message_start`, `content_block_start`, `content_block_delta`, `content_block_stop`, `message_delta`, `message_stop`). Upstream SSE lines are parsed per-format (see `upstream.Client.streamLoop`), pushed as IR events, then re-encoded to the client's format. Token usage is aggregated from `message_start`/`message_delta` events — including Anthropic cache tokens and OpenAI reasoning tokens — and made available via `Result.Usage()`.

To add a new format (e.g. Google): create a new package under `internal/translate/`, implement the decode/encode pair, and wire it into `upstream/client.go` (`Call`) and `gateway/handler_openai.go` (`decodeInbound`, the response encoders, and the stream encoder switch). Cross-format equivalence is tested in `internal/translate/cross_test.go` and `internal/gateway/cross_stream_test.go`.

### Gateway request lifecycle

`internal/gateway/router.go` routes the four public endpoints (`/v1/models`, `/v1/chat/completions`, `/v1/messages`, `/v1/responses`). `handler_openai.go` implements the pipeline:

1. **Ext-key auth** — `Authorization: Bearer sk-all-...` (legacy `all-sk-` still accepted) or `x-api-key` header; validated against DB and `Enabled` flag; `last_used_at` touched via async writer. `/v1/models` requires the same auth and lists only that key's allowed models.
2. **Model-permission check** — each key carries `allowed_models`, a whitelist of *public* model names (alias or `upstream/model` — exactly the ids `/v1/models` lists); empty = unrestricted, exact match only. An unlisted model → 403 `permission_error`, before alias resolution.
3. **Model resolve** — the request model is first exact-matched against **model aliases** (`model_aliases` + `model_alias_bindings`, fixed external names each bound to an ordered list of `upstream + real model`; aliases take precedence even for names containing `/`). An alias stores one or more named **profiles** (arbitrary names, default `default`), each an independent binding chain; `model_aliases.active_profile` selects the one the gateway resolves, and admins switch it manually via `POST /api/admin/aliases/:id/activate` (no automatic time windows and no cross-profile fallback — the active profile's candidates are the whole chain). On a miss it falls back to the `upstream-name/model-name` split on the first `/`; unknown upstream → 404. Alias candidates beyond the first provide automatic failover: the dispatch loop tries each in `priority` order (non-stream: until one succeeds; stream: until one call returns, since headers/keep-alives are already flowing — once content frames flow there is no failover). Candidates over their upstream token limit, or pointing at **disabled** upstreams, are skipped *before* dispatch (a disabled upstream on the direct route 404s with "is disabled", and `/v1/models` omits it — disable keeps models/bindings alive for re-enable, unlike delete). Upstreams can also carry an **expiry** (`expires_at`, nullable, read-time check via `store.Upstream.Expired` — no background job); an expired upstream is treated exactly like a disabled one (direct route 404s "is expired", candidates drop out of the chain, `/v1/models` omits it) but `enabled` is left untouched, so extending the date restores service without re-enabling. Usage records store the **actual** upstream model of each attempt.
4. **Token-limit check** — daily/monthly quotas on both the ext key and the upstream (aggregated from `usage_records` over local-day/local-month windows; `0` = unbounded), exceeded → 429.
5. **Dispatch** — decode inbound → IR, call upstream, encode response back. Each candidate is first resolved through `effectiveUpstream` (in `handler_openai.go`): an upstream may carry **extra format endpoints** (`extra_endpoints` on the `upstreams` row — `[{format, base_url}]` for the vendor's other protocol entries); when one matches the inbound endpoint format the candidate calls that endpoint in its native format (zero translation), otherwise the primary `base_url`/`format` applies and the IR translates as before. The *effective* format is recorded in `usage_records.up_format` and drives the mid-stream error-type passthrough check. Each candidate first acquires a slot on its upstream's concurrency semaphore (`internal/gateway/concurrency.go`, capacity = the upstream's `max_concurrent`, default 100, 0 = unlimited); a full candidate is skipped, all-full → 429 `rate_limit_error` (streams get it cleanly before headers flush). Errors are written in the *client's* format (`WriteError`/`mapErrorType` in `errors.go`).

Every request ends in `recordUsage` (via the async writer, so it never blocks the response). Upstream errors carry their status through as `upstream.UpstreamError` and the gateway maps status → the client format's error type.

**Config read cache** (`internal/store/cache.go`) — steps 1 and 3 read ext keys, upstream rows and alias binding chains through a process-local read-through cache (`CachedExtKey` / `CachedUpstreamByName` / `CachedAliasTargets`): first request queries the DB, every later request is served from memory, and hits return **copies** (the gateway shares the cache across goroutines). Each entry also carries a **fixed 1-hour TTL** (`configCacheTTL`): on expiry the entry is treated as a miss — re-query, re-store, reset the timer — so a missed invalidation (or an out-of-band DB edit) is stale for at most an hour instead of forever. A failed re-query keeps the old entry and lets the next request retry. Concurrent misses are **single-flighted**: only one goroutine per key actually queries (the rest wait on an in-flight flight and then take the leader's broadcast result — negatives included, so a burst of direct-route alias probes costs one query), so a TTL boundary or cold start doesn't turn into N queries; the leader reports its own DB error while waiters retry. The re-fill is **guarded twice**: it records the entry it saw before querying plus a per-namespace write **generation** that every write-path function bumps (even for no-op evictions and wholesale namespace resets, which leave no visible entry change), and only stores if both are unchanged, so a config write landing mid-query can't be overwritten by the older row the query returned. Token limits (step 4) are deliberately *not* cached — they aggregate `usage_records`, which is usage data, not config. Consistency is primarily write-time: every config write in `internal/store` (`Create/Update/Delete` for keys, upstreams, aliases) refreshes or evicts the affected entries right after the DB write succeeds, inside the same `writeSync` closure, so an admin change is visible on the very next request. Because all admin CRUD and config import go through those functions, no caller can forget to invalidate. Misses are never cached (otherwise arbitrary strings would grow the maps), alias candidates are stored *unfiltered by expiry* but only for the alias's **active profile** (switching profiles evicts, like any config write), their `expires_at` is evaluated at read time against the caller's `now` (unrelated to the entry TTL), and `TouchExtKey` intentionally does not invalidate (`last_used_at` drives nothing on the hot path).

### Streaming specifics (handler_openai.go)

- The response header is flushed before the upstream call completes; a 500ms ticker sends keep-alive pings (`: kp` for OpenAI, `ping` events for Anthropic) until the call returns.
- Anthropic clients abort if they receive a `content_block_delta` for an index that never had `content_block_start` — the gateway synthesizes missing `content_block_start` events for upstreams like DeepSeek that omit them.
- If the upstream answers a stream request with a non-stream JSON body (compat layers that ignore `stream: true`), the complete response is expanded back into IR stream events (`translate.ResponseStreamEvents`) and re-encoded as a **proper SSE stream** — writing the bare JSON into an `text/event-stream` response would be dropped line-by-line by strict SDKs, and the pre-2024 behaviour (nothing at all) left the client with an empty stream. `upstream.Client.Call` detects this by an explicit JSON `Content-Type` only, so upstreams that omit the header still get real streaming.
- If the upstream emits an in-band error event mid-stream (`event: error` for Anthropic, `response.failed` for Responses → IR `{Type:"error"}`), the gateway writes a client-format error frame (`writeStreamErrorFrame`), stops the stream, skips `Flush` (a failed stream must not be rewritten as a normal completion) and records the usage as `error`. None of the three stream encoders has an `error` branch, so without this the event is silently dropped.
- On stream end, `encoder.Flush()` emits trailing frames (e.g. Responses `response.completed`).

### DB layer

- **`db.Writer`** (`internal/db/writer.go`) serializes *all* DB writes through a single goroutine with a buffered channel (capacity 512). `DoAsync` is fire-and-forget (drops on full buffer / after `Stop`); `DoSync` blocks and returns `ErrWriterStopped` (mapped to HTTP 503) during shutdown. Usage records, key touches, and admin writes go through it; read queries hit the `*sql.DB` directly. This means no two goroutines write concurrently — mirror this for new writes.
- **Usage rollups** (`usage_daily_rollups`): `store.InsertUsage` writes `usage_records` and additive-upserts the `(day, model, upstream_id)` rollup row in one transaction (`db.UpsertAddSuffix`; `day` is a local `YYYY-MM-DD` text, records without an upstream use sentinel `0`), and startup migration `migrateUsageDailyRollup` backfills the table once when it is empty on an existing database. `store.UsageOverviewStats` and `UsageDailyStats` read only this rollup table — do not point them back at `usage_records`; any new writer of `usage_records` must maintain the rollup in the same transaction (go through `InsertUsage`). The rollup assumes `usage_records` is append-only (there are no update/delete paths); if retention/cleanup is ever added, it must adjust the rollup too.
- **Dialect abstraction — one schema, three renderers** (`internal/db/schema.go` + `internal/db/dialect.go`): the canonical schema is a single `[]Table` of `Column`/`Index` values; per-dialect renderers emit `CREATE TABLE` / `CREATE INDEX` / `ALTER TABLE ADD COLUMN`. **Adding a column means editing that one definition** — flag it `LateAdd: true` if it postdates the initial schema so old databases get the `ALTER` (the flag is the only registry; there is no second list to keep in sync). All declared indexes are likewise created on every dialect: partial-unique ones via `migratePartialUniqueIndexes`, plain ones via `migratePlainIndexes`, both rendered from the same declaration (SQLite/PG via `CREATE INDEX IF NOT EXISTS`; MySQL inlines them in `CREATE TABLE` on fresh DBs, and `migratePlainIndexesMySQL` backfills missing plain indexes on existing DBs). The old `migrationSQLite` / `migrationPG` / `sqliteSoftDeleteSpecs` trio and its "keep these in sync" warning are gone. SQLite gets `INTEGER PRIMARY KEY AUTOINCREMENT` + `DATETIME`, PG `BIGSERIAL` + `TIMESTAMP(0)`, MySQL `BIGINT AUTO_INCREMENT` + `DATETIME(0)`.
  Queries are written with `?` and passed through `db.Rebind(d, q)` which rewrites them to `$N` for PostgreSQL only (SQLite and MySQL use `?` natively); string literals and SQL comments are skipped. `db.DialectOf` infers the dialect from the driver — never store dialect as global state.
  Everything else dialect-specific is a named helper in `internal/db`, not a switch in business code: `InsertReturningID` / `InsertReturningIDTx` (MySQL has no `RETURNING`), `ConflictIgnoreSuffix` / `UpsertSuffix` / `UpsertAddSuffix` (MySQL has no `ON CONFLICT`; `UpsertAddSuffix` adds the new row's values to the existing ones via table-qualified `excluded`/`VALUES()`), `JSONPlaceholder`, `DayBucketExpr`, `ConcatExpr`, `CastTextExpr`, `QuoteIdent`, `IsUndefinedTable`, `ListTablesLike`, `NextShardID`, and the `Dialect.SupportsConversationArchive()` capability predicate.
  MySQL's biggest gap is **no partial indexes** — the "unique among active rows" scheme is lowered to a generated column plus a plain unique key (MySQL allows multiple NULLs, so soft-deleted rows stop occupying the slot). MySQL also needs **8.0.13+**: `BLOB`/`TEXT`/`JSON` columns reject a literal `DEFAULT ''` (error 1101) and only accept it wrapped as an expression (`DEFAULT ('')`), which is how the renderer keeps defaults identical across dialects. Read the `MySQL specifics` entry in `AGENTS.md` before touching any of this.
- Backend tests use in-memory SQLite via `t.TempDir()`; PG and MySQL behavior is covered in `pg_e2e_test.go` / `mysql_e2e_test.go`, both skipped unless `DB_TEST_PG_DSN` / `DB_TEST_MYSQL_DSN` is set. CI runs **both** a `mysql:8.0` and a `postgres:17` service (with the matching DSNs), so both e2e suites execute for real there.

### Auth — two independent schemes

- **Admin** (`internal/auth`): password login → HMAC-SHA256 session cookie `s` (24h expiry, path-scoped to `/api/admin`), sliding — re-issued with a fresh full TTL once less than half remains, so active sessions don't expire. Session secret is auto-generated and persisted to `ANY_LLM_SESSION_SECRET_FILE` (default `./.session-secret`) so sessions survive restarts.
- **Public gateway**: stateless ext keys, `sk-all-` + 32 base62 chars (legacy `all-sk-` keys still valid), stored in DB.

### Server wiring (cmd/any-llm/main.go)

One `http.ServeMux` serves three traffic classes: `/v1/*` (gateway), `/api/admin/*` (admin API wrapped in auth middleware), `/*` (embedded SPA, with `assets/` cached immutable, everything else no-cache). Graceful shutdown: 30s drain via `signal.NotifyContext`, no `WriteTimeout` because SSE streams are long-lived. `//go:embed all:web/dist` requires `cmd/any-llm/web/dist/` to exist at compile time — `npm run build` copies it there; CI stubs it.

### Frontend (web/)

Vue 3 + TypeScript + Naive UI + Vue Router (hash history) + Axios. **One shared view set** lives in `src/views/` (8 pages + `Layout.vue` + `Login.vue`) on a single route tree in `router.ts` (`/`; the old `/glass/*` liquid-glass suite was merged away and now redirects to the matching page). `src/themes/theme.ts` is the single naive override builder. Shared UI lives in `src/components/` (`PageHeader`, `EmptyState`, `SideNav`, `StatCard`, `ThemePicker`); design tokens and shared classes (`.chip` / `.status` / `.quota` / `.seg` / `.chart-tip` / `.empty-hint`) are in `style.css`. Business logic shared across pages goes into `src/composables/` and `src/utils/` (e.g. `utils/range.ts` date-range shortcuts, `utils/bill.ts` money/bucket formatting). `src/api/` has typed API modules with a shared axios instance whose response interceptor redirects to login on 401. Imports use the `@/` alias for `src/`. Vite dev server proxies `/api`, `/v1` and `/health` to `localhost:6718`.

**界面主题**（`src/composables/useTheme.ts`）：单一维度，共五套主题（注册表 `src/utils/themes.ts`）——深色 / 浅色（默认蓝两档）+ 初号机 / 明日香 / 凌波丽（EVA 机体色，暗色皮肤）。每个主题登记一整套基础色（表面 / 描边 / 文字 / 强调 / 语义 / 8 色图表色板），naive-ui 的色族与组件颜色由 `src/themes/theme.ts` 从同一份基础色派生——注册表是唯一来源。解析优先级旧版 EVA `any-llm-accent`（迁移成同名主题后删除，且优先于旧明暗）> localStorage `any-llm-theme` > `prefers-color-scheme` > 暗色；主题挂在 `<html data-theme="dark|light|eva-01|eva-02|eva-00">` 上，`style.css` 的 `:root` 是深色默认值，浅色靠 `:root[data-theme='light']`、机体主题靠 `:root[data-theme='eva-XX']` 整块覆盖；`App.vue` 按 `mode` 在 naive-ui 的 `darkTheme` / `lightTheme` 之间切换，主题覆盖统一来自 `src/themes/theme.ts` 的 `themeOverrides(theme)`。`index.html` 有一段等价的内联脚本负责首帧前预置 `data-theme` 防闪屏，改解析顺序要同步改它。切换入口是 `src/components/ThemePicker.vue`（侧栏底部弹出主题列表，半色色样 + 名称 + 副标题；登录页为带名称的主题胶囊按钮，二者共用 `useTheme().setTheme`）。视觉语言是「中性克制下的清晰层次」：中性灰阶承担界面，彩色只出现在强调色 / 语义色 / 图表三处；层级靠表面明度台阶（`--bg` / `--bg-elevated` / `--bg-subtle`）与 1px 描边，卡片用 `--card-shadow` 微质感（暗色内高光、浅色轻投影），重阴影只留给浮层；弱文字 `--text-4` 在卡片底上亦满足 4.5:1；机体主题只保留配色与表面染色，蜂窝纹理 / 警示条纹 / 光晕 / 渐变文字等装饰已全部去掉。注意 watcher 用 `flush: 'sync'`，且只有用户主动选择才写 localStorage（否则系统偏好会被固化）。

## Gotchas

- **The upstream call for streams runs in a goroutine while keep-alives are written** — the first-phase loop in `handleStream` waits for the call result *or* client disconnect; the client context drives cancellation of the upstream call.
- **Responses-format sessions** (`gateway/session.go`): `previous_response_id` threads conversation history stored in the `response_sessions` table (24h idle TTL). The response `id` returned to the client must equal the session key, or continuation fails with 400 — non-stream Responses responses get their ID re-stamped (`result.Response.ID = sess.respID`).
- Client request headers (except hop-by-hop and auth ones) are forwarded verbatim to the upstream (`upstream.copyForwardableHeaders`) — e.g. `anthropic-beta` or trace headers.
- Always injects `stream_options: {include_usage: true}` into OpenAI upstream requests; never use `CURRENT_TIMESTAMP` in SQLite comparisons where sub-second precision matters (see the comment in `session.go Put`).
- **Timestamps are server-local everywhere**: write `time.Now()` (never `.UTC()`); PG `TIMESTAMP(0)` columns store the bare local wall clock and `OpenPG`'s custom `timestamp` codec (`internal/db/pgtime.go`) relabels scans from UTC back to `time.Local`, so JSON emits the local offset. SQLite stores RFC3339-with-offset text and needs no help. MySQL uses `DATETIME(0)` with DSN `parseTime=true&loc=Local`, so the driver reads/writes the local wall clock directly — no codec needed. `response_sessions.messages` must be `LONGTEXT` on MySQL (its `TEXT` caps at 64 KiB, and that column holds the whole accumulated session history).
- No rate-limiting middleware and no CORS middleware — the only traffic shaping is the per-upstream concurrency cap above.
- **Config read cache is process-local** — it is refreshed by writes going through `internal/store` *and* by a fixed 1-hour TTL per entry (`configCacheTTL`), so an out-of-band DB edit (raw SQL, or several processes sharing one database) goes stale for at most an hour before the next read re-queries. There is no env var to disable it. Adding a config write? Put it in `internal/store` next to its siblings and invalidate there — not in `adminapi`.
