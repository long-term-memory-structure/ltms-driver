# ltms-driver

ltms-driver is an agent session driver written in Go, designed first for the handoff from one context window to the next, and second for working across providers at the HTTP level, with no provider SDK. Each session is one context window. When a window is nearly full, the driver does not compact it: the window gets one last turn, without tools, to write a handoff document for its successor, and that document becomes part of the next window's system prompt. It talks to Anthropic, DeepSeek, xAI and Google Gemini, each over that provider's own HTTP API, and keeps the transcript in a provider-neutral form that it renders into the provider's format for every call, so a window can switch to another provider's model, and after a handoff the next window keeps that model. Every event is kept in an append-only store whose nodes are named by their SHA-256 hashes.

This is version 1.0.0, released on 2026-11-24. [CHANGELOG.md](CHANGELOG.md) says what it holds, how it was tested and what its known limits are. Read the known limits before you run it: **the HTTP API has no authentication.**

## How it works

Four words carry the design:

| word | meaning |
|---|---|
| lineage | one continuous piece of work, across any number of windows |
| session | one context window: a system prompt and a message list that grow until the window is nearly full, and then stop for good |
| iteration | one user turn inside a session, possibly with several tool steps |
| step | one HTTP round trip to a provider |

After every response the driver knows how full the window is: the provider reports the prompt and output token counts, and the driver adds an estimate of anything appended since. Three thresholds act on that number:

- `notice` and `warn`: a short `[driver]` line at the start of the user's turn says how full the window is; past `warn` it also tells the agent to converge and put durable state on disk. The same line carries the time on the first turn and again once more than 10 minutes have passed.
- `handoff`: the window gets one last turn, without tools, and writes a handoff document under five headings (Goal, State, Next action, Do not repeat, Files and notes), within `handoff_max_tokens`. The next window's system prompt is the base prompt, a short note on which window it is, and that handoff. If the window cannot write its handoff, the driver writes a mechanical one whose first line is `## NOT AUTHORED`. The handoff threshold is lowered when needed, so that `handoff_max_tokens` plus 768 tokens stay free in the window.

The base prompt is read again from `system_prompt_file` each time a window opens; a failed or empty read keeps the one in use. The agent can ask how full its window is at any time with the `context_status` tool, keep durable notes with `note`, and run a task in a separate window with `spawn_subagent`, which returns only the subagent's final text.

The transcript is never rewritten. Each event is a DAG node named by the SHA-256 of its fields (the node encoded with its own name left empty), and those fields name its parents. `driver verify` reads every node the log (`log.jsonl`) lists and reports any whose fields no longer hash to the name the log gives it, any whose file is missing or no longer parses, and any parent that is not the name one of those node files carries. It checks the fields, not the file's bytes, and only the nodes the log lists, so a pass does not show that the log is complete or unchanged: a log cut short passes, and so does a node rewritten under a new name with its log line when its file keeps its old name in its own name field, whether or not the node has a child, with no node after it renamed. The CHANGELOG's known limits list what passes and what fails. A handoff is an edge: the next window's first node names the previous window's handoff node as its parent.

## Requirements

- Go 1.26 or later (`go.mod` names 1.26). There are no other Go modules to fetch.
- A Unix system with `make`. Only Linux (amd64) has been tested.
- `sudo`, for two things only: `make install`, which runs the installer as root, and the four install-root tests (see Tests). Building and every other test need no `sudo`. The official `golang` image has no `sudo`, so `make install` fails there (`make: sudo: No such file or directory`); build and test in it, and install on a machine that has `sudo`.
- An API key for at least one provider: Anthropic, DeepSeek, xAI or Google Gemini.

## Get the source

```sh
git clone https://github.com/long-term-memory-structure/ltms-driver.git
cd ltms-driver
```

Every command below runs in that directory.

