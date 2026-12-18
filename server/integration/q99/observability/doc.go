// Package observability is the Q99「全站观测故障注入收敛测试」slice
// (server/integration/q99/observability, 任务 S89900). It composes the already
// integrated ops/alert、ops/metricquery、ops/ingest、ops/retention、ops/audit
// contracts and the jobs/engine、jobs/annex、jobs/backup contracts over
// synthetic SQLite + in-memory object stores + an in-memory MetricReader/
// Notifier, and injects the three fault classes named by
// plans/20261215-go-rewrite.md 第 5.3 节 —— worker 中断、合成上游超时、对象
// 不可读 —— to prove the whole-site observability invariant:
//
//   - alert 评估命中一次 → 恢复后 handleClear：注入故障后告警恰好触发一次
//     (FireEvent created=true / stat.Triggered==1)，故障恢复、推进 recover_minutes
//     后 handleClear 把活动事件置 recovered（stat.Recovered==1、event.Status==
//     recovered），随后再评估收敛（不再产生新事件/新通知）。
//   - 失败可见：worker 中断被 engine.RecoverOverdue 看门狗标记为 failed 并由
//     ListByKey 可见；backup 对象读失败经 BackupJob.MarkFailed 落
//     status=failed 与 error_message；同一次失败经 audit.Recorder 记
//     success=false 的审计行。
//   - 收敛后无重复副作用 / 无重复告警计数：alert_event 恰一行、notify_cnt==1、
//     Notifier 记录恰好 1 次触发 + 1 次恢复；retention.DELETE+INSERT 重放仍
//     恰一行；engine 任务键重放不产生重复 run。
//
// 三类故障与 d15 的边界（避开 integration/ops/d15 已覆盖的「停 Valkey」分支）：
//   - d15 G05 覆盖「Valkey down → SumRecentMinutes 返回 ErrMetricsUnavailable →
//     alert 跳过 / ipblock fail-open」。本包不注入 Valkey down，改注入一个
//     **非 ErrMetricsUnavailable** 的合成上游超时（MetricReader 返回普通错误），
//     断言评估器把超时**包含**在单条规则（stat.Errored，仍退出码 0、不误报、
//     不放大 5xx），并把「受控错误码」负例落到 ingest（限频后端超时 → 429
//     too_many_requests）与 metricquery（未知指标/越界区间 → 422
//     validation_failed；probe 超时不伪造快照）。
//   - d15 G03/G06 分别覆盖 retention 重放幂等与 audit 写入（真实 MySQL/Valkey）。
//     本包以内存实现轻量复用同一契约，只服务「收敛后无重复副作用 / 失败可见」
//     这一观测目标，不重复其端到端断言。
//
// V/G coverage (docs/reference/raw/cases.tsv)：
//   - TestD15/G07 告警状态机（15-ops.md:109）：本包把「triggered → recovered」
//     全链路补到收敛断言（d15 未覆盖 trigger→recover→无重复告警计数）。
//   - TestD15/G05 Valkey 故障不放大（15-ops.md:107）：本包以「合成上游超时」
//     补其未覆盖的**非 Valkey** 超时分支（限频 429 / metricquery 422 / 评估器
//     包含超时），Valkey down 分支仍归 d15。
//   - TestD16/G07 备份/还原重投分型（16-jobs.md:74）：本包以 engine 看门狗
//     （worker claim 后死亡→重投可见失败可恢复）与 backup 对象读失败→任务可见
//     失败可重试，补其未覆盖的「worker 中断 / 对象不可读」两类注入。
//   - TestD15/G04 指标区间上限（15-ops.md:106）：metricquery 未知指标/越界 →
//     422 在「受控错误码」负例中顺带断言。
//
// Unwired (未接线，超出本切片写范围 —— 组件不等于整站，仅测试内合成接线)：
//   - 真实 MetricReader（Valkey 分钟桶）由内存 metricReader 替身；真实 Notifier
//     （渠道驱动/风暴守护）由内存 recordingNotifier 替身。
//   - 真实 MySQL / Valkey / RustFS 由合成 SQLite / 内存对象存储替身。
//   - 「任务失败→metric 自增」的生产接线（metrics.MetricsService.IncrementCounter
//     在失败点写 Valkey）不在本包范围内，测试内显式对 metricReader 自增以模拟
//     该观测接线；真实告警渠道、真实 /admin/* 路由、真实 ip_block 的 fail-open
//     （d15 G05）均未在本包挂载或重复。
//   - 计划 5.3 的「缓存不可用」注入 = Valkey down，已由 d15 G05 覆盖，本包按
//     任务要求避开。
//
// 全部为合成数据，不连网络/真实凭据/RustFS/上游。
package observability
