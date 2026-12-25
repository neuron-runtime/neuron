# Storage Migrations, Backup, and Restore

## Migrations
- Storage backends use a versioned migration framework in `runtime/internal/storage/migrate/`.
- The framework tracks applied versions in a `schema_migrations` table and applies pending migrations transactionally where possible.
- If the database schema version is newer than the binary supports, startup is refused with an error (do not downgrade).
- Migrations run during backend initialization before the store is returned/pinged.

## SQLite
- Default location: `~/.local/share/xiron/xiron-engine.db` (or configured data dir/path).
- Backup: copy the database file while the store is closed, or use SQLite's backup mechanism. For a live database, ensure no active writes or copy the WAL-consistent snapshot.
- Restore: replace the database file with a backup copy and ensure correct permissions.

## PostgreSQL
- Configure via `XIRON_DATABASE_URL` or `--storage-dsn`. The legacy `NEURON_DATABASE_URL` remains a fallback when the Xiron variable is unset. DSNs must not be logged.
- Backup: use `pg_dump` (e.g. `pg_dump -Fc $XIRON_DATABASE_URL > backup.dump`).
- Restore: use `pg_restore` to a prepared database.
- The `schema_migrations` table tracks versions; migrations are applied on startup.

## Upgrade path from existing SQLite databases
Existing SQLite databases created before the versioned migration framework are compatible: migration v1 uses `CREATE TABLE IF NOT EXISTS` and the framework will record it in `schema_migrations` on first run.


## Xiron rename compatibility

The default SQLite location is now `~/.local/share/xiron/xiron-engine.db`. If that directory has not been initialized and the legacy `~/.neuron/nore` directory exists, Xiron Engine continues using the legacy directory so durable executions are not abandoned. Once the Xiron data directory exists, it takes precedence. The legacy directory is not deleted automatically.

The Executor store follows the same rule: `~/.xiron/executors` takes precedence, with `~/.neuron/capabilityRuntimes` used only when the Xiron store has not yet been initialized. Existing global configuration at `~/.config/neuron/config.yaml` is read when `~/.config/xiron/config.yaml` does not yet exist.

New `XIRON_*` environment variables take precedence. Existing `NEURON_*` names remain supported as fallbacks for settings that had a corresponding legacy variable. This applies both to Xiron Engine launch settings and to application configuration loaded from global/project configuration layers. The documented short forms for execution durability, wait deadline policy, maximum lifetime, and timer polling are accepted in both namespaces; when both namespaces are set, the XIRON value wins.

Remote and local CLI clients also accept `NEURON_API_TOKEN` and `NEURON_API_TOKEN_FILE` as fallbacks for `XIRON_API_TOKEN` and `XIRON_API_TOKEN_FILE`. The XIRON variables take precedence when both are set. These token variables are client-side credential sources; they do not replace the daemon's token-file or `--token` configuration.