The comments in the code name the documents it was built from: the identity design, the memory design, the close design, the thresholds design and the UI design; the project's requirements, each by what it asks for, such as the memory-write requirement and the task-folder requirement; the contracts of the changes that built it, which they name by what each changed, such as the memory-roots change; and decisions taken along the way, some of them by date, such as the root-kind decision of 2026-09-02. Those documents are not part of this repository.

## Build

```sh
make build
```

This builds `bin/driverd` (the daemon), `bin/driver` (the terminal client) and `bin/driver-install` (the installer). The soak driver has no Makefile target: `go build -o bin/soak ./cmd/soak`.

## Install

`driverd` runs only on an install root built by `driver-install`, never on the source tree. Run:

```sh
make install ROOT=/opt/driver/dev
```

`make install` builds the binaries and runs `sudo bin/driver-install`. That step needs root (so it cannot run in the official `golang` image, which has no `sudo`), and the need is the point: the installer makes the install root and its `identity/` directory owned by root, which no other process can do, so the daemon, running as the installed account (yours by default), cannot create, rename or delete anything outside `var/`, and cannot change anything under `identity/`. The installer mints a new install id and writes it into `identity/install.json`; it refuses a root that already has one. Then `make install` writes the root's `driver.json` with `sudo`, and copies `./secrets.txt` into `var/secrets.txt`, created with mode 0600, if there is one and the root has none yet.

`driver-install`'s help and some of the daemon's messages call the daemon, running as that account, the substrate: one per install root, it issues the subagents, while the operator, who owns the install, reaches it over the API. In the permission model (`internal/perm`) it is the one party whose reach nothing inside the process bounds: its fence is the operating system's file permissions.

The root it builds:

| path | owner | mode | holds |
|---|---|---|---|
| `<root>/` | `root:root` | 0755 | the daemon may traverse it but not write in it |
| `identity/` | `root:root` | 0755 | |
| `identity/prompts/` | `root:root` | 0755 | |
| `identity/install.json` | `root:root` | 0644 | the install record: install id, principal, operator group, CORS origins |
| `identity/prompts/main.md` | `root:root` | 0644 | the system prompt, copied from `PROMPT` |
| `var/` | `<account>:<operator group>` | 0710 | the daemon's files: store, workspace, memory and transcripts, lease, claim file, secrets file |
| `driver.json` | `root:<operator group>` | 0644 | the configuration, written by `make install`; root changes it (`sudoedit <root>/driver.json`) |

