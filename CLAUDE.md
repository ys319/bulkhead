# bulkhead

A sandbox for development environments, built to limit the damage of supply-chain attacks (the
Go version — a rewrite in progress). The TypeScript version is next door in `../bulkhead-ts/`
(set aside; the canonical spec, ADRs and threat model still live there).

- Spec draft: [docs/rewrite-spec-draft.md](docs/rewrite-spec-draft.md) — what is decided, what
  is open (§12), how to proceed, and **what has not been checked on a real machine** (§13).
- What exists today: the TUI (no arguments), and `create` / `configure` / `rename` / `up` /
  `down` / `restart` / `list` / `status` / `ssh` / `open` / `forward` / `logs` / `init` / `gc` /
  `root-shell` / `key` / `remote` / `gpu` / `settings` / `var` / `secret` / `token` / `doctor` /
  `completion` / `path` / `snapshot` / `rollback` / `export` / `import` / `archive` /
  `unarchive` / `reset` / `destroy` / `migrate` / `version`. What is still missing (`prune`,
  `--json`) is in §13 of the spec draft.
- Distribution: `.github/workflows/` (`ci.yaml` runs the tests on three operating systems;
  `release.yaml` makes a draft release from a tag `vX.Y.Z`). Binaries are built in one place
  only, `scripts/build-release.sh`. Only `actions/*` actions are used, pinned by SHA. The shape
  signing will take when it is added is in §10 of the spec draft.
- Layout:
  - `cmd/bh` — argument parsing and output. Each feature is split into a core function that
    returns data and a thin CLI function that prints it (the TUI calls the core functions from
    the backend in `cmd/bh/tui.go`).
  - `internal/config` — reading and writing the settings directory (env.json, the machine's
    settings in settings.json, the key registry, the token records, and reading the TypeScript
    version's settings).
  - `internal/plan` — pure functions from settings to container specs. **The invariants of the
    boundary are pinned by the tests here.**
  - `internal/ops` — the procedures, with the start gate (up / down / restart / reset /
    destroy / migration), and the summary of state.
  - `internal/engine` — the only place that touches Docker. `enginetest` is the fake for tests.
  - `internal/image` — prepares images from the embedded `containers/` and an environment's
    dev.Dockerfile.
  - `internal/sshkey` / `internal/sshconfig` — the machine key and fingerprints / the
    `Host bulkhead-<name>` entries and the Include line under `~/.ssh`.
  - `internal/forward` — the port-forward notation (`this machine:environment` as in Docker,
    `host:` for the other direction), the arguments passed to ssh, and the locks of named sets.
    It makes no distinction between local and remote.
  - `internal/snapshot` — the snapshot file format (reading, writing and verification).
  - `internal/vault` — where the values of secrets and tokens are kept (the OS credential
    store, or a file).
  - `internal/github` / `internal/huggingface` — what bh knows about each service that issues
    tokens (the issuing page, verification, revocation). When adding a service, add it to the
    list in `cmd/bh/token.go` as well.
  - `internal/doctor` — the checks (pure functions; the inputs are the settings and the actual
    state of the containers).
  - `internal/tui` — the full-screen UI (Bubble Tea). It works only through the `Backend`
    interface.
- The settings directory is `~/.config/bh` (`BH_CONFIG_DIR`). It is separate from the
  TypeScript version's `~/.config/bulkhead` (`BULKHEAD_CONFIG_DIR`), and an environment moves
  over only through `bh migrate`. The `~/.ssh` side is separate from the TypeScript version too
  (`~/.ssh/bh/config` and the `# >>> bh >>>` block).
  When verifying during development, point `BH_CONFIG_DIR` / `BULKHEAD_CONFIG_DIR` /
  `BH_SSH_CONFIG` (the location of the ssh config file) at a working location and set
  `BH_SECRET_STORE=file` (without it, the values of secrets and tokens go into the user's
  keychain). Do not change `HOME` — it changes how the docker context is resolved.
- Values reach an environment by three routes (spec draft §7): var (env.json) / secret / token.
  **Never write the value** of a secret or a token to a record file — read and write it through
  `internal/vault`, and keep only everything other than the value in `tokens.json` /
  `secrets.json`. Do not let this working environment's own `GH_TOKEN` and the like appear in
  the output of tests or verification (pass child processes only the environment variables they
  need).
- **Only four operations delete data.** Volumes are removed in one place, `ops.removeVolumes`,
  and its callers are `Destroy` / `Reset` / `Archive` (a test in `internal/ops` counts them in
  the source to make sure). `ops.Reset` refuses volumes other than home and nix (reset has two
  levels: nix only by default, home too with `--home`). The contents of a volume are changed by
  `engine.ReplaceVolume` (`bh rollback`, and `unarchive` / `import` filling a volume they have
  just created) and by `engine.RestoreFromImage` (the default level of reset puts fixed paths
  inside home back to what the image has). All of them ask for confirmation, and rollback and
  archive read the snapshot they rely on through to the end before deleting anything (spec
  draft §8). Do not add deletion to migrate / undo / restart or any other path. The safeguards
  of migration are in §11 of the spec draft.
  Cleaning up the nix store (`bh gc`, and the collection that runs at start once a week) does
  not count among these — inside, `bh-guest gc` only has nix itself remove what is no longer
  needed; it neither removes a volume nor replaces its contents (spec draft §8).
- The tests that run the scripts deleting a volume's contents in this environment
  (`TestReplaceScriptOnDirectories` / `TestRestoreScriptOnDirectories` in `internal/engine`) do
  not run by default (only with `BH_RUN_REPLACE_SCRIPT=1`). They delete files, so a person runs
  them knowingly.
- The working environment of this repository sometimes has no Docker. In that case, go as far
  as the tests with the fake Engine, and add what has not been checked on a real machine to the
  list in §13 of the spec draft (`bh version` tells you whether Docker is reachable).

## Tools come from the flake's devShell

Go and the other tools are provided by this repository's `flake.nix` (do not add them with
home-manager or `go install`).

