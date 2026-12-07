# AGENTS.md — kanbanmd

Single-binary Go kanban board with embedded web UI. ~1200 lines total, no external runtime deps.

## Commands

```sh
go build -o kanbanmd .       # build binary
go test ./...                # run tests
go vet ./...                 # static analysis
go build ./...               # compile check without producing binary
```

## Architecture

```
main.go                       CLI flags, port fallback, graceful shutdown
internal/store/               on-disk state (board.md + cards/*.md)
  id.go                       6-char Crockford base32 IDs, slug generation
  card.go                     YAML frontmatter + markdown body parser/serializer
  card_test.go                round-trip tests for YAML quoting/escaping
  board.go                    board.md parser/serializer
  store.go                    thread-safe Store, atomic writes, CRUD
  attachment.go               attachment save/delete + reference scanning
internal/watcher/             fsnotify watcher with 150ms debounce
internal/server/              HTTP API + SSE + embedded file server
web/web.go                    //go:embed for web/assets/*
web/assets/                   index.html, style.css, app.js (no build step)
```

`knowledge.md` in the repo root has a deeper architecture doc — read it for data flow and gotchas.

## Key conventions

- **stdlib-only** except `github.com/fsnotify/fsnotify`. Don't add frameworks.
- **All disk writes use `writeAtomic`** (temp file + rename). Never write directly to target paths.
- **Temp files use `.tmp-*` prefix** — the watcher filters them to avoid reload storms.
- **Card IDs are immutable** for the card's lifetime. Slugs change on title rename; the file is renamed and board.md is rewritten atomically.
- **No build step for JS.** `app.js` is hand-rolled vanilla JS with a tiny `h()` helper. No bundler, no npm.
- **No structured error codes.** HTTP errors are plain-text 400 bodies.
- **API routes** use `http.HandleFunc` with manual method dispatch (no router library).

## API endpoints

```
GET    /api/board                full board snapshot
POST   /api/card                 create card (JSON: column, title)
GET    /api/card/:id             get card
PUT    /api/card/:id             update card (JSON: title?, priority?, body?)
DELETE /api/card/:id             delete card
POST   /api/column               add column
PUT    /api/column/:name         rename column
DELETE /api/column/:name         delete column + its cards
PUT    /api/layout               replace full column layout
POST   /api/attachment           upload image (raw body; Content-Type must be on the allowlist: png, jpeg, gif, webp, svg+xml, avif, x-icon, bmp; max 10 MB)
GET    /attachments/:name        serve attachment file (<ID>.<ext>), with nosniff + restrictive CSP headers
GET    /api/events               SSE stream (events: hello, reload)
```

Card IDs in URLs are uppercased by the server (`strings.ToUpper`).

## On-disk format

- `board.md`: `# Title` → `## Column` → `- [Card Title](cards/<ID>-<slug>.md)`
- Card files: `cards/<6-char-ID>-<slug>.md` with YAML frontmatter (`title`, `priority`, `created`, `updated`) + markdown body
- Checklists: `- [ ]` / `- [x]` task items in body (no frontmatter duplication)
- Attachments: `attachments/<6-char-ID>.<ext>` uploaded images, referenced from card bodies as `![alt](attachments/<ID>.<ext>)`; deleting the last card/column referencing one removes the file, and orphaned attachments are swept on board load (files not matching the `<ID>.<ext>` pattern are never touched; files modified within the last 60s are spared)
- Orphaned cards (not referenced in board.md) are auto-placed in the first column on reload

## Testing notes

Tests exist in `internal/store/card_test.go` covering YAML round-trip for special characters (newlines, quotes, backslashes, colons, hashes, YAML keywords, numeric prefixes).

When writing more tests:
- Store logic is testable without a running server — use `store.Open` with a temp dir
- The watcher filters `.tmp-*` files — test that atomic writes don't trigger double reloads
- Card parser handles missing frontmatter gracefully (title falls back to first body line)
