---
title: Installation
description: Install on macOS, Linux, or Windows with Homebrew, Go, GitHub releases, or Docker.
---
For a native installation, make sure `git --version` works in the same shell as Rustydocs. The container image includes Git.

Use Git 2.38 or later. An older Git still works, but it ignores the setting that keeps Rustydocs from adopting configuration found in the content it scans.

## Homebrew

On macOS or Linux, install from the shared NoemaForge tap.

```bash
brew install noemaforge/tap/rustydocs
rustydocs --version
```

To update, run `brew update` followed by `brew upgrade noemaforge/tap/rustydocs`.

## Release binaries

Download the archive for your operating system and CPU from [GitHub Releases](https://github.com/noemaforge/rustydocs/releases/latest), along with `checksums.txt`.

| Platform | Archive platform | Architecture |
| --- | --- | --- |
| macOS | `darwin` | `arm64` for Apple silicon, `amd64` for Intel |
| Linux | `linux` | `arm64` or `amd64` |
| Windows | `windows` | `arm64` or `amd64` |

Compare the archive's SHA-256 digest with its entry in `checksums.txt` before extracting it. On macOS use `shasum -a 256`, on Linux use `sha256sum`, and on Windows use `Get-FileHash` in PowerShell.

For example, on Windows x64 with the v0.11.0 archive in the current directory, run the following commands after verifying the checksum.

```powershell
Expand-Archive .\rustydocs_0.11.0_windows_amd64.zip -DestinationPath .\rustydocs-bin
.\rustydocs-bin\rustydocs.exe --version
```

Put the extracted `rustydocs` or `rustydocs.exe` in a directory on your `PATH`.

## Go

```bash
go install github.com/noemaforge/rustydocs/cmd/rustydocs@latest
```

Add `GOBIN` to your `PATH`, or use the `bin` directory under `go env GOPATH` if `GOBIN` is empty. For reproducible installs, replace `@latest` with a tag such as `@v0.11.0`.

## Docker

The [container](https://github.com/noemaforge/rustydocs/pkgs/container/rustydocs) supports Linux AMD64 and ARM64. Run from the repository root in a POSIX shell.

```bash
mkdir -p reports
docker run --rm \
  --user "$(id -u):$(id -g)" \
  -v "$PWD:/src:ro" \
  -v "$PWD/reports:/reports" \
  ghcr.io/noemaforge/rustydocs:v0.11.0 \
  --content-dir /src/docs --output-dir /reports
```

The read-only mount includes `.git`. The second mount lets the process write reports as your user. For linked worktrees or submodules, the Git storage referenced by the checkout must also be accessible inside the container.

## Upgrading from v0.7.1

Use the NoemaForge module and container paths above. GitHub redirects older repository links, but the old container's `latest` tag no longer gets updates.
