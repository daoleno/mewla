# Daemon builds and boot service internals

Maintainer notes for source builds, release binaries, staging, the installer
trust boundary and `mewla boot`. The user guide is [Install](../install-daemon.md).

## Installer selection and trust boundary

On every fresh bootstrap run without `MEWLA_VERSION`, the installer follows GitHub's `releases/latest` redirect: the newest published release that is not a prerelease (betas and a held stable release are skipped). The default follows that without an embedded version that needs routine README or script updates. `MEWLA_VERSION` is optional pinning only.

### Install location and PATH

With no `MEWLA_INSTALL_DIR`, the installer preserves a safe existing user-owned Mewla location. Otherwise, it selects an existing writable user-owned `bin` directory on `PATH` only when there is exactly one unambiguous choice; the fallback is `~/.local/bin`. It refuses root/system directories and refuses to run as root.

When the fallback is not already on `PATH`, the installer can append one marked, idempotent entry to `.zshrc`, `.bashrc`, or `.config/fish/config.fish`, according to `SHELL`. It will not edit a symlinked or foreign-owned profile. A piped installer cannot modify its parent shell, so the final output prints the exact `export PATH=...` or `fish_add_path ...` command to run immediately and the full installed path to use in the meantime. Set `MEWLA_NO_PATH_UPDATE=1` to suppress all profile changes; the immediate command is still printed.

### Bootstrap trust boundary

The first `install.sh`, release archive, and `SHA256SUMS` arrive over GitHub HTTPS. The checksum detects a damaged or mismatched archive, but because the checksum is delivered through the same HTTPS trust boundary, the bootstrap does **not** claim Ed25519 authentication. Review the repository-root [`install.sh`](../../install.sh), pin its commit in the raw URL if your policy requires reviewed immutable bootstrap code, or use the manual path below.

As optional transport hardening on curl versions that support these flags, require HTTPS for the initial script request:

```sh
curl --proto '=https' --proto-redir '=https' -fsSL https://raw.githubusercontent.com/daoleno/mewla/main/install.sh | sh
```

## Build from source

Startup prints the listening address, available private-network addresses, and one pairing command. Saved model routes are reclaimed when the session host confirms their Sessions are absent. Live or unobservable sessions retain their routes; a model-settings warning for a retained route does not mean the HTTP server failed to start.

Source builds require the Go toolchain declared in `daemon/go.mod`:

```bash
git clone https://github.com/daoleno/mewla.git
cd mewla
bun run daemon:build
./bin/mewla --help
./bin/mewla doctor
```

`bun run daemon:build` and `cd daemon && go run ./cmd/mewla-dev` build with
`CGO_ENABLED=0`. The development watcher rebuilds Go source changes and restarts
the daemon in place (control request `daemon_upgrade`, as `mewla restart` does):
the same process lets every Worker's model reply finish, then execs the new
binary with the model relay's listening sockets still open
(`daemon/listenhandoff`), so a reload cuts no Worker's stream and refuses no
request. Only a daemon that cannot restart itself is stopped (SIGINT, killed
after 20 s) and started again. A `client/` change alone does not restart the
daemon at all (see [Web UI](web-ui.md)). No display libraries are required.

`mewla-dev` also serves the daemon's profiler on a free loopback port (printed as `Dev     Profiler http://127.0.0.1:<port>/debug/pprof/` when it starts, the same after every restart); `go tool pprof "http://127.0.0.1:<port>/debug/pprof/profile?seconds=10"` answers where CPU goes. Set `MEWLA_PPROF_ADDR` (empty turns it off) to choose another address; release daemons never serve it unless that variable is set.

