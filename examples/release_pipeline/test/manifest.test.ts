import assert from "node:assert/strict";
import test from "node:test";

import releaseGate from "../assemblies/release-gate.js";
import releasePublish from "../assemblies/release-publish.js";
import upstreamStatus from "../assemblies/upstream-status.js";

test("release gate composes local runtimes and built-ins", () => {
  const manifest = JSON.stringify(releaseGate);
  for (const name of ["release:validate", "release:artifacts", "neuron:core:filesystem", "neuron:core:command", "neuron:core:set"]) {
    assert.ok(manifest.includes(name), `missing capability runtime ${name}`);
  }
});

test("publish declares a detached retrying local deployment simulation", () => {
  const manifest = JSON.stringify(releasePublish);
  assert.match(manifest, /release:deploy/);
  assert.match(manifest, /detach/);
  assert.match(manifest, /exponential/);
  assert.ok(manifest.includes("document_path"));
  assert.ok(manifest.includes("staging"));
});

test("public upstream REST assembly is separate and fixed to api.github.com", () => {
  const manifest = JSON.stringify(upstreamStatus);
  assert.match(manifest, /neuron:core:http/);
  assert.ok(manifest.includes("api.github.com"));
});
