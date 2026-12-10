---
name: bulkhead
description: Ground rules for working inside, or on the host of, bulkhead (`bh`), a Docker-isolated dev sandbox. If `/usr/local/bin/bh-guest` exists you are inside one — no sudo, no apt; the image already has the everyday tools (rg, fd, jq, gh, python3, make), and what it lacks comes from a flake devShell or home-manager, not from apt. Read this whenever `/usr/local/bin/bh-guest` exists and the task involves dev environment setup, installing tools, "command not found", home-manager / Nix, Node or Vite+, git name and email, git push or gh auth errors, or ports / hosts that cannot be reached, even if the user never says bulkhead. Also for bulkhead or bh itself, e.g. `bh forward`, `bh token`, `bh reset`.
---

# bulkhead

A sandbox for dev environments that contains supply-chain attacks.
An environment is a Docker container the user enters over SSH.

General Nix, home-manager and Vite+ usage is not here. Only facts specific to bulkhead.

## User settings

Edit before installing. `-` means not set: ask the user when it is needed. Never guess.

- GitHub username: `-`
- Commit name: `-` (falls back to the GitHub profile name)
- Commit email: `noreply` (or write a real address here)

## Where am I

- `/usr/local/bin/bh-guest` exists → inside the sandbox.
- No `bh-guest`, but `bh` exists → host.
- Neither → this skill does not apply.

Inside, run `bh-guest status` first.
It shows whether init.sh finished, the GitHub token's scope and expiry, the names of injected variables, and whether the Docker socket is mounted.
The environment's name is `hostname`.

## Inside: ground rules

- User is `developer`. No sudo. `apt-get install` fails; don't try.
- The image has git, gh, curl, wget, rsync, zsh, ssh and Nix.
- It also has `rg`, `fd`, `jq`, `xxd`, `less`, `tree`, `file`, `unzip`, `zip`, `bzip2`, `zstd`, `python3` (no pip), `make`, `patch`, `ss`, `nc`, `nano` and `vi`.
- It has no C compiler, no `tmux` and no `lsof`.
- If one of the listed tools is missing, the host's `bh` is older than this list. Tell the user: after updating `bh`, `bh restart <env>` builds the new image.
- `~/.zshenv` belongs to the image and puts Nix on PATH. Never let home-manager manage it (no `programs.zsh`).
- Interactive shell config goes in `~/.zshrc.local`.
- Command not found? Try `zsh -ic '…'`.
- `~/workspace` is deleted only by `bh destroy`.
- Home is deleted by `bh reset --home`.
- `/nix` is deleted by `bh reset`.
- `/nix` is also garbage-collected when the environment starts, if the last collection is over a week old. To collect now: `bh-guest gc`.
- A collection deletes every store path without a GC root. A devShell has none unless something makes one (nix-direnv does), so it downloads again.
- Everything else (`/tmp`, `/etc`, `/usr/local`) is lost on restart.
- Traffic to private ranges (10/8, 172.16/12, 192.168/16, 169.254/16) is dropped. Neither the host nor the LAN is reachable.
- No Docker. If `bh-guest status` reports a socket, it is the host's real daemon: touch only what you were asked to.

## Inside: where tools go

- Everyday tools → already in the image. Don't set up a package manager just to have them.
- Tools for one project → that repo's flake devShell. A C compiler or Rust goes there too.
- Node → Vite+.
- An everyday tool the image lacks, wanted in every project → `~/workspace/tooling` (home-manager). Create it only then, not up front.
- Anything needing root (apt) → the host's `dev.Dockerfile`. Ask the user.

No `nix profile install`: a reset wipes it and nothing records what was there.

### ~/workspace/tooling

It lives in workspace because no reset deletes that.

- Standalone home-manager, as a flake. Configuration name: `developer`.
- Inputs: stable nixpkgs and home-manager, nothing else.
- A git repo. Commit `flake.lock` too.
- Apply with `apply.sh`, which runs `nix run <tooling>#home-manager -- switch --flake <tooling>#developer`.
- For that, the flake exposes home-manager under `packages`. The same command then works on an empty nix store.
- Some shells have no `USER`; `apply.sh` sets it from `id -un`.
- Before creating it, look for `~/workspace/*/home.nix`. If a config exists elsewhere, don't make a second one.
- Put in only what the image lacks, when it is needed.

After `bh reset`, home keeps dangling links. `apply.sh` restores them; on a collision use `-b bak`.

Calling `apply.sh` from the host's `init.sh` restores the tools automatically after a reset.
Write it so a failure does not abort boot: if init.sh fails, sshd never starts and nobody can get in to fix it.
The user edits init.sh.

### git name and email

- If `git config --global user.email` is already set, keep it.
- Set them with `git config --global`. If home-manager manages git (`~/.config/git/config` is a link into `/nix`), change it there instead.
- `noreply` means `<ID>+<username>@users.noreply.github.com`.
- Get the ID with `gh api users/<username> --jq .id`.
- If `owner:` in `bh-guest status` differs from the username setting, ask which identity to commit as.
- If undecided, ask. Never invent one.

### Worth adding

- tmux, delta, uv, nixfmt.
- direnv with nix-direnv. Put the hook in `~/.zshrc.local`.
- docker-client, only where the socket is mounted.

### Vite+

- Tell the user before installing.
- `curl -fsSL https://vite.plus | VP_NODE_MANAGER=yes bash`. Without the variable it stops at a prompt.
- It installs into home: survives `bh reset`, gone after `--home`.
- `vp` or `node` not found? `zsh -ic 'vp …'`.
- Don't install npm or pnpm separately.

## Inside: ask the host

`bh` cannot run from inside.
Don't look for a workaround; give the user the exact command to run on the host.

- Open the dev server in the user's browser: `bh forward run <env> 3000`. No `--host 0.0.0.0` needed.
- Reach a host service from inside: `bh forward run <env> host:8000`.
- GitHub token: `bh token set <env> github <read|push|contribute>`.
- Expired token: `bh token refresh <env>`.
- Environment variable: `bh var set <env> NAME value`. Secret: `bh secret set <env> NAME`.
- apt package: edit `dev.Dockerfile` (under `bh path <env>`), then `bh restart <env> --rebuild`.
- Rebuild the nix store: `bh reset <env>`. To only free space, `bh-guest gc` from inside is enough (`bh gc <env>` is the same from the host).

Injected variables and tokens take effect in new shells.

## Inside: credentials

- git (HTTPS) and gh work with the injected token as is.
- No `gh auth login`. No `credential.helper store`.
- Use HTTPS remotes. `git@github.com:` does not work with the token.
- 403 / 404 means token scope or expiry.
- Never print token or secret values. Check presence with `${NAME:+set}`.

When asking for a `host:` forward, a wider token scope, or the Docker socket, say that it opens to all code inside.

## Host

- `bh help <command>` is authoritative.
- Bare `bh` is full-screen. Don't launch it.
- Do inside work inside: `bh ssh <env> '<command>'`, or have the user open it with `bh open <env> --in claude`.
- The user runs `bh secret set` and `bh token set` in their own terminal. Never put values in arguments or files.
- `bh reset`, `bh rollback`, `bh archive` and `bh destroy` delete data. Never add `--yes` or `--no-snapshot` on your own.
- When proposing one, say what is deleted and what stays.
- `bh down` and `bh restart` cut SSH sessions. Check first.
