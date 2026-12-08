# Shared GitHub SSH bootstrap for Vercel Sandboxes

This guide configures GitHub SSH for trusted coding-agent sandboxes across repositories. It is designed for a shared publishing identity and a central orchestrator.

## Security model

- Use a dedicated GitHub machine account for publishing, not a personal account, where possible.
- Grant that account access to the repositories the agents need. If you intentionally grant it access to every repository, every sandbox receiving this credential can exercise that account's repository permissions.
- Keep the private key in the trusted orchestration/control-plane secret store. Never commit it, place it in a repository, paste it into chat, or bake it into a sandbox image.
- Only inject the key into trusted agent sandboxes. Any process running as the sandbox user can use the loaded SSH agent while it is running.
- Protect default/release branches with GitHub rulesets and require PR/CI review. SSH authentication does not bypass branch protections.
- Git commit author identity is separate from SSH authentication. Configure `user.name` and `user.email` per agent/repository.

A single SSH key added to a GitHub user account grants the key the repository access of that account. This is broad authority, not a per-repository deploy key. Rotate/revoke it if a sandbox or orchestrator is compromised.

## 1. Create and register the key

Create a dedicated GitHub machine account first, then generate an Ed25519 keypair in a trusted environment:

```bash
ssh-keygen -t ed25519 -C "agent-publisher@your-org" -f github-agent-ed25519
```

Use a passphrase only if your orchestration system can unlock the key non-interactively through a separate secret. Register the **public** key (`github-agent-ed25519.pub`) under the machine account's GitHub **Settings → SSH and GPG keys → New SSH key**, choosing **Authentication Key**.

Store the private key (`github-agent-ed25519`) in the orchestration platform's encrypted secret store as `GITHUB_SSH_PRIVATE_KEY`. Do not add it to this repository or a sandbox snapshot.

For multiple Vercel projects, create `GITHUB_SSH_PRIVATE_KEY` as a **team-level Shared Environment Variable** in Team Settings → Environment Variables, select the required environments, choose the Secret/sensitive setting, and link it to each project that runs a sandbox orchestrator. A shared variable is not automatically attached to every future project: link each new orchestrator project when it is created. The orchestrator process reads it as `process.env.GITHUB_SSH_PRIVATE_KEY`; it passes the value only to the session bootstrap command. Do not set it as a persistent Vercel Sandbox `env` value.

## 2. Bootstrap a sandbox session

The script at `scripts/sandbox/bootstrap-github-ssh.sh`:
- reads the private key from a one-command environment variable;
- writes it briefly to `/dev/shm` (memory-backed temporary storage);
- loads it into a session-local `ssh-agent` with an eight-hour lifetime;
- removes the temporary key file;
- configures Git to rewrite GitHub HTTPS remotes to SSH.

It uses SSH host-key trust-on-first-use (`StrictHostKeyChecking=accept-new`). For environments requiring stronger host authenticity guarantees, provision a pinned GitHub host-key set instead of relying on first-contact trust.

## 3. Run automatically on create and resume

The helper at `scripts/sandbox/github-ssh-lifecycle.ts` returns Vercel Sandbox SDK lifecycle hooks. Use it in the same process that creates/resumes the sandbox:

```ts
import { Sandbox } from "@vercel/sandbox";
import { githubSshLifecycle } from "./scripts/sandbox/github-ssh-lifecycle";

const lifecycle = githubSshLifecycle(
  process.env.GITHUB_SSH_PRIVATE_KEY!,
  "/vercel/sandbox", // repository root inside the sandbox
);

const sandbox = await Sandbox.getOrCreate({
  name: "agent-workspace",
  ...lifecycle,
});
```

For an existing sandbox retrieved by name, use the same hook object with the SDK's `Sandbox.get({ name, ...lifecycle })` call. Ensure the repository and bootstrap script exist at the configured `repoRoot` before invoking the hook.

**Important lifecycle behavior:** `onCreate` runs only when the named sandbox is first created; `onResume` runs when it resumes. Hooks are supplied by the orchestrator call and are not permanently registered inside Vercel. Every agent/orchestrator that creates or resumes sandboxes must use this shared helper. A later process that resumes a sandbox without these hooks will not bootstrap SSH automatically.

The Vercel Sandbox filesystem is snapshotted, but running processes are not. The SSH agent is intentionally session-local, so it must be re-created on each resume. Do not place the key in the sandbox's persistent `env` configuration.

## 4. Verify

Inside a trusted sandbox session:

```bash
SSH_AUTH_SOCK="/tmp/github-agent-$(id -u).sock" ssh-add -l
git config --global --get core.sshCommand
git remote get-url origin
ssh -T git@github.com
```

GitHub's SSH greeting normally exits with status 1 because it does not provide shell access; the greeting itself confirms authentication. Then test a push only on a disposable feature branch in a repository the machine account can access.

## 5. Git identity and branch policy

Set commit identity per repository or agent, for example:

```bash
git config user.name "Neuron Agent"
git config user.email "neuron-agent@users.noreply.github.com"
```

Do not configure a single global human identity for every agent. Keep protected branches protected; agents should push feature branches and open pull requests.

## 6. Operational notes

- Rotate the account key periodically and immediately after suspected exposure.
- Revoke the key from GitHub account settings to disable all sandboxes using it.
- The eight-hour agent lifetime limits exposure within a running session; a sandbox restart requires bootstrap again.
- Do not expose SSH-agent sockets to untrusted users or processes.
- This guide covers SSH authentication. It does not create a GitHub account, register the public key, grant repository permissions, or configure GitHub branch rulesets.
