import { readFileSync } from "node:fs";

const cases = [
  ["schemas/fixtures/module.valid.json", true],
  ["schemas/fixtures/module.invalid-missing-executor.json", false],
  ["schemas/fixtures/module-package.valid.json", true],
  ["schemas/fixtures/module-package.invalid-missing-executor.json", false],
];

for (const [path, shouldBeValid] of cases) {
  const document = JSON.parse(readFileSync(path, "utf8"));
  const executorIds = new Set(Object.keys(document.executors ?? {}));
  const missingRoutes = Object.entries(document.exports ?? {})
    .filter(([, exported]) => !executorIds.has(exported.executor));
  const valid = missingRoutes.length === 0;
  if (valid !== shouldBeValid) {
    const details = missingRoutes.map(([name, exported]) =>
      `Export "${name}" references missing Executor "${exported.executor}"`).join("; ");
    throw new Error(`${path}: expected ${shouldBeValid ? "valid" : "invalid"}; ${details || "no missing Executor route found"}`);
  }
  console.log(`${path} passed route validation (${valid ? "valid" : "invalid"})`);
}
