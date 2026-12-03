# Coordination surface

`.agents/ledger.yaml` is the single source of truth for active work. Do not keep a competing plan in chat.

Before acting, read `/home/muhammad/Desktop/neuron/AGENTS.md` in full and every applicable nested `AGENTS.md`.

Rules:

- One mutating owner per task.
- Read-only research agents receive no lease.
- Mutating agents must stay inside an explicit ledger lease.
- Every completed change must be reviewed, validated, and committed by the coordinator.
- Failed or unavailable checks must be recorded verbatim; never converted into success.
