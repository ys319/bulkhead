# Spec draft for the rewrite (Go, talking to the Docker Engine API directly)

- Date: 2026-11-12
- Status: **draft** (not a decision; it becomes ADRs once the open questions in §12 are settled)
- Premises (2026-11-12): Go is the first choice of language; Docker is driven through the Engine
  API directly, not through the CLI or Compose. Compatibility with the TypeScript version is not
  guaranteed, but it must be possible to take over existing environments.
- Decided 2026-11-12:
  - **The override is dropped** (no environment uses one today. Another route for fine-grained
    settings is no more than a nice-to-have and is not in the first version — §5).
  - **Migration takes over only the settings and the volumes** (containers are safe to
    recreate — §11).
  - **bulkhead itself must not become an entry point for a supply-chain attack** — added as a
    design requirement (§15). The measures rest on two things: fewer chances to take in a bad
    version, and noticing when one has been taken in. **Reducing the number of dependencies is
    not the main measure.**
  - The Engine API client is Docker's official `moby/moby/client`, and the TUI uses Bubble Tea
    (what is maintained and comes from a reliable publisher does get used).
  - The development environment comes from the devShell in flake.nix (not from home-manager —
    §14).
  - The TypeScript version's repository is renamed to `bulkhead-ts` and set aside; this
    repository becomes `bulkhead`.
- Windows can be verified on a real machine (given a build). Cross-building has been confirmed
  (§2).
- Links to the TypeScript version's documents point at its checkout next door
  (`../bulkhead-ts/`).
- Starting points (TypeScript version): [tool-design](../../bulkhead-ts/docs/tool-design.md) (its spec), [threat-model](../../bulkhead-ts/docs/security/threat-model.md),
  [rename-resource-id](../../bulkhead-ts/docs/research/rename-resource-id-2026-10-08.md), [feature-recon](../../bulkhead-ts/docs/research/feature-recon-2026-10-01.md),
  and the four items under "design from scratch in the rewrite" in `.claude/ACTIVE_DESIGN.md`.

## 1. What stays and what changes

**Stays** (the boundary itself):

- The threat model and its five invariants (threat-model, "Preconditions of the boundary").
- The two containers, holder + dev. Only holder has `NET_ADMIN`; dev runs with `cap_drop: ALL` +
  `no-new-privileges` and shares holder's netns. Published ports are on the holder side.
- The contents of `containers/` (`firewall.sh` / `healthcheck.sh` / dev's Dockerfile /
  `bh-guest`). They do not depend on the language, so they are carried over as they are and
  embedded in the binary.
- Connections are SSH; the volumes are workspace / home / nix + hostkeys; one machine key pair +
  a registry of public keys.

**Changes**:

| Item | TypeScript version | Rewrite |
| --- | --- | --- |
| Distribution | clone + `vp install` + a link to the checkout | a single binary (with `containers/` embedded) |
| Driving Docker | child processes of `docker` / `docker compose` | the Engine API (Go client) |
| Describing the setup | a generated compose.yaml + the user's override | container specs built from the settings go straight to the API. The override is dropped |
| Identifying resources | derived from the name | an id (separate from the name) + ownership labels |
| Host → guest handover | environment variables + a bind + two volumes | gathered into one read-only volume (§6) |
| Setting data aside | two families: backup / restore and export / import | one bundle format and one set of plumbing (§8) |
| Tokens | two families: `github` and `token` | two menus, variables and secrets, over a single handover (§7) |
| remote | gathered under `bh remote ...` as a separate family | only registration is `remote`; operations use the same commands as local (§9) |

## 2. What was confirmed (2026-11-12)

