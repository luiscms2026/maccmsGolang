package aivideo

import "context"

// PlayerSetup ensures the write-back target player entry exists (v11
// AivideoPlayerSetup::ensure). The concrete D02 player adapter is 待联调; a nil
// setup is a no-op and enable never blocks on it (v11 same).
type PlayerSetup interface {
	Ensure(ctx context.Context, from string) error
}

// Lifecycle is the aivideo plugin lifecycle callback set, implementing
// lifecycle.Lifecycle (wire it onto the aivideo plugin's `Lifecycle` field when
// the lifecycle registry is assembled; the registry currently leaves it nil,
// 待联调).
//
// AfterEnable ensures the write-back player entry exists, mirroring v11
// AivideoPlugin::afterEnable: a failure does NOT block enable (v11 "失败不阻断
// 启用，写回时还会再确保一次").
//
// BeforeUninstall reaps orphan result objects before a drop-data uninstall,
// mirroring v11 AivideoPlugin::beforeUninstall: only when dropData is true (the
// table is about to be dropped, after which the objects can never be recognised
// again); a plain uninstall keeps the task table and touches nothing.
type Lifecycle struct {
	tasks   *TaskService
	players PlayerSetup
}

// NewLifecycle returns a Lifecycle over the given TaskService and PlayerSetup.
// A nil tasks yields a conservative no-op service; a nil players makes
// AfterEnable a no-op.
func NewLifecycle(tasks *TaskService, players PlayerSetup) *Lifecycle {
	if tasks == nil {
		tasks = New(nil, nil, nil, nil)
	}
	return &Lifecycle{tasks: tasks, players: players}
}

// AfterEnable implements lifecycle.Lifecycle. It never returns an error for a
// player-setup failure — enable must not be blocked by the write-back target
// (v11 afterEnable swallows the ensure result).
func (l *Lifecycle) AfterEnable(ctx context.Context) error {
	cfg, err := l.tasks.Config(ctx)
	if err != nil {
		return nil
	}
	if cfg.PlayFrom == "" || l.players == nil {
		return nil
	}
	_ = l.players.Ensure(ctx, cfg.PlayFrom)
	return nil
}

// BeforeUninstall implements lifecycle.Lifecycle. A drop-data uninstall first
// reclaims orphan result objects (the ones no task and no vod play address
// references); a plain uninstall leaves everything untouched.
func (l *Lifecycle) BeforeUninstall(ctx context.Context, dropData bool) error {
	if !dropData {
		return nil
	}
	_, err := l.tasks.PurgeOrphanResults(ctx, 20000)
	return err
}
