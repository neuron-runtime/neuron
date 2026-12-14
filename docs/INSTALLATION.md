# Installation

**One product, one binary.** The `neuron` CLI and the `nore` runtime ship together in a single archive. You install `neuron`, and the CLI locates and starts the bundled runtime for you — there is nothing else to install, start, or maintain.

There is no daemon to install and no service to manage. The CLI runs the Neuron runtime as needed: it starts a project runtime bound to loopback TCP, and later commands find it again through the project's runtime discovery record under `<project>/.neuron/runtime/`.

---

## Supported platforms

Release archives are published for the following platforms:

| Platform | Architectures |
| --- | --- |
| Linux | `amd64`, `arm64` |
| macOS | `amd64`, `arm64` |
| Windows | `amd64` |

Each archive contains both the `neuron` CLI and the `nore` runtime. On every platform the product is used the same way: you invoke `neuron`, and the CLI runs the runtime.

---

## Option 1 — Install an official release

### 1. Download the archive

Go to the [releases page](https://github.com/neuron-runtime/neuron/releases) and download the archive for your operating system and architecture:

```text
neuron-0.1.0-linux-amd64.tar.gz
neuron-0.1.0-linux-arm64.tar.gz
neuron-0.1.0-darwin-amd64.tar.gz
neuron-0.1.0-darwin-arm64.tar.gz
neuron-0.1.0-windows-amd64.zip
```

Every release also publishes `SHA256SUMS`, the expected cryptographic digests for every archive.

> [!IMPORTANT]
> Verify the archive checksum **before extracting**. See [Verifying the installation](#verifying-the-installation).

Prefer the latest release to keep up to date.

### 2. Extract the archive

The archive contains a single folder, `neuron/`, holding the product binaries.

**Linux / macOS (terminal):**

```bash
tar -xzf neuron-0.1.0-linux-amd64.tar.gz
```

**Windows (PowerShell):**

```powershell
Expand-Archive .\neuron-0.1.0-windows-amd64.zip -DestinationPath .
```

### 3. Put `neuron` on your PATH

Inside the `neuron/` folder you will find the `neuron` executable. Move or link it somewhere on your `PATH`:

```bash
sudo mv neuron/neuron /usr/local/bin/neuron
```

On Windows, add the extracted folder to your `PATH` environment variable, or move `neuron.exe` into a directory already on your `PATH`.

> [!TIP]
> Keep the `nore` binary next to `neuron` in the same directory. When the runtime is not found on the system `PATH`, the CLI falls back to a `nore` executable sitting beside itself — which is exactly the layout the release archive ships.

### 4. Verify

```bash
neuron version
```

That is the entire install. No daemon to configure, no service to start, no environment to initialize — the CLI starts the runtime on demand.

---

## Option 2 — Build from source

Building from source is only necessary when contributing, testing unreleased changes, or packaging a custom build.

### Prerequisites

- Go `1.26.5` or newer.
- Node.js — only needed for the TypeScript SDK, not required to build the CLI.

### Clone and build

```bash
git clone https://github.com/neuron-runtime/neuron.git
cd neuron
go build -o neuron ./application/cmd/neuron
```

`application` and `nore` are separate Go modules in a workspace; the command above builds the CLI from within the workspace. The CLI locates the runtime by falling back to a `nore` executable in its own directory, a `nore` build inside the source tree, or the system `PATH`; you can pin a specific runtime explicitly with `--nore-path <path>`.

Install the built binary wherever you keep executables:

```bash
sudo mv neuron /usr/local/bin/neuron
```

### Build the runtime separately

The CLI and the runtime are separate binaries. To build both for development:

```bash
go build -o neuron ./application/cmd/neuron
go build -o nore ./nore/cmd/nore
```

### Version stamping

Local builds report the development version (`dev`). Official releases stamp the release version into the binary:

```bash
go build -ldflags "-X github.com/neuron-runtime/neuron/shared/version.Version=v0.1.0" \
  -o neuron ./application/cmd/neuron
```

See [scripts/release.sh](../scripts/release.sh) for the release build.

---

## Verifying the installation

### Check the version

```bash
neuron version
# e.g. neuron 0.1.0
```

### Verify the archive checksum

Compare the SHA-256 digest you compute locally with the one published in `SHA256SUMS`.

**Linux / macOS:**

```bash
shasum -a 256 neuron-0.1.0-linux-amd64.tar.gz
```

**Windows (PowerShell):**

```powershell
Get-FileHash .\neuron-0.1.0-windows-amd64.zip -Algorithm SHA256
```

The digest shown must match the published value exactly.

### Smoke-test the full flow

The maintained end-to-end smoke test is the TypeScript [release-pipeline flagship](../examples/release_pipeline/README.md). From a repository checkout:

```bash
pnpm install --frozen-lockfile
pnpm --filter @neuronruntime/sdk build
pnpm --dir examples/release_pipeline typecheck
pnpm --dir examples/release_pipeline test
pnpm --dir examples/release_pipeline build:runtimes

cd examples/release_pipeline
neuron --nore-path /path/to/nore provider build
PATH="$PWD/node_modules/.bin:$PWD/../../node_modules/.bin:$PATH" neuron --nore-path /path/to/nore build
```

Start the project runtime in one terminal:

```bash
PATH="$PWD/node_modules/.bin:$PWD/../../node_modules/.bin:$PATH" neuron --nore-path /path/to/nore
```

In a second terminal, from `examples/release_pipeline`, run the default offline gate:

```bash
neuron run release-gate --format json
```

A successful run returns `approved: true`, the fixture release ID, three validation checks, an aggregate manifest digest, and workspace exit code 0. The optional `release-publish` Assembly returns a simulation dispatch acknowledgement; `upstream-status` performs a public GitHub REST request and requires network access.

These commands and outputs are exercised by CI. The full repository validation command is `./scripts/script.sh`; see [Getting Started](./GETTING_STARTED.md) for the complete walkthrough and the detached durability test.

---

## Uninstalling

Remove the binary from your PATH:

```bash
sudo rm /usr/local/bin/neuron
```

If you want to remove local state created by the CLI and the runtime (registered assemblies, instances, installed modules, and per-project runtime records), delete the Neuron directory under your home folder:

```bash
rm -r ~/.neuron
```

Also delete any project-local `.neuron/` directories in projects you no longer need.

> [!WARNING]
> Removing `~/.neuron` destroys installed modules, registered assemblies, and execution history. Do it only if you really want a clean slate.

---

## System requirements

- A 64-bit operating system from the [supported table](#supported-platforms).
- Disk space for the binaries (tens of megabytes) plus whatever space registered assemblies, installed modules, and execution records occupy under `~/.neuron`.
- On Linux, the executable bit must be set (true after extraction from a release archive).

External modules are hosted out-of-process by the runtime; executing them has the same system requirements as the module's own platform target.

---

## Notes for Linux users

Release archives are built for glibc-based Linux distributions (`amd64` and `arm64`). If you are on a minimal distribution, verify the runtime starts as part of the [smoke test](#smoke-test-the-full-flow).

---

## Troubleshooting

<details>
<summary><strong>`neuron: command not found`</strong></summary>

The binary is not on your `PATH`. Move it onto the `PATH` as in [step 3](#3-put-neuron-on-your-path), then log out and back in or reopen the terminal.

</details>

<details>
<summary><strong>`neuron version` prints nothing / errors</strong></summary>

The binary may be for a different platform, or the archive was extracted partially. Verify the checksum and that you are executing the matching platform build.

</details>

<details>
<summary><strong>Registration fails when the walkthrough references an external module</strong></summary>

External modules must be resolvable through a configured registry. The shipped examples use only built-in modules and need no registry. See [docs/MODULES.md](./MODULES.md) for configuring registries.

</details>

<details>
<summary><strong>The runtime cannot be found</strong></summary>

The CLI looks for the `nore` runtime binary beside itself, then in the source tree, then on the system `PATH`. If none is found it reports `nore runtime not found`. Keep `nore` next to `neuron` as the release archive ships it, or pass `--nore-path <path>` to point at the runtime binary explicitly.

</details>

---

## Releasing

> [!NOTE]
> This section is for maintainers of the Neuron repository. End users never run it.

Each distributable artifact has its own version line and its own tag prefix, so the layers move independently without overwriting each other's releases. Everything is published through **tag-driven GitHub Actions workflows**. Registry credentials live only in the GitHub `release` **environment** as secrets — never in this repository — and environment protection rules (required reviewers, wait timers) can gate every publish job.

| Artifact | Registry | Tag | Workflow | Credentials |
| --- | --- | --- | --- | --- |
| `neuron` CLI + Neuron runtime binaries | GitHub Releases | `v*` | `.github/workflows/release.yml` | `GITHUB_TOKEN` (built in) |
| `@neuronruntime/sdk` | npm | `sdk-v*` | `.github/workflows/publish-sdk.yml` | `NPM_TOKEN` secret (`release` environment) |
| `Neuron.Executor` | NuGet | `dotnet-v*` | `.github/workflows/publish-executor-dotnet.yml` | `NUGET_API_KEY` secret (`release` environment) |
| `shared` Go module | Go module proxy | `shared/v*` | `.github/workflows/publish-go-sdk.yml` | none (tags only) |
| `packages/executor-sdks/golang` | Go module proxy | `packages/executor-sdks/golang/v*` | `.github/workflows/publish-go-sdk.yml` | none (tags only) |

One-time GitHub setup shared by npm and NuGet: **Settings → Environments → New environment** named `release`, then add the environment secrets `NPM_TOKEN` and `NUGET_API_KEY` described below. Because the publish jobs declare `environment: release`, GitHub scopes the secrets to those jobs only; any protection rules on the environment gate the publish.

The binary release (`v*`) is handled by `release.yml` together with `scripts/release.sh`; its `gh release create` step runs with the built-in `GITHUB_TOKEN`. CI (`ci.yml`) validates Go, the TypeScript SDK, and the release build matrix on every branch push and pull request; release tags are excluded so each artifact's publish workflow owns its tag.

### npm — `@neuronruntime/sdk`

One-time setup: create an npm **automation or granular access token** with publish rights for the `@neuronruntime` scope ([npmjs.com → Access Tokens](https://www.npmjs.com/settings)), and store it as the `release`-environment secret `NPM_TOKEN`. The workflow publishes with `--provenance`, so every release also carries a signed GitHub-backed attestation (verify with `npm view @neuronruntime/sdk dist.attestations`); provenance needs `id-token: write`, which the workflow already grants.

> [!IMPORTANT]
> The `@neuronruntime` npm scope must be owned by an npm account you control before the first publish. Create or claim the scope, then set the token.

```bash
git tag sdk-v0.1.0
git push origin sdk-v0.1.0
```

The tag version replaces the version in `package.json` before publishing; the tag is the source of truth.

### NuGet — `Neuron.Executor`

One-time setup: create an **API key** on [nuget.org](https://www.nuget.org) scoped to the `Neuron.Executor` package with **Push** rights (https://www.nuget.org → API keys → Generate Key), and store it as the `release`-environment secret `NUGET_API_KEY`. Rotate the key before it expires; the workflow reads only that secret.

```bash
git tag dotnet-v0.1.0
git push origin dotnet-v0.1.0
```

The tag version is passed to `dotnet pack`/`dotnet build` as `-p:Version`.

### Go modules — `shared` and `packages/executor-sdks/golang`

Go modules have no upload step: a version is published by pushing a tag whose prefix matches the module path. There is one ordering constraint: consumers **ignore** a module's local `replace` directives, so the executor SDK — whose `go.mod` currently `replace`s `shared` with the local checkout — can only be published after `shared` is public and the replace has been removed. The `publish-go-sdk.yml` workflow enforces this: it fails the executor-SDK tag if the replace (or its placeholder version) is still present.

```bash
# 1. publish shared first
git tag shared/v0.1.0
git push origin shared/v0.1.0

# 2. merge the commit that removes the replace from
#    packages/executor-sdks/golang/go.mod and pins the published
#    github.com/neuron-runtime/neuron/shared version

# 3. then publish the executor SDK
git tag packages/executor-sdks/golang/v0.1.0
git push origin packages/executor-sdks/golang/v0.1.0
```

`publish-go-sdk.yml` validates the tagged module (gofmt, `go vet`, `go test`, `go build`) and verifies the tag prefix matches the module path, so a mistyped tag cannot silently declare a version.

### Version synchronization and verification

Each artifact carries its own version and is versioned independently — `@neuronruntime/sdk` from `packages/assembly-sdks/typescript/package.json`, `Neuron.Executor` from `packages/executor-sdks/dotnet/Directory.Build.props`, Go modules from the git tag itself. The tag always overrides the checked-in version at release time; update the checked-in version in the same change that prepares a release if you want the repository to reflect the published version outside of CI.

Verify a published release with `npm view @neuronruntime/sdk version` (plus `dist.attestations` for provenance), `dotnet nuget search Neuron.Executor`, and `go list -m github.com/neuron-runtime/neuron/shared@v0.1.0` through the public proxy.

---

## Related

| | |
| --- | --- |
| **Getting started** | The full run-through — [docs/GETTING_STARTED.md](./GETTING_STARTED.md) |
| **CLI reference** | Every `neuron` command and flag — [application/README.md](../application/README.md) |
| **Modules & capability runtimes** | The unified module model — [docs/MODULES.md](./MODULES.md) |
