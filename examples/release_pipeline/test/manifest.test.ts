import releaseGate from "../assemblies/release-gate.js";
import releasePublish from "../assemblies/release-publish.js";
import upstreamStatus, { PUBLIC_REPOSITORY_URL } from "../assemblies/upstream-status.js";

function assert(condition: unknown, message: string): asserts condition {
  if (!condition) {
    throw new Error(message);
  }
}

function assertIncludes(value: string, expected: string, label: string): void {
  assert(value.includes(expected), `${label}: expected manifest to include ${expected}`);
}

const gateManifest = JSON.stringify(releaseGate);
for (const capability of [
  "release:validate",
  "release:artifacts",
  "neuron:core:filesystem",
  "neuron:core:command",
  "neuron:core:set",
]) {
  assertIncludes(gateManifest, capability, "release-gate");
}

const publishManifest = JSON.stringify(releasePublish);
assertIncludes(publishManifest, "release:deploy", "release-publish");
assertIncludes(publishManifest, "detach", "release-publish");
assertIncludes(publishManifest, "exponential", "release-publish");
assertIncludes(publishManifest, "document_path", "release-publish");
assertIncludes(publishManifest, "staging", "release-publish");

const upstreamManifest = JSON.stringify(upstreamStatus);
assertIncludes(upstreamManifest, "neuron:core:http", "upstream-status");
assertIncludes(upstreamManifest, "api.github.com", "upstream-status");
assert(PUBLIC_REPOSITORY_URL === "https://api.github.com/repos/neuron-runtime/neuron", "upstream-status: endpoint must remain fixed to the public repository");

console.log("flagship assembly manifest assertions passed");
