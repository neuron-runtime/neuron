# Local release capability runtimes

All four binaries are built from the shared `runtimes` Go module and speak the one-shot `neuron/capability-runtime-v1-json` protocol. Each reads one `{"params": ...}` request from stdin and writes one `{"result": ...}` or `{"error": ...}` response to stdout.

| Command | Capability | Input | Output |
| --- | --- | --- | --- |
| `checks` | `release:validate` | `document: string` containing a release descriptor | release identity, SemVer/artifact checks, pass/fail, failures |
| `artifacts` | `release:artifacts` | same descriptor | release identity, canonical aggregate digest, artifact references |
| `deploy` | `release:deploy` | release ID, manifest digest, target | stable deployment ID and simulated steps |
| `upstream` | `release:project-config` | no params | fixed descriptor path plus public GitHub REST GET contract (URL, headers, format, timeout) |

The artifact runtime validates caller-supplied SHA-256 digest declarations and hashes a sorted canonical manifest. It does not read artifact bytes. The deployment runtime is deliberately side-effect-free and returns `simulation: true`.

Run `bash runtimes/build.sh` from the example root to build the current host binary artifacts, generate manifests with platform checksums, and package each runtime into the local catalog. The generated catalog is build output and is ignored by Git.
