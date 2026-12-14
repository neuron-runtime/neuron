import type { Sandbox } from "@vercel/sandbox";

/**
 * Returns Vercel Sandbox lifecycle hooks that configure GitHub SSH on every
 * new session. The private key remains in the trusted orchestrator process
 * and is passed only to the bootstrap command; it is not written to a
 * persistent sandbox environment variable or snapshot.
 *
 * Only use this with trusted coding agents. Any process running as the
 * sandbox user can use the SSH identity while the agent is alive.
 */
export function githubSshLifecycle(
  privateKey: string,
  repoRoot = "/vercel/sandbox",
) {
  if (!privateKey.trim()) {
    throw new Error("A GitHub SSH private key is required");
  }

  const bootstrap = async (sandbox: Sandbox) => {
    const probe = await sandbox.runCommand("bash", [
      "-lc",
      "command -v ssh-agent >/dev/null && command -v ssh-add >/dev/null",
    ]);

    if (probe.exitCode !== 0) {
      const update = await sandbox.runCommand({
        cmd: "apt-get",
        args: ["update"],
        sudo: true,
      });
      if (update.exitCode !== 0) {
        throw new Error(
          `Unable to update apt package indexes: ${(await update.stderr()).trim()}`,
        );
      }

      const install = await sandbox.runCommand({
        cmd: "apt-get",
        args: ["install", "-y", "openssh-client"],
        sudo: true,
      });
      if (install.exitCode !== 0) {
        throw new Error(
          `Unable to install openssh-client: ${(await install.stderr()).trim()}`,
        );
      }
    }

    const result = await sandbox.runCommand({
      cmd: "bash",
      args: ["scripts/sandbox/bootstrap-github-ssh.sh"],
      cwd: repoRoot,
      env: { GITHUB_SSH_PRIVATE_KEY: privateKey },
    });

    if (result.exitCode !== 0) {
      const detail = (await result.stderr()).trim();
      throw new Error(
        `GitHub SSH bootstrap failed (exit ${result.exitCode}): ${detail}`,
      );
    }
  };

  return {
    onCreate: bootstrap,
    onResume: bootstrap,
  };
}
