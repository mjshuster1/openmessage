# OpenMessage

OpenMessage is a local-first messaging workspace for Google Messages, WhatsApp, and Signal. Use it from the native macOS app, the localhost web UI, or any MCP-compatible client.

Built on [mautrix/gmessages](https://github.com/mautrix/gmessages) (libgm) for the Google Messages protocol and [mcp-go](https://github.com/mark3labs/mcp-go) for the MCP server.

## About this fork

`mjshuster1/openmessage` is a personal fork of
[MaxGhenis/openmessage](https://github.com/MaxGhenis/openmessage), based on
upstream commit `a455f63`. Sync by hand before each phase (GitHub "Sync fork",
or `git fetch upstream && git rebase upstream/main`). A weekly routine flags upstream changes worth taking; see
[`cloud/UPSTREAM-WATCH.md`](cloud/UPSTREAM-WATCH.md).

It adds a spam rules watcher, kept in new files so upstream merges stay small:

- `internal/spamwatch/`: checks each fresh incoming SMS/RCS text from a number
  that is not in the phone's contacts against spam phrases and an optional
  rules file, and logs every match. Group texts and short codes are logged
  and tagged. It never deletes a message and never acts on a saved contact.
- Blocking is **off by default**. `"mode": "block"` in the rules file turns on
  automatic block-and-report for 1:1 threads only: never group threads, not
  short codes unless `"block_short_codes": true`, at most 25 a day (change
  with `"max_blocks_per_day"`). `"no_report": true` blocks without reporting.
  The block runs off the libgm event goroutine, which also delivers Google's
  reply.
- `internal/app/spam_block.go`: the block / block-and-report / unblock call
  (libgm `UpdateConversation`, request shaped like mautrix-gmessages'
  `HandleMatrixBlockUser`).
- `openmessage spam-report [--days N]` prints what was logged or blocked.
- `openmessage spam-block <conversation_id> [--no-report] [--unblock]` blocks
  or unblocks one thread by hand through the running app (local endpoint
  `POST /api/spam/block`; needs the control token as a Bearer header, a
  loopback client and no browser Origin).
- `serve --mcp-read-only` keeps only the MCP tools that read
  (`internal/tools/readonly.go`, an allowlist, so tools upstream adds later
  stay off until reviewed). Texts are untrusted input; without send tools a
  malicious text cannot make an agent send anything.
- `cloud/worker/`: a Cloudflare Worker so claude.ai can reach `/mcp` on the
  Mac through a Cloudflare Tunnel and Workers VPC (no public hostname), with Google sign-in for one account and a
  second read-only filter. Its tool list, `cloud/worker/readonly-tools.json`,
  is checked against the Go list by `internal/tools/readonly_test.go`.
  Deployed 2026-11-02 at `openmessage-connector.mjshuster1.workers.dev`; see `cloud/worker/README.md`.
- `openmessage spam-scan [--days N] [--block] [--max N]` checks stored
  history against the same rules through the running app (local endpoint
  `POST /api/spam/scan`, same guards as spam-block) and lists matching
  threads; `--block` block-and-reports the blockable ones, one at a time,
  25 per run by default.
- `scripts/mac-autorun/`: `install.sh` runs `serve --web --mcp-sse
  --mcp-read-only` as a user launchd agent (starts at login, restarts on
  crash) and adds a second agent that runs `update.sh` every 30 minutes:
  fast-forward to this fork's `main`, build, run the spamwatch and tools
  tests, then restart. On failure the running binary stays. Upstream is never
  pulled. Stop it with `uninstall.sh`, or restart by hand with
  `launchctl kickstart -k gui/$(id -u)/com.mjshuster.openmessage.serve`.
  Logs: `~/Library/Logs/openmessage/`. The agents need a logged-in user, so
  after a reboot nothing runs until login (automatic login needs FileVault off).
- `cloud/vm/`: setup scripts and steps for running OpenMessage on a Google
  Cloud e2-micro instead of the Mac, behind the same Worker (phase 1 test:
  72 hours with no Mac and no browser).
- Upstream files touched: `cmd/serve.go` (hook, blocker, endpoint, the
  `--mcp-read-only` flag), `main.go` (three commands, help lines),
  `.gitignore` and `.vercelignore`. New files in upstream packages:
  `internal/app/spam_block.go`, `internal/tools/readonly.go`.

Data files live in the data dir (`~/.local/share/openmessage` by default) and
never in this repository, because they hold phone numbers and message text:

- `spam-rules.json` (optional), for example
  `{"phrases": ["candidate name"], "numbers": ["5551234567"], "mode": "log"}`.
  Phrases match case-insensitively; numbers match on their last 10 digits.
  Edits are picked up without a restart.
- `spam-watch.jsonl`: one JSON line per match or block action.

## What it does

- **Google Messages for Mac** — pair your Android phone and read/send SMS + RCS locally
- **Live WhatsApp support** — link WhatsApp as a live companion device on your machine
- **Live Signal support** — link Signal locally and keep its threads in the same inbox
- **One local inbox** — search, route-aware threads, favorites, media, reactions, drafts, scheduled sends, and grouped contacts
- **Rich compose** — text, media, GIFs, drag/drop attachments, link previews, replies, forwards, and browser-side queued sends while a route reconnects
- **macOS app + PWA web UI** — native wrapper with notifications and contact photos, plus an installable localhost UI
- **MCP-ready** — expose the same local inbox to Claude Code and other MCP clients over stdio, Streamable HTTP, or SSE

## Quick start

### Prerequisites

- **Go 1.26+** ([install](https://go.dev/dl/))
- **Google Messages** on your Android phone

### 1. Clone and build

```bash
git clone https://github.com/mjshuster1/openmessage.git
cd openmessage
go build -o openmessage .
```

### 2. Pair with your phone

OpenMessage uses **Google Account pairing with emoji confirmation**. QR setup is no longer supported: [Google documents that QR pairing is unavailable in the US](https://support.google.com/messages/answer/9077245?co=GENIE.Platform%3DDesktop&hl=en), and the [upstream transport retired QR login](https://github.com/mautrix/gmessages/releases/tag/v0.2605.0).

On your phone, open **Google Messages > Account menu > Device pairing** and sign in to your Google Account. On your computer, open [Messages for web](https://messages.google.com/web) and sign in to the same account.

For the CLI on any platform:

1. In the browser's developer tools, open **Network**, select a request to `messages.google.com` with a `Cookie` request header, and copy that header's value (or **Copy as cURL** if it includes a `Cookie` header).
2. Run:
   ```bash
   ./openmessage pair --google
   ```
3. Paste the cookies, then send end-of-input: **Ctrl-D** on macOS/Linux, or **Ctrl-Z then Enter** on Windows. Tap the matching emoji in Google Messages on your phone when prompted.

The CLI also accepts a JSON object of cookie names and values through stdin or `--google-file path`. Treat this input as a credential; keep it local. The session saves to `~/.local/share/openmessage/session.json` by default, or `OPENMESSAGES_DATA_DIR` when set.

On **macOS**, you can instead read cookies from a signed-in Chrome profile:

```bash
./openmessage pair --google-chrome             # Default profile
./openmessage pair --google-chrome "Profile 1" # Another profile
```

The native macOS app offers Google sign-in and an advanced cookie-paste method. If embedded sign-in fails, use the advanced method. Running bare `openmessage pair` prints account-pairing instructions before opening a connection or changing a session.

### 3. Start the server

```bash
./openmessage serve
```

This starts the **Web UI** at [http://127.0.0.1:7007](http://127.0.0.1:7007). A bare `serve` is web-only.

MCP transports require an explicit opt-in:

- `./openmessage serve --mcp-sse` starts MCP Streamable HTTP and SSE without the web UI.
- `./openmessage serve --web --mcp-sse` starts the web UI and both HTTP MCP endpoints.
- `./openmessage serve --mcp-stdio` starts MCP over stdio for pipe-based clients.

#### The control token

The server can answer `/api/*` and `/mcp*` only to requests that carry its control token, and refuse everything else with `401`. That stops another program, or a web page you visit, from reading or sending your messages through it. The token is a random value the server writes to `control.token` in its data directory (readable only by you) on first start. On this fork the refusal is off by default: a request without the token is served and logged, until you start the server with `OPENMESSAGES_CONTROL_AUTH=enforce`.

- **Web UI:** `serve` prints a single-use link (`…/auth/bootstrap?t=…`) when it starts. Open it once and the browser keeps a cookie. A browser without the cookie shows a form where you can paste the contents of `control.token` instead.
- **macOS app:** handles the token itself.
- **CLI and stdio MCP:** find the token in `OPENMESSAGES_DATA_DIR`, the macOS app's data directory or `~/.local/share/openmessage`, whichever the running server accepts.
- **Scripts and HTTP MCP clients:** send `Authorization: Bearer <token>`. Keep the token off command lines, where other users' `ps` can see it; for example:

  ```bash
  printf 'Authorization: Bearer %s\n' "$(cat ~/.local/share/openmessage/control.token)" \
    | curl -s -H @- http://127.0.0.1:7007/api/status
  ```

`GET /healthz` answers without the token, for liveness checks.

### 3a. Optional: link WhatsApp or Signal

After `serve` is running, open the local UI and link WhatsApp or Signal from the Connections surface. OpenMessage keeps those bridges local and syncs them into the same inbox as Google Messages.

### 3b. Safe demo mode for screenshots and recordings

```bash
./openmessage demo
```

or:

```bash
./openmessage serve --demo
```

Demo mode starts the same local UI on the normal port, but:
- uses a fresh temporary data directory instead of your real message store
- seeds fake SMS and WhatsApp conversations for screenshots and demos
- disables live Google Messages, WhatsApp, and local desktop import sync

This is the safest way to capture website screenshots, App Store assets, or demo recordings without real messages bleeding back in.

### 4. Connect to Claude Code

Add to `~/.mcp.json`:

```json
{
  "mcpServers": {
    "openmessage": {
      "command": "/path/to/openmessage",
      "args": ["serve", "--mcp-stdio"]
    }
  }
}
```

Restart Claude Code. The MCP tools appear automatically.

To let a client connect over HTTP, start OpenMessage with `--mcp-sse` (or `--web --mcp-sse` to keep the web UI), then point it at the endpoint below with the header `Authorization: Bearer <contents of control.token>` (see [the control token](#the-control-token)):

- Streamable HTTP: `http://127.0.0.1:7007/mcp`
- SSE: `http://127.0.0.1:7007/mcp/sse`

## Features

- **Read messages** — full conversation history, search, media, replies, reactions, and route-aware conversation previews
- **Send messages** — SMS/RCS plus live WhatsApp and Signal text, media, reactions, replies, forwards, and send-later scheduling
- **Queued compose** — browser-side pending sends keep text and attachment previews visible while a route reconnects, then flush with idempotency keys to avoid duplicate sends
- **GIF picker** — Klipy-backed GIF search, preview proxying, favorites, captions, and media sends from the web composer
- **Attachment workflow** — upload, paste, drag/drop, preview, fullscreen viewing, PDFs, audio/video, and generic file cards
- **Link previews** — local preview/image proxying for message URLs with SSRF-safe URL validation
- **Favorite threads** — star important conversations and jump to them from the favorites rail
- **Live WhatsApp sync** — pair a local WhatsApp companion device for inbound messages, typing indicators, read state, and media
- **Live Signal sync** — pair a local Signal linked device for inbound messages, media, reactions, and group threads
- **React to messages** — emoji reactions on any message
- **Image/media display** — inline images, video, audio, and fullscreen viewer
- **Contact workspace** — grouped people across routes, contact metadata, tags, reach-out cadence, and relationship summaries
- **Google repair flows** — detects expired Google cookies, stuck sessions, and dead credentials, then offers guided reconnect or re-pair flows
- **Desktop notifications** — native macOS notifications for fresh inbound messages
- **Web UI + macOS app** — real-time conversation view at localhost:7007 and a native wrapper
- **MCP tools** — conversation lookup, route-aware text/media/reaction sends, media download, import helpers, and story/viz tools
- **Local storage** — SQLite database, your data stays on your machine

## MCP tools

| Tool | Description |
|------|-------------|
| `get_messages` | Recent messages with filters (phone, date range, limit) |
| `get_conversation` | Messages in a specific conversation |
| `search_messages` | Full-text search across all messages |
| `send_message` | Send a direct text by platform. Defaults to SMS/RCS and also supports direct WhatsApp/Signal recipients |
| `send_to_conversation` | Send a text reply directly to an existing conversation ID |
| `send_media_to_conversation` | Send a local file attachment to an existing conversation ID |
| `send_group_message` | Send to a group by its members' phone numbers |
| `react_to_message` | Add, remove, or switch a reaction on an existing message |
| `set_message_transcript` | Save or update a transcript for an audio/media message (not on a v2-primary install, whose v2 store keeps no transcripts) |
| `list_conversations` | List recent conversations |
| `list_contacts` | List/search contacts |
| `resolve_contact_routes` | Resolve a person or phone number to the available SMS/WhatsApp/Signal routes |
| `get_status` | Google Messages, WhatsApp, and Signal connection status |
| `download_media` | Resolve an attachment (message ID or `v2msg:<id>:<n>` media_id) to its local API URL and metadata; `save=true` also writes a private copy under the export directory |
| `draft_message` | Save a draft for the local app to review/send later |
| `import_messages` | Import Google Chat, iMessage, WhatsApp export, or Signal Desktop history |
| `get_person_messages` | Load messages for conversations matching a person's name |
| `get_person_messages_range` | Load a bounded time range of messages matching a person's name |
| `conversation_stats` | Summarize conversation counts, cadence, and activity |
| `person_stats` | Summarize a person's cross-route activity |
| `generate_story` | Generate a narrative summary for one conversation |
| `generate_person_story` | Generate a narrative summary for a person across routes |
| `generate_viz` | Generate a local HTML visualization of the messages with a person |
| `render_story` | Render a story/viz HTML artifact with optional local photos |

## MCP examples

- List recent Signal threads: `list_conversations(source_platform="signal")`
- Search WhatsApp for a keyword: `search_messages(query="airbnb")`
- Send a direct Signal message: `send_message(platform="signal", recipient="+15551230000", message="On my way")`
- Send a text into a route-aware thread: `send_to_conversation(conversation_id="whatsapp:15551234567@s.whatsapp.net", message="On my way")`
- Send a photo from disk: `send_media_to_conversation(conversation_id="signal-group:abc123", file_path="/tmp/photo.jpg", caption="Here")`
- React to a message: `react_to_message(conversation_id="signal-group:abc123", message_id="signal:...", emoji="🔥")`
- Resolve a person's available routes before sending: `resolve_contact_routes(query="Taylor")`
- Review one person's cross-platform history: `get_person_messages(name="Taylor", limit=50)`
- Import Signal Desktop history: `import_messages(source="signal", path="$HOME/Library/Application Support/Signal", name="Your Name", address="+15551230000")`

## Web UI

The web UI runs at `http://localhost:7007` when the server is started. It provides:

- Conversation list with search and grouped multi-route contacts
- Message view with images, video, audio, reactions, and reply threads
- Favorites rail and thread-level shortcuts
- Route-aware compose, send, reply, forward, react, and send later
- GIF picker, emoji picker, media upload, drag/drop attachments, paste attachments, captions, and attachment previews
- Link previews and document/file cards
- Browser-side queued sends for temporarily disconnected routes
- Contact popovers, copied numbers, person-level summaries, tags, and reach-out cadence
- Google Messages + WhatsApp + Signal connection controls
- Google reconnect, cookie-expiry, and re-pair affordances
- Live typing indicators, read-state rendering, and notifications

## Native macOS app

The repo also includes a native Swift wrapper around the same local backend:

- embedded local OpenMessage backend
- native notifications
- contact photos
- the same Google Messages, WhatsApp, and Signal pairing/runtime model as the web UI

The macOS app lives under `macos/OpenMessage/`.

## Configuration

| Env var | Default | Purpose |
|---------|---------|---------|
| `OPENMESSAGES_DATA_DIR` | `~/.local/share/openmessage` | Data directory (DB + session) |
| `OPENMESSAGES_LOG_LEVEL` | `info` | Log level (debug/info/warn/error/trace) |
| `OPENMESSAGES_PORT` | `7007` | Web UI port |
| `OPENMESSAGES_CONTROL_AUTH` | accept and log | Set to `enforce` to refuse API and MCP requests without the control token with `401` |
| `OPENMESSAGES_MCP_SHOW_CODES` | unset (off) | Set to `1` to stop hiding one-time codes in `--mcp-read-only` results |
| `OPENMESSAGES_HOST` | `127.0.0.1` | Host/interface to bind the local web server to |
| `OPENMESSAGES_MY_NAME` | system user name | Display name for outgoing imported iMessage/WhatsApp messages |
| `OPENMESSAGES_STARTUP_BACKFILL` | `auto` | Startup history sync mode: `auto`, `shallow`, `deep`, or `off` |
| `OPENMESSAGES_BACKFILL_DISCOVER_ORPHANS` | `0` | Opt in to deep backfill's Phase C (contact-based orphan discovery). **Off by default** because it creates an empty SMS thread on your phone for each contact without prior message history. Enable with `1`/`true`/`yes`/`on` only if you understand the side effect. |
| `OPENMESSAGES_KLIPY_API_KEY` | unset | Optional Klipy API key for the web compose GIF picker. GIF search is unavailable until this is set. `KLIPY_API_KEY` is also accepted as a fallback. |
| `OPENMESSAGE_COOKIE_REFRESH_SCRIPT` | unset | Optional command run before reconnect when Google session cookies expire. If unset, OpenMessage backs off and prompts for manual re-pair instead of hammering Google's auth endpoint. |
| `OPENMESSAGES_MACOS_NOTIFICATIONS` | interactive macOS `serve` sessions only | Enable/disable native macOS notifications for fresh inbound live messages (`1`/`0`). Click-through opens the matching thread when `terminal-notifier` is available. The macOS app sets this to `0` and posts its own notifications (with tap-to-open and active-thread suppression) instead. |
| `OPENMESSAGES_SIGNAL_TMP_SWEEP` | enabled | Set to `0` to disable the cleanup of stale signal-cli temp directories (the app-owned run dirs plus `libsignal*` dirs older than 24h that pre-v0.2.10 builds leaked into the system temp dir — see #27). |
| `OPENMESSAGES_SIGNAL_CLI` | auto-detected `signal-cli` | Optional path to a specific `signal-cli` binary. |
| `OPENMESSAGES_GOOGLE_AVATAR_SYNC` | enabled | Set to `0` to disable Google contact avatar sync. The older singular `OPENMESSAGE_GOOGLE_AVATAR_SYNC` name is also accepted. |
| `OPENMESSAGES_EXPORT_DIR` | `~/Documents/OpenMessage` | Directory for `generate_viz` / `render_story` HTML outputs and photo inputs when using the default confined export mode. |
| `OPENMESSAGES_ALLOW_ANY_EXPORT_PATH` | unset (off) | Set to `1`/`true`/`yes`/`on` to allow viz/story tools to read photos from, or write HTML to, arbitrary local paths. |
| `OPENMESSAGE_TELEMETRY` | unset (off) | Set to `1` to send one anonymous heartbeat per launch (max one per 24h). Reports only: random install ID, version, OS/arch, and which platforms are paired (Google Messages / WhatsApp / Signal). No message content, no contact info, no IP-based identity. See `internal/telemetry/`. |

`OPENMESSAGES_HOST` defaults to localhost for safety. With `OPENMESSAGES_CONTROL_AUTH=enforce` every API and MCP request needs the control token on any interface (off by default on this fork, see [The control token](#the-control-token)), and the web UI only works when reached through a loopback address, so to use it from another machine forward a port over SSH rather than binding to the network. The Docker Compose file publishes the port on the host's loopback only for the same reason.

### GIF picker setup

The web compose GIF picker uses Klipy search. To enable it:

1. Create a Klipy API key.
2. Start OpenMessage with the key in the environment:

   ```bash
   export OPENMESSAGES_KLIPY_API_KEY=<your key>
   ./openmessage serve
   ```

3. Optional: verify the local endpoint can reach Klipy:

   ```bash
   printf 'Authorization: Bearer %s\n' "$(cat ~/.local/share/openmessage/control.token)" \
     | curl -s -H @- "http://127.0.0.1:7007/api/gifs/trending?limit=1"
   ```

4. Open the web UI and use the `GIF` button in a media-capable conversation. GIF sends use the same media path as other attachments, so they are only enabled for routes that currently support media.

OpenMessage does not include a bundled GIF provider key. Without `OPENMESSAGES_KLIPY_API_KEY`, GIF search endpoints return a setup error and the rest of messaging continues to work normally.

If you launch OpenMessage from the macOS app, launchd, systemd, or another supervisor, configure the environment there too; exporting the key in a shell only affects `serve` processes started from that shell.

## Architecture

- **libgm** handles the Google Messages protocol (pairing, encryption, long-polling)
- **whatsmeow** handles live WhatsApp pairing, sync, text/media send, receipts, typing, and avatars through a separate local session store
- **signal-cli** powers the local Signal linked-device bridge, message sync, media, and reactions
- **SQLite** (WAL mode, pure Go) stores messages, conversations, and contacts locally
- Real-time events from the phone are written to SQLite as they arrive
- The native macOS app and the localhost web UI run against the same local backend
- WhatsApp Desktop import remains as a fallback/repair path when the live bridge is not active
- Signal Desktop history can be imported into the same local store for backfill and repair workflows
- On first run, a deep backfill fetches full SMS/RCS history in the background; later runs do a lighter incremental sync by default
- Scheduled messages live in SQLite, are claimed atomically by the background scheduler, and retry when the target platform is temporarily disconnected
- The web composer stores pending browser-side sends in local storage/IndexedDB and attaches idempotency keys to prevent duplicate delivery during retry
- MCP tool handlers read from SQLite for queries and route sends through the same local runtime
- MCP HTTP transport supports both Streamable HTTP at `/mcp` and SSE at `/mcp/sse` when enabled with `--mcp-sse`; stdio is available with `--mcp-stdio`
- GIF and link-preview proxies validate remote URLs, cap downloads, and keep provider fetches inside the local backend
- Auth tokens auto-refresh and persist to `session.json`; expired Google cookies can be refreshed by an optional script or surfaced as a guided re-pair flow

`handoffs/` holds notes one Claude session leaves for the next; a session deletes its file once the work is picked up.

## Development

```bash
go test ./...        # Run all tests
go build .           # Build binary
npm install          # Install Playwright test runner
npx playwright install chromium
npm run test:e2e     # Run browser-level web UI tests
./openmessage pair --google # Pair via Google Account and emoji
./openmessage serve # Start server
./openmessage demo  # Start isolated fake-data demo mode
```

Before publishing a build or website update, run through [the release checklist](docs/release-checklist.md).

Debugging a live install (failing sends, re-pairing, the two-data-dir gotcha, signal-cli version)? See [docs/agent-runbook.md](docs/agent-runbook.md).

## License

MIT
