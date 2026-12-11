# bulkhead

A sandbox for development environments, built to limit the damage of supply-chain attacks. Each
environment is isolated in Docker containers, and you work in it over SSH — from VS Code, Claude
Code, or a plain terminal. The command is **`bh`**: run it without arguments for a full-screen
TUI, or with a subcommand as a CLI. It runs on Windows, macOS and Linux.

**This is a rewrite in Go, and it is still in progress.** Features are being carried over from
the TypeScript version, and some parts have not been checked on real machines yet — the current
state is in §13 of [docs/rewrite-spec-draft.md](docs/rewrite-spec-draft.md) (the spec draft is
still in Japanese for now).

This is a personal project: issues are welcome, pull requests are generally not accepted. MIT
licensed.

## Requirements

- **Docker** (Docker Desktop or similar). bh talks to the Docker Engine API directly and does
  not use Docker Compose. Only image builds go through the `docker` command, so it has to be on
  your PATH.
- **An ssh client** (`ssh` and `ssh-keygen`).

## Installation

Standalone binaries are on the [Releases](https://github.com/ys319/bulkhead/releases) page
(`bh-windows-amd64.exe` / `bh-windows-arm64.exe` / `bh-darwin-arm64` / `bh-darwin-amd64` /
`bh-linux-amd64` / `bh-linux-arm64`). Download the one for your system and put it somewhere on
your PATH as `bh` (`bh.exe` on Windows). That is all there is to install.

```
gh attestation verify bh-windows-amd64.exe --repo ys319/bulkhead   # built by this repository's release.yaml
```

The binaries are not code-signed. If you download one with a browser, Windows warns about an
unknown publisher and macOS warns that it cannot be opened.

To build it yourself:

```
nix build                 # result/bin/bh (if you have Nix)
```

Or, with Go 1.26 or later:

```
go build -o bh ./cmd/bh
```

Put the resulting `bh` somewhere on your PATH. Nothing else is needed — the container
definitions are embedded in the binary.

### Installing with Nix (flake)

The flake in this repository exposes `bh` as `packages.<system>.default` (Linux and macOS, on
x86_64 and aarch64). Completions for zsh and bash come with it, so you don't need
`eval "$(bh completion …)"`. An example of adding it to a home-manager configuration (flake):

```nix
# inputs in flake.nix
bulkhead.url = "github:ys319/bulkhead";

# a home-manager module (assuming inputs are passed through extraSpecialArgs)
{ pkgs, bulkhead, ... }:
{
  home.packages = [ bulkhead.packages.${pkgs.stdenv.hostPlatform.system}.default ];
}
```

I recommend not adding `inputs.nixpkgs.follows`: without it, bh is built with the nixpkgs (and
so the Go toolchain) pinned by this repository's `flake.lock`. To update, run
`nix flake update bulkhead`.

```
bh version       # the build, and the Docker Engine it connects to
bh               # the TUI
```

## Usage

```
bh create web    # define an environment (this only writes its settings)
bh up web        # start it (the first start builds the image)
bh ssh web       # open a shell in it
bh open web      # open it in VS Code (--in claude for the Claude desktop app)
bh down web      # stop it (containers and data stay)
```

Running `bh` on its own gives you the same operations from a full-screen menu. `bh help` lists
the commands, and `bh help <command>` (or `bh <command> --help`) shows how to use one.

`bh open web --in claude` opens the new-session screen of the Claude desktop app (v2.110.0 or
later) with the SSH host `bulkhead-web` and the folder `/home/developer/workspace` filled in —
it only hands over a `claude://code/new` link. Whether to connect is confirmed on the app's
side. The key, port and user are not in the link; they come from the `Host bulkhead-web` entry
that bh writes under `~/.ssh`, the same path VS Code uses.

`/dev/shm` (shared memory) inside an environment can grow up to 8 GB. Docker's default is 64 MB,
which is not enough for browser tests or data preprocessing. It is a limit, not a reservation,
so memory is taken only as far as it is actually used. To fit it to your machine, use
`bh settings --shm-size 16g` (or `4g`, `512m`, …) — it applies to every environment on that
machine, and an environment picks up the new size at its next `bh restart`.

Settings live in `~/.config/bh` (`%APPDATA%\bh` on Windows; `BH_CONFIG_DIR` changes the
location). An environment's data lives in Docker volumes, and **the only commands that delete it
are `bh destroy` / `bh reset` / `bh archive` (which remove volumes) and `bh rollback` (which
replaces their contents)**. All of them ask for confirmation first.

### Forwarding ports

Ports can be carried between an environment and this machine, in either direction (through the
environment's SSH connection).

```
bh forward run web 3000                 # the environment's 3000, on this machine's localhost:3000
bh forward run web 8080:80 host:8000    # as many as you like; until Ctrl-C
bh forward save web api host:8000 host:9000   # save them under a name, and open them right away
bh forward run web api                  # from then on, this opens them
bh forward list
```

The notation is the same as Docker's `-p`: **this machine's port on the left, the environment's
port on the right**. A single number means the same port on both sides.

| Notation | Meaning |
| --- | --- |
| `3000` | Opens the environment's 3000 on this machine's `localhost:3000` |
| `8080:80` | Opens the environment's 80 on this machine's `localhost:8080` |
| `host:8000` | Opens this machine's 8000 on `localhost:8000` inside the environment |
| `host:80:8080` | Opens this machine's 80 on `localhost:8080` inside the environment |

- **A forward with `host:` is a hole through which code inside the environment can reach a
  service on this machine** (to use an API or a database running on this machine from the
  environment, for example). It exists only while it is open, and you can see where one is open
  in `bh list`, `bh status`, `bh forward list` and the full-screen list (a `⇄` next to the name).
- Both sides listen on localhost only.
- Saved sets that are switched on are **opened automatically while the full-screen UI (`bh`
  without arguments) is open**. `bh forward off web api` turns a set into one that opens only
  when you name it.
- Only one bh opens a given set at a time. With two full-screen UIs open, one of them does the
  forwarding, and when it closes the other takes over within a few seconds.
- The same commands work for environments on another machine (`bh remote add`).

## Passing values to an environment

There are three routes. Each of them ends up as environment variables inside the environment,
effective from the next new shell.

```
bh var set web NODE_ENV development     # a variable that is not secret; the value is shown, and copied along with the settings
bh secret set web OPENAI_API_KEY        # a secret value you already have; the input is not echoed
bh token set web github push            # a credential issued by a service (GitHub / Hugging Face)
```

A token is written as environment, service and preset in a row, as in
`bh token set web github push`. The GitHub presets are `read` / `push` / `contribute`, and the
page for issuing the token opens with the fields filled in. Completion shows what you can choose
(zsh: `eval "$(bh completion zsh)"`, bash: `eval "$(bh completion bash)"`, PowerShell:
`bh completion powershell | Out-String | Invoke-Expression`) — services, presets and what they
mean, and even an environment's variable names and snapshot names. When a token is about to
expire, `bh token refresh web` has you reissue the same token and paste it in again.
`bh token remove` also revokes it.

The values of secrets and tokens go into the OS credential store (the macOS Keychain, for
example) and are not left in the files of the settings directory. Where no store is available
(over ssh, say), `bh secret store file` keeps them in a file only you can read. Any code inside
the environment can read the values you pass in — the only protection is the scope of the
permissions you give a token.

## Keeping your data

The workspace and home of a stopped environment can be saved into a single file (a snapshot).

```
bh snapshot create web        # take one into snapshots/ in the settings directory
bh rollback web latest        # go back to it (the current state is saved to a snapshot first)
bh export web ~/backup        # write one out wherever you like
bh import ~/backup/bh-web-….tar.gz web2   # create a new environment from a file
bh archive web                # take a snapshot and let go of the volumes (it stays in the list)
bh unarchive web              # bring it back
```

Garbage in the nix store is collected automatically when an environment starts, if the last
collection was more than a week ago (profile generations older than 14 days, and anything that
is no longer referenced). `bh gc web` does it right away. devShells without a GC root are
removed too, so they are fetched again the next time you use them.

If your tools end up in a broken state, or the nix store is still large after a collection, use
`bh reset web`. It deletes only the nix store and the caches, and at the next start `init.sh`
installs the tools again (the data in workspace and home stays). `bh reset web --home` also
wipes home (a snapshot of home is taken first).

Snapshots do not include the nix store or the caches. After restoring from an archive or
importing, `init.sh` runs again at the first start and reinstalls the tools (tools that are not
in `init.sh` do not come back). What is in home (logins, keys, history) is included as it is, so
treat the file the way you would treat the environment itself.

## Moving from the TypeScript version

The TypeScript version's settings (`~/.config/bulkhead`) and environments stay as they are.
Environments are taken over one at a time:

```
bh migrate           # list the environments that can be taken over
bh migrate <name>    # show what will happen, then take it over once you confirm
```

Volumes are neither copied nor deleted; they are used as they are. If something goes wrong, the
original containers are started again, and `bh migrate --undo <name>` takes the environment back
to the TypeScript version. Details are in §11 of the spec draft.
**Try the first one on an environment you can afford to lose.**

You can check, independently of bh, that the migration did not touch your data (read-only: it
compares the volumes' creation times, every file in the workspace, the SSH host keys and so on,
before and after):

```
scripts/verify-migrate.sh before <name>
bh migrate <name>
scripts/verify-migrate.sh after <bh> <name>
```

## Development

The tools come from the devShell in `flake.nix`:

```
nix develop --command go test ./...
nix develop --command go vet ./...
nix develop --command govulncheck ./...
```

The layout and the conventions are in [CLAUDE.md](CLAUDE.md).

## Issues and pull requests

This is a personal project, built around the way I use it myself.
Issues are welcome, but I can't promise a reply or a fix.
Pull requests are generally not accepted — if you notice something, please open an issue.

## License

[MIT](LICENSE)
