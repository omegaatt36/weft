# Weft

A native desktop Markdown editor inspired by Obsidian, built entirely in Go with **Wails v3.2.0** and **FluidUI** (GPU-rendered, no embedded web view). Designed with a local-first client/server architecture for optional 3-way synchronization and server-side backup snapshots.

## Features

- **3-Pane Obsidian Workspace**: resizable file tree (folders, filter, search, `#tags`), editor/preview/graph center pane, and right inspector (outline, backlinks, outgoing links, metadata).
- **Obsidian-Style Markdown**: YAML frontmatter parsing, `[[WikiLinks]]`, `[[Target|Alias]]`, inline `#tags`, live split preview, automatic creation of missing wiki-linked notes, and an interactive force-directed link graph.
- **Command Palette & Shortcuts**: `Cmd/Ctrl+K` (Command Palette), `Cmd/Ctrl+S` (Save), `Cmd/Ctrl+E` (Split View), `Cmd/Ctrl+G` (Graph View), `Cmd/Ctrl+\` (Toggle Sidebar).
- **Local-First Client/Server Sync & Backups**:
  - Plain `.md` files stored on disk; hidden directories (e.g., `.weft/`) store sync baseline hashes without cluttering notes.
  - 3-way hash-based sync with optimistic locking (`expected_hash`). Divergent edits preserve local notes and save the remote version as `*.conflict-<timestamp>.md`.
  - Server-side immutable backup snapshots via `weft-server`.
- **Roadmap**: ACP integration to invoke local AI agents and external/local models directly against your vault.

## Architecture

Dependencies point strictly inward following pragmatic clean architecture:

```
internal/domain                  # Pure types, path validation, Markdown parser (stdlib only)
internal/transport/syncapi       # Shared v1 JSON wire DTOs
internal/service/vault           # Vault CRUD, wiki-links, search, tags, backlinks, graph
internal/service/sync            # 3-way client sync and remote backup orchestration
internal/service/backup          # Server-side vault sync and snapshot orchestration
internal/repository/localfs      # Atomic local Markdown store & .weft/sync-state.json
internal/repository/remote       # HTTP client for /api/v1
internal/repository/serverfs     # Concurrency-safe server note & snapshot store
internal/handler/httpapi         # /api/v1 HTTP router, auth, body limit, error mapping
internal/ui                      # FluidUI desktop workspace, dialogs, and reactive state
cmd/weft                         # Desktop entrypoint (Wails v3 + FluidUI)
cmd/weft-server                  # Backup & sync HTTP server entrypoint
```

## Quick Start

### Desktop App

```sh
go run ./cmd/weft
# Optional flags (or env vars WEFT_VAULT, WEFT_CONFIG):
go run ./cmd/weft --vault ./my-vault --config ./config.json
```

### Sync & Backup Server

```sh
go run ./cmd/weft-server --addr :8080 --data ./data/weft-server --token my-secret
# Or provide settings via environment variables (WEFT_SERVER_ADDR, WEFT_SERVER_DATA, WEFT_SERVER_TOKEN):
WEFT_SERVER_TOKEN=my-secret go run ./cmd/weft-server
```

Then open **Sync & Backup Settings** inside Weft, enter `http://127.0.0.1:8080`, Vault ID, and Bearer Token, and click **Save & Test**.

## HTTP API (`/api/v1`)

| Method | Path | Description |
| --- | --- | --- |
| `GET` | `/api/v1/health` | Health check (unauthenticated) |
| `GET` | `/api/v1/vaults/{vault}/manifest` | List all note paths and SHA-256 hashes |
| `GET` | `/api/v1/vaults/{vault}/notes/{path...}` | Read a note |
| `PUT` | `/api/v1/vaults/{vault}/notes/{path...}` | Write a note (`expected_hash` optimistic lock) |
| `DELETE` | `/api/v1/vaults/{vault}/notes/{path...}` | Delete a note |
| `POST` | `/api/v1/vaults/{vault}/backups` | Create a point-in-time snapshot |
| `GET` | `/api/v1/vaults/{vault}/backups` | List snapshots newest first |

## Verification

```sh
go vet ./...
go test -race -count=1 ./...
go build -o bin/weft ./cmd/weft
go build -o bin/weft-server ./cmd/weft-server
```
