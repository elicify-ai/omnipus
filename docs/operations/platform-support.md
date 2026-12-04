# Platform support

Omnipus is a single static Go binary. Most Go cross-compile targets will build, but only a subset is exercised in CI and shipped as a signed release artifact. This page tracks what is covered by the v0.1 release matrix, what is planned but deferred, and what to do if you need an unlisted platform.

Omnipus supports three operating systems: **Linux, macOS, and Windows**. What "supported" means differs per platform, and the differences are stated below rather than averaged away. The BSD family (FreeBSD, OpenBSD, NetBSD) is **not supported**: no CI leg builds it, no release artifact ships for it, and nothing is tested there. A binary you cross-compile for a BSD target yourself is untested and unsupported.

The minimum supported Go toolchain is `go 1.27.4` (`go.mod:3`). All listed platforms build with `CGO_ENABLED=0` and the standard release build tags `goolm,stdjson`.

## Officially supported in v0.1 (CI-tested)

The `cross-platform.yml` workflow is a required PR gate and runs on every push to `main`. It builds, tests, and smoke-boots the binary on three runner targets:

| OS | Architecture | Runner | Sandbox |
|---|---|---|---|
| Linux | amd64 (`x86_64`) | `ubuntu-latest` | Full Landlock + seccomp on kernel 5.13+. Landlock ABI is detected at boot; ABI v4 enables kernel-level `NET_BIND_TCP` and `NET_CONNECT_TCP` rules (kernel 6.7+). |
| Linux | arm64 (`aarch64`) | `ubuntu-24.04-arm` | Same as amd64. The `seccomp_linux_arm64.go` BPF emitter is exercised here. |
| macOS | arm64 (Apple Silicon) | `macos-latest` | Seatbelt confines every process Omnipus starts; the gateway process itself is not confined. Application-level checks apply to the gateway, and to children too only when `sandbox-exec` is missing or disabled. |

Source of truth: `.github/workflows/cross-platform.yml:24-34`. Each job runs `go build`, `go test -short`, and a smoke boot of `omnipus start` that hits `/health`. Release archives are produced by `.goreleaser.yaml` for these three targets and for macOS Intel (see below).

## Release downloads and document-preview components

Each release publishes:

| Download | Platforms |
|---|---|
| `omnipus_<Os>_<arch>.tar.gz` — the binary, plus the bundled Chrome-for-Testing in `chromium/` | `Linux_x86_64`, `Linux_arm64` (no bundled Chrome; the browser tools fall back to their managed Chrome download), `Darwin_arm64`, `Darwin_x86_64` |
| `omnipus_x86_64.deb` / `.rpm`, `omnipus_aarch64.deb` / `.rpm` — binary, bundled Chrome (x86_64 only) and both document-preview components | Linux x86_64 and ARM64 |
| `office_<os>_<arch>.tar.gz` — official LibreOffice 26.8 build with its packaged manifest | `linux_amd64`, `linux_arm64`, `darwin_arm64`, `darwin_amd64` |
| `pdfium_<os>_<arch>.tar.gz` — the PDF page renderer | the same four |
| `pdfium_windows_amd64.zip` — the PDF page renderer for Windows, to unpack and register with `omnipus pdf-renderer register <folder>` | Windows x86_64 |
| Docker image `ghcr.io/elicify-ai/omnipus` — binary and both document-preview components | linux/amd64, linux/arm64 |
| `checksums.txt` — a SHA256 entry for every file above | — |

The one-line installer fetches the binary archive and, unless told otherwise with `--without-office` or `--without-pdf-renderer`, both components for the machine it runs on, and checks each against `checksums.txt` before installing. Windows has no LibreOffice download: on Windows you install LibreOffice 26.8 yourself and register it with `omnipus office register <folder>`. See [getting-started](../getting-started.md) and [documents](../documents.md).

## Test-only candidate binaries

A candidate binary is published by a successful **build** GitHub Actions run as
an artifact named `candidate-binaries-<built-commit-sha>-<run-id>-<run-attempt>`,
retained for seven days. That build runs in exactly two situations: a pull
request targets `release/v0.1.1` or `main` — in practice, a train or
standalone-candidate PR — or a push lands on `release/v0.1.1` or `main`. A push
to an ordinary work branch publishes nothing; candidates exist only where a
change is being integrated for release or has landed. These are **test-only
binaries**, not signed release packages, installers, or evidence that a platform
has passed runtime acceptance tests. This does not change the release matrix
above.

