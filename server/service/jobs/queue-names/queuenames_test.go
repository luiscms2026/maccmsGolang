package queuenames

import (
	"errors"
	"sort"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/task"
)

// TestD16 is the D16 domain entry point for the queue:names command body. It
// aggregates the command's positive and negative examples so
// `go test -run '^TestD16$'` exercises real assertions (no zero-test pass).
//
//	valid_roles  四个角色的输出为逗号分隔、字典序、与 task.Registry 一致（正例）
//	unknown_role 未知角色 fail-closed（反例，非 nil 错误 → 非 0 退出码）
func TestD16(t *testing.T) {
	t.Run("valid_roles_output_comma_separated_sorted_names", testValidRoles)
	t.Run("unknown_role_fails_closed", testUnknownRole)
}

// testValidRoles: Run(role) must equal the comma-separated, sorted queue names
// from the single source of truth (task.Registry.RoleQueues) for every one of
// the four registered roles — a real, non-empty, deterministic output, never a
// fabricated or empty list. The three small dedicated-connection roles are also
// pinned to their exact v11 literals, since their isolation is the point of the
// four-way partition.
func testValidRoles(t *testing.T) {
	// Hard-pin the isolation-critical roles: backup/restore/migrate on the db
	// connection, data.replace on the data connection, ai.task.member on the
	// member-AI connection (issue #2010). These are the contracts a deploy file
	// consumes, so an exact literal check is warranted.
	exact := map[string]string{
		"queue-db":        "db.backup,db.restore,system.migrate",
		"queue-data":      "data.replace",
		"queue-ai-member": "ai.task.member",
	}
	for role, want := range exact {
		got, err := Run(role)
		if err != nil {
			t.Fatalf("Run(%q) unexpected error: %v", role, err)
		}
		if got != want {
			t.Fatalf("Run(%q) = %q, want %q", role, got, want)
		}
	}

	// Every role must reproduce task.Registry.RoleQueues exactly, joined by
	// commas, with no trailing/leading comma and no empty token.
	for _, role := range Roles() {
		wantNames, err := task.Registry.RoleQueues(task.Role(role))
		if err != nil {
			t.Fatalf("RoleQueues(%q): %v", role, err)
		}
		if len(wantNames) == 0 {
			t.Fatalf("role %q has no queues: a registered role must be non-empty", role)
		}
		want := strings.Join(wantNames, ",")

		got, err := Run(role)
		if err != nil {
			t.Fatalf("Run(%q) unexpected error: %v", role, err)
		}
		if got != want {
			t.Fatalf("Run(%q) = %q, want %q", role, got, want)
		}

		// Output properties: deterministic (sorted), every token a registered
		// queue name, no empty tokens, no stray separators.
		tokens := strings.Split(got, ",")
		if !sort.StringsAreSorted(tokens) {
			t.Fatalf("Run(%q) output not sorted: %q", role, got)
		}
		for i, tok := range tokens {
			if tok == "" {
				t.Fatalf("Run(%q) has empty token at index %d: %q", role, i, got)
			}
			if !task.Registry.IsKnown(tok) {
				t.Fatalf("Run(%q) emitted unregistered queue name %q", role, tok)
			}
		}
	}
}

// testUnknownRole: a role outside the four registered values is a fail-closed
// error — Run returns a non-nil error carrying ErrUnknownRole, which the command
// layer maps to a non-zero exit code. There is no silent fallback to an empty
// list or to "all queues".
func testUnknownRole(t *testing.T) {
	for _, role := range []string{"", "foo", "queue-db ", " queue", "queue_db", "all", "queue-ai", "QUEUE"} {
		got, err := Run(role)
		if err == nil {
			t.Fatalf("Run(%q) = %q, want a non-nil fail-closed error", role, got)
		}
		if !errors.Is(err, ErrUnknownRole) {
			t.Fatalf("Run(%q) error = %v, want ErrUnknownRole", role, err)
		}
		if got != "" {
			t.Fatalf("Run(%q) = %q, want empty output on error", role, got)
		}
	}
}
