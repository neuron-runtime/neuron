import releaseGate from "../assemblies/release-gate.js";
import releasePublish from "../assemblies/release-publish.js";
import upstreamStatus from "../assemblies/upstream-status.js";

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
  "release:project-config",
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
assertIncludes(publishManifest, "assemblyParam", "release-publish");
assertIncludes(publishManifest, "target", "release-publish");
assertIncludes(publishManifest, "deployment_dispatched", "release-publish");

const upstreamManifest = JSON.stringify(upstreamStatus);
assertIncludes(upstreamManifest, "neuron:core:http", "upstream-status");
assertIncludes(upstreamManifest, "release:project-config", "upstream-status");
assertIncludes(upstreamManifest, "capabilityResult", "upstream-status");
assertIncludes(upstreamManifest, "url", "upstream-status");
assertIncludes(upstreamManifest, "descriptor", "upstream-status project config mapping");
assertIncludes(upstreamManifest, "upstream", "upstream-status project config mapping");

console.log("flagship assembly manifest assertions passed");