| Candidate filename | Platform | Release status |
|---|---|---|
| `omnipus-linux-amd64` | Linux x86_64 | Candidate; release platform unchanged |
| `omnipus-linux-arm64` | Linux arm64 | Candidate; release platform unchanged |
| `omnipus-darwin-arm64` | macOS Apple Silicon | Candidate; release platform unchanged |
| `omnipus-darwin-amd64` | macOS Intel | Test-only; not currently released |
| `omnipus-windows-amd64.exe` | Windows x86_64 | Test-only; not currently released |

The artifact contains exactly these five binaries and `manifest.json`, with no
configuration, home directories, credentials, source files, dependencies, or
build logs. Publication fails if any binary is missing, empty, nonregular,
symlinked, older than the current build, or accompanied by an unlisted entry.
A failed build or validation step does not publish an artifact.

The JSON manifest records `built_commit_sha` from the actual checkout, the
`goolm,stdjson` build tags, `CGO_ENABLED=0`, each platform, byte size and SHA256
checksum, and the artifact's creation time and GitHub run context. For a pull
request, `creation_context.pull_request_head_sha` records the submitted head
separately; `checkout_differs_from_pull_request_head` tells you whether it
matches the built checkout. A default pull-request checkout can build GitHub's
synthetic merge commit instead of the submitted head. Do not treat the head
SHA or `creation_context.event_commit_sha` as the built commit without checking
`built_commit_sha`.

Open the successful **build** run on GitHub's Actions page and select its named
candidate artifact. GitHub requires you to be logged in to use the artifact
link, and the artifact expires after seven days. Check the downloaded binaries
against the manifest's SHA256 checksums before use. GitHub's zipped artifact
transfer does not preserve executable permissions; restore the executable bit
on Linux/macOS binaries before running them. Windows keeps the explicit `.exe`
filename. No release or installer is created by downloading a candidate.

## Planned but not in v0.1

Each of these targets is deferred from v0.1; the linked tracking issue (where one exists) captures the work required to add it to CI and to the release matrix.

### macOS amd64 (Intel)

Intel Macs are now a release and installer target: `.goreleaser.yaml` builds `omnipus_Darwin_x86_64.tar.gz`, the installer accepts Intel Macs, and the release carries `office_darwin_amd64.tar.gz` and `pdfium_darwin_amd64.tar.gz`. The release pipeline builds and starts both components on a `macos-15-intel` runner before publishing them. What is still missing is the `cross-platform.yml` leg: the Go tests and the smoke boot do not run on an Intel Mac in CI. The sandbox behaves as on arm64: Seatbelt confines spawned children, and the gateway process itself is not confined.

### Windows amd64

