// Package queuenames implements the D16 `queue:names` command body
// (v11 app/common/command/QueueNames.php): read a worker role, validate it
// fail-closed against the four registered roles, and return the queue names
// that worker must consume as a comma-separated, lexicographically sorted list
// — the value a deployment file passes to a worker's `--queue=` argument,
// replacing the hand-maintained hard-coded list that used to live outside the
// repository.
//
// The single source of truth is jobs/task.QueueRegistry (the Go-side
// transcription of v11 app/common/service/queue/QueueRegistry.php). This
// package holds no queue list of its own: it reads task.Registry.RoleQueues and
// formats its output, exactly as v11 QueueNames::execute reads
// QueueRegistry::namesForRole. Duplicating the list here would recreate the
// very drift the v11 registry was introduced to kill (QueueRegistry 类文档
// 「起因」: the deploy file and the code-side Queue::push() call sites fell out
// of sync because each kept its own copy).
//
// Fail-closed contract (v11 QueueNames::execute + the BufferFlush precedent for
// unregistered names): a role outside the four registered values is an error —
// Run returns a non-nil error carrying ErrUnknownRole — and the command layer
// maps a non-nil error to a non-zero exit code. There is no silent fallback to
// an empty list, no "all queues" default, and no fake success. A role that
// parses to one of the four values but whose queue list is empty would still be
// reported verbatim (empty output, exit 0), but as of the current registry every
// role has at least one queue, so an empty output would itself be the honest
// signal of a mis-wired registry rather than a hidden error.
//
// Out of scope for this slice (left to the integrator, per the 16 jobs command
// dispatch): parsing the `--role` CLI option, the exit-code mapping (non-nil
// error → non-zero exit), and registering the command name in the server
// command dispatch. This package is a component — 组件不等于整站 — it only
// produces the command body; wiring it into a runnable CLI is the integrator's
// serial job.
package queuenames

import (
	"errors"
	"fmt"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/task"
)

// ErrUnknownRole is returned by Run when role is not one of the four registered
// worker roles (queue / queue-db / queue-data / queue-ai-member). The command
// layer maps this (via any non-nil error) to a non-zero exit code — a visible
// failure, never a silent no-op.
var ErrUnknownRole = errors.New("queue-names: unknown worker role")

// Roles returns the four valid worker roles, in registration order, read from
// the single source of truth (task.Registry). It mirrors v11
// QueueRegistry::ROLES: queue, queue-db, queue-data, queue-ai-member.
func Roles() []string {
	rs := task.Registry.Roles()
	out := make([]string, len(rs))
	for i, r := range rs {
		out[i] = string(r)
	}
	return out
}

// Run returns the comma-separated, lexicographically sorted queue names a
// worker of role must consume (v11 `php think queue:names --role=<role>` output:
// implode(',', QueueRegistry::namesForRole(role))). The names come verbatim from
// task.Registry.RoleQueues, which already sorts them for deterministic output.
//
//   - role is one of the four registered roles → (comma-separated names, nil).
//   - role is anything else (empty, misspelled, padded) → ("", ErrUnknownRole),
//     i.e. a fail-closed error, never a fabricated list or a fake success.
func Run(role string) (string, error) {
	names, err := task.Registry.RoleQueues(task.Role(role))
	if err != nil {
		return "", fmt.Errorf("%w: %q", ErrUnknownRole, role)
	}
	return strings.Join(names, ","), nil
}
