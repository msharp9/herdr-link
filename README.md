# herdr-link

Link your computers' herdr-cores over Tailscale, without SSH keys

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

### Linting

Run every hook against the whole repo:
```bash
uvx prek run --all-files
```