Tracked as [#113](https://github.com/elicify-ai/omnipus/issues/113). Roughly 15 unit tests assume POSIX semantics (file mode bits, advisory `flock`, fork-time signals), so the full suite does not run on Windows yet. CI does cover Windows in three ways today: the `windows-compile` job cross-compiles the production code for `windows/amd64` on every PR, the `windows-daemon-tests` job runs the daemon package's tests on a real Windows runner, and the `windows-tools-tests` job runs the file-tool path tests for Windows path forms (drive letters such as `C:\`, forward-slash drive paths, network `\\server\share` paths, backslash-relative paths and a drive root) on a real Windows runner. That last job runs only those eight path tests, not the rest of the tools package.

There is no kernel sandbox on Windows: `selectBackendPlatform` returns the application-level fallback everywhere Windows runs. Job Objects are used, but only to cap a child's memory and to kill children when the gateway dies — not for confinement. A real confinement design exists (a low-integrity token plus deny rules on secrets, no admin rights needed) and is deliberately deferred; #113 tracks Windows test coverage, not the sandbox backend.

Windows also has no available-memory reader. Agent concurrency therefore stays at its unmeasurable-host floor unless you set `performance.max_parallel_agents` explicitly, and the browser pool permits one browser for the whole host. No amount of physical RAM raises those automatic floors. Windows support is degraded and unsupported for these memory-governed features.

When Omnipus itself runs on Windows, an agent's preview of an Office file (`.docx`, `.xlsx` or `.pptx`) is text only in this version: it shows the extracted text, when text can be extracted, and no page pictures. The agent sees the sentence "Office page pictures are not available on Windows in this version; the text is shown" (the preview record carries the reason `browser_missing`). The cause is that the built-in Chrome launcher cannot start on Windows yet, because it uses a way of connecting to Chrome that Windows does not support. The Library's Office viewers run in the person's own browser and are not affected, and PDF previews are not part of this change.

The boot counter in the data directory (`boot_epoch.json`) is flushed and then renamed with write-through. Windows cannot flush a directory without privileges Omnipus does not ask for, so a power cut can still lose that rename. The gateway logs this once at startup. Two copies of Omnipus started at the same moment on one data directory can also pick the same boot number, because Windows does not provide the file lock used on Linux and macOS. That shared-number case is accepted; other recovery guarantees are not relaxed with it.

This differs from Linux with an unreadable `/proc/meminfo`, such as a gVisor, distroless, or hardened-seccomp deployment. That remains a supported deployment, but Omnipus cannot measure its available memory and therefore applies the same conservative floors. Restore a readable procfs or set the agent limit explicitly when the deployment can support more concurrency.

### Linux riscv64, loong64, armv7, mipsle

Go has cross-compile targets but there are no GitHub Actions runners and no smoke tests. Build with `GOOS=linux GOARCH=<arch> go build -tags goolm,stdjson ./cmd/omnipus`. The seccomp BPF emitter (`pkg/sandbox/seccomp_linux.go::assembleBPFMode`) carries per-arch constants for six architectures — amd64, arm64, arm, mipsle, riscv64 and loong64, one `seccomp_linux_<arch>.go` file each — and arms on all of them; only amd64 and arm64 are exercised by CI, so on these targets the kernel sandbox compiles in and arms but has never been smoke-tested.

## Building for an unsupported platform

For any target Go supports, the standard build steps work:

```bash
npm run build
rm -rf pkg/gateway/spa/assets && cp -r dist/spa/* pkg/gateway/spa/
CGO_ENABLED=0 GOOS=<os> GOARCH=<arch> go build -tags goolm,stdjson -o omnipus-<os>-<arch> ./cmd/omnipus/
```

The kernel sandbox is Linux-only by construction (`//go:build linux` on `pkg/sandbox/sandbox_linux.go` and `pkg/sandbox/seccomp_linux.go`). On macOS, Seatbelt confines the processes Omnipus starts, but never the gateway itself. On Windows and every other GOOS there is no kernel confinement at all: `sandbox.SelectBackend()` returns the application-level `FallbackBackend`. The gateway will still boot, the SPA will still serve, and tool path-guard checks still apply in Go — but security guarantees are best-effort and the threat model documented in `docs/operations/sandbox-limitations.md` applies in full.

The BSD family (FreeBSD, OpenBSD, NetBSD) falls under this section: it is not a supported platform, nothing is built or tested there, and whatever a cross-compile produces is yours alone.

There is no plan to backport Landlock-equivalent enforcement to non-Linux platforms; the upstream LSM does not exist outside the Linux kernel. The deferred Windows confinement design is described above under "Windows amd64".

## Reporting platform-specific issues

For platform-specific bugs, file an issue on [github.com/elicify-ai/omnipus/issues](https://github.com/elicify-ai/omnipus/issues) with the following information.

**`omnipus doctor` output** — runs pre-flight configuration checks and exits non-zero if any warning is raised (`cmd/omnipus/internal/doctor/command.go:42-63`). Current checks cover DM-policy gaps, exec-egress configuration, and preview-port collisions.

**`/api/v1/security/sandbox-status` response** — run `curl -s http://localhost:5000/api/v1/security/sandbox-status` (admin-authenticated) to confirm the active backend, kernel ABI, and which Landlock features the kernel reports as supported.

**`~/.omnipus/logs/gateway_panic.log`** — include this file's contents if the gateway exited silently on boot.

**Kernel/OS version** — run `uname -a` on Linux; `sw_vers` on macOS; `winver` on Windows.

If the issue reproduces on Linux amd64 or arm64 (the two officially-supported Linux targets), please flag that explicitly — those reproductions block release and get prioritised over the deferred-platform tracking issues.
