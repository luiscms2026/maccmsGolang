package task

import (
	"fmt"
	"sort"
)

// Role is a worker role. The four roles partition the queue names and mirror
// v11 QueueRegistry::ROLES: each role is consumed by a dedicated worker process
// so a long-running job cannot block a head-of-line-sensitive one. The
// isolation rationale is true head-of-line blocking, not merely retry_after.
type Role string

const (
	// RoleQueue consumes the default connection (裸 Queue::push): buffer.flush,
	// schedule.run, collect.*, annex.*, ai.task, notify.push, mail/sms, etc.
	RoleQueue Role = "queue"
	// RoleQueueDB consumes the dedicated db connection (db.backup/db.restore/
	// system.migrate), long-running database operations.
	RoleQueueDB Role = "queue-db"
	// RoleQueueData consumes the dedicated data connection (data.replace),
	// which is isolated because a single replace run takes ~8.5s.
	RoleQueueData Role = "queue-data"
	// RoleQueueAIMember consumes ai.task.member, isolating member AI image/
	// playlist jobs from the admin ai.task queue (issue #2010).
	RoleQueueAIMember Role = "queue-ai-member"
)

// QueueEntry is one registered queue name with its role and rationale.
type QueueEntry struct {
	Name        string
	Role        Role
	Description string
}

// queueEntries is the explicit, authoritative list of queue names (显式静态
// 清单，不扫描类目录、不由配置值拼名字). It is scoped to the D16 foundation's
// own consumers plus the domains that reuse it (schedule/backup/datareplace and
// 10 collect / 12 notify / 14 ai). Names follow the v11 literals verbatim so a
// future scan can diff against the PHP reference.
var queueEntries = []QueueEntry{
	// ---- role: queue (default connection) ----
	{Name: "buffer.flush", Role: RoleQueue, Description: "刷写单个异步缓冲计数到业务表（D16，BufferFlushService/CounterBuffer::incr 达阈值投递）"},
	{Name: "schedule.run", Role: RoleQueue, Description: "执行 ScheduleRegistry 登记的定时任务命令（D16，后台手动触发）"},
	{Name: "custom_schedule.run", Role: RoleQueue, Description: "执行站长自定义定时任务（D16，custom-schedule:dispatch-due / 立即执行端点入队）"},
	{Name: "annex.init", Role: RoleQueue, Description: "附件台账重建预览/执行（D16，低频人工触发）"},
	{Name: "annex.scan", Role: RoleQueue, Description: "附件台账扫存储预览/执行（D16，低频人工触发）"},
	{Name: "annex.verify", Role: RoleQueue, Description: "附件台账核对预览/执行（D16，低频人工触发）"},
	{Name: "collect.fetch", Role: RoleQueue, Description: "采集抓页（D10）"},
	{Name: "collect.image", Role: RoleQueue, Description: "采集图片下载（D10）"},
	{Name: "collect.ingest", Role: RoleQueue, Description: "采集入库（D10）"},
	{Name: "collect.health_check", Role: RoleQueue, Description: "资源站健康检测（D10）"},
	{Name: "cj.url", Role: RoleQueue, Description: "自定义规则采集·取链接（D10）"},
	{Name: "cj.content", Role: RoleQueue, Description: "自定义规则采集·取内容（D10）"},
	{Name: "cj.publish", Role: RoleQueue, Description: "自定义规则采集·发布（D10）"},
	{Name: "ext.sync", Role: RoleQueue, Description: "外部数据源同步（D10）"},
	{Name: "notify.push", Role: RoleQueue, Description: "Web Push 批次投递（D12）"},
	{Name: "mail.send", Role: RoleQueue, Description: "邮件发送（D12）"},
	{Name: "sms.send", Role: RoleQueue, Description: "短信发送（D12）"},
	{Name: "social.dynamics_fanout", Role: RoleQueue, Description: "公开动态推给发布者粉丝（D11，每批 500 个粉丝）"},
	{Name: "ai.task", Role: RoleQueue, Description: "后台 AI 调用执行（D14）"},

	// ---- role: queue-ai-member (default connection, member-AI dedicated) ----
	{Name: "ai.task.member", Role: RoleQueueAIMember, Description: "会员 AI 异步任务（D14，与后台 ai.task 隔离，issue #2010）"},

	// ---- role: queue-db (dedicated db connection) ----
	{Name: "db.backup", Role: RoleQueueDB, Description: "整库备份（D16，独立 db 连接）"},
	{Name: "db.restore", Role: RoleQueueDB, Description: "整库还原（D16，独立 db 连接）"},
	{Name: "system.migrate", Role: RoleQueueDB, Description: "后台执行待执行的数据库迁移（D16，分钟级长任务，同备份还原走 db 连接）"},

	// ---- role: queue-data (dedicated data connection) ----
	{Name: "data.replace", Role: RoleQueueData, Description: "批量数据替换（D16，独立 data 连接，单次约 8.5s 故隔离）"},
}

