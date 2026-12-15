# agy-byom (npm installer)

Installs [agy-byom](https://github.com/minhdevtry/agy-byom), the local BYOM/BYOK gateway for Google Antigravity, without a Go toolchain and without `curl | bash` or `irm | iex`.

```bash
npx -y agy-byom@latest install
```

What it does:

1. Downloads the release binary for your platform from the matching [GitHub release](https://github.com/minhdevtry/agy-byom/releases).
2. Verifies its SHA-256 against the release's `SHA256SUMS.txt`. A missing or mismatching checksum aborts the install (override only with `AGY_BYOM_SKIP_CHECKSUM=1`, not recommended).
3. Installs it to `~/.local/bin` (`%LOCALAPPDATA%\agy-byom\bin` on Windows), the same place as `get.sh` and `get.ps1`.
4. Runs `agy-byom install --sync`, `agy-byom install-plugin`, `agy-byom fix` and `agy-byom doctor`: background service, Antigravity integration, BYOM Studio plugin, then a check that repairs what is safe to repair.

Then open Antigravity and run `agy-byom verify` to check that your models show up. Running the same command again updates agy-byom and keeps your config. If something cannot be repaired automatically, `agy-byom report` prepares a redacted report you can send (nothing is sent automatically).

| Option / variable | Effect |
| --- | --- |
| `--binary-only` | Only download and verify the binary; skip the service, integration and plugin setup |
| `AGY_BYOM_VERSION=vX.Y.Z` | Install a specific release (default: the release matching this package version) |
| `AGY_BYOM_BIN_DIR=<dir>` | Install directory |
| `AGY_BYOM_SKIP_CHECKSUM=1` | Skip SHA-256 verification (not recommended) |

The package has no dependencies and no `postinstall` script; everything happens when you run the command. Any command other than `install` runs the installed binary, so `npx agy-byom doctor` also works.

Requires Node.js 18 or newer. Windows arm64 has no published build yet.

License: MIT.
