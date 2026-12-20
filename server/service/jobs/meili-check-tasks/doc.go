// Package meilichecktasks implements the D04 `meili:check-tasks` command (v11
// app/common/command/MeiliTaskCheck.php:30, commands.tsv row 30, domain 04): a
// periodic poller that scans Meilisearch's recent async tasks for the content
// index and logs newly failed ones (task-level failure observability). It
// mirrors the two v11 layers:
//
//   - MeiliTaskMonitor::checkFailedTasks — poll `GET /tasks?indexUids=…&limit=…`,
//     compare each task uid against a last-seen cursor kept in Valkey, log every
//     task with status `failed` whose uid is newer than the cursor, and advance
//     the cursor to the max observed uid (regardless of status, so the same
//     batch is never re-scanned). Meili document writes return HTTP 202 "enqueued";
//     the real success/failure is only visible on this task list, so this poller
//     is the only place an index_primary_key_multiple_candidates_found-style
//     task failure surfaces.
//   - MeiliTaskCheck::execute — run the check and print
//     `本次检查发现 N 个新失败任务（已记入日志）`.
//
// The contract is fail-closed and deliberately stronger than v11 (which catches
// every failure and always exits 0): any failure to perform the check itself —
// missing wiring, a cursor read/write failure, or a Meili list failure
// (unreachable/timeout/non-2xx/undecodable body) — returns a non-nil error so
// the schedule.run worker marks the run failed. The command never converts an
// un-runnable check into a fake "0 failed tasks" success. Meili being disabled
// (config.meili.enabled=false) is a legitimate no-op success (0, nil), matching
// v11's early return.
//
// A component is not the whole site. This package only delivers the command
// handler body and the production HTTP/Valkey adapters it drives. Wiring is the
// integrator's serial job — (1) add the `meili_check_tasks` dispatch case in
// initialize/schedule_worker.go (currently it falls through to the fail-closed
// "command not implemented"), (2) resolve config.meili.enabled, (3) construct a
// meilisync.MeiliIndexNaming for the content index uid, an HTTPTaskLister from
// the resolved meilihttp.Config, and a RedisCursorStore over the shared Valkey
// client, and (4) provide the Logger. Only the isolated Meili stand-in is ever
// targeted; no real third-party instance is contacted.
package meilichecktasks
