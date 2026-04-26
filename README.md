# kanbanmd

A portable, single-binary kanban board backed by plain markdown files. Run it and it serves a live-syncing web UI at `localhost:7777`, reading and writing cards from a default global directory (`~/.config/kanbanmd/`) or a project-local `.kanbanmd/`.

- **Single binary.** No runtime dependencies. Drop the binary anywhere.
- **Plain markdown on disk.** Edit your board in any text editor, or commit it to git. The UI picks up external changes live.
- **Self-contained UI.** HTML/CSS/JS embedded at compile time. Works offline.

## Install

### From source

```sh
git clone <your-repo>
cd kanbanmd
go build -o kanbanmd .
```

Move the produced `kanbanmd` binary anywhere on your `PATH`.

### Cross-compile

```sh
GOOS=linux   GOARCH=amd64 go build -o dist/kanbanmd-linux-amd64 .
GOOS=darwin  GOARCH=arm64 go build -o dist/kanbanmd-darwin-arm64 .
GOOS=windows GOARCH=amd64 go build -o dist/kanbanmd-windows-amd64.exe .
```

## Usage

```sh
kanbanmd                # hub mode: opens current board from ~/.config/kanbanmd/
kanbanmd .              # creates/finds .kanbanmd/ in current project
kanbanmd some-project/  # creates/finds .kanbanmd/ inside some-project/
```

On first run, `kanbanmd` creates the board directory with a starter board and opens your browser to `http://127.0.0.1:7777`.

### Board subcommands (hub mode)

Manage multiple named boards from the terminal:

```sh
kanbanmd board list              # list all boards
kanbanmd board create work       # create a new board, switch to it
kanbanmd board switch work       # switch to an existing board
kanbanmd board rename work jobs  # rename a board
kanbanmd board delete personal   # delete a board and all its cards
```

Or switch boards from the web UI using the board picker in the top-right corner.

### Flags

| Flag         | Default | Description                                             |
| ------------ | ------- | ------------------------------------------------------- |
| `--port`     | `7777`  | Starting port; falls back to next free.                 |
| `--dir`      | `""`    | Explicit board directory (overrides positional arg).    |
| `--no-open`  | `false` | Don't auto-open the browser (useful on SSH).            |

## On-disk layout

The board can live in a global XDG directory (with multiple named boards) or inside any project:

```
~/.config/kanbanmd/              # global hub (XDG-aware)
├── master-board.md              # board index with ← on the current board
└── boards/
    ├── default/                 # starter board (created on first run)
    │   ├── board.md
    │   └── cards/
    └── work/
        ├── board.md
        └── cards/

your-project/.kanbanmd/          # project-local (via `kanbanmd .`)
├── board.md
└── cards/
```

### `master-board.md`

Lists all boards and marks the active one with `←` — hand-editable like `board.md`:

```markdown
# Boards

- [Default](boards/default/board.md)
- [Work](boards/work/board.md) ←
- [Personal](boards/personal/board.md)
```

### `board.md`

Columns are `## headings`; cards are ordered markdown links:

```markdown
# Board

## Todo
- [Welcome to kanbanmd](cards/A1B2C3-welcome-to-kanbanmd.md)
- [Hand-edit board.md](cards/X9Y8Z7-hand-edit-board-md.md)

## Doing

## Done
```

Reorder lines, move a line between columns, or delete one — the UI reflects your edit within ~150ms.

### Card files

Each card is `<id>-<slug>.md` where `<id>` is a stable 6-char Crockford base32 identifier. Slugs derive from titles; the id never changes even if you rename the card.

```markdown
---
title: Welcome to kanbanmd
priority: medium
created: 2024-11-01T10:00:00Z
updated: 2024-11-01T10:00:00Z
---

Edit this card, drag it between columns, or delete it.

### Getting started
- [x] Open the app
- [ ] Create your first card
- [ ] Try editing board.md in your text editor — changes sync live
```

Checklists are ordinary GitHub-flavored task items (`- [ ]` / `- [x]`). Toggling them in the UI does a minimal rewrite of the markdown.

## Two-way sync

Edits in the UI write back to markdown. Edits in your text editor are picked up via `fsnotify` and pushed to the browser over Server-Sent Events. The sync indicator in the top bar shows `live` / `saving` / `external change`.

## Scope

v1 is intentionally tight: no auth, no multi-board, no attachments, no full-text search. One board per directory, global board by default, project-local via positional argument. Meant for personal use on `localhost`.