```
nix develop --command go test ./...
nix develop --command go vet ./...
nix develop --command govulncheck ./...
nix build            # result/bin/bh
```

Verification on a real machine (needs Docker; resources are created under the names
`bulkhead-<id>-*` and are removed by the final `destroy`):

```
export BH_CONFIG_DIR=/tmp/bh-config BH_SSH_CONFIG=/tmp/bh-ssh/config    # leaves ~/.ssh/config alone
nix develop --command go build -o dist/bh ./cmd/bh
./dist/bh create verify-a --port 23901
./dist/bh up verify-a
scripts/verify.sh ./dist/bh verify-a
./dist/bh destroy verify-a --yes
```

For the migration of a TypeScript-version environment (`bh migrate`), run
`scripts/verify-migrate.sh before <env>` → the migration → `… after <bh> <env>` to confirm from
docker that the data was not touched (read-only).

The flake only sees files that git tracks — `git add -N` new files first.

## When changing dependencies (spec draft §15)

- Do not adopt a version that was published only recently. Record in the commit why it is
  raised and what you looked at.
- When go.mod / go.sum change, update `vendorHash` in flake.nix in the same commit (set it back
  to `pkgs.lib.fakeHash` and run `nix build` to get the right hash; left as it is, the old
  dependencies are reused and the build fails).
- Do not use `go run <external>@latest` / `go install <external>@latest`.
- Code that touches Docker stays inside `internal/engine`.

## Language

Everything in this repository is written in English: documents, comments, commit messages,
release notes, and what bh prints. Japanese stays only as test data that is there to be
non-ASCII (a file name in a snapshot, a value passed to an environment).
`docs/rewrite-spec-draft.md` is still in Japanese; translating it is a piece of work of its own.

- README and the other documents: the tone of a personal project — reasonably formal, not
  stiff.
- Release notes: the layout common in open-source projects, with emoji headings
  (`✨ What's New`, `🔧 Changes`, `⚠️ Upgrade notes`, `📦 Downloads`, `🚧 Known limitations`, and
  the `Full Changelog` link at the end). Follow the previous release. There is no
  `CHANGELOG.md` — the release notes are the record. The workflow only drafts the release; the
  notes are written into the draft before it is published.