The daemon collects its heap when it has grown by half of what is live (`daemonGCPercent`; Go's default is to let it double). A `GOGC` in its environment wins. Its memory is therefore about one and a half times what `go tool pprof http://127.0.0.1:<port>/debug/pprof/heap` shows in use.

While `daemon/ghostty-libs` exists (made by `scripts/build-libghostty-desktop.sh`),
`mewla-dev` builds with `CGO_ENABLED=1 -tags ghosttyvt` instead, so the session
host, a Labs feature, has its terminal engine; that needs a C compiler. If the
tagged build fails, it builds once more without the tag and the daemon keeps
running without the engine; it prints one line, and the full output goes to
`<binary>-tagged-build.log`. The runner rebuilds only `cmd/mewla`: after its
own source changes, restart `go run ./cmd/mewla-dev`.

Product version for banners and release staging comes from `client/ui/nsh.json` (`version`, read by `scripts/lib/release_identity.py`). The daemon default is `daemon/cmd/mewla/version.go` and can be overridden at link time (`-X main.Version=…`).

## Release binaries (Linux and Apple Silicon macOS)

`scripts/build-daemon-linux.sh` builds the Linux amd64, Linux arm64 and Darwin
arm64 release binaries with `-trimpath`, `-buildvcs=false` and stripped ldflags.
Every release binary carries the session host's terminal engine: build tags
`ghosttyvt,netgo,osusergo`, `CGO_ENABLED=1`, and libghostty-vt linked
statically from `scripts/build-libghostty-desktop.sh` (signed, pinned release,
pinned Zig; cached in `~/.cache/mewla/ghostty-desktop`). `netgo` and `osusergo`
keep DNS and user lookups on the same pure-Go code as the earlier
`CGO_ENABLED=0` releases.

- **Linux** binaries are linked fully static against musl with the pinned
  Zig's `zig cc` (library targets `linux_amd64_musl`, `linux_arm64_musl`), so
  they run on any distribution, glibc or musl. Both build on any Linux host.
- **Windows** (`mewla-windows-amd64.exe`) is linked statically against MinGW with the same `zig cc` (library target `windows_amd64`, Zig's `ghostty-vt-static.lib` kept as `libghostty-vt.a`); it needs only Windows' own DLLs and the Universal CRT that ships with Windows 10 and later. It builds on any Linux host and is packaged as `mewla-windows-amd64.zip`.
- **macOS** links with Apple's clang and so builds only on a Mac (minimum
  macOS 12.0, the same floor as before). The release workflow builds it on a
  `macos-latest` runner (GitHub's macOS 26 image, checked).

```bash
./scripts/build-daemon-linux.sh                           # Linux: linux-amd64, linux-arm64, windows-amd64
./scripts/build-daemon-linux.sh --targets darwin-arm64    # on a Mac
./scripts/build-daemon-linux.sh --engine off              # every target, CGO_ENABLED=0, no session host
./scripts/build-daemon-linux.sh --web-ui prebuilt         # embed the daemon/webui/dist build-web-ui.sh staged
# → dist-download/staging/bin/mewla-<os>-<arch>
```

The release workflow builds each target's engine and the web UI once, side by
side on their own runners, and hands them to one daemon build per target:
`MEWLA_GHOSTTY_DESKTOP_CACHE` points at the engine (used as it is when its
manifest matches the lock), and `--web-ui prebuilt` embeds the web UI.

The release workflow runs every binary on its own platform before staging it
(`daemon/releasesmoke`): `mewla version`, the session host with the engine, a
shell and `vi` in host Sessions, `mewla attach` in a real terminal, and the
daemon's `/health`. Run it by hand on any built binary:

```bash
cd daemon && MEWLA_RELEASE_SMOKE_BINARY=../dist-download/staging/bin/mewla-linux-amd64 \
  MEWLA_RELEASE_SMOKE_VERSION=0.3.0 go test -count=1 -v ./releasesmoke/
```

Full local stage (clean directory each run; **no** GitHub Release). It needs
all four binaries, so on Linux build `mewla-darwin-arm64` on a Mac first and
pass `--skip-build`:

```bash
./scripts/stage-release.sh
# → dist-download/vVERSION/
#    mewla-linux-amd64.tar.gz
#    mewla-linux-arm64.tar.gz
#    mewla-darwin-arm64.tar.gz
#    SHA256SUMS  release-manifest.json  release-manifest.json.sig
```

Each archive contains the `mewla` binary plus `LICENSE`, `NOTICE`, and `TRADEMARKS.md`. The command prints the exact stage path; tracked release notes remain on the GitHub Release page instead of becoming duplicate download assets.

Release staging requires the Ed25519 manifest key through `MEWLA_UPDATE_SIGNING_KEY` (a local PEM path) or `MEWLA_UPDATE_SIGNING_KEY_BASE64` (CI). The committed public key is the trust root embedded in the daemon; private key material is never stored in Git.

Verify identity sources and stage checksums:

```bash
./scripts/verify-release-identity.sh
VERSION="$(python3 scripts/lib/release_identity.py version)"
./scripts/verify-release-identity.sh --stage "dist-download/v$VERSION"
(cd "dist-download/v$VERSION" && sha256sum -c SHA256SUMS)

## Runtime equivalence

`mewla` is the whole runtime. Running it in a persistent shell
and running it under systemd are equivalent deployment choices: the same ELF,
the same arguments, the same `-state-dir`, identity, port and authority. The
development command `mewla-dev` exists only to rebuild and restart that same
runtime while you edit source; it is not a different daemon and adds no
separate trust, enrollment, scope or state database. A build failure leaves the
last healthy daemon running.

## `mewla boot` contract

The unit carries the explicit runtime contract: an absolute `ExecStart` with
`-state-dir` and `-addr` (or `-lan`), `WorkingDirectory`, and the non-secret
`HOME`/`PATH` environment. Relative paths and `~` are resolved at install time
against the invoking directory, so a relative `-state-dir` never becomes a
second state, identity or loopback bind. Pointing `-binary` at `mewla-dev`
requires `-work-dir` (by default the current directory) to be the source
module root because the DEV runner rebuilds there.

Install validates the contract before writing anything: it refuses to run as
root, refuses a binary or working directory this user cannot execute, refuses a
foreign `mewla.service`, and refuses when the state directory is already locked
by a process outside the installed unit's own systemd cgroup, or when the
listen address is unavailable. It never kills those processes; stop them
first. After `enable --now` (or `restart` for a changed contract) it verifies
that the unit is active, its main process is the installed binary, a process
inside the unit's own cgroup holds the installed state's lifecycle lock, and
`/health` on the installed address serves the installed state's `daemon_id`.
Only then does it report success. Re-running `install` with the same contract
leaves a healthy daemon running; any changed runtime context (binary, state,
address, working directory, `HOME`/`PATH`) updates the unit and restarts it
explicitly.

The unit is enabled into `default.target` without `After=default.target`: a
target already orders itself after the units it wants, so that line would form
an ordering cycle at boot and drop the implicit ordering. Ownership is bound
to the unit, not to a same-binary guess: an active unit that owns a different
state does not satisfy the cgroup-lock and identity checks above.
`KillMode=process` is intentional: the session host the daemon starts, and
every Session in it, outlive the daemon, so stopping or restarting
`mewla.service` terminates only the daemon; the session host, its Sessions and
the pairing/state files are outside the unit's lifecycle.

Known dependency: the DEV runner (`mewla-dev`) binds its daemon child to the
watcher lifetime on Linux (`PR_SET_PDEATHSIG`), so an abrupt watcher death
stops the child and releases the state lock. Even with that binding, `mewla boot
install` and `uninstall` treat a process inside the unit cgroup that still
holds the state lock as an own leftover and refuse or retain the configuration
instead of deleting it; real guest acceptance of the DEV crash path is still
owned by the runtime worker.

Lingering starts the unit before an interactive login (`mewla boot install`
reports `sudo loginctl enable-linger <user>` when it cannot enable it itself).
`mewla boot status` always reads the installed unit configuration rather than the
invocation defaults, shows the installed binary hash, and attributes `/health`
to the installed state identity. `mewla boot uninstall` requires readable
installed metadata, stops the unit, confirms it is no longer active and that
no process inside (or unattributable to) the unit still holds the state lock,
then disables and removes only its own unit and metadata; on any metadata,
stop, disable or ownership failure — including a still-held lifecycle lock
whose holder cannot be attributed — it retains the unit and configuration for
a retry and never deletes a running owner. Daemon state and pairing are never
touched.

## Docker (advanced)

See `daemon/Dockerfile`. Prefer the host binary so agents and their CLIs share your own environment. Build from the repository root:

```bash
docker build -f daemon/Dockerfile -t mewla .
```

The image's daemon carries the session host's terminal engine, built and linked statically the same way as the Linux release binaries (`zig cc`, musl, `ghosttyvt`), so Sessions run in the container. `daemon/Dockerfile.dockerignore` keeps the build context to `daemon/`, `scripts/`, `native/terminal-vt/` and the few client files the engine's library build checks (`verify-libghostty.sh --contract`). The image never updates itself; rebuild it. Container use requires mounting state, publishing or proxying port 9876, and installing or mounting the agent CLIs yourself.
