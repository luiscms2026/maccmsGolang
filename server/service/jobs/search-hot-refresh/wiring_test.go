package searchhotrefresh

import (
	"context"
	"testing"
)

// TestNewCommandFailsClosedOnMissingDeps verifies the production assembly is a
// real handler, not a fake: NewCommand with a nil db and nil Valkey returns a
// non-nil Command whose Run fails closed (the bufferflush.Service surfaces the
// missing dependency as an error) instead of reporting a success that did not
// happen. The constructor itself never panics on nil deps.
func TestNewCommandFailsClosedOnMissingDeps(t *testing.T) {
	cmd := NewCommand(nil, nil, "")
	if cmd == nil {
		t.Fatal("NewCommand = nil, want a non-nil Command")
	}
	if _, err := cmd.Run(context.Background()); err == nil {
		t.Fatal("Run(nil db, nil redis) = nil, want fail-closed error")
	}
}
