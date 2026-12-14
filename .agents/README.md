# Coordination Surface

This directory is the coordinator's coordination surface for multi-agent work. It is not
product code and must not contain generated artifacts.

- `ledger.yaml` — authoritative active-work ledger (task state, owners, leases, evidence).
- `ownership.yaml` — path-to-owner map and required sign-off triggers.
- `reports/` — one evidence report per delegated task, plus session handoffs.
- `decisions/` — architecture/design decision records.

## Rules

- One mutating owner per task; one active write lease per path.
- Read-only agents (`explore`, `reviewer`, `security`, `performance`) never receive leases.
- A task is `done` only when every acceptance criterion is verified, required checks pass,
  required sign-offs are recorded, changes are committed, and evidence is recorded.
- Do not record assumptions as facts. Every repository claim needs `file:line` evidence in a
  report.
- Product behavior questions that materially change the result are escalated to the user.
