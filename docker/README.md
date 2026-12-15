# T05 internal trial — isolated MySQL 8.4 + Valkey 9.2.2 stack

Internal trial (T05). Everything lives under `docker/`. It does **not** touch
the `server/` or `web/` modules, reads no `.env`, uses no host ports, no
external network, and no original-site resources. All credentials are synthetic
ephemeral placeholders (see `compose.test.yml`); override via `T05_MYSQL_*`.

## What it verifies

1. **Empty-database replay** — versioned, ordered, reentrant DDL applied to an
   empty DB, then re-applied; the second `up` is a no-op and the schema
   fingerprint is unchanged.
2. **Minimal persistent task, same-key idempotency** — redelivering the same
   task key returns the original result and applies the effect exactly once;
   a different amount for an already-applied key is rejected; a pending
   task may be retried with corrected parameters.
3. **Rollback** — a rejected unit of work leaves no partial effect/audit row
   and the task stays pending for retry; the unique idempotency key remains the
   last line of defence.
4. **Valkey smoke** — PING / SET / GET / DEL over the internal network.

## Commands

```sh
cd /home/ubuntu/devel/maccmsgo/maccmsGolang/docker

# 1. build the static test binary (host Go 1.26.12, no CGO)
mkdir -p e2e/bin
( cd e2e && go mod tidy && CGO_ENABLED=0 go build -o bin/e2e . )

# 2. bring up the isolated stack (independent project name)
export COMPOSE_PROJECT_NAME="mgo-t05-$(date +%s)"
docker compose -f compose.test.yml config --services
docker compose -f compose.test.yml up -d --wait mysql valkey

# 3. run the checks (first run: empty DB; rerun: reentrant no-drift)
docker compose -f compose.test.yml run --rm test
docker compose -f compose.test.yml run --rm test

# 4. tear down only this task's resources (container + tmpfs)
docker compose -f compose.test.yml down -v --remove-orphans
```

Notes: MySQL data lives on a per-container `tmpfs`, so each fresh `up` starts
from an empty database and `down -v` removes nothing persistent on the host.
