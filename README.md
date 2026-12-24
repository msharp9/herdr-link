# herdr-link

Link your computers' [herdr](https://herdr.dev) cores over [Tailscale](https://tailscale.com), without
SSH keys. Every computer you sign in to Tailscale with can open and steer the agents running on the
others, from the herdr app or the herdr phone app.

Status: early. It works between macOS and Windows; installers and automatic discovery are still to
come.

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

## Use

On each computer, with Tailscale signed in and [herdr-core](https://herdr.dev/core/) installed:

```bash
go build -o bin/ ./cmd/herdr-link
bin/herdr-link serve                      # leave it running
```

Then, on each computer, add the others to herdr. Use the name Tailscale shows for the computer:

```bash
hc machine add --name pc --via "/path/to/herdr-link dial pc"
```

In the herdr phone app, add each computer by its Tailscale name, port 2222. Any username works.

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