// QueueRegistry is the single source of truth for queue names and their worker
// roles. It is an explicit static list (not a class-directory scan), so
// `RoleQueues` can generate a worker's `--queue=` list from code rather than a
// hand-maintained deploy file.
type QueueRegistry struct {
	entries []QueueEntry
	byName  map[string]QueueEntry
}

// newQueueRegistry builds an immutable registry, panicking on duplicate names
// (a programming error that must fail fast).
func newQueueRegistry(entries []QueueEntry) *QueueRegistry {
	byName := make(map[string]QueueEntry, len(entries))
	for _, e := range entries {
		if _, dup := byName[e.Name]; dup {
			panic(fmt.Sprintf("task: duplicate queue name %q", e.Name))
		}
		byName[e.Name] = e
	}
	// Copy so callers cannot mutate the authoritative list.
	cp := make([]QueueEntry, len(entries))
	copy(cp, entries)
	return &QueueRegistry{entries: cp, byName: byName}
}

// Registry is the process-wide queue registry used by Service.Enqueue to
// validate queue names.
var Registry = newQueueRegistry(queueEntries)

// Roles returns the four worker roles in a stable order.
func (r *QueueRegistry) Roles() []Role {
	return []Role{RoleQueue, RoleQueueDB, RoleQueueData, RoleQueueAIMember}
}

// IsKnown reports whether name is registered.
func (r *QueueRegistry) IsKnown(name string) bool {
	_, ok := r.byName[name]
	return ok
}

// Get returns the entry for name, or ErrUnknownQueue if unregistered.
func (r *QueueRegistry) Get(name string) (QueueEntry, error) {
	e, ok := r.byName[name]
	if !ok {
		return QueueEntry{}, fmt.Errorf("%w: %s", ErrUnknownQueue, name)
	}
	return e, nil
}

// All returns every registered entry in registration order.
func (r *QueueRegistry) All() []QueueEntry {
	cp := make([]QueueEntry, len(r.entries))
	copy(cp, r.entries)
	return cp
}

// Names returns every registered queue name in registration order.
func (r *QueueRegistry) Names() []string {
	names := make([]string, len(r.entries))
	for i, e := range r.entries {
		names[i] = e.Name
	}
	return names
}

// RoleQueues returns the queue names a worker of the given role must consume,
// sorted for deterministic output (v11 QueueRegistry::namesForRole sorts).
func (r *QueueRegistry) RoleQueues(role Role) ([]string, error) {
	valid := false
	for _, rr := range r.Roles() {
		if rr == role {
			valid = true
			break
		}
	}
	if !valid {
		return nil, fmt.Errorf("task: unknown worker role %q", role)
	}

	var names []string
	for _, e := range r.entries {
		if e.Role == role {
			names = append(names, e.Name)
		}
	}
	sort.Strings(names)
	return names, nil
}
