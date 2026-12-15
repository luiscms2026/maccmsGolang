// Package openapp is the D17 (开放应用管理) integration slice that composes
// the four already-implemented pieces into one minimal, real closed loop and
// verifies the two hard security properties across the package boundary:
//
//  1. 权限拒绝不查库 — a caller lacking the open_app.read/update/delete point
//     is refused 403 by the coarse permission-point check before the request
//     ever reaches the credential service (and therefore the store).
//  2. 响应与日志脱敏 — the one-shot plaintext app_secret appears exactly once
//     (Create / ResetSecret); every read path and every log line shows only
//     credentials.SecretMask, and at-rest storage holds only the reversible
//     protected representation.
//
// Composed slices (all reused, none re-modeled):
//
//   - server/api/v1/openapp (T15): the /admin/open-apps HTTP adapter
//     (OpenAppApi + InitOpenAppRouter) and its ActorResolver seam.
//   - server/service/cmsadmin/permissions (H01): the open_app.read/update/
//     delete points in DefaultCatalog and the Set.Allows authorization
//     judgment the adapter checks.
//   - server/service/schema/versionledger + server/service/schema/openapp
//     (H02): the version-ledger migration that creates the open_app table by
//     explicit DDL (never AutoMigrate) and records version 20260920000101.
//   - server/service/openapp/credentials (T53): the credential CRUD service,
//     backed here by MemoryStore (unit slice) or the GORM store over the
//     migrated MySQL table (version-migration slice).
//
// The domain entry TestD17 always runs over MemoryStore (no external service,
// --network none) for the create→mask→reset→delete, permission-rejection and
// no-leak scenarios, and its G03 sub-test additionally runs the version
// migration against an isolated synthetic MySQL 8.4 instance, gated on
// OPENAPP_TEST_MYSQL_DSN exactly like service/schema/openapp (unset → skip,
// set-but-unreachable → fail).
package openapp
