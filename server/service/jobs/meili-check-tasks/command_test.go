package meilichecktasks

import (
	"context"
	"errors"
	"testing"
)

func TestRunCountsFailed(t *testing.T) {
	lister := &fakeLister{tasks: []Task{{UID: 1, Status: "failed", Type: "documentAdditionOrUpdate"}}}
	store := &fakeStore{vals: map[string]int64{}}
	m := newMonitor(enabled(Config{Enabled: true}), &fakeNamer{uid: "content_zh-hans"}, lister, store, nil)
	c := NewCommand(m)

	res, err := c.Run(context.Background())
	if err != nil {
		t.Fatalf("Run err = %v, want nil", err)
	}
	if res.FailedCount != 1 {
		t.Fatalf("FailedCount = %d, want 1", res.FailedCount)
	}
	if want := "本次检查发现 1 个新失败任务（已记入日志）"; res.Summary() != want {
		t.Fatalf("Summary = %q, want %q", res.Summary(), want)
	}
}

func TestRunDisabledSuccess(t *testing.T) {
	m := newMonitor(enabled(Config{Enabled: false}), &fakeNamer{uid: "x"}, &fakeLister{}, &fakeStore{}, nil)
	c := NewCommand(m)

	res, err := c.Run(context.Background())
	if err != nil {
		t.Fatalf("Run err = %v, want nil", err)
	}
	if res.FailedCount != 0 {
		t.Fatalf("FailedCount = %d, want 0", res.FailedCount)
	}
	if want := "本次检查发现 0 个新失败任务（已记入日志）"; res.Summary() != want {
		t.Fatalf("Summary = %q, want %q", res.Summary(), want)
	}
}

func TestRunErrorPropagates(t *testing.T) {
	lister := &fakeLister{err: errors.New("unreachable")}
	m := newMonitor(enabled(Config{Enabled: true}), &fakeNamer{uid: "x"}, lister, &fakeStore{}, nil)
	c := NewCommand(m)

	_, err := c.Run(context.Background())
	if err == nil {
		t.Fatalf("Run err = nil, want fail-closed error")
	}
}

func TestRunNilMonitorFailClosed(t *testing.T) {
	c := NewCommand(nil)
	_, err := c.Run(context.Background())
	if err == nil {
		t.Fatalf("Run err = nil, want fail-closed error")
	}
}

func TestResultSummaryPlural(t *testing.T) {
	res := Result{FailedCount: 3}
	if want := "本次检查发现 3 个新失败任务（已记入日志）"; res.Summary() != want {
		t.Fatalf("Summary = %q, want %q", res.Summary(), want)
	}
}
