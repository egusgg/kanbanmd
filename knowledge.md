# kanbanmd

Portable single-binary markdown-backed kanban board. Run `kanbanmd` to open a global board at `~/.config/kanbanmd/`, or `kanbanmd .` for a project-local `.kanbanmd/` — serves a web UI at `localhost:7777`.

## Quickstart

```sh
go mod tidy          # fetch deps (fsnotify)
go build -o kanbanmd .
./kanbanmd           # global board at ~/.config/kanbanmd/
./kanbanmd .         # project-local board at ./.kanbanmd/
./kanbanmd --no-open # serve only, for SSH/remote
go test ./...        # run tests (when added)
go vet ./...         # static checks
```

Cross-compile with `GOOS=... GOARCH=... go build -o dist/kanbanmd-<target> .`

## Architecture

- `main.go` — CLI flags (`--port`, `--dir`, `--no-open`), positional arg (board path, defaults to XDG), port fallback, browser open, graceful shutdown.
- `internal/store/` — on-disk state.
  - `id.go` — 6-char Crockford base32 IDs, slug normalization, card filename parse/compose.
  - `card.go` — YAML frontmatter + markdown body parser/serializer; checklist/progress computation from `- [ ]`/`- [x]` items.
  - `board.go` — `board.md` parser/serializer (`##` column headings + `- [title](cards/<id>-<slug>.md)` links).
  - `store.go` — thread-safe `Store` with atomic writes (temp+rename), first-run seeding, reload-from-disk, CRUD for cards/columns.
- `internal/watcher/` — `fsnotify`-backed debounced reloads; pub/sub for SSE subscribers.
- `internal/server/` — HTTP handlers.
  - `GET /api/board`, `POST /api/card`, `GET|PUT|DELETE /api/card/:id`
  - `POST /api/column`, `PUT|DELETE /api/column/:name`, `PUT /api/layout`
  - `GET /api/events` (SSE)
  - `/` serves embedded `web/assets/*` via `//go:embed`.
- `web/assets/` — `index.html`, `style.css`, `app.js`. Self-contained, no CDN. Tiny hand-rolled markdown renderer in `app.js` (headings, lists, task items, code, blockquote, inline emphasis, links).

Data flow for a UI edit: `app.js` → `PUT /api/card/:id` → `store.UpdateCard` (atomic write + rename if title changed + rewrite `board.md`) → `watcher.NotifyChange()` → SSE `reload` to all clients (ignored by the originating client via `state.selfChange` flag).

Data flow for an external edit: user saves a card file → `fsnotify` event → 150ms debounce → `store.Reload()` → SSE `reload` → clients refetch `/api/board`.

## On-disk format

Board can live in a global XDG directory or project-local `.kanbanmd/`:

```
~/.config/kanbanmd/          # global default (XDG-aware)
├── board.md                 # `# Board` + `## Column` + `- [title](cards/<id>-<slug>.md)` lines
└── cards/
    └── A1B2C3-slug.md       # YAML frontmatter (title, priority, created, updated) + markdown body

.kanbanmd/                   # project-local (via `kanbanmd .` or `kanbanmd <dir>`)
├── board.md
└── cards/
```

- Card ID = 6-char Crockford base32 (alphabet: `0123456789ABCDEFGHJKMNPQRSTVWXYZ`). Immutable for card lifetime.
- Filename slug is regenerated on title change; file is renamed and `board.md` links updated atomically.
- Checklists live as task-list items in the card body (`- [ ] foo`). No frontmatter duplication.

## Conventions

- Go 1.22+, stdlib-only except `github.com/fsnotify/fsnotify`.
- All disk writes go through `store.writeAtomic` (temp + rename).
- Temp files use `.tmp-*` prefix; watcher filters them out to avoid reload storms.
- Errors bubble up as HTTP 400 with a plain-text body. No structured error codes.
- JS avoids frameworks; uses a tiny `h()` helper for DOM creation. No build step.

## Gotchas

- The `selfChange` flag in `app.js` skips reload-after-own-write. If we add multi-tab support later, this will need revisiting (other tabs won't refresh on our writes).
- `store.ProgressTotal` counts task items anywhere in the body, including nested subtasks, so displayed `X/Y` rolls up children.
- The hand-rolled markdown renderer is intentionally minimal; for richer output (tables, footnotes) we'd vendor `marked` or similar.
- `.agents/types/` files are Codebuff-managed type defs — don't hand-edit.

## Scope (v1)

No auth, no multi-board, no attachments, no full-text search. Global board by default (`~/.config/kanbanmd/`), project-local via positional arg. Single board per directory, localhost only.
