# kanbanmd

Portable single-binary markdown-backed kanban board with multi-board support. Run `kanbanmd` to open the global hub at `~/.config/kanbanmd/`, or `kanbanmd .` for a project-local `.kanbanmd/` — serves a web UI at `localhost:7777`. Switch between named boards from the web UI or CLI. `kanbanmd .` stays single-board. 

## Quickstart

```sh
go mod tidy          # fetch deps (fsnotify)
go build -o kanbanmd .
./kanbanmd           # hub mode: opens current board from ~/.config/kanbanmd/
./kanbanmd .         # project-local board at ./.kanbanmd/
./kanbanmd --no-open # serve only, for SSH/remote
kanbanmd board list           # list all boards (hub mode only)
kanbanmd board create work    # create and switch to a new board
kanbanmd board switch personal # switch to an existing board
go test ./...        # run tests (when added)
go vet ./...         # static checks
```

Cross-compile with `GOOS=... GOARCH=... go build -o dist/kanbanmd-<target> .`

## Architecture

- `main.go` — CLI flags (`--port`, `--dir`, `--no-open`), positional arg (board path, defaults to XDG), board subcommands (`board list/create/switch/rename/delete`), port fallback, browser open, graceful shutdown.
- `internal/hub/` — multi-board hub: `master-board.md` parse/serialize, board CRUD, board switching.
- `internal/store/` — on-disk state.
  - `id.go` — 6-char Crockford base32 IDs, slug normalization, card filename parse/compose.
  - `card.go` — YAML frontmatter + markdown body parser/serializer; checklist/progress computation from `- [ ]`/`- [x]` items.
  - `board.go` — `board.md` parser/serializer (`##` column headings + `- [title](cards/<id>-<slug>.md)` links).
  - `store.go` — thread-safe `Store` with atomic writes (temp+rename), first-run seeding, reload-from-disk, CRUD for cards/columns. Exports `WriteAtomic` for use by the hub package.
- `internal/watcher/` — `fsnotify`-backed debounced reloads; pub/sub for SSE subscribers; `Retarget()` serializes via mutex, waits for old goroutine (stops pending timers) before starting new one; supports callbacks for hub-aware change routing.
- `internal/server/` — HTTP handlers.
  - `GET /api/board`, `POST /api/card`, `GET|PUT|DELETE /api/card/:id`
  - `POST /api/column`, `PUT|DELETE /api/column/:name`, `PUT /api/layout`
  - `POST /api/attachment` (image upload allowlist, max 10 MB), `GET /attachments/:name`
  - `GET /api/events` (SSE)
  - `/` serves embedded `web/assets/*` via `//go:embed`.
- `web/assets/` — `index.html`, `style.css`, `app.js`. Self-contained, no CDN. Tiny hand-rolled markdown renderer in `app.js` (headings, lists, task items, code, blockquote, inline emphasis, links).

Data flow for a UI edit: `app.js` → `PUT /api/card/:id` → `store.UpdateCard` (atomic write + rename if title changed + rewrite `board.md`) → `watcher.NotifyChange()` → SSE `reload` to all clients (ignored by the originating client via `state.selfChange` flag).

Data flow for an external edit: user saves a card file → `fsnotify` event → 150ms debounce → `store.Reload()` → SSE `reload` → clients refetch `/api/board`.

## On-disk format

In hub mode (`kanbanmd` with no args), boards live under a shared directory:

```
~/.config/kanbanmd/              # hub directory
├── master-board.md              # board index with ← on the current board
└── boards/
    ├── default/                 # starter board (created on first run)
    │   ├── board.md             # `# Board` + `## Column` + `- [title](cards/<id>-<slug>.md)` lines
    │   ├── cards/
    │   │   └── A1B2C3-slug.md   # YAML frontmatter + markdown body
    │   └── attachments/
    │       └── A1B2C3.png       # uploaded image, served at /attachments/<name>
    └── work/
        ├── board.md
        ├── cards/
        └── attachments/

.kanbanmd/                       # project-local (via `kanbanmd .` or `kanbanmd <dir>`)
├── board.md
├── cards/
└── attachments/
```

`master-board.md` follows the same markdown-list pattern as `board.md`:

```markdown
# Boards

- [Default](boards/default/board.md)
- [Work](boards/work/board.md) ←
- [Personal](boards/personal/board.md)
```

Moving the `←` marker manually (via editor) changes the active board on next server start.

- Card ID = 6-char Crockford base32 (alphabet: `0123456789ABCDEFGHJKMNPQRSTVWXYZ`). Immutable for card lifetime.
- Filename slug is regenerated on title change; file is renamed and `board.md` links updated atomically.
- Checklists live as task-list items in the card body (`- [ ] foo`). No frontmatter duplication.
- Uploaded images live in `attachments/` as `<ID>.<ext>` and are referenced from card bodies as `![alt](attachments/<ID>.<ext>)`. Uploads accept only an allowlist of image media types (png, jpeg, gif, webp, svg+xml, avif, x-icon, bmp), max 10 MB.
- Deleting a card or column extracts those references from the deleted bodies first; afterwards any attachment no longer referenced by a remaining card (checked in memory AND on disk under `cards/`) is removed. Cleanup failures never fail the delete.
- On every board load (`Open` and watcher reloads) an orphan sweep also removes `attachments/<ID>.<ext>` files no card references, using the same conservative check (in memory AND on disk; unreadable card files keep everything). Files not matching the `<ID>.<ext>` pattern are left alone, and files modified within the last 60 seconds are spared — an upload can land before the card body that references it. Sweep failures never fail the reload.

## Conventions

- Go 1.22+, stdlib-only except `github.com/fsnotify/fsnotify`.
- All disk writes go through `store.WriteAtomic` (temp + rename; exported so hub package uses it too).
- Temp files use `.tmp-*` prefix; watcher filters them out to avoid reload storms.
- Errors bubble up as HTTP 400 with a plain-text body. No structured error codes.
- JS avoids frameworks; uses a tiny `h()` helper for DOM creation. No build step.

## Gotchas

- **Concurrency model:** `Hub` uses `sync.RWMutex` for `boards`/`current`/`store` (accessors read-lock, mutations write-lock). `Server` uses `sync.RWMutex` for the `store` pointer (handlers snapshot it under RLock, board switches use Lock). `Watcher.Retarget` serializes via `retargetMu`, waits for the old event loop to exit and stops pending timers before starting a new one.
- The `selfChange` flag in `app.js` skips reload-after-own-write. If we add multi-tab support later, this will need revisiting (other tabs won't refresh on our writes).
- `store.ProgressTotal` counts task items anywhere in the body, including nested subtasks, so displayed `X/Y` rolls up children.
- The hand-rolled markdown renderer is intentionally minimal; for richer output (tables, footnotes) we'd vendor `marked` or similar.
- `.agents/types/` files are Codebuff-managed type defs — don't hand-edit.
- Board rename renames the board directory on disk. If you rename the current board, the server re-opens the store and retargets the watcher to the new path.
- External edits to `master-board.md` (e.g., moving `←`) take effect on next server start. The watcher ignores them during a running session.
- Board operations (create/switch/delete) are only available in hub mode. Project-local mode (`kanbanmd .`) has no hub and shows a single board.
- Board directories use `store.Slug()` naming (lowercase ASCII, hyphens, max 50 chars) — same slugification as card filenames.

