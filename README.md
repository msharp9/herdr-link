# herdr-link

Link your computers' [herdr](https://herdr.dev) cores over [Tailscale](https://tailscale.com), without
SSH keys. Every computer you sign in to Tailscale with can open and steer the agents running on the
others, from the herdr app or the herdr phone app.

Status: early. It works between macOS and Windows.

## How it works

`herdr-link serve` runs an SSH server on the computer's Tailscale address only. Before anything else,
it asks Tailscale who is calling and admits only your other devices: signed in as you, and not
tagged. There are no keys to copy and no passwords. The computer itself is refused, because Tailscale
can't tell its local accounts apart.

`herdr-link dial HOST COMMAND` runs a command on another of your computers through its link. herdr uses
it to reach that computer.

Anyone signed in to your Tailscale account on any device can run commands on every computer running
the link, as the user running it. Only use it on a tailnet where that's acceptable.

## Download

Each [release](https://github.com/msharp9/herdr-link/releases) has binaries for macOS, Windows and
Linux (amd64 and arm64), a `checksums.txt`, and a GitHub build attestation. To check that a binary
was built here from the tagged source:

```bash
gh attestation verify herdr-link-darwin-arm64 --repo msharp9/herdr-link
```

## Install

On each computer, with Tailscale signed in. No administrator rights are needed.

macOS (or Linux with a systemd user session):

```bash
curl -fsSL https://github.com/msharp9/herdr-link/releases/latest/download/install.sh | sh
```

Windows, in PowerShell:

```powershell
irm https://github.com/msharp9/herdr-link/releases/latest/download/install.ps1 | iex
```

The installer downloads herdr-link from the same release and checks it against `checksums.txt`,
installs [herdr-core](https://herdr.dev/core/) if it's missing, and runs `herdr-link serve` at login:
a LaunchAgent on macOS, a systemd user unit on Linux, a scheduled task on Windows. Running it again
updates herdr-link. The first time, macOS or Windows asks whether herdr-link may accept incoming
connections: allow it. The desktop app is separate: [herdr.dev/download](https://herdr.dev/download/).

| Setting | What it does |
|---|---|
| `HERDR_LINK_PORT` | The link's port (default 2222; 22 is refused) |
| `HERDR_LINK_NO_SERVICE=1` | Install only; don't run it at login |
| `HERDR_LINK_SKIP_CORE=1` | Don't install herdr-core |

Logs: `~/Library/Logs/herdr-link.log` on macOS, `~/.local/state/herdr-link/herdr-link.log` on
Linux, `%LOCALAPPDATA%\herdr-link\herdr-link.log` on Windows.

## Use

Every few minutes, each computer's link looks for your other computers on Tailscale that run the link
too, and adds them to herdr. Phones and tagged devices are skipped. It never changes or removes a
machine, and a computer it added that you then remove from herdr stays removed. To turn this off,
add `--no-discover` to `serve`.

To add a computer by hand instead, use the name Tailscale shows for it:

```bash
hc machine add --name pc --via "$HOME/.local/bin/herdr-link dial pc"
```

On Windows the path is `%LOCALAPPDATA%\Programs\herdr-link\herdr-link.exe`.

In the herdr phone app, add each computer by its Tailscale name, port 2222. Any username works.

### Windows Subsystem for Linux

Install Linux [herdr-core](https://herdr.dev/core/) in the distro. Keep Tailscale and
`herdr-link serve` on Windows. Discovery adds the Windows host and finds one running distro
with a core, such as `pc-ubuntu` on another computer or `ubuntu` on Windows. It keeps checking
for WSL every few minutes until it finds a distro or recognizes an existing WSL connection.
A distro installed later appears once it is running during a scan. After a WSL connection is
known, discovery stops checking that host for distros, including after a removal. Update the
discovering workstations to a release that includes WSL discovery.

To add a distro manually, the following example uses `pc` as the Windows Tailscale name
and assumes `herdr-link` is on the calling computer's PATH.

```bash
hc machine add --name pc-ubuntu --via 'herdr-link dial --wsl Ubuntu pc'
```

`--wsl` runs the command in the distro's Linux home and works with a Windows link running
v0.3.0. It needs `/bin/sh` and `base64` in the distro. Use a registered distro name beginning
with a letter or digit and containing only letters, digits, dots, underscores or hyphens.
The encoded command goes through the Windows command prompt, so keep commands under about 6 KB.
Input sent through stdin is separate from that limit.

On the Windows host itself, connect directly and specify the distro's home so WSL doesn't
inherit the Windows working directory.

```powershell
hc machine add --name ubuntu --via 'wsl.exe -d Ubuntu --cd ~ -e sh -c'
```

Choose a Linux path such as `/home/<user>` or `/home/<user>/projects/<repo>` when creating
a space. A space already saved with a path such as `/mnt/c/Users/<user>` continues to use it.

### Port

The link uses port 2222. To use another, set `--port N` or `HERDR_LINK_PORT` on `serve`, and the same
on `dial`. Port 22 is refused: it belongs to the computer's own SSH server.

## Contributing

### Setup Git Hooks (Optional)

All linting is done in CI, however, if you want to run it locally, you can use prek as documented below.

```bash
uvx prek install
```

### Issues

Issues are tracked with [beads](https://beads.gascity.com). In a fresh clone, pull them in and add beads' section to the same git hooks:

```bash
bd bootstrap
bd hooks install
```

Re-run `bd hooks install` after any `uvx prek install`: prek rewrites the hook and drops beads' section.

### Tests

```bash
go test -race ./...
```

CI fails if coverage drops below 95%; check it with `go test -cover ./...`.

### Linting

Install [golangci-lint](https://golangci-lint.run/welcome/install/), then:

```bash
go vet ./...
golangci-lint run
```

Run every git hook against the whole repo:
```bash
uvx prek run --all-files
```
