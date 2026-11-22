# Changelog

## 1.0.0 (not yet released)

go-driver is an agent session driver written in Go. Each session is one context window. When a window is nearly full, the driver does not compact it: the window gets one last turn, without tools, to write a handoff document for its successor, and that document becomes part of the next window's system prompt. Every event is kept in an append-only store whose nodes are named by their SHA-256 hashes.

### What 1.0 holds

- 124 Go files with 33,659 lines: 15,017 lines in 69 non-test files and 18,642 lines in 55 test files. They form 16 packages: 4 commands and 12 internal packages. `go.mod` names Go 1.26 and has no `require` block, so the module uses only the Go standard library.
- `driverd`, the daemon. It owns all session state, calls the model providers, and serves a JSON API (16 routes under `/api/`), a server-sent events stream and a web UI. The web UI is plain HTML, CSS and JavaScript, embedded in the binary. It sets every string the daemon sends into the page as text, a tool name the model chose included, so none of them is parsed as HTML.
- The API's guard. CORS decides only what a web page may read, so the daemon refuses, before anything is served, what CORS cannot: a request whose `Host` is not an IP address, `localhost` or the `listen` address's host (421, reads and preflights included: a page on a DNS name that resolves to this machine would otherwise reach the daemon as its own origin); on a method that changes state, an `Origin` that is present and neither listed in the install record nor the daemon's own (403; `null` and an empty value included, `null` even when the record lists it); and on such a method, a `Content-Type` other than `application/json` (415). The guard reads that header, not the body. A browser sends `application/json` to another origin only after a preflight, and only a listed origin passes it (measured in Firefox 160). A read or a preflight that names an accepted `Host` is answered as it would be without the guard: an unlisted origin gets no `Access-Control-Allow-Origin` and no 403. The terminal client and the web UI send JSON, and the terminal client sends no `Origin` (measured); `soak` does the same in its code (read, not run).
- What else keeps web pages out. The balance read is a `POST` (`/api/balance`), because it calls the provider with the API key and a page can send the daemon any `GET` (an image, a no-cors fetch, a `HEAD`) with no `Origin` for the guard to read; a test sweeps the 11 `GET` routes, as `GET` and `HEAD`, and none calls a provider. An entry of `null` or `*` in the install record grants nothing: `null` is the origin of every sandboxed frame, `data:` URL and `file://` page on every site, so listing it would list them all. Every response the handler writes carries `Content-Security-Policy: frame-ancestors 'none'` and `X-Frame-Options: DENY`, so a browser that honours them does not show the web UI inside another page, where a decoy could take the operator's clicks.
- `driver`, the terminal client. It holds no state: each command is an HTTP call to the daemon.
- `driver-install`, the installer. It must run as root. It builds the install root, writes the install record `identity/install.json` with a newly minted install id, and creates `var/`, the one directory the daemon writes to.
- `soak`, a test driver for a running daemon. It runs a long conversation drawn from a seeded random generator, so a failing run can be replayed, and mixes in adversarial inputs and control actions.
- The window lifecycle. After every response the driver measures how full the window is from the provider's own token counts, plus an estimate of anything added since. A short `[driver]` line is added to the start of the user's turn with the time (on the first turn, and again once more than 10 minutes have passed) and, past the `notice` and `warn` thresholds, with how full the window is. At the `handoff` threshold the window writes its handoff. If it cannot, the driver writes a mechanical one whose first line is `## NOT AUTHORED`.
- Subagents. The `spawn_subagent` tool runs a task in a separate window and returns only its final text.
- Model switching inside a window, across providers. The transcript is kept in a provider-neutral form and rendered into each provider's format for every call.
- 8 tools for the agent: `read_file`, `write_file`, `list_dir`, `vscode`, `context_status`, `note` and `spawn_subagent`, plus `read_blob`, which the session adds. The file tools work only inside the workspace directory, and a symbolic link cannot lead out of it. `read_blob` accepts only a blob id, the 64 lowercase hex digits of the blob's SHA-256, so the id cannot name a path outside the store.
- The record. DAG nodes are JSON files named by the SHA-256 of their bytes, with an ordered log beside them. Tool output larger than `tool_result_cap_bytes` is stored whole as a blob. Each handoff document is also written to a file, each API call adds one metrics record, and each window that closes leaves a frozen copy of its transcript under `var/transcripts/`, sealed by a node in the DAG.
- The install identity: the install record, the local account authority that is asked which account the daemon runs as, a lease with a time to live, and a claim file so that only one daemon runs per install root.
- An economics report (`driver cost`): spend in total and by model, session, kind of call and price tier, the dollars per hour of wall-clock time between the first and the last call, and the same rate for a subscription seat.
- A model catalog of 16 models (3 DeepSeek, 4 Anthropic, 4 xAI, 5 Gemini) with their context windows and prices. Each entry records a source, a confidence and the date it was priced: 2026-08-25 for all 16.

### Providers

All four are called over HTTPS with Go's standard library, with no vendor SDK:

- Anthropic: the Messages API (`POST /v1/messages`), with automatic prompt caching requested on every call.
- DeepSeek: the OpenAI-compatible chat completions API (`/v1/chat/completions`). `driver balance` reads the DeepSeek account balance; no other provider's balance is read.
- xAI: the OpenAI-compatible chat completions API (`/v1/chat/completions`).
- Google Gemini: `generateContent` (`/v1beta/models/<model>:generateContent`).

### Tests

`go test ./...` runs 525 tests: 343 top-level tests and 182 subtests, in the 13 packages that have test files. Measured on this tree on Linux (amd64), as an ordinary user, with no install root and no passwordless sudo:

| Go | `go build ./...` | `go vet ./...` | pass | fail | skip |
|---|---|---|---|---|---|
| 1.27.4 | no output | no output | 521 | 4 | 0 |
| 1.26.11 (the `golang:1.26` image) | no output | no output | 520 | 4 | 1 |

- The 4 failures are the 4 tests in `cmd/driverd` that need an install root and passwordless sudo; without them these tests fail rather than skip, by design. With passwordless sudo and no `DRIVERD_SEAM_ROOT` they build a throwaway install root with `sudo` and remove it afterwards with `sudo rm -rf`.
- The skip is `TestTheLayoutRenders` in `internal/memory`, which needs `/usr/bin/tree`.
- Two tests in `cmd/driver-install` fail when the suite runs as root, by design, so run it as an ordinary user.
- Under the race detector (`make race`) one more test runs, `TestTheBalanceReadDoesNotRaceAModelSwitch` in `internal/session`, which builds only there: on Go 1.27.4, 526 tests, 522 pass and the same 4 fail.
- The browser half was measured in Firefox 160 (headless, Linux) against the daemon's own handler, with every provider call refused or answered inside the process. From a page on another port of the same machine: 11 state-changing requests sent without a preflight (no-cors fetches, forms and a beacon) got 403, and the 3 that needed one were never sent; 5 images, 5 no-cors fetches and 2 `HEAD`s of `/api/balance` made no provider call (12 while the balance read was a `GET`); a frame of the web UI showed Firefox's blocked-page notice and loaded nothing; with `null` listed in the record, a sandboxed frame and a `data:` frame could neither post nor read. In the web UI, a tool name that a provider's reply gave as markup was shown as text and ran nothing (2 elements and 4 posts to `/api/inject` while the UI parsed it as HTML). The web UI opened as a page, and a page on the listed origin, got the same answers as before these changes.

### What it does not do

- No compaction. A full window is closed and handed off, and its transcript is never rewritten.
- No token streaming. Provider calls are not streamed, and the event stream carries one event per lifecycle step, not per token.
- No shell tool. The agent reads and writes files only inside the workspace. The `vscode` tool runs the VS Code `code` command on the machine where the daemon runs.
- One active window. One iteration runs at a time. Subagents nest one level deep, and a subagent gets neither `spawn_subagent` nor `vscode`.
- No start from the source tree. `driverd` starts only on an install root that `driver-install` built.

### Known limits

- **The HTTP API has no authentication.** Any program on the machine that can reach the `listen` address can drive the daemon, as the terminal client does: it sends no credential. Keep `listen` on a loopback address: the guard accepts any IP address as the `Host`. Measured in Firefox 160 from a page on another port of the same machine, every way the page tried to change state, call a provider, read a reply or frame the web UI was refused, but a page can still make the daemon do the work of any read without seeing the reply: it made the daemon recompute every hash in the store (`GET /api/verify`) and hold an event stream open (`GET /api/stream`). In Firefox 160 a page on a public address got none of its images, fetches or frames through to the daemon, only a top-level navigation: that is the browser's rule for local network access, not the guard. A browser extension, or another program running as any user on the machine, is not held back.
- Only the local account authority works. The `ad` issuer is a stub: `driver-install` refuses `-issuer ad`, and the daemon's AD issuer answers that it is not implemented.
- Unix only. On other systems the local authority is not implemented, so the daemon cannot start, and the installer cannot read file ownership back. Tested only on Linux (amd64).
- A daemon that is killed leaves its claim file, `var/uspcs.lock`, behind, and the next start is refused until an operator removes that file. Stopping it with SIGINT or SIGTERM releases the claim.
- One iteration at a time. A request waits for the engine's lock and keeps waiting after its caller has given up. Each response reports how long it waited, as `queued_ms`.
- The prices were read on 2026-08-25, and the program never refreshes them. A `models.json` in the install root adds models, or replaces the embedded entries that have the same key.
- The daemon's start banner and the web UI still call themselves "go-driver 0.2".
- `driver verify` checks the DAG: that each node hashes to its own name and that every parent exists. No command checks the transcript seals written when windows close.
- Some code has no caller at run time in 1.0: the permission check `perm.InScope`, the package `internal/memory/mark`, and the memory-node writer in `internal/seal`. The spawn profiles (`-profile`) and the adopted store head (`-adopted-head`) are written into the install record, and nothing reads them.
- Prompt caching needs a long enough prompt. For the Anthropic models the catalog's minimum cacheable prefix is 4096 tokens, and the daemon warns at boot when the window is smaller than twice that minimum.
- Provider calls time out after 180 seconds, and are retried up to 3 times after a transport error, an HTTP 429 or a 5xx response.