Who can read and do what on an installed root, measured in a container under the usual umask 022 (the CHANGELOG's known limits have the details):

| who | while the daemon runs | after it stops |
|---|---|---|
| the account | everything | everything |
| a member of the operator group who is not the account | through the API: every turn, reply and node, the system prompt, the metrics and the cost; it can drive the agent, which spends the account's provider credit. On disk: nothing under `var/` (it can see an entry of `var/` by name), and it cannot change `driver.json` | on disk, the same |
| any other local user | through the API, the same as the group; on disk, nothing under `var/` | nothing under `var/` |

Everything the daemon writes under `var/` is 0700 (directories) or 0600 (files), whatever the umask. A secrets file made by hand under umask 022 is 0644: the daemon refuses to start with it, and until you `chmod 600` it the group can read it. Everyone reads `identity/install.json`, `identity/prompts/main.md` and `driver.json`.

A root an earlier build installed keeps what that build made, because `make install` refuses a root that exists: `driver.json` stays 0664, which the group can write, and the files under `var/` keep their modes, which the group can read. The daemon refuses to start while `driver.json` is writable by its group or by others, naming the mode and the fix. While it was 0664, any member of the group could change it, so read it first; then, with the daemon stopped:

```sh
sudo chmod 644 /opt/driver/dev/driver.json
cd /opt/driver/dev && chmod -R go= var/    # as the account, which owns everything under var/
```

The second command also makes `var/` itself 0700 (the installer makes it 0710); the daemon starts on it.

The Makefile variables, with their defaults: `ROOT` (`/opt/driver/dev`), `ACCOUNT` (your user name), `PRINCIPAL` (`ACCOUNT`), `OPERATOR_GROUP` (your primary group), `ISSUER` (`local`, the only issuer that works), `PROMPT` (`prompts/main.md`), `LEASE_TTL` (`12h`) and `MODEL` (`deepseek:deepseek-v4-flash`). `driver-install` itself also takes `-origin` (repeatable) for the CORS allow-list and `-profile` and `-adopted-head`, which nothing reads yet. It takes an `-origin` only as one origin exactly as a browser sends it in an `Origin` header, by the URL standard's serialization: `http` or `https`, `://`, the host and, only when it is not the scheme's default, `:` and a port from 1 to 65535, with nothing after them. The host is a name of lower-case ASCII letters, digits, `-`, `_` and `.`, with no empty label but a final one and a last label that is not a number; an IPv4 address in dotted decimal; or an IPv6 address in brackets, with no zone, written as the URL standard writes it: lower case, no leading zeros, the first longest run of two or more zero groups as `::` and an IPv4-mapped address in hexadecimal, such as `[::1]` or `[::ffff:7f00:1]`. It also takes a Chrome extension's origin, so that a UI shipped as a Chrome extension can be listed: `chrome-extension://` and the extension's id, 32 lower-case letters from `a` to `p`, with nothing after it; no other extension's scheme. It refuses anything else before anything is created, naming the value, why, and both forms it takes; for an `http` or `https` URL that differs from such an origin only by a user name, a path, a query, a fragment, a trailing `/`, upper case, an empty, zero-padded or default port, or how its IPv6 address is written, the refusal also gives the origin a browser sends for it (not measured in a browser, and neither is what Chrome sends for an extension); the installer used to write whatever string it was given, so a record could list two origins joined by a space, or an entry no browser sends, which lists nothing. The match is exact, and `null` and `*` in a record made by hand grant nothing.

## Configuration

`driver.json` sits at the top of the install root, `root:<operator group>` 0644: change it with `sudo` (`sudoedit /opt/driver/dev/driver.json`), then restart the daemon. The daemon refuses to start when its group or other users can write it. Relative paths in it are resolved against the install root. A key that is absent takes the default below; `make install` writes `listen`, `store_dir`, `workspace`, `secrets_file`, `system_prompt_file`, `model` and the `identity` block.

| key | default | meaning |
|---|---|---|
| `listen` | `127.0.0.1:8178` | the HTTP address of the API, the event stream and the web UI; must be a loopback address (an IP address in 127.0.0.0/8 or `::1`, or `localhost` when every address it resolves to is one of those: the daemon listens on the address it checked), with a port from 1 to 65535 (an empty port or 0, on which the system would pick the port, is refused), and brackets only around an IPv6 address, such as `[::1]:8178` (the API's guard refuses a `Host` with them around anything else); any other host name is refused, because the API's guard takes the `listen` host as the daemon's own |
| `store_dir` | `var/store` | the DAG, its log, blobs, handoff files and metrics; must be inside `var/`, not `var/` itself, and not hold the secrets file, `var/lease.json` or the claim file |
| `workspace` | `var/workspace` | the only directory the file tools can reach; must be inside `var/`, not `var/` itself, and not hold the secrets file, `var/lease.json` or the claim file |
| `model` | `deepseek:deepseek-chat` | `provider:model`, a key of the catalog (`driver models`) |
| `window_override` | `24000` | the window size in tokens, when smaller than the model's; 0 uses the model's window |
| `max_output` | `1500` | the most output tokens asked for per response, lowered to fit the room left in the window |
| `thresholds` | `notice` 0.55, `warn` 0.75, `handoff` 0.88 | fractions of the window |
| `max_tool_steps` | `8` | tool steps per iteration |
| `tool_result_cap_bytes` | `6000` | a longer tool result is stored whole as a blob; the window sees its start and the blob id for `read_blob` |
| `handoff_max_tokens` | `1200` | the length limit of a handoff document |
| `subagent_model` | `""` | the subagents' model; empty means the window's own model |
| `subagent_window` | `12000` | a subagent's window in tokens, when smaller than the model's |
| `subagent_max_steps` | `6` | a subagent's tool steps |
| `system_prompt_file` | `prompts/main.md` | the base system prompt (an installed root uses `identity/prompts/main.md`); with every symlink evaluated, inside the install root, outside `var/`, and not the secrets file, checked at start and at every read |
| `subscription_usd_per_month`, `subscription_hours_per_month` | `200`, `40` | a subscription seat to compare the API spend with, in `driver cost` |
| `git_auto_commit` | `true` | when the install root is a git repository, commit the store and the workspace when the daemon stops |
| `secrets_file` | `secrets.txt` | the API key file (an installed root uses `var/secrets.txt`); with every symlink evaluated, inside the install root, and readable or writable by no one but its owner |
| `identity.principal_name` | none | must equal the record's principal name |
| `identity.issuer` | none | `local`; must equal the record's authority |
| `identity.lease_ttl` | `1h` | how long the authority's answer stands before it is asked again; a string such as `"12h"`, never a number |

The daemon refuses to start when `identity` disagrees with `identity/install.json`, when it is not running as the record's account, or when `store_dir` or `workspace` is outside `var/`; and when `listen`, `store_dir`, `workspace`, `secrets_file`, `system_prompt_file`, the secrets file's mode or `driver.json`'s mode breaks the rules above. Each refusal names what it refused (the key and its value, or the file and its mode) and the next command. A `models.json` in the install root adds models to the embedded catalog, or replaces entries with the same key.

The `driver.json` at the top of this repository shows the other keys with example values. It is not an install's configuration: it has no `identity` block, and its `store_dir` and `workspace` are not inside a `var/`.

## API keys

Set one environment variable per provider:

| provider | variable |
|---|---|
| Anthropic | `ANTHROPIC_API_KEY` |
| DeepSeek | `DEEPSEEK_API_KEY` |
| xAI | `XAI_API_KEY` |
| Google Gemini | `GEMINI_API_KEY` |

Or put them in the secrets file, one `provider: key` line each (`anthropic`, `deepseek`, `xai`, `gemini`; `claude`, `grok` and `google` are accepted as aliases; lines starting with `#` are skipped). An environment variable wins over the file. The daemon exits at boot when the configured model's provider has no key. `secrets.txt` is git-ignored. The daemon refuses a secrets file its group or other users can open, as ssh refuses such a key: a file you make yourself takes your umask's mode (0644 under umask 022), so make it 0600 (`chmod 600 <root>/var/secrets.txt`).

## Run

```sh
make run ROOT=/opt/driver/dev    # bin/driverd -root /opt/driver/dev
make tiny ROOT=/opt/driver/dev   # the same with a 6000-token window, to watch handoffs happen
```

The web UI is at `http://127.0.0.1:8178` (the `listen` address). The daemon refuses a request that names a `Host` other than an IP address or `localhost`, compared in ASCII case only (421; brackets are taken off only as one pair around an IPv6 address, and a `Host` with any other bracket names no host; the `listen` host is always one of them; a `Host` header with a byte outside ASCII gets 400 from Go's HTTP server first), a request that changes state with more than one `Origin` field, or from a web page whose origin is neither in the install record nor the daemon's own (403; the daemon's own compared in ASCII case only), and a request that changes state with a `Content-Type` other than `application/json`, one with a byte outside ASCII included, or with more than one `Content-Type` field (415). Every response it writes tells the browser not to show it inside another page's frame. The CHANGELOG says why, and what a web page can still do. `driverd` flags: `-root` (the install root, default `.`; a directory with no installed `driver.json`, such as the source tree, is refused with a message that names `make install`), `-listen`, `-model` (the first lineage's model), `-window` (overrides `window_override`; 0 turns the override off) and `-open` (open the web UI with `xdg-open`). SIGINT or SIGTERM closes the current window, seals its transcript and releases the claim on the root.

The terminal client talks to `DRIVER_ADDR` (default `http://127.0.0.1:8178`), or to `-addr=…` given as its first argument. A host name in it other than `localhost` is refused (421). Each command exits 1, printing the daemon's error, when the daemon answers outside 2xx; `driver verify` exits 1 on FAIL and 0 on PASS. `driver help` lists the 15 commands:

| command | does |
|---|---|
| `driver status` | where the context window stands (the default command) |
| `driver chat` | an interactive session with live lifecycle events; ctrl-d leaves |
| `driver send "text"` | one message |
| `driver watch` | follow the lifecycle event stream |
| `driver handoff [reason]` | hand off now |
| `driver model [provider:id]` | show or switch the model of the current window |
| `driver models` | the catalog, with windows and prices |
| `driver inject "text"` | queue an operator line for the next turn |
| `driver cost` | the economics report: spend per hour, API against subscription |
| `driver balance` | the DeepSeek account balance against the driver's own arithmetic; another provider has no balance endpoint, and a failed DeepSeek read is an error |
| `driver verify` | check every node the log lists against its name and its parents |
| `driver log [session]` | the raw DAG nodes |
| `driver sessions` | every session in the DAG, with its lineage |
| `driver transcript` | the current window's messages |
| `driver open` | open the web UI |

To soak a running daemon, build `soak` and a daemon with the race detector, start the daemon, and drive it with `soak`. The daemon runs in the foreground until it is stopped, so start it in a second terminal, or in the background (`&`) and wait for its banner:

```sh
go build -o bin/soak ./cmd/soak
go build -race -o bin/driverd-race ./cmd/driverd
./bin/driverd-race -root /opt/driver/dev -window 5000    # in a second terminal
./bin/soak -n 60 -seed 11 -conc 3 -ctrl 15 -sweep
```

`soak` flags: `-n` (turns, default 40), `-seed` (default 1), `-conc` (concurrent senders, default 1), `-ctrl` (percent of turns that are control actions, default 12), `-sweep` (send every kind of input at least once before sampling), `-pause`, `-addr` and `-dry` (print the plan and send nothing).

## Packages

| package | what it is |
|---|---|
| `cmd/driverd` | the daemon: boots on an install root, owns all session state, serves the API, the event stream and the web UI |
| `cmd/driver` | the terminal client; every command is an HTTP call to the daemon |
| `cmd/driver-install` | the installer, run as root: builds the install root and writes the install record |
| `cmd/soak` | drives a running daemon through a long, seeded conversation with adversarial inputs and control actions |
| `internal/config` | reads `driver.json` and the API keys |
| `internal/dag` | the append-only, content-addressed store and its verification |
| `internal/ident` | the install identity: the record, the local account authority, the lease and the claim on the root |
| `internal/llm` | provider-neutral messages, rendered for Anthropic, DeepSeek, xAI and Gemini over plain HTTPS, and the model catalog |
| `internal/memory` | the `mem://`, `txt://` and `dag://` addresses and the directories under `var/` they resolve to |
| `internal/memory/mark` | line-span citations into a frozen transcript (no caller at run time yet) |
| `internal/metrics` | one record per API call, and the economics report |
| `internal/owneronly` | creates the daemon's files and directories under `var/` as 0600 and 0700, whatever the umask |
| `internal/perm` | the permission model as data: actors, roles, capabilities and scopes (at run time only its registry of memory roots is used) |
| `internal/seal` | the seal that ties a file in the memory tree to its node in the DAG |
| `internal/server` | the JSON API, the server-sent events stream and the embedded web UI |
| `internal/session` | the lifecycle engine: iterations, the budget, thresholds, handoff, subagents and closing a window |
| `internal/tools` | the agent's tools |

## Tests

```sh
make test-unprivileged    # every test but the four install-root tests: no install root, no sudo
make race-unprivileged    # the same under the race detector
make counts    # the same with -json into bin/test.json, then the pass, fail and skip counts and go test's exit status; make exits 2 when go test fails
make vet    # go vet ./...
make test    # go test ./...: the full suite, the four install-root tests included
make race    # go test -race -count=1 ./...
```

`make test-unprivileged` needs no install root and no sudo, and calls no sudo. It passes when an ordinary user who owns the checkout runs it. As root, two installer tests fail, by design: under root they would measure nothing. As a user who does not own the checkout, three other tests fail where they build the daemon or list its packages: git refuses to read a repository another user owns, and the build stops with `error obtaining VCS status`. As root on a checkout another user owns, both happen: five fail. The full suite (`make test`, `make race`) runs four tests more. Four tests in `cmd/driverd` need an install root and passwordless sudo: `TestSeamHoldsAnIssuedIdentityForTheProcessLifetime`, `TestSeamRefusesWhenDriverJSONDisagreesWithTheRecord`, `TestBootSeatsEveryRuntimeWritePathInsideTheMutableHalf` and `TestBootRefusesAnUnmigratedConfiguration`. Without both they fail rather than skip, by design, so on a machine without them `make test` and `make race` exit non-zero with exactly those four failing, and each failure says what it needs.

**If passwordless sudo works on your machine, `make test` and `make race` use it, and they perform root operations.** With no `DRIVERD_SEAM_ROOT` the four tests build a throwaway install root under `$TMPDIR` with `sudo` and remove it afterwards with `sudo rm -rf`. With `DRIVERD_SEAM_ROOT=<root>` (or `make seam ROOT=<root>`, which runs the tests whose names contain `Seam`) they use that root, and they still need passwordless sudo: they replace its `driver.json` with `sudo` for each test and put back its content and its mode afterwards, keep their test key in `var/seam-test-secrets.txt` (never in `var/secrets.txt`) and remove it, and boot a daemon on that root. They refuse a root whose claim file, `var/uspcs.lock`, exists: stop the root's daemon first (SIGINT or SIGTERM releases the claim), and if it was killed, remove the file yourself. They used to remove it, which took the root from its running daemon and booted a second daemon on its store. To run the suite without handing it root, run `make test-unprivileged`, or run it in a container as an ordinary user:

```sh
docker run --rm -v "$PWD":/src -w /src golang:1.26 sh -c \
  'useradd -m -u "$(stat -c %u /src)" builder &&
   runuser -u builder -- env HOME=/home/builder PATH="$PATH" make test-unprivileged'
```

The image runs as root by default, and as root on your checkout 5 tests fail (see above). `docker run --user 1000` alone fails sooner: `HOME` is `/`, and the Go build cache cannot be made there. The recipe makes a user with a home directory and the uid that owns your checkout, so that it can write `bin/`. It needs a checkout that, as the container sees it, a uid other than 0 owns. Under rootless docker or podman your checkout shows as root's inside the container, and the recipe stops at `useradd` with `UID 0 is not unique`; there, run `make test-unprivileged` as the image's root (`docker run --rm -v "$PWD":/src -w /src golang:1.26 make test-unprivileged`): on a checkout root owns, the two installer tests fail, by design, and the rest pass (measured on a root-owned copy).

To count a run: `out=$(mktemp -d)/test.json`, then `go test -json ./... > "$out"`, then `grep -c '"Action":"pass","Package":"[^"]*","Test":' "$out"`, and the same with `fail` and `skip`. The file goes under a new temporary directory, not into the checkout. That counts top-level tests and subtests together, as the CHANGELOG does; `make counts` does it for the unprivileged set. `TestTheLayoutRenders` skips without `/usr/bin/tree`. `make race` runs one more test, which builds only under the race detector. A run removes the daemon binary it builds under `$TMPDIR`. CHANGELOG.md has the counts.

## License

MIT License — see [LICENSE](LICENSE).