| Claim | Basis | Confidence |
| --- | --- | --- |
| The Go client is `github.com/moby/moby/client` (the old `github.com/docker/docker/client` stopped being updated at v29). It is created with `client.New(client.FromEnv)`, and API version negotiation is on by default | [pkg.go.dev](https://pkg.go.dev/github.com/moby/moby/client) (v0.6.2, supports API 1.40–1.56) | Primary source |
| `FromEnv` reads only `DOCKER_HOST` / `DOCKER_API_VERSION` / `DOCKER_CERT_PATH` / `DOCKER_TLS_VERIFY`. It does not read the docker context (currentContext in `~/.docker/config.json`) | Same (no mention of contexts) | Confirmed that the primary source does not mention it. bh resolves it itself (next row) |
| The docker CLI picks its endpoint as **`DOCKER_HOST` > `DOCKER_CONTEXT` > currentContext in config.json > the default**. A context is stored as `Endpoints.docker.Host` in `<DOCKER_CONFIG or ~/.docker>/contexts/meta/<sha256 of the name>/meta.json` | Measured (docker CLI 29.8.1 — created contexts in a temporary config directory and checked the endpoint under combinations of the environment variables) | Measured. The same order is implemented in `internal/engine` and pinned by tests. Contexts with TLS or `ssh://` are not supported (bh stops with an error) |
| `POST /containers/create` has `NetworkMode: container:<id>`, Healthcheck, DeviceRequests, GroupAdd, Sysctls, Tmpfs, Init, SecurityOpt, CapAdd / CapDrop, RestartPolicy and PortBindings | [The OpenAPI definition of Engine API v1.52](https://docs.docker.com/reference/api/engine/version/v1.52.yaml) | Primary source |
| `version` of `POST /build` is `1` (classic, deprecated, the default) or `2` (BuildKit). The `session` parameter is not in the OpenAPI definition | Same | Primary source. That sending a local context with BuildKit needs a session implementation is secondary information — **needs a spike** |
| `GET /system/df` can be narrowed with `type` (it can return volumes only) | Same | Primary source |
| The daemon at hand is API 1.56 and its default builder is BuildKit (`Builder-Version: 2` in `_ping`) | Measured (Docker Desktop, Engine 29.9.3) | Measured |
| The existing workspace / home / nix / hostkeys volumes carry four compose labels (project / volume / version / config-hash); the `_github` volume has no labels. There is one holder image per environment | Measured (`docker volume inspect` / `docker image ls`) | Measured |

**Measured size of the dependencies** (2026-11-12 — Go 1.26.10; the modules that ended up in the
binary were counted with `go version -m`, for a minimal program that only sends `_ping` to the
Engine and for programs that merely import a library).
**These numbers are for reference and do not decide the choice** (decided 2026-11-12 — the policy
in §15: use the official client and Bubble Tea):

| Subject | Modules in the binary (windows/amd64) | Notes |
| --- | --- | --- |
| The official client `moby/moby/client` v0.6.2 | 20 (48 in the build list) | five OpenTelemetry modules, containerd/errdefs, opencontainers, go-winio and others |
| An implementation of our own that points the standard library's `net/http` at the unix socket | 2 (go-winio, x/sys). 0 on Linux / macOS | go-winio is needed only for the named pipe |
| Bubble Tea v1.3.10 / v2.1.1 (`charm.land/bubbletea/v2`) | 19 / 15 | |
| tview / tcell | 9 / 7 | |
| `golang.org/x/term` / `golang.org/x/crypto/ssh` | 2 / 1 | maintained by the Go team |

Both minimal programs build without cgo for linux/arm64, windows/amd64, windows/arm64 and
darwin/arm64 (5–7 MB), and the linux build connected to the daemon at hand. **Running them on
Windows and macOS has not been checked.**

Since 1.19, Go's `os/exec` refuses an executable that resolved to the current directory, with
`ErrDot` (the same goes for `.\go.exe` on Windows — [pkg.go.dev/os/exec](https://pkg.go.dev/os/exec)).
The path that [ADR 0040](../../bulkhead-ts/docs/decisions/0040-windows-process-spawn.md) patched in the TypeScript version is closed by the standard
library (how empty or relative elements of PATH are handled is to be checked at implementation
time).

## 3. Resource model

An environment has an **id** (identifies its Docker resources and data; never changes after
creation) and a **name** (what people use; can be changed). A new id is a short random value (12
hex digits); an environment taken over from the TypeScript version has **id = its old name** (as
agreed in rename-resource-id — no data migration at all).

| Resource | Name | Notes |
| --- | --- | --- |
| Network | `bulkhead-<id>` | a bridge per environment (the resolver is read at run time — see the pitfall index) |
| Containers | `bulkhead-<id>-holder` / `bulkhead-<id>-dev` | |
| Volumes | `bulkhead-<id>_{workspace,home,nix,hostkeys,inject}` | the separator is `_`, as in the TypeScript version (compose's default). Kept so that volumes can be taken over |
| Images | `bulkhead-holder:<asset hash>` / `bulkhead-dev-base:<asset hash>` / `bulkhead-<id>-dev:<hash>` | holder is shared too (the TypeScript version built the same image for every environment) |

**Labels** (put on every newly created resource. The prefix is `io.github.ys319.bulkhead.` —
decided 2026-11-13. Builds before that used `bulkhead.`. Containers are recreated at the next
`bh up` and get the new labels, but volumes and networks keep the labels they were created with,
so whatever reads labels (`prune`) handles both prefixes, plus the compose labels on volumes that
came from the TypeScript version):

- `owner=<ID of the settings directory>` — ownership can be decided even when several settings
  directories share one daemon (the condition for reintroduction in
  [ADR 0039](../../bulkhead-ts/docs/decisions/0039-remove-prune.md)).
- `env=<id>` / `role=holder|dev|workspace|...`
- On containers, `spec=<hash of the container spec>` — used to detect drift between the settings
  and what actually exists, and to decide whether a container has to be recreated (the role
  compose's config-hash played).

**A volume's labels cannot be changed after creation.** Volumes that were taken over get no
ownership label, so what they belong to is traced from the settings side (the environment
directory). If bulk cleanup (prune) comes back, its targets are only "resources whose owner is
this settings directory and that no environment refers to", and **a resource without labels is
not removed even if its name starts with `bulkhead-`** (it is listed, to be removed by hand).

**The environment directory's name is the id** (a proposal — stage 1 was implemented this way.
It can still change before a release): `name` lives inside `environments/<id>/env.json`.

- Renaming becomes rewriting one field of env.json (an atomic write) + regenerating the ssh
  config fragment; neither a directory rename nor any Docker operation is needed.
- Even when env.json is broken the id can still be read, so the resources of a broken
  environment are not lost track of (the "most important open question" of rename-resource-id
  disappears by construction). A broken environment is shown under its id.
- The cost: when editing by hand, the directory name of a new environment does not tell you
  which one it is (look it up with `bh path <name>`). Duplicate names are stopped by validation
  at load time.

### Layout of the settings directory (as implemented in stage 1)

```
<settings directory>/
  bulkhead.json                  # {"version": 1, "id": "<12 digits>"} — the mark of the rewrite, and the value of the owner label
  settings.json                  # settings that apply to every environment on this machine (absent until changed — "The machine's settings" below)
  run/<id>/forward-<name>.lock   # the lock held by the bh that has that set's forwards open (forward in §9)
  environments/<id>/env.json     # an environment's settings. Has "version": 1 and "name"
  id_ed25519, id_ed25519.pub     # the machine key (generated by bh in Go. The TypeScript version's can be used as it is)
  keys.json                      # additional public keys (same shape as the TypeScript version)
```

- The settings directory is **in a different place from the TypeScript version's** (decided
  2026-11-12): `BH_CONFIG_DIR` > `%APPDATA%\bh` > `$XDG_CONFIG_HOME/bh` > `~/.config/bh`. The
  TypeScript version's `BULKHEAD_CONFIG_DIR` is not looked at (§11).
- **A settings directory that has environments but no `bulkhead.json` is taken to be the
  TypeScript version's, and is neither read nor written** (with the separate location this does
  not normally happen; it is a backstop for when `BH_CONFIG_DIR` points at the TypeScript
  version's location). An env.json without `version` is listed as broken.
- env.json is the TypeScript version's fields (sshPort / publish / restart / authorizedKeys /
  gpu / cdiDevices / dockerSocket; for a remote, host / sshPort) plus `version` and `name`. An
  unknown field is an error (a typo made while editing by hand is not silently ignored). When
  writing, every field is written out.
- An unreadable env.json does not stop the other environments (it is listed as broken, under its
  id; `bh path <id>` and `bh destroy <id>` work). Duplicate names, and duplicate sshPort values
  among local environments, fail the load as a whole.

### The machine's settings (`settings.json`, decided 2026-11-25)

The place for **settings that apply to every environment on this machine**, as opposed to
per-environment ones. They are not part of an environment, so they are not included in copies,
snapshots or exports, and another machine has its own values (so that machines with different
amounts of memory can use different values).

```json
{ "version": 1, "shmSize": "8g" }
```

- **`shmSize`** — the size of dev's `/dev/shm` (`HostConfig.ShmSize`). The default is **8g**,
  the minimum 64m (Docker's default). It is written as a number and `m` / `g` (`512m`, `16g`).
  - What prompted it: an agent inside an environment hit the 64MB limit in a test. Training and
    preprocessing have hit it before as well (browser tests, DataLoader workers and so on. The
    symptom is a crashed tab or a Bus error, which does not tell you what ran short).
  - **It is a limit, not a reservation.** `/dev/shm` is a tmpfs and uses memory only for what is
    written. dev has no memory limit, so widening it does not change the boundary (a process
    inside could already use up the memory with ordinary allocations). The only added risk is
    that files left in `/dev/shm` keep occupying memory until the container restarts.
  - Why it is not a per-environment setting: whether it is enough depends on the machine's
    memory, and no case comes to mind where it should differ by environment. If that is ever
    needed, a field of the same name can be added to env.json and used when present.
  - Not applied to holder (nothing of the user's runs there). Widening it with `--ipc=host` is
    not an option — doctor fails that setting as a breach of the boundary.
  - It is part of the container spec, so **changing it changes dev's spec hash**. An existing dev
    keeps the size it was created with; doctor warns that it "differs from the current
    settings", and it is recreated at the next `bh restart` (or a `bh up` that notices the
    change). Unlike an environment's settings, it is not "locked while running" — otherwise it
    could not be changed without stopping every environment.
  - Adding this field changed the spec hash in itself, so a dev created by an earlier build is
    recreated at the next `bh up` (volumes are not touched).
- It is read the same way as env.json: an unknown field is an error, and `version` is required.
  Fields that are not written take their defaults. With no file, everything is the default, and
  reading alone does not create the file.
- **An unreadable settings.json keeps every environment from starting** (dev is not created with
  guessed values). `bh settings --shm-size` also stops without overwriting it (what was edited
  by hand is not silently clobbered). The machine section of doctor reports it as a fail.
- Operations: `bh settings` (show) / `bh settings --shm-size 16g`. In the TUI: System →
  Settings → Shared memory.

## 4. Lifecycle (the procedures over the Engine API)

The layer that builds container specs from the settings is made of **pure functions** (the
counterpart of the TypeScript version's `generate.ts`; the fields that bear on the invariants are
pinned by the tests here). The layer that touches Docker is separated by an interface and tested
automatically with a fake.

**up**:

1. Read and validate the settings. Build the container specs and their hashes.
2. Make sure the images are there (build if the tag for the asset hash is missing; the
   environment's image too if there is a dev.Dockerfile).
3. Make sure the network and the volumes are there (create them with labels if missing).
4. Bring the contents of the inject volume in line with the state on the host (§6).
5. holder: if a container with the same spec hash exists, start it; if it differs, recreate and
   start it. **Wait until it is healthy.** If it does not become healthy, fail with the tail of
   holder's log and do not touch dev (bh now holds the start gate that compose's
   `depends_on: service_healthy` used to provide).
6. dev: create it with `NetworkMode: container:<holder's ID>`. **Whenever holder is recreated,
   dev is always recreated too** (the reference is by ID). Even when holder was only restarted,
   dev is started again (the netns changes).

**down**: stop dev, then holder. **Nothing is removed** ([ADR 0041](../../bulkhead-ts/docs/decisions/0041-stop-keeps-containers.md)
holds unchanged when talking to the API directly — removing the containers would make the
volumes look unused).

**restart**: stop → remove both → up. Both are always recreated. `--rebuild [--pull] [--no-cache]`
rebuilds the images as well (absorbing the TypeScript version's `rebuild`).

**reset**: remove the containers → remove home and nix → recreate the containers (without
starting them).

**destroy**: revoke the secrets → remove the containers, volumes, network and the environment's
image → remove the environment directory → clean the matching lines out of known_hosts →
regenerate the ssh config fragment.

**Settings that cannot be changed while running** (the TypeScript version's
`LOCKED_WHILE_RUNNING`): the line is drawn in the same place.

Points to note:

- **When the restart policy brings containers back automatically, the start gate is not
  evaluated** (threat-model — a window of up to about 35ms as measured). compose uses the same
  `container:<id>` internally, so going to the API directly is expected to make this neither
  better nor worse. **Needs measuring.**
- Operations that hand over the terminal (root-shell, following logs) connect the exec / logs
  APIs to the terminal ourselves. This needs raw mode and following the terminal size, and the
  Windows console is the biggest unknown.
- Interactive SSH still calls the system's `ssh` (so that ssh itself resolves ProxyJump and the
  like from `~/.ssh/config`). Key generation is done in Go (`internal/sshkey`). The plan was to
  do the cleanup of known_hosts in Go as well and so remove the dependency on `ssh-keygen`; as
  implemented, `bh destroy` and `bh remote remove` still call `ssh-keygen -R` for it (a failure
  is ignored, and the old entry just stays), so `ssh-keygen` is still a requirement (README).

## 5. Dropping the override (decided 2026-11-12)

`compose.override.yaml` and `bh compose` go away. No environment uses an override today.

- Gained: "the user's override can disable the invariants" (limitations) disappears. What can be
  written in the settings is exactly what bh knows about.
- Lost: the escape hatch of arbitrary compose syntax.
- **Another route for fine-grained settings is not in the first version.** When something turns
  out to be needed, it is promoted to a first-class field of env.json (the same path as GPU = ADR
  0019 and the Docker socket = ADR 0029). The candidates are additional mounts (feature-recon ④ —
  the threat model has to be revisited first) and additional published ports (placed on the
  holder side). No general "field where anything can be written" is made — it would bring back
  an opening through which the invariants can be broken.
- doctor's checks of the actual state stay — to catch containers recreated by hand with the
  docker CLI, and bugs in bh itself.

## 6. Handing things from the host to the guest (the inject volume)

The TypeScript version has four routes (the environment variable `SSH_AUTHORIZED_KEYS`, the bind
of init.sh, the `_github` volume and the `_tokens` volume). The proposal is to gather them into
**one volume mounted read-only** (`/etc/bulkhead/inject/`):

```
/etc/bulkhead/inject/
  authorized_keys     # sshd's AuthorizedKeysFile points here
  init.sh             # the shared initialization hook
  env                 # one NAME=value per line (variables and secrets)
  github/token, meta  # for git's credential helper and GH_TOKEN
```

- **Adding and removing keys takes effect without recreating the container** (in the TypeScript
  version it is an environment variable, hence "reboot to apply").
- **The host's file system is no longer bind-mounted** (except for the opt-in Docker socket).
  Windows drive letters, and path mismatches when bh runs from inside a container, go away.
- The direction stays one-way, host → guest (ADR 0035). The list of handovers becomes a single
  line.
- For writing, the proven method is the TypeScript version's: a throwaway container,
  `--network none`, contents over stdin. Sending an archive through the API to a container that
  is not running (no process has to run) **needs a spike**.
- Whether sshd's StrictModes accepts an authorized_keys on a volume **needs checking on a real
  machine**.

## 7. Values passed to an environment: var / secret / token

**Decided and implemented (2026-11-13; not checked on a real machine — §13).** The direction is
the maintainer's: "Issuing tokens does not belong under secret. Keep secret and token apart. var,
secret and token each mean something different, so they stand as three meanings and three
routes." The earlier proposal (making GitHub one of the services of secrets) is not adopted.
Unifying the handover (§6) is put off (decided 2026-11-13) — this section stands on today's two
volumes.

### Three meanings

| | var | secret | token |
| --- | --- | --- | --- |
| What it is | an environment variable that is not secret | a secret value the user already has | a credential a service **issues for this environment** |
| What bh knows | the name and the value | the name and the value | per service: how it is issued, how it is verified, its expiry, how it is refreshed and revoked |
| Operations | `set` / `unset` / `list` | `set` / `remove` / `list` | `set` / `refresh` / `remove` / `list` |
| Where it is kept | env.json (carried along by a `create --from` copy) | `secrets.json` (0600; carried by neither copies nor snapshots) | `tokens.json` (0600; likewise not carried) |
| Is the value shown | yes | no | no |
| destroy / archive | destroy: goes with the settings. archive: stays | destroy: goes. archive: stays | revoked, for services that can revoke |

Inside the environment, all three arrive as **environment variables** (from the next new shell;
a shell that is already running keeps the old values). A token also has a per-service receiving
end (for GitHub, git's credential helper).

- A name can be defined by only one route. The variable names a token provides (`GH_TOKEN` and
  the like) cannot be used for a var or a secret, and a name that exists as a var cannot be used
  for a secret (or the other way round).
- A value is a single line (no newlines or control characters). Spaces and symbols are allowed
  (the current restriction, "no spaces and no `'`", goes away by fixing the quoting on the
  reading side inside the environment).

### Commands

```
bh var list <env>
bh var set <env> <KEY> <VALUE>
bh var unset <env> <KEY>

bh secret list <env>                  # names only
bh secret set <env> <NAME>            # the value is typed without echo on a terminal, otherwise read from standard input
bh secret remove <env> <NAME>

bh token list [<env>]                 # service, preset, scope, expiry
bh token set <env> <service> [<preset>] [--owner …] [--days …] [--no-open]
bh token refresh <env> [<service>]
bh token remove <env> [<service>] [--yes]
```

**Missing arguments are not asked for interactively** (decided 2026-11-13 by the maintainer. It
was first built as "ask for whatever was left out, in order", and after also considering
extending that to every command, it was withdrawn — choosing is the job of **shell
completion**). When something is missing, bh reports a usage error that says what is missing and
what can be chosen. `<service>` can be left out only when the environment has exactly one token.
The word order stays verb first (not `bh <env> …` — decided the same day).

**Help**: the CLI is for situations where the TUI cannot be used, so what one relies on is help
first, before completion (2026-11-13, the maintainer). `bh help` prints the list;
`bh help <command>` and `bh <command> --help` (`-h`) print that command's part — to standard
output, with exit code 0, and without doing anything. Commands with subcommands, and
`configure`, print their own usage text; the others print their own entry from the list (the
text lives in one place, so it cannot disagree with the list). `--help` works even in the middle
of the flags (`bh create web --port 1 --help` creates nothing). What follows `bh ssh <env>` is a
command to run on the other side, so bh does not take a `--help` there.

**Completion** (`bh completion zsh|bash|powershell`): the script on the shell side is only an
entry point; bh itself answers with the candidates (`bh __complete -- <the words typed so far…>`).
From its tables and the settings directory it offers, position by position: commands and
subcommands (with descriptions), environments (those that fit the command — for `up`, ones that
are not archived; for `unarchive`, ones that are), services, that service's presets (with a
description of what each allows, weakest first), the tokens, variable names, secret names,
snapshots (`latest` too for `rollback`) and keys the environment has, and flags and their
values. It touches neither Docker nor the credential store. The script is registered for `bh`
and also for the name it was called by (`bh-darwin-arm64` before it is installed, for example).
Some versions of PowerShell cannot pass an empty argument to a program, so "the cursor is after
a space" is conveyed with `--new-word`. Where bh has no candidates, PowerShell falls back to
file-name completion (returning an empty string to stop that makes pwsh 7.6 throw an exception).
bash has nowhere to show descriptions, so it gets names only. The order is the order bh answered
in (`compopt -o nosort` — from bash 4.4; before that it becomes alphabetical). No completion
package was adopted (2026-11-13 — the completion-only ones have either stopped being updated or
assume cobra, and there is not enough reason to move the whole CLI to cobra).

- `set` (`set`, not `add` — there is one per environment and service, and running it again
  replaces it; it also lines up with `set` for var / secret): open the issuing page (with the
  fields that can be filled in already filled) → the user issues the token and pastes it → ask
  the service to verify it → show what was learned (owner, scope, expiry) → record it and put it
  into the environment. If the environment already has a token for the same service, bh says
  that it will be replaced, and revokes the previous one after the swap.
- `refresh`: **reissue the same token on the service's page and paste it** (what it specifies
  stays; the value and the expiry are new). The difference from `set` is that "what the token
  carries" does not change. bh verifies what was pasted and points out anything that differs
  from the previous record (owner, scope). If the previous value is still alive, it is revoked.
- `remove`: take it out of the environment, and revoke it where the service can. For services
  that cannot, bh shows where to delete it.
- `list`: marks tokens that expire soon (within 7 days) or have expired. doctor and the TUI warn
  about the same ones.

### Presets

Rules:

1. A preset is a name for "what this token lets code inside the environment do to the outside".
   It is named after the furthest-reaching act among the things it allows.
2. One word. Within a service they stack up from small to large (a later one includes the
   earlier ones). **Some services have no presets** — when the issuing page is helpful enough,
   and bh cannot fill in the fields or there is no point in doing so (Hugging Face). In that
   case there is no "preset" step and a third argument is not accepted. The list shows the kind
   learned from verification (what the service says).
3. `read` means "can only read" in every service. Beyond that, the names are those of acts in
   that service.
4. **Nothing that lets an environment widen its own permissions, or reach other secrets, goes
   into any preset.** To add such a thing, the user adds it on the issuing page at their own
   discretion.
5. There is no default. On the screen where one is chosen, each preset shows "what can happen"
   in one line.
6. The preset bh records is "what was asked for". The actual scope and expiry are recorded
   separately, as far as verification reveals them, and shown.

**GitHub** (`github`. A fine-grained personal access token. The variable `GH_TOKEN` and git's
credential helper)

| Preset | Permissions filled in on the issuing page | What can be done from inside the environment |
| --- | --- | --- |
| `read` | Contents: read | clone / fetch of private repositories |
| `push` | Contents: write, Actions: read, Commit statuses: read | In addition: pushing commits, branches and tags (unprotected branches can also be rewritten and deleted), and reading CI results, logs and artifacts |
| `contribute` | The above plus Pull requests: write | In addition: creating, updating, commenting on and reviewing pull requests. Merging too, if the rules allow it |

- Names: the TypeScript version's `push+pr` becomes `contribute` (converted during migration).
- **Reading CI (Actions: read / Commit statuses: read) is included from `push` up** (the
  maintainer's direction — so that "push, look at CI, fix" can be done in one go). These are
  read-only permissions: no re-running, cancelling or approving. The added exposure is the logs
  and artifacts of every run in the selected repositories (secrets printed by mistake, data that
  CI handled). **Once a token can push, it can rewrite and push the code that existing workflows
  run (test and build scripts), and so run code under the secrets those workflows are given** —
  compared with that, what adding read access changes is small. It is not in `read` (that preset
  is often given for other repositories, to fetch dependencies, and their CI is none of this
  environment's business).
- Why `push` and `contribute` are separate: Pull requests: write can submit reviews in the user's
  name (including approving other people's PRs). An environment that only needs to push does not
  get it.
- In none of them: Workflows (can take secrets out through CI), Secrets, Administration,
  Webhooks.
- Issues is not included (Pull requests: write is enough for commenting on PRs).
- The user selects the repositories on the page (the URL cannot fill that in — confirmed in the
  official documentation). There is one owner (`--owner`; your own account if omitted). The
  default expiry is 30 days (`--days`).
- Verification and revocation stay as they are (reading the owner, expiry and repositories
  through the API / `POST /credentials/revoke`).
- `refresh`: uses Regenerate on the token's page (**the repository selection is kept** —
  confirmed by the maintainer, 2026-11-13; the official documentation does not say). The token's
  page is `…/settings/personal-access-tokens/<ID>`, but there is no way to learn that ID from
  the token itself, so bh opens the list page and guides by name: "open `bh-<env>-…` and press
  Regenerate".

**Hugging Face** (`huggingface`, or `hf` for short. The variable `HF_TOKEN`)

- **There are no presets** (decided 2026-11-13 by the maintainer — the issuing page is more
  helpful than GitHub's, so opening it is enough). `bh token set <env> huggingface` opens the
  tokens page, and the user picks the kind (read / write / fine-grained) there. bh reads the kind
  of the pasted token through the API, records it and shows it in the list.
- There is no expiry. Revocation is possible through the API (`POST /api/credentials/revoke`, no
  authentication needed — confirmed in the official documentation). bh does not revoke Hugging
  Face tokens today, so this becomes possible.
- `refresh`: reissue it with Manage → refresh on the page and paste it.

**Cloudflare** (`cloudflare`. The variable `CLOUDFLARE_API_TOKEN`)

- The issuing page can be opened with fields filled in (`permissionGroupKeys`, the name, the
  account and zone scope — confirmed in the official documentation). Verification is through the
  verify API (status and expiry).
- The token cannot revoke itself (that needs the token-management permission, which is not
  included). `remove` shows where in the dashboard to go. `refresh` is Roll in the dashboard.
- **Deferred** (decided 2026-11-13 — the main use is deploying with wrangler. When it is added,
  the starting point is a preset called `wrangler` (the set of permissions that deploying with
  wrangler needs)).
- The account ID (`CLOUDFLARE_ACCOUNT_ID`) is not secret, so it is passed as a var.

### What to decide when adding a service

A service is defined in one place: its name (and short alias) / its presets and what each
allows / the issuing page (the fields that can be filled in, and what the user chooses) / how it
is verified and what that reveals / the variable name it provides and its receiving end / how it
is refreshed / how it is revoked (through the API, or by hand) / the default expiry.

### Storage (decided 2026-11-13)

**The authoritative copy stays on the host side** (as it is today), because the volume inside
the environment is a copy rewritten from the records at every start, and the value is also
needed for revoking on replacement or destroy. What changes is how the value is kept on the host
side.

**The values (of tokens and secrets) go into the OS credential store** (the maintainer's
direction: "if the OS has a keychain, I want to use it").

| OS | Where |
| --- | --- |
| macOS | Keychain (the login keychain) |
| Windows | Credential Manager |
| Linux | Secret Service (GNOME Keyring and the like; present in a desktop session) |

- What stays in files is **everything but the value**: the name, service, preset, owner, scope,
  expiry and the token's name. Lists, doctor and what the TUI shows need only the files and do
  not read the store. The value is read only when writing to the environment (set, refresh,
  `bh up`) and when revoking.
- An item is named "ID of the settings directory / ID of the environment / name". Items are
  separate per settings directory (those of a directory used for testing bh do not mix with the
  real ones). `remove` and destroy delete them.
- **Where the store cannot be used, the values go into a file (0600). The switch is never made
  silently.** This applies to machines used only over ssh (on macOS the keychain is locked),
  headless Linux and WSL. Which one is used is a per-machine setting, decided when the first
  value is stored: the store if it is usable; if not, bh stops and shows how to set it to keep
  values in a file. doctor shows which one is in use.
- The verification scripts use the file (they do not touch the user's keychain).

**What it protects against, and what it does not.**

| | File (0600) | Credential store |
| --- | --- | --- |
| Backups and syncing of the settings directory, an accidental commit to dotfiles | the plaintext goes along | it does not |
| The disk being taken (when it is not encrypted) | readable | encrypted with the login password |
| Showing up in a careless `cat` / `grep` | it does | it does not |
| A malicious program running on the host as the same user | readable | **not prevented on macOS** — below |
| Code inside the environment | readable (handing it over is the point; the only protection is the scope of the permissions) | same |

- The macOS keychain can restrict who may read an item by the app's signature, but bh is an
  unsigned standalone binary and reads and writes through the `security` command that comes with
  the OS. A program of the same user can read an item by calling `security`. **It is no
  protection once malicious code runs on the host** (keeping that from happening is bulkhead's
  job; this is outside what it protects).
- The volume inside the environment holds a plaintext copy (as today). The store protects only
  the copy on the host side.
- The machine key (`id_ed25519`) stays a file, because ssh reads it as a file.

**Implementation** (`internal/vault`): `github.com/zalando/go-keyring` v0.2.8 (decided
2026-11-13. The GitHub CLI uses it for the same purpose. On macOS it calls `/usr/bin/security`
and passes the value on standard input, not as an argument. It needs no cgo). The dependencies
that come with it are `danieljoos/wincred` and `godbus/dbus`.

**In the future: once the distributed binaries are signed, macOS can restrict who may read.** A
standalone CLI binary can be signed too (on macOS, signing with a Developer ID and notarization;
on Windows, Authenticode). With a signature, a keychain item can be tied to "only programs with
this signature" — but for that bh has to call the keychain API directly instead of going through
the `security` command. Getting and renewing certificates takes effort, so this is considered
when distribution (§10) is put in order.

### Records and migration

- **`github.json` is dropped** (decided 2026-11-13 by the maintainer). Tokens go into
  `tokens.json` whatever the service, secrets into `secrets.json`, vars into `vars` in env.json.
- `tokens.json` / `secrets.json` live in the environment's directory (0600; kept out of the
  build context). The values are in the credential store, and the files hold everything else. On
  a machine set to keep values in a file, they go into `values.json` (0600) in the same
  directory.
- **`bh migrate` converts from the TypeScript version**: `github.json` → token `github`
  (`push+pr` becomes `contribute`), kind `hf` in `tokens.json` → token `huggingface`, kind
  `custom` → secret. The values go into the credential store at this point.
- Environments already in bh's settings directory (created by an earlier build) go through the
  same conversion once, the first time they are read.
- After migration, the TypeScript version's files (the plaintext `github.json` and so on) remain
  in `environments.migrated/` (for `--undo`). No operation is made to delete them (decided
  2026-11-13 — once every migration is done, the user deletes the TypeScript version's settings
  directory as a whole).
- Where they are kept inside the environment (two volumes), and rewriting them from the records
  before a start, stay as they are.

### TUI

Three entries: Settings → Variables / Secrets / Tokens. Tokens has Add (choose a service → a
preset), Refresh and Remove, and shows the expiry.

### Not decided yet

- How the argument is written. Next to var, `<env>` is easy to confuse with environment
  variables (the maintainer). `<name>` collides with the names of secrets and vars. `<sandbox>`
  is the clearest, but together with "environment" in the texts that makes two names for one
  thing, so if it changes, the texts are aligned to "sandbox" as well (as a separate piece of
  work). For now it stays `<env>`.
- Whether to include Issues (not included now).
- Cloudflare (deferred).

## 8. Setting data aside (snapshots)

**Decided (2026-11-13, by the maintainer) and implemented.** The TypeScript version's backup /
restore and export / import have been merged into one thing, the **snapshot**. The earlier
proposal (keeping a set-aside copy of the three volumes inside the settings directory, and a
separate bundle for carrying around) is not adopted.

Direction (the maintainer's):

- The volumes rank workspace > home > nix, hostkeys in importance. For home, `.cache` and the
  like are dropped.
- Only export creates a `.tar.gz` outside. Export stands in for backup, and import is the
  operation that reads one in. There is little demand for moving an environment to another
  machine (the use is backup).
- Archiving is "reduce the space it takes and let it sleep"; the environment stays in the list.
- When restoring from a snapshot that leaves nix out, `init.sh` installs the tools again
  (even with home-manager or flakes this can be redone, so it is safe enough).

### What goes into a snapshot

| | Included | Not included |
| --- | --- | --- |
| Volumes | workspace, home | nix (large, and `init.sh` brings it back), hostkeys (not data but the environment's identity), the token volumes (the records on the host side are the authoritative copy) |
| Inside home | everything except what the next column lists | `.cache`, `.vscode-server`, what points at nix (`.nix-profile`, `.nix-defexpr`, `.nix-channels`, `.local/state/nix`), the completion mark of `init.sh` (`.config/bulkhead/initialized`) |
| Settings | `dev.Dockerfile` | env.json (settings are not carried — as decided for the TypeScript version on 2026-11-07), keys, tokens |

**What is left out of home is not touched when restoring either.** home has links that point
into the nix store (the `nix` command itself is behind one), and restoring home alone without
nix breaks them (the reason the TypeScript version "restores home and nix only as a pair"). So
the part that belongs to nix is left out of the snapshot of home, and that part stays paired
with "the nix volume that is there now":

- **Rollback** — the nix volume, and the nix state, caches and completion mark inside home, stay
  as they are. `init.sh` does not run again. If tools are missing, use `bh init`.
- **Unarchive and import** — the nix volume is brand new (from the image). The home volume also
  starts empty, so at the first start the image's home (including the initial nix state) goes
  in, and the snapshot is extracted on top of it. There is no completion mark, so `init.sh` runs
  and installs the tools again. **Tools installed by hand, without being written into `init.sh`,
  do not come back.**

### The file format (`internal/snapshot`)

A single gzip-compressed tar (`.tar.gz`). Its contents, in order:

```
snapshot.json          what this is a snapshot of (format version, kind, the environment's id and name, time, note,
                       the volumes included and the paths left out of each)
dev.Dockerfile         if there is one
volumes/<key>/...      the contents of each volume. The entries the container's tar produced, laid out as they are
                       with a prefix on their names (owner, mode and links stay as in the tar headers)
complete.json          the number of entries and bytes of each volume. Last
```

- It is written to `<name>.partial` and renamed once `complete.json` is in. A file under its real
  name is a complete one. For a file that was carried elsewhere, `complete.json` says the same
  thing.
- **`Verify` reads the file through to the end** (down to the checksum of the compression).
  Rollback and unarchive run it before deleting a single byte. Archive runs it on the file it
  has just taken, before removing the volumes.
- bh does not extract the contents on this machine. The volume parts flow from container to
  file, and from file to container, as a tar stream.
- The list of left-out paths comes from the file, so it is checked before use (it goes into the
  script that empties a volume).
- The file is 0600 and the directory that holds it 0700. home contains logins, keys and history.
  There is no encryption.

### Location and operations

Snapshots are at `snapshots/<the environment's id>/<UTC time>.tar.gz` in the settings directory.
They are not put inside the environment's directory because that is the build context of
dev.Dockerfile and goes away on destroy. **Snapshots remain after destroy** (insurance against
destroy). They are never deleted automatically.

| Operation | What it does |
| --- | --- |
| `bh snapshot create <env> [--note]` / `list [<env>]` / `remove <env> <name>` | take one from a stopped environment / list them / delete one |
| `bh export <env> [<file or directory>]` | write the same thing wherever you like (the only operation that takes data outside) |
| `bh rollback <env> <name \| latest \| file> [--only workspace\|home] [--no-snapshot] [--yes]` | put the environment's data back to a snapshot. **The current state is taken into a snapshot automatically first** (`--no-snapshot` skips that). A snapshot of another environment is refused |
| `bh archive <env> [--yes]` | take a snapshot → read it through to verify it → write `archived` into env.json → remove the containers, the network and the volumes other than hostkeys. It stays in the list as `archived` |
| `bh unarchive <env>` | verify → create the volumes and fill them → remove `archived`. If it fails partway, the mark stays and it can be run again |
| `bh import <file> [<name>]` | create a new environment with the default settings and put the `dev.Dockerfile` and the data in |

- Taking and restoring both happen **only while stopped** (as in the TypeScript version; while
  running, half-written files would be picked up).
- While archived, `up` / `restart` / `ssh` / `reset` / `snapshot create` and so on are refused
  and point to `bh unarchive`. The snapshot an archive rests on cannot be deleted with
  `snapshot remove`. doctor looks at that file instead of the containers (a fail if it is
  missing). The hostkeys volume and the port assignment remain, so the ssh identity does not
  change when the environment comes back.
- **Archiving revokes the environment's tokens** (decided 2026-11-13 — a sleeping environment
  does not keep a usable credential). That means the tokens of every service that can revoke:
  GitHub and Hugging Face (§7). They are revoked after the Docker side has been removed, and
  their records are deleted too. If the service does not respond, the record is kept with a
  warning, and `bh token remove <env> <service>` can retry. While archived, `bh token set` /
  `refresh` and `bh secret set` / `remove` are refused (there is no volume to put them into).
  Secrets and variables are kept and go into the volume at the `bh up` after unarchiving.
- TUI: Snapshot / Roll back / Archive under Maintenance, and Unarchive for an archived
  environment.

### How volumes are read and written (`ReadVolume` / `ReplaceVolume` in `internal/engine`)

GNU tar runs in a throwaway container that has only that volume (the same image as dev, no
network, `cap_drop ALL`).

- Reading: the volume is read-only and the only capability is `DAC_READ_SEARCH`. Paths are left
  out with `--anchored --no-wildcards --exclude`.
- Writing: the capabilities are `CHOWN` / `DAC_OVERRIDE` / `FOWNER` / `FSETID`. The volume is
  mounted at the same place as in dev (an empty volume receives the image's contents only when
  a container starts with it at that place). The script goes: check the location → delete
  everything but the left-out paths → check that it is gone → extract.

The Engine's archive API (the equivalent of `docker cp`) worked in a prototype (2026-11-13: a
volume can be read and written through a container that is not running. To restore owners as
they are, do not set copyUIDGID. An empty volume receives the image's contents at start, not at
create), but it was not adopted. The API has no way to leave paths out, so the caches would all
be read and then thrown away, and the contents of "hard links whose first name is a left-out
path" would be lost as well.

### reset (decided 2026-11-13: two levels)

The operation that "puts things back to the state the image provides". How far back is chosen
from two levels. workspace is never a target (that is destroy).

| | What is deleted | What stays |
| --- | --- | --- |
| `bh reset <env>` — tools | the nix volume. Inside home, the paths that snapshots leave out (the nix state, the caches, the completion mark of `init.sh`) | workspace, the data in home |
| `bh reset <env> --home` | the above plus the whole home volume | workspace |

- **The tools level loses nothing of the user's.** The nix state inside home is not "deleted"
  but **put back to what the image has** (`engine.RestoreFromImage` — it copies only those paths
  from the image's home), because links that match the new nix volume are needed. The home side
  is restored first, and then the nix volume is removed (if it stops partway, running it again
  finishes the job). `init.sh` runs again at the next start. It gives the same result as
  `archive` → `unarchive`, without reading or writing workspace.
- **`--home` takes a snapshot of home first** (`--no-snapshot` skips that. Its kind is
  `before-reset` and it contains only home). `bh rollback` can bring it back.
- Both stop the environment. Both ask for confirmation (`--yes` is required when not on a
  terminal). In the TUI, Reset lists the two levels, and each asks for confirmation.

### Cleaning up the nix store (decided 2026-12-10 by the maintainer)

The nix store grows the more it is used. Measured in one environment, of 5.7 GB in `/nix`,
1.39 GiB was reachable from GC roots and 2.95 GiB was not referenced from anywhere. The aim is
to reduce the space; the time it takes to fetch things again is not a concern.

- **At every start, a collection runs if 7 days or more have passed since the last one.** dev's
  entrypoint calls `bh-guest gc --if-due`. The time of the last run is the modification time of
  `/nix/.bh-gc` inside the nix volume (it goes away with the nix volume on reset, and is not in
  snapshots). If it does not exist, the collection runs — an existing environment gets cleaned
  up once at its first start on the new image.
- **What goes**: `nix-collect-garbage --delete-older-than 14d` — profile generations older than
  14 days, and store paths not reachable from a GC root. The current generation stays.
- **It neither delays the start nor stops it.** It runs in the background, detached from the
  entrypoint, and sshd does not wait for it. A failure is only one line in the log. The time is
  updated only on success, so the next start tries again.
- **By hand, right now**: from inside, `bh-guest gc`; from outside, `bh gc <env>` (it only calls
  `bh-guest gc`); in the TUI, Collect Garbage under Maintenance. No confirmation is asked — it is
  the same thing that runs by itself at start, and what goes is only what can be fetched again.
- There are no settings (7 days and 14 days are fixed). They are added if a need comes up.
- **Accepted**: a devShell without a root is removed and fetched again the next time it is used
  (`nix develop` does not create a root. Going through something that does, like nix-direnv,
  keeps it).

Alternatives not adopted:

- **A Nix daemon container and a volume shared by all environments.** The build sandbox needs
  privileges (loosening seccomp, or `CAP_SYS_ADMIN`). The store becomes readable across
  environments (a flake's source is copied into the store). The GC roots inside an environment
  are not visible from the daemon, so cleaning up actually gets harder.
- **Running it at stop.** Stopping gets slower, and the collection is killed partway by the
  timeout.
- **Running it at fixed times.** Something would have to stay resident. An environment is
  started every time it is used, so the start is enough.

### The rules for operations that delete

Four operations delete data (cleaning up the nix store is not counted — it removes no volume;
what it deletes is only the store paths nix itself judges unnecessary and the links of old
profile generations inside home). **Volumes are removed** by `destroy` / `reset` / `archive` (in
one place, `ops.removeVolumes`. A test in `internal/ops` counts its callers. `ops.Reset` refuses
anything other than home and nix), and **the contents of a volume are changed** by
`engine.ReplaceVolume` for `rollback` (and for `unarchive` / `import`, which fill volumes they
have just created) and by `engine.RestoreFromImage` for the tools level of `reset` (fixed paths
in home only). All of them ask for confirmation, and before deleting anything they read the
snapshot they rely on through to the end.

### Not decided yet

- Whether to let the user add paths to leave out of home (a fixed list for now).
- Compression is gzip at its fastest level. To be revisited if it is slow on a large workspace.

## 9. The command set

Names change as little as possible. They change only where things were merged.

| TypeScript version | Rewrite | |
| --- | --- | --- |
| `create` / `configure` / `list` / `status` / `up` / `down` / `logs` / `ssh` / `open` / `reset` / `destroy` / `doctor` / `key ...` / `gpu list` / `path` / `completion` / `root-shell` | same | |
| `restart` / `rebuild` | `restart [--rebuild]` | merged |
| `init-run` | `init <env>` | renamed |
| (none) | `rename <env> <new>` | new |
| `remote add / configure / remove` | same | only managing the registration stays |
| `remote list / status / ssh / open` | `list --all` / `status` / `ssh` / `open` | handled by the same commands as local |
| `github ...` / `token ...` | `token ...` / `secret ...` / `var ...` | §7 (proposal) |
| `backup` / `restore` | `snapshot ...` | §8 |
| `export` / `import` | same | the format version is raised |
| `compose` | dropped | §5 |
| (none) | `open <env> --in claude` | new (2026-11-16, a trial). See the paragraph below |
| (none) | `settings [--shm-size <size>]` | new (2026-11-25). Settings that apply to every environment on this machine — §3, "The machine's settings" |
| (none) | `forward run / save / on / off / remove / list` | new (2026-11-25). Port forwarding — see the paragraph below |
| (none) | `gc <env>` | new (2026-12-10). Cleans up what the nix store no longer needs, right now — §8, "Cleaning up the nix store" |
| (none) | `migrate` | §11. Removed once migration is done |
| (none) | `prune` (deferred) | reintroduced under the conditions in §3 |

The TUI carries over the TypeScript version's arrangement (`src/ui/menus.ts` and tool-design) as
its spec. What changes: Settings → Tokens becomes two entries, Variables and Secrets; Remote rows
get the same operations as local ones; Rename goes into the environment menu. Updates come from
the Engine API's events, and logs from the logs stream (the resident child processes go away).

**`open --in claude` (2026-11-16, a trial)**: hands the OS a `claude://code/new` link for the
Claude desktop app ("Open an SSH session from a link" in the
[official documentation](https://code.claude.com/docs/en/desktop). v2.110.0 or later — earlier
versions ignore the SSH part and only open the new-session screen).

- The link is `claude://code/new?ssh_host=bulkhead-<name>&ssh_folder=/home/developer/workspace`.
  `ssh_host` is the alias of the entry bh writes into `~/.ssh/bh/config`, without a user or a
  port. The key (the machine key, `IdentitiesOnly`), the port, the user and `HostKeyAlias` come
  from the entry — the same path VS Code uses; a link cannot carry a key (there is no means to).
  If `127.0.0.1` and the port were passed directly, the app would try its default keys, and
  known_hosts would be recorded by address and port.
- Before opening, bh does what it does for VS Code: checking that the environment is running,
  making sure the machine key is there, and rewriting the ssh entry.
- Whether to connect is asked by the app (it uses a registered connection if host, user and port
  match; otherwise it shows a dialog to add one). bh's output goes only as far as "handed over;
  confirm it there". No prompt (`q`) is passed.
- How it is handed over: on macOS, bh waits for `open <link>` (it fails when no app takes the
  link). On Windows it is `rundll32 url.dll,FileProtocolHandler` and elsewhere `xdg-open` — these
  are only launched, so a failure goes unnoticed.
- "Open in Claude" in the TUI appears only when the app seems to be there: on macOS, when
  `Claude.app` is in `/Applications` or `~/Applications` or a folder inside them (up to three
  levels down — for installs into a lower level through Homebrew's `--appdir` and the like. The
  inside of an `.app` and hidden folders are not searched. Links are followed). It is looked for
  only once while the TUI is open. On Windows it is always shown (who takes `claude://` cannot be
  known without looking at the registry); elsewhere it is not shown. The CLI tries on any OS.

**`forward` (decided 2026-11-25)**: carries ports between an environment and this machine. It
works in either direction, through the environment's SSH connection (`ssh -N -L / -R`).

- **The image is unchanged.** dev's sshd does not restrict forwarding (OpenSSH's defaults:
  forwarding allowed, listening on loopback only) and has accepted both directions all along.
  Typing `ssh -R … bulkhead-<name>` by hand already worked. What bh adds is the notation,
  saving, and keeping track of and showing "who has it open".
- **No distinction between local and remote** (`internal/forward` does not know the kind of
  environment). ssh is called with arguments built the same way as for `bh ssh`, so the same
  commands work for an environment on another machine. The bh on the other machine is not
  involved.
- **The notation is the same as Docker's `-p`** (the maintainer's decision): this machine's port
  on the left, the environment's port on the right. A single number means the same on both
  sides. Left and right stay the same whatever the direction.

  | Notation | Meaning | ssh |
  | --- | --- | --- |
  | `3000` | the environment's 3000, on this machine's `localhost:3000` | `-L 127.0.0.1:3000:127.0.0.1:3000` |
  | `8080:80` | the environment's 80, on this machine's `localhost:8080` | `-L 127.0.0.1:8080:127.0.0.1:80` |
  | `host:8000` | this machine's 8000, on `localhost:8000` inside the environment | `-R 127.0.0.1:8000:localhost:8000` |
  | `host:80:8080` | this machine's 80, on `localhost:8080` inside the environment | `-R 127.0.0.1:8080:localhost:80` |

  Only the reverse direction (the service is on this machine's side) needs `host:`. Which side
  opens a hole is visible in the text itself. Both sides listen on loopback only, and the
  destination of the reverse direction is limited to this machine itself (another host on the
  LAN cannot be written — it would be a way around the filter). The destination is written by
  name, `localhost`, because a service on this machine may be listening on `::1` only (ssh tries
  both).
- **How the threat model treats it (the maintainer's decision): "it is enough that one can tell
  forwarding is happening".** The reverse direction is an intended hole through which code
  inside the environment (malicious dependencies included) reaches a service on this machine. No
  restriction is added; it is made visible instead: `run` prints each forward it opened on its
  own line, with its direction / `forwarding <name>` in the NOTE column of `bh list` / the
  definitions, on/off and the process ID of the bh that has them open, in `bh status` and
  `bh forward list` / doctor shows the sets with a reverse direction in one line (ok, not warn —
  the user set them up) / the TUI shows `⇄` next to the name in the list, and the state of each
  set near the top of the details.
- **Named sets, and one-offs**: `bh forward run <env> [<name|port>...]` takes any mix of saved
  sets and ports written on the spot (a name starts with a letter and a port starts with a digit
  or `host:`, so they can be told apart). With nothing written, it opens every set that is on.
  `save` saves the set (switched on) and then opens it just as `run` would — it prints "from now
  on, `bh forward run <env> <name>`". A reason it cannot open (the local environment is stopped,
  another bh has it open) is only reported; it does not make the save fail. `--no-run` only
  saves.
- The definitions are `forwards` in env.json (for local and remote alike):
  `{"name", "on", "ports": ["8080:80", …]}`. A port is the same string as when typed. They are
  not part of the container spec (nothing gets recreated). `create --from` does not copy them
  (two environments would want the same port on this machine).
- **It works only while bh is running.** `run` lasts until Ctrl-C. SIGTERM and SIGHUP (the
  terminal was closed) also stop ssh. ssh gets `ExitOnForwardFailure=yes` (it does not silently
  carry on when listening fails), `BatchMode=yes` and `ServerAliveInterval=15`.
- **While it is open, the TUI opens the sets that are on, in the background**
  (`cmd/bh/forwarder.go`). For a local environment, only while dev is running; for a remote one
  the state cannot be seen, so it keeps trying. One ssh per set. When it drops, it reconnects
  after a pause (from 2 up to 30 seconds). ssh says nothing on success, so a set counts as
  "open" once ssh has stayed alive for 1.5 seconds.
- **There is one rule among several bh processes: only one bh at a time opens a named set.** An
  OS file lock (`flock` / `LockFileEx`) is taken per set. The OS releases it when the process
  dies, so nothing stale is left behind. The lock file records the process ID that holds it (for
  display; the truth is the lock itself).
  - A second TUI does not open the set itself; it shows "another bh is forwarding", tries every
    3 seconds, and takes over once the set is free (the forward is down in between).
  - Definitions and on/off can be changed from any bh; the TUI reads the settings file every 3
    seconds and notices changes (the bh that has the set open re-establishes it).
  - While a TUI is open, `bh forward run <env> <name>` ends with "another bh has it open".
    Unnamed forwards take no lock; if the port cannot be taken, they end with ssh's failure.
  - Sharing the connection through ControlMaster is not adopted (OpenSSH on Windows does not
    have it).
  - Writing `LocalForward` / `RemoteForward` into the Host entry in `~/.ssh/bh/config` is not
    adopted either (they would open silently every time VS Code or the like connects, and the
    second connection would fail to listen).
- A known gap: **when bh dies of SIGKILL, ssh is left behind** (the lock is released, so the
  list says "not open" while the forward goes on). On Linux a child can be stopped on its
  parent's death, but macOS has no equivalent mechanism, so this is not implemented.

## 10. Distribution

- Standalone binaries for macOS / Linux / Windows × amd64 / arm64 go on GitHub Releases
  (cross-built without cgo). Installing is just "put one file on your PATH".
- `containers/` is embedded, and the image tag is the hash of those assets. After bh is updated,
  the next up builds a new image, and doctor warns about environments still running on the old
  image (this replaces the TypeScript version's "warning about drift between the build and the
  checkout" and its check of bh-guest's version).
- Signing and notarization (macOS / Windows) are not included at first — the shape they take when
  added is in "When signing is added" below. Self-update and package-manager support are open.
- **It can also be installed from the Nix flake** (2026-11-15 — for distributing it to my own
  machines with home-manager): `packages.<system>.default`. The build has no git checkout, so
  the flake passes the commit with `-X main.commit=` (it appears in `bh version`). The zsh / bash
  completions are in the package (`share/zsh/site-functions/_bh` and
  `share/bash-completion/completions/bh.bash` — the zsh script was written to work both through
  eval and as a file in fpath). The build and the completions were checked on Linux (aarch64).
  **`nix build` has never been tried on macOS** — the tests that run during the build (`cmd/bh`)
  would also be running on a Mac for the first time.
- **The build path was the remaining issue** (§12-2 — settled on 2026-11-13: the docker CLI is
  called, for builds only). Building images is the one thing that is heavy to do through the API
  directly.

### GitHub Actions (2026-11-18)

`ci` passed on the three operating systems on 2026-11-18 (at the third run; what failed in the
first two is below).
`release` passed for v0.1.0, which was published the same day (what was checked is in the table
in §13).

There are two workflows in `.github/workflows/`.

- **`ci.yaml`** — on pushes to main and on PRs, runs `go vet` and `go test` on Windows / macOS /
  Linux, all three (this is the first time the tests run on Windows and macOS). gofmt and
  `go mod verify` run on Linux only.
- **`release.yaml`** — on the push of a tag `vX.Y.Z`, creates a **draft release** with six
  binaries (`bh-<os>-<arch>`, `.exe` on Windows) and `SHA256SUMS` attached. Publishing is done by
  a person, from the web page. A tag containing `-` (`v0.1.0-rc.1`) becomes a prerelease.

The jobs are split by "what they can do":

| Job | What it does | Permissions |
| --- | --- | --- |
| `test` | calls `ci.yaml` as it is. Nothing is released from a commit that does not pass | read only |
| `build` | `scripts/build-release.sh` | read only |
| `release` | checks `SHA256SUMS` → provenance (artifact attestation) → the draft release | writes releases, signs attestations |

The jobs that run the Go toolchain over the dependencies' code hold nothing that could be used
to publish or sign. The job that can publish does not execute a single line of this repository's
code (it only receives the artifacts).

- **Builds happen in one place**: `scripts/build-release.sh <version>` builds the six without
  cgo, with `-trimpath` and `-buildvcs=false`, and passes the version and the commit with `-X`.
  The workflow and a local build use the same script. Building twice on the same machine was
  confirmed to give matching hashes.
- **Go is upstream's**: `actions/setup-go` reads the `toolchain` line of go.mod — `go1.26.10`
  for v0.1.0 and v0.2.0 (the devShell's version at the time), `go1.27.5` since v0.3.0 (one patch
  release ahead of the devShell — §14). Raising it follows the same procedure as raising a
  dependency (§15).
  **What is built with the devShell's Go (the nixpkgs build) does not match the released
  binaries** — a nixpkgs patch embeds paths such as `/nix/store/…-iana-etc` in the binaries for
  Linux and macOS (no path is embedded in the Windows ones, but the bytes did not match either).
  The `dist/` binaries that had been handed over by hand until then were like that. To rebuild
  the released binaries and compare, run the script with the Go from go.dev that the `toolchain`
  line names at that tag. Under nixpkgs' `GOTOOLCHAIN=local` the toolchain line is ignored, so
  the flake build is not affected (`vendorHash` does not change either).
- **The actions** are GitHub's own (`actions/*`) only, pinned by commit SHA. setup-go is v7.0.0,
  avoiding v7.1.0, which had come out the day before (the waiting period of §15-B). The release
  is created with the `gh` that is on the runner; no outside action is added. No cache is used
  (nothing from an earlier run goes into the released binaries).
- **How to check** (for users): `gh attestation verify bh-windows-amd64.exe --repo ys319/bulkhead`
  shows that "this repository's release.yaml built it from this commit". `SHA256SUMS` merely
  sits in the same release, so it only detects a broken download.

**Repository settings (for the owner to do — not done yet)**:

- Actions: restrict the allowed actions to GitHub's own. Make the default of `GITHUB_TOKEN`
  read-only.
- Protect the tags `v*` (restrict who can create them; forbid deleting and moving them). Turn on
  the setting that forbids replacing a release (immutable releases).
- The Socket GitHub App (§12-7).

### When signing is added (an outlook — there are no certificates yet)

Signing goes between `build` and `release`, as **an independent job per OS**. It only receives
the artifacts, signs the files for its own OS and passes them on; the other jobs are not
changed. The certificate (or access to a signing service) is kept in an environment only that
job can use, set to require approval at every run.

**Windows (Authenticode)**

- What it gives: fewer "unknown publisher" warnings on browser downloads, and fewer antivirus
  false positives. **The protection of credentials does not change** — Windows Credential
  Manager can be read by any program of the same user (there is no mechanism to restrict by
  signature).
- Since 2023, code-signing certificates are required to keep the private key in hardware (an
  HSM). The old way of putting a `.pfx` into an Actions secret is not possible with a newly
  obtained certificate. A cloud signing service will have to be used (Microsoft's Trusted
  Signing, SignPath Foundation for open source, a certificate authority's HSM). Whether an
  individual can use them, and the cost, are to be checked when signing is added.
- From the workflow, the aim is to sign in to the service with OIDC rather than a long-lived
  secret.

**macOS (signing with a Developer ID, and notarization)**

- `codesign` with a Developer ID Application certificate from the Apple Developer Program (an
  annual fee) (`--options runtime --timestamp`; the identifier is `io.github.ys319.bulkhead` —
  the same as the label prefix), then zip and notarize with `notarytool`. The notarization
  result cannot be attached to a standalone binary (it cannot be stapled), so Gatekeeper checks
  online at the first run. Done on a macOS runner.
- **To protect the keychain by signature, signing alone is not enough.** Three things are
  needed:
  1. **A stable identity**: a Developer ID and a fixed identifier. Today's arm64 binaries carry
     the one-off (ad-hoc) signature the linker adds, and every build is treated as a different
     program.
  2. **bh itself calls the keychain API**: today it goes through `/usr/bin/security`, so the one
     that can read an item is "the `security` command" — that is, anyone (§7). The macOS side of
     `internal/vault` is replaced so that it calls Security.framework directly (it is behind
     `vault.Store`, so nothing else changes). If it is called through cgo, the macOS builds move
     to a macOS runner (no more cross-building from Linux). With a library that calls it
     dynamically without cgo, cross-building stays — at the cost of one more dependency. Either
     way the split of jobs does not change.
  3. **Moving the existing items**: items created by `security` remain readable from `security`,
     so bh reads them and creates them anew.
- **A bh installed with Nix has no signature** (it is built on each machine). The Nix build
  would read items created by the signed release as "a different program" (a confirmation dialog
  appears, or it cannot read them). I distribute it to my own machines with home-manager, so
  this will have to be decided: make the flake package "fetch the signed release", or keep the
  Nix build on today's method.
- A signed file does not match the hash of a rebuilt one (the signature is in it). Comparison is
  done after removing the signature (`codesign --remove-signature`), or by also publishing the
  hashes from before signing.

What can be decided now: the identifier (`io.github.ys319.bulkhead`) and the split into jobs.
The rest can wait until it is decided to get certificates.

## 11. Migrating from the TypeScript version

**Policy (decided 2026-11-12): only the settings and the volumes are taken over.** Volumes are
not copied but used as they are; containers, networks and images are recreated. Taking over is
done by an explicit command (`bh migrate`), never automatically.

**Decided 2026-11-12 (implemented): environments move one at a time. The settings directory is
separate. Volumes are not touched.**

- The rewrite's settings directory is `~/.config/bh` (overridden by `BH_CONFIG_DIR`). It is
  separate from the TypeScript version's `~/.config/bulkhead` (`BULKHEAD_CONFIG_DIR`), and
  neither reads the other's files. An environment moves from one to the other only through
  `bh migrate`.
- `bh migrate` — lists the TypeScript version's environments and whether each can be moved
  (`ready` / `blocked: reason`).
- `bh migrate <name>` — moves one. It **shows what it will do, along with the current state, and
  acts only after confirmation** (`--yes` skips the confirmation).
- `bh migrate --undo <name>` — gives it back to the TypeScript version. The only way to take an
  environment out of the rewrite without `bh destroy` (which deletes data).

Safeguards (pinned by tests — `internal/ops/adopt_test.go` and `cmd/bh/migrate_test.go`):

1. **Volumes are not removed, not recreated, not copied.** No path through migrate or undo
   removes a volume. All six (workspace / home / nix / hostkeys / github / tokens) are used as
   they are, under the same names.
2. **There is never a moment when no container refers to the volumes.** The new containers are
   created first (without starting them), and the old ones are removed only after that.
3. **The old containers are not removed until the new ones pass the start gate.** If they do
   not, the new ones are removed, the old ones are started again in the order holder → (wait for
   healthy) → dev, and bh reports that "nothing was moved". Retrying is the same command.
4. **Containers are touched only after confirming they are the TypeScript version's.** Even when
   the name matches, bh stops if the compose project label differs.
5. **Only one thing changes in the TypeScript version's settings directory**: the directory of
   the moved environment goes from `environments/<name>` to `environments.migrated/<name>` (a
   rename; nothing is deleted). The TypeScript version no longer sees it, so the accident of
   starting the same environment from both old and new cannot happen.
6. **If it stops partway, the same command picks up where it left off** (the order is: swap on
   the Docker side → write the settings → set the old settings aside. It can be re-run at any
   step).

The procedure (local; for a remote, only the settings):

1. Check whether it can be moved ("Conditions that stop it" below). Docker is not touched.
2. Show and confirm.
3. Keys: if the rewrite has no machine key, the TypeScript version's is **copied** (the original
   stays). If there is already a different key, the TypeScript version's public key is
   registered in keys.json and added to that environment (existing SSH setups keep working).
   Additional keys the environment refers to are copied into keys.json too.
4. Make sure the images are there (the environment keeps running).
5. Create the network and the new holder / dev (without starting them). Since id = the old
   name, the volumes of the same names are used as they are.
6. If it was running: stop the old dev → holder (freeing the SSH port), and start the new ones
   through the start gate. If it was stopped: nothing is started (it stays stopped).
7. Remove the old containers and network.
8. Write `environments/<id>/env.json` and set the TypeScript version's directory aside.

Conditions that stop it (the environment stays with the TypeScript version, unmoved): there is a
`compose.override.yaml` / a key it refers to is not in keys.json / the rewrite has an
environment with the same name, the same id or the same SSH port / env.json cannot be read.

What moves along (added on the evening of 2026-11-12 — **not checked on a real machine**):

- The user's files in the environment directory (`dev.Dockerfile` and the files it COPYs) and
  the token records (`github.json` / `tokens.json`) are **copied** into the rewrite's
  environment directory (the originals stay where they were set aside). What the TypeScript
  version generated for itself (`compose.yaml` and so on) is not copied. The copied token
  records are converted to the current shape at the end of the migration (§7, "Records and
  migration" — the values go into the credential store and do not remain in the files of the
  rewrite's directory).
- A token issued with the TypeScript version's `push` / `push+pr` becomes a record under the
  corresponding name (`push` / `contribute`), but **the token itself is the same as before** and
  does not have the read access to CI results that the current presets added. migrate says so,
  and shows the command to issue it again.
- The tokens' contents are in the `_github` / `_tokens` volumes, and the volumes are used as
  they are, so they come along without anything being done (the mount points are the same as in
  the TypeScript version too).
- `init.sh`: if the rewrite does not have one yet, the TypeScript version's is copied. If there
  is one already and its contents differ, it is not copied and bh says so (from then on the
  rewrite's is the one that runs).
- The GPU settings (`gpu` / `cdiDevices`) move with env.json.
- `Host bulkhead-<name>` in the SSH configuration is written by the rewrite into its own
  fragment (`~/.ssh/bh/config`). The entry of the same name left in the TypeScript version's
  fragment stays until the TypeScript version rewrites its SSH configuration (the rewrite's
  Include is read first).

What is preserved: sshPort and hostkeys are the same, so **there is no known_hosts warning**.

undo: removes the new containers and network (the volumes stay), puts the old settings back at
`environments/<name>`, and deletes the rewrite's settings. The values (tokens and secrets) of
that environment that the rewrite put into the credential store are deleted too — left there,
they would stay in the keychain as values with no owner. Nothing is revoked on the service side
(the TypeScript version goes on using the same tokens from the files that came back).
After that, the environment is started with the TypeScript version's `bh up`.
**Until then no container refers to the volumes**, so bh tells you not to run
`docker volume prune -a`.

Checked on a real machine (2026-11-12, with an environment of the same shape as the TypeScript
version's, created with compose):

- Migrating a running environment (about 5 seconds). The contents of workspace / home / nix, the
  SSH host keys and the volumes' creation times are the same before and after. The old
  containers and network are gone, and the environment disappears from the TypeScript version's
  list.
- A migration in which the new holder was made to fail on purpose → the old containers run
  again, and both sets of settings are as they were.
- `scripts/verify.sh` passed all 52 checks on the migrated environment.
- undo → the volumes are intact and the old settings are back. The environment can be started
  again with compose, with its contents as they were.
- Migrating a stopped environment (it stays stopped; the new containers have been created and
  refer to the volumes) → `bh up`.
- Migrating and starting an environment with `dockerSocket: true` (the socket is reachable from
  dev; the other restrictions are unchanged).

Compared against the TypeScript version's source (2026-11-14 — a check ahead of the real
machine. `../bulkhead-ts/src`):

- Names: the compose project `bulkhead-<name>`, the containers `…-holder-1` / `…-dev-1`, the
  network `…_default`, the volumes `bulkhead-<name>_<key>` (six) and their mount points — they
  match `Legacy*` in `plan` and today's `Volume` / `VolumeTarget`.
- The fields of env.json (`type` / `sshPort` / `publish` / `restart` / `authorizedKeys` / `gpu` /
  `cdiDevices` / `dockerSocket`) — they match the reading side.
- The shape of `github.json` / `tokens.json`, and the shape inside the volumes (github: `token`
  and `meta`; tokens: `NAME=value` in `env`) — they match the conversion and today's writing.
  The contents of the volumes can be read by the new containers without being rewritten.
- `FROM bulkhead-dev-base` in `dev.Dockerfile` — the rewrite also puts a tag of the same name on
  its base before building. **While both are in use, this tag points at the base image of
  whichever tagged it last** (each re-tags before a build, so the build of its own environments
  starts from its own base. A TypeScript-version environment that is not customized may end up
  running on the rewrite's base image when its container is recreated).

Not checked: **an environment with a compose.yaml actually generated by the TypeScript version**
(the host-side settings are not visible from this machine, so the same shape was built by hand
and tried). Try the first one on an environment you can afford to lose.

How to check on a real machine (`scripts/verify-migrate.sh` — it does not rely on what bh says;
it looks through docker):

```
scripts/verify-migrate.sh before <env>             # while still on the TypeScript version, read the volumes and note them down
bh migrate <env>
scripts/verify-migrate.sh after <bh-binary> <env>  # compare
```

What is compared: the six volumes are the same ones (same creation times) / every entry in
workspace (path, size, modification time) / the SSH host keys (byte for byte) / no path has
disappeared from home (caches and editor servers excepted) / the number of entries in the nix
store / the old containers and network are gone / the new dev uses the same volumes at the same
places / it is running if it was running / `bh status` and an ssh login. It only reads (the
volumes are attached read-only to a throwaway container without a network). The notes go into
`${TMPDIR:-/tmp}/bh-migrate-check/<env>`, and file names are not printed.
**This script has never yet been run against a real Docker** (it has only been run against a
fake docker, through a successful migration and through the cases where a file disappeared, a
volume was recreated, a host key differed, a path in home disappeared, and an old container was
left behind).

## 12. Open questions (in the order to decide them)

1. **Whether the environment directory's name is the id** (§3). If not, the protection of
   broken environments in rename-resource-id §4-1 has to be decided separately. **Stage 1 is
   implemented with "it is the id"** — this needs confirming, including the fact that the
   name shown by `docker ps` becomes `bulkhead-<12 digits>-dev` (the name is looked up through
   the host name and `bh list`).
2. **The build path.**
   (a) Call `docker buildx build` for builds only — the smallest implementation. The docker CLI
       remains a prerequisite.
   (b) Embed a BuildKit client — the CLI is no longer needed.
   (c) Distribute holder and the dev base prebuilt — the user's builds come down to
       dev.Dockerfile alone. This would revise the non-goal "no distribution of our own
       container images (for now)".
   Proposal: start with (a), and put building behind an interface so that it can be swapped
   later.
3. **Whether to fold GitHub tokens in as one of the services of secrets** (§7).
4. **The label namespace** (`bulkhead.*`, or reverse-DNS form).
5. **The command name while old and new coexist** (whether to install the new version under
   another name for the time being).
6. **Whether building the CLI first and the TUI afterwards is the right order.**
7. **The number of days to wait before updating a dependency** (§15-B. Proposal: 7 days), and
   **whether to install the Socket GitHub App** (that is done with the repository owner's
   account).
8. **Whether to pin apt packages with snapshot.debian.org** (§15-F).
9. **How to connect the editor and the devShell** (§14 — bring in direnv, or launch the editor
   from `nix develop`).

Settled (2026-11-12): the Engine API client is the official `moby/moby/client`, and the TUI is
Bubble Tea. The order in which the docker context is resolved was measured and implemented (§2).

Settled (2026-11-13, by the maintainer):

- **2. The build path**: stays (a). buildx is preferred where it is available, but the build is
  not a complex one, so plain `docker build` being somewhat slower is acceptable (today's docker
  CLI uses BuildKit by default).
- **4. The label namespace**: a namespace is used (reverse-DNS form). The prefix is
  `io.github.ys319.bulkhead.` (implemented — §3).
- **5. The command name during coexistence**: for the time being it is used under the name of
  the released file (`bh-<os>-<arch>`), and installed as `bh` once migration is done.
- **7. Waiting before updating a dependency**: about one week. Socket is installed when GitHub
  Actions is set up.
- **8. Pinning apt packages**: do it if possible (this is not a server exposed to the outside,
  so pinning is chosen over keeping up with vulnerability fixes).
- Keeping the `~/.ssh` side separate from the TypeScript version (`~/.ssh/bh/config`) is final.
  Remembering known_hosts by the environment's id (`HostKeyAlias bh-<id>`) is "probably fine as
  it is".
- `bh reset`: the maintainer wants to redesign it (it may be removed later). No change for now.

## 13. How to proceed (proposal)

| Stage | Contents | Done when |
| --- | --- | --- |
| 0. Spikes | resolving the docker context and connecting / starting holder → dev through the API and passing the start gate and the equivalent of verify.sh / the build path / connecting exec to the terminal (Windows included) / writing to inject and sshd's StrictModes | the "needs checking" and "needs a spike" items of §2 are gone |
| 1. Core | settings, container specs (pure functions), the Docker layer + `create / up / down / restart / status / list / ssh / open / logs / doctor` + `migrate` + automatic builds to Releases | daily use can move to the new version |
| 2. Settings | `configure` / `key` / `remote` / `var` / `secret` / `init` / `root-shell` / `reset` / `destroy` / `rename` | on par with the TypeScript version's CLI |
| 3. TUI | carry over the TypeScript version's arrangement | the TypeScript version's checkout can be set aside |
| 4. Data | `snapshot` / `export` / `import` / `archive` / `prune` | |

The TypeScript version's tests (compose generation, doctor, events, the settings schema) are read
as the spec for stages 1–2.

The stage 0 spikes are also built for Windows and run on a real machine (connecting to the named
pipe, the docker context and connecting exec to the terminal are the Windows-specific unknowns).

Progress (2026-11-12):

- **Resolving the docker context and connecting** — implemented (`internal/engine`; `bh version`
  prints the endpoint and the Engine's version). Both the default socket and going through a
  docker context were checked in a Linux dev container.
- **Starting holder → dev through the API** — implemented. The container specs are pure
  functions (`internal/plan` — the invariants are pinned by tests), the procedures are in
  `internal/ops` (the start gate, down, removal; tested with a fake Engine), and the entry point
  is a temporary command `bh spike up / down / rm <id>` (to be removed once the real commands
  that read the settings file exist). Images are built from the embedded `containers/`, and the
  tag is the hash of the contents.
- **Verification on a real machine** — `scripts/verify.sh` (the TypeScript version's verify.sh,
  changed to take names) **passed all 49 checks** (Docker Desktop / Engine 29.9.3, linux/arm64).
  It covers: the four blocked ranges and the host and sibling containers being unreachable
  (confirmed by the DROP counters), WAN / DNS, dev having zero capabilities, the shared netns,
  published ports on holder only, logging in with a key (a key that was not injected is
  refused), the same containers coming back after down / up, the volumes not looking unused
  while stopped, the volumes and host keys surviving a recreation, and so on.
- **The start gate on a real machine** — holder's self-check was made to fail on a network with
  no way out, and it was confirmed that `bh spike up` fails with holder's log and that **dev is
  not created**.
- **SSH through the published port** — logging in worked from the host network on the Docker
  VM's side. **Connecting from the host OS's loopback has not been checked** (this verification
  was done from inside a container).

What the spikes showed:

- **When only holder restarts, dev is left behind in the previous namespace** (both look
  running, but there is no connectivity). In the TypeScript version the only fix was recreating
  with `bh restart`. The rewrite's up detects it by "dev's start time is older than holder's"
  and restarts dev so that it joins the current namespace (pinned by tests, confirmed on a real
  machine).
- `docker build -` (the context passed as a tar on standard input) is enough for building, and
  nothing has to be extracted to a temporary directory. The Dockerfile is the same as the
  TypeScript version's, so the build cache applied and even the first build took only 17
  seconds.
- If the flake's `vendorHash` is left as it is after the contents of the dependencies change,
  the build stops (the old fixed-output derivation is reused and it fails on a missing package).
  Set it back to `pkgs.lib.fakeHash`, build, and put in the hash that is printed.

Progress of stage 1 (2026-11-12):

- **Reading and writing the settings** (`internal/config` — the layout in §3) and **the machine
  key** (`internal/sshkey` — generated in Go, with no dependency on `ssh-keygen`. If only the
  private key is left, the public key is derived from it rather than a new pair being made).
- **Commands**: `create` / `up` / `down` / `restart` / `list` / `status` / `ssh` / `path` /
  `destroy` (confirmed by typing the name; `--yes` skips that). The temporary command `bh spike`
  was removed.
- **up stops on settings that cannot be honored yet**: `gpu` (anything but off),
  `dockerSocket: true`, `dev.Dockerfile` — because starting while silently ignoring them would
  look like success.
- **The summary of state** (`running` / `starting` / `stopped` / `not created` / `degraded`).
  `degraded` is "looks alive in docker ps but is broken as an environment": only one of the two
  is running, holder is unhealthy, dev is in an old namespace, or a container keeps restarting.
  `bh up` fixes it.
- **On a real machine**: `scripts/verify.sh <bh> <env>` (changed to drive bh's real commands)
  **passed all 52 checks**. Logging in through the published port with the machine key generated
  in Go worked too (from the host network on the Docker VM's side). Starting on macOS was
  confirmed by the maintainer.

What stage 1 showed:

- **With the default restart policy (unless-stopped), a holder that failed its self-check stays
  there, restarting over and over** (the spikes were fixed to `no`, so this did not show). The
  rewrite's up stops holder before failing when the start gate did not open (the log remains,
  and the next up can retry). Pinned by tests, confirmed on a real machine.
- Dependency: `golang.org/x/crypto` v0.58.0 (key generation and fingerprints). v0.59.0 had been
  published the day before, so it was passed over (the waiting period of §15-B). govulncheck
  reports x/crypto's openpgp (a deprecated package that is not used) at the module level — there
  are no calls into it.

- **migrate** (§11 — one at a time, with confirmation, with undo) and **the opt-in Docker
  socket** (`dockerSocket: true`). The socket's gid is measured on the Engine side — the
  TypeScript version pulled `alpine:3` for that, but the rewrite runs `stat` in the holder image
  it already has, so nothing is fetched from outside. An environment that opted in is always
  marked: a warning at `up`, the NOTE column of `list`, the boundary line of `status`.

Progress of stages 1–3 (the evening of 2026-11-12 — **what is in this part was written in an
environment without Docker**):

A decision on how to proceed (the evening of 2026-11-12): **the features the TypeScript version
had are carried over first, the TUI included.** §6 (a single inject volume) and §7 (the
reorganization into var / secret) are redesigns that need spikes on a real machine, so they were
put off, and for now the TypeScript version's mechanisms (the `_github` / `_tokens` volumes, the
read-only bind of `init.sh`, `bh github` / `bh token`) were carried over as they are. That the
tokens of a migrated environment keep working without anything being done follows from this.
Setting data aside (§8 — snapshot / export / import / archive) and `prune` were put off as well.

- **Commands that only edit settings**: `configure` (stops on settings that cannot be changed
  while running) / `rename` (new — the id does not change, so no Docker resource is touched) / `key`
  (the registry, attach / detach) / `remote add | configure | remove` / `create --from` /
  `down --all`.
- **SSH configuration** (`internal/sshconfig`): writes `Host bulkhead-<name>` into
  `~/.ssh/bh/config`, and adds only one marked Include line to `~/.ssh/config`. Both the marker
  and the directory differ from the TypeScript version's. `open` (VS Code) goes through this
  entry. `destroy` deletes the matching lines of known_hosts.
- **What reaches into the containers**: `init.sh` (shared; created from a template and not
  touched afterwards) / `logs` (mixes the two containers line by line and marks which one a line
  is from) / `init` (runs it right now through bh-guest) / `root-shell` (a privileged root exec +
  the terminal in raw mode).
- **GPU** (legacy / cdi. For CDI, the devices are checked against the daemon's list and actually
  attached to a throwaway container, and then the gids of the device nodes are added) and
  **dev.Dockerfile** (an image per environment. The token records and env.json are kept out of
  the build context), `restart --rebuild [--pull] [--no-cache]`.
- **Tokens**: `github set | status | revoke` and `token list | set | remove`. The file shapes
  and the contents of the volumes are the same as in the TypeScript version. Writing is done by
  a throwaway container of the holder image (`--network none`, contents on standard input).
- **doctor**: checks of the host's readiness, and of the invariants against the actual state of
  the containers (`internal/doctor` — pure functions. The expected values come from the same
  facts as `internal/plan`). **Completion** (`completion zsh|bash|powershell`) and **help** (§7).
- **reset**: removes home and nix and recreates them. The code that removes volumes is in one
  place, `ops.removeVolumes`, and only Destroy and Reset call it (a test counts them in the
  source).
- **TUI** (`internal/tui` — Bubble Tea v2): the TypeScript version's arrangement (the four
  sections of the list, state shown by the color of the name, the environment menu, Runtime /
  SSH under Settings, Maintenance, Keys, Machine key, confirmation dialogs, greying out settings
  that cannot be changed while running, the events subscription and r, the messages at the
  bottom and m). Things that take over the terminal (ssh, logs, root shell, the editor,
  rebuilding) are handed to a child process, and control comes back afterwards. The feature
  where a command without an environment name offers a selection was carried over, and then
  withdrawn (decided 2026-11-13 — **the CLI is not interactive, the TUI is**. Choosing is the
  job of completion — §7).
- **Disk usage**: shown in `status` and in the TUI's details (not collected for the list).

**Checked on a real machine (2026-11-13, macOS, Docker Desktop 29.9.3, arm64).**
`scripts/verify-features.sh <bh>` creates a throwaway environment in a settings directory of its
own and checks the features, then runs `scripts/verify.sh` (the boundary) on the same
environment, and removes it at the end. With the build of `75b6ee0`:

- **The boundary (verify.sh) passed all 54 checks** — it holds for a dev that now has the bind
  of `init.sh` and the two token volumes as well.
- Passed: `init.sh` (runs once, the first time; cannot be rewritten from inside) / the token
  volumes cannot be rewritten from inside / `logs` (marked lines, Ctrl-C while following) / the
  disk line of `status` / adding and removing keys and the ssh Host entry / dev.Dockerfile /
  `reset` / `rename` / `down --all` / the cleanup after `destroy`.
- Passed by hand: `root-shell`, `bh github set`, the basic operations of the TUI (macOS).
- Found and fixed:
  - doctor reported FAIL on a healthy environment. The temporary directory on macOS is a
    symbolic link, `/var/folders` → `/private/var/folders`, and Docker Desktop reports a bind by
    the path the link resolves to. The resolved path was added to the comparison.
  - `bh open` only brought the open VS Code to the front (the folder to open was not being
    passed).
  - Stopping a `bh logs` started from the TUI with Ctrl-C ended the TUI along with it.
  - When a program started from the TUI failed, the full screen came back at once and the
    output could not be read (ssh's "host key has changed" warning, for example). On failure it
    now waits for Enter.
  - known_hosts was per port, so a port another environment had used before produced a warning.
    It is now remembered under a name from the environment's id (`HostKeyAlias bh-<id>`).
  - Menus with rows that carry values (Runtime and others) stretched across the whole screen.
  - Two mistakes on the script's side (how it read the line count of a re-run of `bh init`; the
    token checks being skipped).

**var / secret and the credential store (the same day, the build of `4d8c20b`):
`BH_VERIFY_KEYCHAIN=1 scripts/verify-features.sh` passed 89 checks, 0 failed.** Values
containing spaces, quotes and `$` reach a new shell unchanged; lowercase names; the value of a
secret does not remain in the records; the value goes into the macOS keychain (not into a file),
can be read back at `bh restart`, and the item is gone once it is removed. (The first run failed
because the script's test names began with `BH_`, which bh refused as reserved.)

**The two levels of reset and the label switch (the same day, the build of `72efe5a`):
`scripts/verify-features.sh` passed 70 checks, 0 failed, and the boundary checks that follow
passed all 54.** The tools level (the first time the script that puts the nix state in home
back from the image actually ran) and the `--home` level, and a full pass on an environment
created with labels under the new prefix.

**Snapshots (the same day, the build of `0efabc9`): `scripts/verify-snapshots.sh` passed 77
checks, 0 failed.** snapshot / rollback (whole and one side) / export and import / archive and
unarchive. This includes: owners, modes, hard links and dangling links come back; left-out paths
are not touched; nix works on a new volume and `init.sh` runs again; the ssh host keys do not
change. This was the first time the script that empties a volume actually ran.

**Re-run after the fixes (the same day, the build of `07c050d`): 55 checks passed, 0 failed**
(the only one skipped was `bh github set`, which is checked by hand). The boundary passed all 54
checks. What passed for the first time here: doctor reports nothing on a freshly started
environment / `bh token set` reaches a new shell and `remove` takes it away (owner uid 1000,
mode 600) / re-running `bh init`.

**The tools in the base image, and cleaning up the nix store (2026-12-10, arm64 / Docker
Desktop, server 29.9.3).**
Checked by running the image directly, not in an environment started by bh — in this working
environment the settings directory (where `init.sh` lives) is not visible to the Docker daemon,
and `bh up` stops at dev's bind. `bh up` does get as far as building the images.

- The tools (the build of `8dfa3ef`): the image builds. trixie's apt accepts the signature of
  gh's repository (gh 2.106.1 was installed). The listed tools are all there on the image-only
  PATH. fd-find runs as `fd` (fd 10.2.0). `vi` is vim-tiny. The editor git opens is nano — but
  **without `TERM` (the default of `docker exec`), git does not return the editor's name**.
  `TERM=xterm` was added to the check in `scripts/verify.sh`.
- Two mistakes in `scripts/verify.sh` (fixed on 2026-12-11): when the `TERM=xterm` above was
  added, the space after `sh -c` was dropped, so the editor check always failed / the gh check
  passed even without gh. After the fix, the check lines themselves were run against the current
  image (7 checks passed) and the v0.2.0 image (6 checks failed). Given a bh older than the
  script, the image is old as well and the tool and cleanup checks fail across the board — the
  script now says so at its beginning and end.
- Cleanup (the build after that; started the way bh does, with `init`, `cap_drop: ALL` and
  `no-new-privileges`): it runs at the first start, and sshd begins listening before it
  finishes. `/nix/.bh-gc` is created. No process is left once it is done. If the recorded time
  is recent, a restart does not run it. A package without a root, once installed, is removed by
  `bh-guest gc` (349 paths, 48.6 MiB) — and nix still works afterwards. With the recorded time
  set to 8 days ago, a restart runs it and the time is updated.
- An environment started by bh (2026-12-11, macOS, arm64, a build from `67c560c` or later):
  `scripts/verify.sh` passed 61 checks, 0 failed. They include the four tool checks and the
  three cleanup checks (a real `bh gc` among them).
- An existing environment (the same day): after updating bh and restarting, the tools are
  visible on the image-only PATH. The cleanup ran at the first start on the new image, and
  `/nix` went from 5.7 GB to 1.5 GB (the time it took was not measured).

**Not yet checked on a real machine.** (hand) marks what can only be looked at by hand.

| Subject | What to check |
| --- | --- |
| The tools in the base image | that the build passes on amd64 |
| Cleaning up the nix store | Collect Garbage in the TUI (it has only run against the fake Engine. The exec path is the same as `bh gc`) / that when an environment is stopped in the middle of a collection, the store is usable at the next start and the collection is tried again / how long it takes on a large store (several GiB of garbage) |
| Nix 2.35.6 in dev (2026-12-11) | **Checked on the host (2026-12-11, macOS, arm64)**: bh was updated to the build that has it, and `scripts/verify.sh` was run again and passed. Remaining: that `nix --version` is 2.35.6 in a newly created environment (`scripts/verify.sh` looks at neither the Nix version nor whether the environment is running on the current bh's image) |
| Bubble Tea v2.2.0 (2026-12-11) (hand) | going through the TUI on a real machine (broken rendering, handing over to Logs or a shell and coming back, the progress display). What was looked at here: the tests with the fake Backend, and starting it in a pseudo-terminal, where it draws and exits on Ctrl-C (the number of output bytes is the same as with the v2.1.1 binary) |
| The fixes above (hand) | `bh open` opens a new window / Ctrl-C in Logs from the TUI returns to the TUI / it waits for Enter after a failed ssh / VS Code Remote SSH connects with an entry that has `HostKeyAlias` / the width of the menus / the order at the bottom (messages → key help) |
| open --in claude (hand) | **Not checked on a real machine** (there is no desktop here. The shape of the link was only compared with the example in the official documentation). That `bh open <env> --in claude` brings up a confirmation dialog in Claude Desktop (v2.110.0 or later) with `bulkhead-<env>` and `/home/developer/workspace` filled in / that it becomes "use that one?" when the same connection is already registered / that it connects / that "Open in Claude" appears in the TUI / that the failure is reported on a Mac without Claude Desktop. Windows is not checked |
| shm-size (done) | **Passed on 2026-11-25** (the maintainer, Mac): after Reboot in the TUI, `df` inside the environment showed that `/dev/shm` had grown |
| shm-size (hand) | Not known whether these were checked: after `bh settings --shm-size 16g`, doctor warns and `bh restart <env>` makes it 16G / holder stays at 64M / it starts even with a value larger than the memory of Docker Desktop's VM (expected to work, since it is a limit) / Settings → Shared memory in the TUI |
| forward (done, here) | 2026-11-25, in this development environment, against **a real ssh and an sshd set up for the work** (not a bulkhead environment itself): HTTP goes through in both directions with `bh forward run` (`18080:18081` and `host:18082:18083`) / a second forward on the same listener ends with ssh's failure / `save` opens right away / while open, it shows in `bh forward list` and `bh list` / a second run of the same set is refused with "another bh" / sending SIGTERM to bh alone stops ssh too, and the port closes / it goes through only while the TUI is open / with two TUIs open, one of them forwards, and when it is closed the other takes over within 5 seconds / when all are closed, no ssh is left |
| forward (done) | **The reverse direction (`host:`) worked in a real environment** (2026-11-25, the maintainer, Mac): `curl localhost:<port>` inside the environment reached a port published by Docker on this machine (an API gateway), and the gateway's response came back. holder's filter does not catch it — as expected |
| forward (hand) | **Not checked on a real machine**: the environment → this machine direction (`3000`, `8080:80`) / a remote environment / ssh and `flock` on macOS / the Forwards menu and the details in the TUI, `⇄` / that the TUI's forwards stop when the environment is stopped and come back when it starts / **Windows** (`LockFileEx`, the path that stops `ssh.exe` — CI goes only as far as a fake ssh) / that no ssh is left when the terminal is closed (SIGHUP) |
| The credential store (hand) | that the guidance to "use a file" appears where the store cannot be used, such as over ssh. Windows and Linux are not checked (the macOS keychain passed on 2026-11-13 — above) |
| Completion (hand) | with `eval "$(bh completion zsh)"`, services appear after `bh token set <env> `, then presets with descriptions, weakest first / variable names after `bh var unset <env> ` / snapshots after `bh rollback <env> `. Here this was checked by driving a real zsh in a pseudo-terminal. PowerShell was checked by calling `TabExpansion2` in pwsh 7.6.5 on Linux (commands, subcommands, environments, services, preset descriptions, flags and their values, quoted words) — **not checked on Windows or on Windows PowerShell 5.1**. bash was checked by driving an interactive bash 5.2.37 (Linux) in a pseudo-terminal (commands, subcommands, environments, services, presets weakest first, variable names, flags and their values, file names (with spaces, inside a directory), the middle of a line, nothing offered where there are no candidates) — **bash 3.2 on macOS**: on 2026-11-18 the script met 3.2 for the first time, on CI's macOS, and **a bug was found** — when IFS has no space, 3.2 joins a slice of an array (`"${COMP_WORDS[@]:1:COMP_CWORD}"`) into one word, so the words were reaching bh lumped into one. It was fixed by taking the words out before changing IFS, and the same test (`TestBashScriptCarriesTheLineAndTheAnswer`) passes on macOS. How it looks interactively (there is no `compopt`, so the order is alphabetical; the escaping of spaces in file names and the trailing `/` on directories are expected to be missing) is not checked |
| token (hand) | **GitHub passed on 2026-11-14** (the maintainer, Mac — assigning a real token, `bh token refresh`, `gh auth status` inside the environment). Remaining: revocation by `bh token remove`, for Hugging Face, reading the token's kind and revoking it (**the Hugging Face API has only been read about in the documentation and has never been called**), that `gh run view --log` works with `push`, the display when the expiry is near. That a token set by an earlier build (`github.json`) is converted |
| GitHub tokens (hand) | `revoke`, revocation at `destroy`, that it can be used from git and gh. Input without echo on the Windows console |
| restart --rebuild (hand) | with `--pull --no-cache` the image is rebuilt and the containers start on the new image |
| GPU (hand, capable machines only) | starting with legacy / cdi, `bh gpu list`, the gids of the device nodes |
| events (hand) | with the TUI open, `bh up` / `bh down` in another terminal → the list follows |
| migrate (done) | **Passed on 2026-11-15** (the maintainer — after moving one environment on a Mac and checking it, all the remaining environments were migrated in a row. This development environment has been migrated too. Whether `verify-migrate.sh` was used was not asked). What follows is what is not known to have been checked then |
| migrate (hand) | migrating **an environment actually created by the TypeScript version**, with before / after of `scripts/verify-migrate.sh` (§11). An environment with a dev.Dockerfile, tokens and init.sh; a stopped environment; that after `--undo` it can be started again with the TypeScript version. The script itself would also be running against a real Docker for the first time |
| GitHub Actions (done) | `ci` passed on Windows / macOS / Linux (2026-11-18, `1f0b551`). **It was the first time the tests ran on Windows and macOS.** What was found: under bash 3.2 on macOS, completion joined the words into one (a bug; fixed) / tests on Windows were checking file modes (on Windows every file looks like 0666. bh itself has never looked at modes on Windows — the tests were looking at Windows files while pretending to be on Linux. They now go through `internal/filemode.Kept`) |
| Release (done) | **v0.1.0 was published on 2026-11-18** (the tag is at `9ad2522`). The draft had the six binaries and `SHA256SUMS` attached / downloaded, they pass `sha256sum --check` / all six pass `gh attestation verify --signer-workflow …/release.yaml --source-ref refs/tags/v0.1.0`, and an unrelated file fails / the downloaded linux-arm64 identifies itself as `bh 0.1.0 (9ad2522, linux/arm64)` / no `/nix/store` paths are in it / after publication the same files download from `releases/latest/download/…` |
| Release v0.2.0 (done) | **Published on 2026-11-25** (the tag is at `c287abf`. `bh forward` and `bh settings`). Before that, `ci` passed on the three operating systems — **it was the first time the file-lock tests (`flock` / `LockFileEx`) ran on macOS and Windows**. The same checks as for v0.1.0: the six binaries match `SHA256SUMS` / all six pass `gh attestation verify --signer-workflow …/release.yaml --source-ref refs/tags/v0.2.0`, and an unrelated file fails / the downloaded linux-arm64 identifies itself as `bh 0.2.0 (c287abf, linux/arm64)` / no `/nix/store` paths are in it / after publication the same files download from `releases/latest/download/…` |
| Release v0.3.0 (done) | **Published on 2026-12-12** (the tag is at `9fbb12b`. `bh gc` and the cleanup at start, the tools in the base image, the dependency updates). `ci` and `release` passed on the three operating systems with Go 1.27.5 (the first release on the 1.27 line). The same checks as for v0.2.0: the six binaries match `SHA256SUMS` / all six pass `gh attestation verify --signer-workflow …/release.yaml --source-ref refs/tags/v0.3.0`, and an unrelated file, and giving the tag as `v0.2.0`, both fail / the downloaded linux-arm64 identifies itself as `bh 0.3.0 (9fbb12b, linux/arm64)` / no `/nix/store` or `/home/runner` paths are in it / after publication the same seven files download from `releases/latest/download/…` without a token. In addition: all six were built with go1.27.5 and contain Bubble Tea v2.2.0 and otel v1.47.0 (`go version -m`) |
| Release (hand) | **that a downloaded Windows binary runs on a real machine** (what passed on CI goes only as far as the tests with the fake Engine — see the Windows row of this table). That a rebuild with upstream Go — the version of the `toolchain` line at the tag: 1.26.10 for v0.1.0 and v0.2.0, 1.27.5 for v0.3.0 — matches the hashes of the released binaries (what was built with the devShell's Go did not match, the Windows ones included — as expected). The repository settings (restricting actions, protecting tags, forbidding the replacement of releases — replacement is possible as things stand) are in §10 |
| Windows (hand) | connecting to the named pipe, the bind of `init.sh` (a path with a drive letter; doctor's comparison too), root-shell, the TUI |
| Snapshots (hand) | Snapshot / Roll back / Archive / Unarchive in the TUI. The time taken on a large workspace. Revocation of the GitHub token on archive (with a real token) |
| reset (hand) | the two levels of Reset in the TUI |
| The label switch (hand) | `bh up` on an environment created by an earlier build → the containers are recreated and run. Until then doctor warns that it "differs from the current settings" |

A request to take in when redesigning (2026-11-13):

- **Refreshing a GitHub token.** A flow is needed for reissuing a token that is already set, with
  the same specification (preset, owner, repositories). At the time the only way was to redo
  `bh github set` from the beginning. Done with the redesign of §7: `bh token refresh` (passed
  by hand on 2026-11-14 — the table above).


**Wording to straighten out (2026-11-25, pointed out by the maintainer — not started yet)**: the
operation that recreates the containers is not called the same thing everywhere. The TUI menu
says **Reboot**, the CLI command is **restart**, and messages and doctor say **recreate /
created again** ("the next bh up web recreates it", "once its dev container is created again
(`bh restart <env>`)" and so on). Even within one screen, Shared memory in the TUI says "after its
next Reboot" where the CLI says "created again" for the same thing. It should be unified on
either Reboot or recreate. What to look at when deciding: the confirmation text of Reboot in the
TUI is "Recreate the containers and start again?", with both words in one dialog / whether to
change the command name `bh restart` (if so, completion, help and the README too).

Remaining: `prune` / `--json` (once its shape is decided — the TypeScript version's shape
contains compose coordinates and cannot be carried over as it is) / unifying the handover (§6 —
§7 was redesigned on 2026-11-13) / measuring the behavior when the restart policy brings
containers back automatically.

Where it differs from the TypeScript version (what the port changed):

- `rebuild` is `restart --rebuild`, and `init-run` is `init` (as in §9). There is no
  `remote list / status / ssh / open`; those are handled by the same commands as local. `logs`
  no longer passes straight through to compose and has `--tail` / `--no-follow` /
  `--timestamps`.
- Before starting, `bh up` / `bh restart` rewrite the tokens in the records into the two volumes
  (as in the TypeScript version). `destroy` revokes the GitHub token after removing the Docker
  side.
- doctor: the checks of compose.override.yaml and of generated files are gone, and it
  **compares the actual state of the containers with the spec `internal/plan` would produce**.
  Every bind of a host path (other than init.sh and the opted-in socket) is a fail. The warning
  about "drift between the build and the checkout" was replaced by a warn for when the image
  differs from what the current bh builds.
- Issuing a GitHub token from the TUI chooses only the preset (changing the owner and the expiry
  is the CLI's `bh token set <env> github <preset> --owner / --days`).
- There is no selection when the environment name is left out (the CLI asks nothing. Completion
  offers the candidates for arguments).

## 14. Development environment (the devShell in flake.nix)

The project's tools live in the repository's `flake.nix` and are not put into the user's
home-manager. The division of roles extends bulkhead's own policy (the system and everyday
tools = the image (the base and dev.Dockerfile), the user = init.sh, tools the image does not
have = Nix — §15-F):
**per-project tools = that repository's devShell**.

```nix
{
  description = "bulkhead";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-26.11";

  outputs =
    { nixpkgs, ... }:
    let
      systems = [ "aarch64-linux" "x86_64-linux" "aarch64-darwin" "x86_64-darwin" ];
      forAllSystems = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});
    in
    {
      devShells = forAllSystems (pkgs: {
        default = pkgs.mkShell {
          packages = [ pkgs.go pkgs.gopls pkgs.govulncheck ];
          GOTOOLCHAIN = "local";      # keeps the go command from fetching another version
          GOFLAGS = "-mod=readonly";  # keeps go.mod from being rewritten in the middle of a build
          CGO_ENABLED = "0";
        };
      });
      formatter = forAllSystems (pkgs: pkgs.nixfmt-rfc-style);
    };
}
```

- Measured (2026-11-12, a dev container on aarch64-linux): with this content `nix develop` came
  up in about a minute, with Go 1.26.10, gopls 0.22.0 and govulncheck 1.3.0.
- **From nixos-26.05 to nixos-26.11 on 2026-12-11** (26.05 is maintained until 2026-12-31). It
  brings Go 1.27.4, gopls 0.24.0, govulncheck 1.10.0 and capslock 0.3.4.
  - The `toolchain` line of `go.mod` is **go1.27.5**. That is a security release (2026-12-08)
    with fixes in `net/http`, and nixpkgs does not have it yet. CI and release build with the
    version of the `toolchain` line, so they have the fixes. The devShell and `nix build` stay
    on 1.27.4 until nixpkgs catches up — in the meantime the standard-library findings remain in
    a local govulncheck. Once it catches up, the lock is raised to bring them in line.
  - A go command under `GOTOOLCHAIN=local` works even with a `toolchain` line newer than itself
    (only the `go` line acts as a lower bound. Checked with build, vet and `go mod tidy`).
  - The `go 1.26.0` line is unchanged — the default run-time behavior (GODEBUG) stays that of
    1.26.
  - gofmt in Go 1.27 changed the indentation of composite literals inside a `return` with
    several values. Two files in `internal/engine` were reformatted (whitespace only).
- nixpkgs is the only input (no helper flakes such as flake-utils — every added input is one
  more party to trust). `flake.lock` is committed, and the tools' versions are pinned there.
- It is used as `nix develop` (interactive) or `nix develop --command go test ./...` (one-off).
  CI does not use the devShell: `ci.yaml` and `release.yaml` set up upstream Go with
  `actions/setup-go`, at the version of the `toolchain` line (§10. The plan at first was for CI
  to use the same devShell).
- The excerpt above is the devShell only. The repository's flake.nix also has `packages.default`
  (`buildGoModule` + `vendorHash`), and `nix build` produces `result/bin/bh` (§15-A, §15-D).
  capslock was also added to the devShell as an inspection tool. Nix users can install directly
  from the flake.
- There is no Nix on Windows (apart from WSL). The Windows binaries are cross-built: on a Linux
  runner for a release (§10), from the devShell for a local build.
- The editor runs outside the devShell, so something has to be done for it to find gopls
  (§12-9).

## 15. Supply-chain measures for bulkhead itself

bh runs on the host and touches the Docker socket (= the equivalent of root on the host). **If
bh is compromised, the boundary as a whole becomes meaningless.**

**Policy (decided 2026-11-12): reducing the number of dependencies is not the main measure.**
Libraries that are maintained and come from a reliable publisher are used (Docker's
official client, Bubble Tea). When the official client is compromised, Docker Desktop and the
docker CLI are suffering the same fate — little is gained by avoiding a party whose fate we
share anyway, and rewriting it ourselves would add entry points for bugs. The measures rest on
these two:

- **Fewer chances to take in a bad version** (§A, §B)
- **Noticing when one has been taken in** (§C, §D)

Keeping the attack surface small is good in itself, so the practice of leaving a one-line reason
when a new direct dependency is added continues.

### A. Pin versions (nothing changes on its own)

- **Go modules**: go.mod names exact versions, not ranges, and the same version is used until it
  is raised explicitly. go.sum holds the hashes of the contents, and the checksum database
  (sum.golang.org) makes sure that "everyone in the world gets the same contents".
- **Pinned twice**: the flake's `vendorHash` holds the hash of all the modules fetched for a
  build (implemented). If even one dependency changes, the build stops, so the fact that
  something changed always ends up in a commit.
- **Tools**: Go, gopls and the inspection tools come from the nixpkgs pinned by flake.lock
  (§14). `GOTOOLCHAIN=local` keeps the go command from fetching another version.
- **Other inputs**: GitHub Actions by commit SHA, the containers' base images by digest (not
  done yet — §F), what is fetched during a build by sha256 (§F).

With this, the only way new code comes in is **"a change that raises a dependency"**.

### B. Fewer chances to take something in

- **A version that was only just published is not adopted.** Most malicious versions are found
  and withdrawn within a few days. Dependabot's `cooldown` (supported for gomod and
  github-actions; 3 days even when nothing is configured) is to be set on the long side (the
  number of days is in §12-7). Security updates are exempt from the wait.
  **Not set up yet**: the repository has no Dependabot configuration. Until it has, the wait is
  kept by hand — the update of 2026-12-11 waited 7 days (§C).
- **Updates come only through PRs. No auto-merge.** They are done in batches, less often — each
  time something is taken in is itself a chance.
  **Not in place yet**: without Dependabot nothing opens such PRs, and the repository has had
  no PR so far. The update of 2026-12-11 was made by hand, in one batch, as commits on main.
- **The occasions on which dependency code runs are limited.** Go has no scripts that run at
  install time (the counterpart of npm's postinstall). Dependency code runs only inside built
  artifacts, tests and `go generate`. `go run <external>@latest` /
  `go install <external>@latest` are not used; tools come from the flake.
- **Dependencies are fetched, built and tested in an environment without the Docker socket**
  (§G).

### C. Detect — when raising a dependency

These run automatically on PRs, and what a person reads is the result (on the premise that one
individual cannot read every diff of the dependencies).

| Means | What it tells | State |
| --- | --- | --- |
| **Socket** (GitHub App) | known malicious packages and suspicious behavior in a dependency change | Go support became generally available in 2025-04. Whether PR scanning works for Go is to be checked when it is installed. The free tier of Socket Firewall does not support Go |
| **capslock** (Google) | the "capabilities" a package has (network, files, starting processes, unsafe and so on). **It can diff between versions** — it mechanically catches "a display library suddenly started reaching the network" | added to the devShell (0.3.2 at first, 0.3.4 since 2026-12-11 — §14). Checked as far as running it on bh and getting the list of capabilities, and used by hand to compare before and after the update of 2026-12-11 (below). Saving a baseline and looking at the diff on CI is not implemented (the result differs per OS) |
| **govulncheck** | known vulnerabilities, with the paths that actually call them | added to the devShell. The result of a run is below |
| GitHub's dependency review | the dependencies a PR adds or removes, and their known vulnerabilities | not set up |
| A person reads | for updates of direct dependencies: the changelog and the diff between releases | practice |

The result of a trial run of govulncheck (2026-11-12): one finding in the standard library of
Go 1.26.10 (GO-2026-6859 — a problem on the HTTP/1 server side, and bh uses it only as a
client. Fixed in Go 1.26.11). Known vulnerabilities in the dependency modules: 0. The finding
was expected to go away once the nixpkgs in flake.lock had a newer Go, and it did with the move
to nixos-26.11 on 2026-12-11 (what a run reports since then is at the end of the update below).

**The update of 2026-12-11** (in one batch before the release). Only what there was a reason to
raise was raised; direct dependencies without known problems (moby's api and client, x/crypto,
x/sys, x/term) were left where they were. The wait is 7 days.

- **Bubble Tea v2.1.1 → v2.2.0** (x/ansi v0.11.9 → v0.12.0 comes with it). v2.1.3 fixes a
  problem where a single line with an escape sequence of more than 32 parameters makes the
  renderer panic. v2.3.0 was published 2 days earlier, so it is not adopted.
  **No path has been found by which bh hits this problem** (checked after the update. At the
  time of the update it was written that "a process inside could crash the host's TUI", which
  was a mistake, written without checking): strings that come from outside (container output,
  key comments, other programs' errors) are passed through `ansi.Strip` by `sanitize`
  (`internal/tui/style.go`) before drawing, and the control characters that remain (ESC
  included) are dropped too. `ansi.Strip` removes sequences with 33, 64 and 5000 parameters
  without crashing, in both v0.11.9 and v0.12.0. What raising it achieves is limited to not
  crashing even if some path forgot to go through `sanitize` (one more layer of defense).
- **otel v1.35.0 → v1.47.0, otelhttp v0.60.0 → v0.72.0** (indirect dependencies of the Docker
  client; a pair released on the same day). govulncheck judged GO-2026-6974 to be reachable from
  bh. bh does not configure a tracing SDK, so there is hardly any real harm, but the result of
  the check is kept empty. What came along: go-logr v1.4.4, httpsnoop v1.1.0, auto/sdk v1.2.1,
  and newly otel/log v1.47.0 and cespare/xxhash v2.3.0. All of them were published more than 2
  months ago.
- **Before and after were compared with capslock** (a baseline taken with `-output json` and
  passed to `-output compare`): at the package level, no capability was added or removed. At the
  function level there are 58 more UNSAFE_POINTER paths, all ending in xxhash's
  `Digest.WriteString` (hashing otel's attributes). The number of paths for the other
  capabilities, including network, files and starting processes, is unchanged.
- **govulncheck** (the devShell with Go 1.27.4): 0 findings in the dependency modules. Four in
  the standard library (GO-2026-7052, 7051, 7049, 7038) — all fixed in go1.27.5, which is the
  version the `toolchain` line names (§14).

### D. Detect — builds and released binaries

- **Reproducible builds**: build the same commit with a local `nix build` and compare the hashes
  with the released binaries. Even if CI is tampered with, the mismatch reveals it. That a
  rebuild on the same machine matches has been confirmed. **A match with another machine or with
  CI has not been confirmed.** The released binaries are built with upstream Go, so the
  comparison is done not with `nix build` but by running `scripts/build-release.sh` with
  upstream Go (§10 — the nixpkgs Go embeds paths, so the result does not match).
- The released binaries carry **provenance** (which commit, built by which workflow). GitHub's
  artifact attestation (`actions/attest-build-provenance`) and `gh attestation verify` — added
  to `release.yaml` (§10. **In use since v0.1.0** — for every release so far, all six binaries
  passed `gh attestation verify`; see the table in §13). The repository is public, so there is
  no extra cost.
- The setting that forbids replacing a release after publication, protection of tags and main,
  two-factor authentication on the account (passkeys).
- The versions of the dependencies in a released binary can be read with `go version -m`.
  govulncheck can scan released binaries too.

### E. While running

- **No self-update and no update check.** The only traffic bh sends out is calling the APIs of
  GitHub and Hugging Face to verify and revoke tokens (and opening, in the browser, the issuing
  page the user asked for).
- capslock's results are to be used on bh itself as well: the list of "packages that reach the
  network" is kept as a baseline, and CI stops when it grows. **Not implemented yet** (§C): no
  baseline is saved, and CI does not run capslock.

### F. What goes into the containers

- The base images (`debian:trixie-slim` / `alpine:3.22`) are to be **pinned by digest, not by
  tag**. **Not done yet**: the two Dockerfiles in `containers/` still name the tags.
- What is fetched during a build is pinned by sha256. grml's zshrc and the Nix installer are
  pinned (the installer since 2026-12-11. The value is the `install.sha256` that
  releases.nixos.org places next to it, and it was confirmed to match the value computed from
  what was fetched. The installer holds the hash of the tarball for each system and checks what
  it fetches against it, so the pin reaches down to the binaries).
- **The Nix in dev is 2.35.6** (2026-12-11, from 2.35.1). 2.35.3 fixes five advisories. The one
  relevant to a single-user setup is the overflow in `builtins.genList`; the rest concern the
  daemon and macOS. 2.36.0 is not adopted (there is no reason yet to move to the next line.
  nixos-26.11 is on 2.35.6 as well). **The nix volume of an existing environment stays on the
  old version** — the new one arrives in newly created environments and in environments that
  went through `bh reset`.
- `alpine:3`, which the TypeScript version pulls separately (a moving tag) to measure the
  socket's gid, is not used: the rewrite measures it in the holder image that is already built
  locally (done — §13).
- apt packages are not pinned to versions (Debian's archive signatures are trusted). The
  proposal of pinning the date with snapshot.debian.org is open, weighed against the maintenance
  effort (§12-8).
- **Everyday tools go into dev's base image through apt** (decided 2026-12-10 by the
  maintainer): ripgrep, fd-find (its name on Debian is `fdfind` — a link is placed so that `fd`
  works too), jq, xxd, less, tree, file, unzip, zip, bzip2, zstd, python3 (without pip), make,
  patch, wget, rsync, iproute2, netcat-openbsd, nano, vim-tiny, gh. Until then they were
  installed by writing a home-manager configuration in each environment, so the nix store grew
  once per environment for the same tools (measured in one environment, the set of tools took
  1.2 GiB). As an image layer they are shared between environments, and rebuilding the image
  brings them to existing environments as well (unlike the contents of Nix, which are copied
  into the volume only once, the first time).
  No C compiler is included (a project that needs one has it in its devShell). The image grows
  by about 118 MB in layer size (tools 78 MB, gh 39 MB — measured 2026-12-10, arm64).
- **gh comes from GitHub's apt repository** (the gh in Debian trixie is 2.46 — a version from
  2024-03). The key file is pinned by sha256 (the value is the one published in gh's
  installation instructions). **The version cannot be pinned** — the repository only ever holds
  the latest version. As with Debian's packages, the signature is trusted, and likewise the
  version that gets installed depends on the day of the build.
- The hash of the embedded `containers/` is the image tag (§10), so "was this image built by
  this binary" can be told from the name.

### G. The development environment

- Developing bulkhead needs Docker, so the environment used for development tends to be one that
  has opted in to the Docker socket and is therefore **outside the isolation**. Fetching
  dependencies or running tools there lets a compromise reach the host directly.
- This is also why the layer that touches Docker is separated by an interface (§4): **unit tests
  that run on the fake, everyday editing and dependency updates are done in an ordinary
  environment without the socket.** Only the tests that touch a real machine are kept apart, in
  an environment with the socket (or on CI).
- The policy of generally not accepting PRs (the TypeScript version's README) is kept. No
  secrets are given to workflow runs from forks.

### H. What cannot be protected against

- A compromise of the Go toolchain, nixpkgs or GitHub.
- **Docker itself and the official client** — bulkhead builds its trust on Docker (the policy at
  the top of this section).
- A compromise of the author's account (a malicious version comes out of the legitimate
  workflow — provenance cannot prevent that. The damage is reduced by comparing against a local
  build and by not rushing updates).
