// Package updatetask implements the D16 "官方安全更新" update:task command
// handler (v11 app/common/command/UpdateTask.php, issue #1732).
//
// It exposes exactly the fixed action set frozen in domains/16-jobs.md §A —
// claim / heartbeat / finish / fail / cancel / rollback / policy / state /
// manifest — and never accepts URL, path or shell parameters. Each action
// dispatches to the real update.UpdateTaskService (the service slice delivered
// alongside this command); this layer only parses the argv tail, validates the
// options, dispatches and renders the v11 line protocol. It is fail-closed: an
// unknown action, a missing or unknown option, a malformed --enable, an unsafe
// input value or any service error all yield a non-zero exit code, and "OK=1"
// is only ever emitted after the underlying service call actually returned
// success.
//
// The CLI entry point (argv wiring) and any schedule/admin registration are
// the integrator's serial-wiring concern and are deliberately out of scope
// here; this package only exposes the command handler and its exit codes.
package updatetask

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/update"
)

// Exit codes returned by Run, mirroring the v11 think console contract: 0 for
// success (including "no task to claim" and "heartbeat not owned", which are
// normal outcomes, not failures), 1 for a real operation failure (service
// error or unsafe input), 2 for a usage error (unknown op, missing/unknown
// option, malformed --enable).
const (
	ExitOK    = 0
	ExitFail  = 1
	ExitUsage = 2
)

// dbTimeLayout matches v11 date('Y-m-d H:i:s'), the wire format the host
// executor parses for DEADLINE and the state rows' datetime fields.
const dbTimeLayout = "2006-01-02 15:04:05"

// Command is the update:task command handler. It holds the real task service;
// nothing here reaches the network, the filesystem or a shell — every action
// is a closed dispatch into update.UpdateTaskService.
type Command struct {
	tasks *update.UpdateTaskService
}

// NewCommand returns an update:task Command over tasks. A nil tasks is a
// fail-closed precondition: Run reports a missing-dependency error and exits
// non-zero rather than fake success.
func NewCommand(tasks *update.UpdateTaskService) *Command {
	return &Command{tasks: tasks}
}

// Run executes one update:task invocation. argv is the command tail after
// "update:task": the op (a positional argument) followed by --key=value (or
// --key value) options. It returns the rendered stdout and the process exit
// code; it never writes to os.Stdout/os.Stderr itself so it can be composed
// with a CLI entry point or a test harness directly.
func (c *Command) Run(ctx context.Context, argv []string) (string, int) {
	if c == nil || c.tasks == nil {
		return "update:task: task service not wired (missing dependency)", ExitFail
	}
	op, opts, err := parseArgs(argv)
	if err != nil {
		return err.Error(), ExitUsage
	}
	if err := validateOpts(opts); err != nil {
		return err.Error(), ExitUsage
	}
	out, err := c.dispatch(ctx, op, opts)
	if err != nil {
		if isUsage(err) {
			return err.Error(), ExitUsage
		}
		return err.Error(), ExitFail
	}
	return out, ExitOK
}

// usageError marks an argument-shape problem (unknown op, missing/unknown
// option, malformed --enable), mapped to ExitUsage. A service rejection is not
// a usage error — it exits 1.
type usageError struct{ msg string }

func (e *usageError) Error() string { return e.msg }

func usagef(format string, args ...any) error {
	return &usageError{msg: fmt.Sprintf(format, args...)}
}

func isUsage(err error) bool {
	var ue *usageError
	return errors.As(err, &ue)
}

// allowedOpts is the closed option whitelist: exactly the options the §A fixed
// action set consumes. The v11 UpdateTask CLI exposes more options for
// out-of-scope actions (enqueue/verify/download/extract/--limit for list),
// which this command deliberately does not implement: they accept a path or a
// shell argument, or belong to an action outside the fixed set, so an unknown
// option is rejected (fail-closed) rather than silently swallowed.
var allowedOpts = map[string]bool{
	"executor": true,
	"task":     true,
	"error":    true,
	"actor":    true,
	"enable":   true,
}

func validateOpts(opts map[string]string) error {
	for k := range opts {
		if !allowedOpts[k] {
			return usagef("unknown option --%s", k)
		}
	}
	return nil
}

// parseArgs splits argv into the leading op and an option map. Options may be
// --key=value or --key value; an unknown shape, a flag missing its value or a
// stray positional argument is a usage error (fail-closed, never a silent
// swallow).
func parseArgs(argv []string) (string, map[string]string, error) {
	if len(argv) == 0 {
		return "", nil, usagef("missing op (want claim|heartbeat|finish|fail|cancel|rollback|policy|state|manifest)")
	}
	op := argv[0]
	opts := map[string]string{}
	for i := 1; i < len(argv); i++ {
		arg := argv[i]
		if !strings.HasPrefix(arg, "--") {
			return "", nil, usagef("unexpected argument %q (options must be --key=value)", arg)
		}
		body := strings.TrimPrefix(arg, "--")
		if body == "" {
			return "", nil, usagef("empty option name")
		}
		key, val := body, ""
		hasValue := false
		if eq := strings.IndexByte(body, '='); eq >= 0 {
			key, val = body[:eq], body[eq+1:]
			hasValue = true
		}
		if key == "" {
			return "", nil, usagef("empty option name")
		}
		if !hasValue {
			if i+1 >= len(argv) || strings.HasPrefix(argv[i+1], "--") {
				return "", nil, usagef("option --%s requires a value", key)
			}
			val = argv[i+1]
			i++
		}
		opts[key] = val
	}
	return op, opts, nil
}

// dispatch runs one op against the task service. Returned errors are either
// usage errors (missing required option) or the service's own rejection; the
// caller maps them to ExitUsage / ExitFail.
func (c *Command) dispatch(ctx context.Context, op string, opts map[string]string) (string, error) {
	switch op {
	case "claim":
		executor := optStr(opts, "executor", "executor")
		task, err := c.tasks.ClaimNext(ctx, executor)
		if err != nil {
			return "", err
		}
		if task == nil {
			return "NONE=1\n", nil
		}
		return claimOutput(task), nil

	case "heartbeat":
		taskID, err := requireOpt(opts, "task")
		if err != nil {
			return "", err
		}
		executor := optStr(opts, "executor", "executor")
		ok, err := c.tasks.Heartbeat(ctx, taskID, executor)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("OK=%d\n", boolToInt(ok)), nil

	case "finish", "fail":
		taskID, err := requireOpt(opts, "task")
		if err != nil {
			return "", err
		}
		errorCode := optStr(opts, "error", "")
		actor := optStr(opts, "actor", "cli")
		if err := c.tasks.Finish(ctx, taskID, op == "finish", errorCode, actor); err != nil {
			return "", err
		}
		return "OK=1\n", nil

	case "cancel":
		taskID, err := requireOpt(opts, "task")
		if err != nil {
			return "", err
		}
		actor := optStr(opts, "actor", "cli")
		status, err := c.tasks.Cancel(ctx, taskID, actor)
		if err != nil {
			return "", err
		}
		return "STATUS=" + status + "\n", nil

	case "rollback":
		taskID, err := requireOpt(opts, "task")
		if err != nil {
			return "", err
		}
		actor := optStr(opts, "actor", "cli")
		if err := c.tasks.Rollback(ctx, taskID, actor); err != nil {
			return "", err
		}
		return "OK=1\n", nil

	case "policy":
		enable, err := requireOpt(opts, "enable")
		if err != nil {
			return "", err
		}
		if enable != "0" && enable != "1" {
			return "", usagef("policy --enable must be 1 or 0, got %q", enable)
		}
		actor := optStr(opts, "actor", "cli")
		if err := c.tasks.Policy(ctx, enable == "1", actor); err != nil {
			return "", err
		}
		return "OK=1\n", nil

	case "state":
		states, err := c.tasks.State(ctx)
		if err != nil {
			return "", err
		}
		b, err := json.Marshal(stateOutput{
			Stable:   toChannelState(states["stable"]),
			Security: toChannelState(states["security"]),
		})
		if err != nil {
			return "", err
		}
		return string(b) + "\n", nil

	case "manifest":
		taskID, err := requireOpt(opts, "task")
		if err != nil {
			return "", err
		}
		envelope, err := c.tasks.Manifest(ctx, taskID)
		if err != nil {
			return "", err
		}
		return base64.StdEncoding.EncodeToString([]byte(envelope)) + "\n", nil

	default:
		return "", usagef("unknown op %q (want claim|heartbeat|finish|fail|cancel|rollback|policy|state|manifest)", op)
	}
}

// requireOpt returns the value of a required option, or a usage error when it
// is absent or empty.
func requireOpt(opts map[string]string, key string) (string, error) {
	v, ok := opts[key]
	if !ok || v == "" {
		return "", usagef("option --%s is required", key)
	}
	return v, nil
}

// optStr returns the option value or the default when absent/empty.
func optStr(opts map[string]string, key, def string) string {
	if v, ok := opts[key]; ok && v != "" {
		return v
	}
	return def
}

// claimOutput renders the v11 claim success lines in the exact key order
// UpdateTask::execute iterates (task_id→channel→version→sequence→
// artifact_sha256→manifest_sha256→deadline→requested_by→status, keys
// uppercased).
func claimOutput(t *update.Task) string {
	var b strings.Builder
	fmt.Fprintf(&b, "TASK_ID=%s\n", t.TaskID)
	fmt.Fprintf(&b, "CHANNEL=%s\n", t.Channel)
	fmt.Fprintf(&b, "VERSION=%s\n", t.Version)
	fmt.Fprintf(&b, "SEQUENCE=%d\n", t.Sequence)
	fmt.Fprintf(&b, "ARTIFACT_SHA256=%s\n", t.ArtifactSHA256)
	fmt.Fprintf(&b, "MANIFEST_SHA256=%s\n", t.ManifestSHA256)
	fmt.Fprintf(&b, "DEADLINE=%s\n", t.Deadline.UTC().Format(dbTimeLayout))
	fmt.Fprintf(&b, "REQUESTED_BY=%d\n", t.RequestedBy)
	fmt.Fprintf(&b, "STATUS=%s\n", t.Status)
	return b.String()
}

// stateOutput is the v11 update:task state op JSON shape:
// {"stable": {row}, "security": {row}}.
type stateOutput struct {
	Stable   channelState `json:"stable"`
	Security channelState `json:"security"`
}

// channelState is the JSON view of one update_site_state row, keyed by the v11
// column names (snake_case) with datetime fields as "Y-m-d H:i:s" strings or
// null and auto_install_security as 0/1.
type channelState struct {
	Channel             string  `json:"channel"`
	HighestSequence     int64   `json:"highest_sequence"`
	LatestVersion       *string `json:"latest_version"`
	LatestSeverity      *string `json:"latest_severity"`
	LatestPublishedAt   *string `json:"latest_published_at"`
	LatestExpiresAt     *string `json:"latest_expires_at"`
	ManifestSHA256      *string `json:"manifest_sha256"`
	TrustDocSHA256      *string `json:"trust_doc_sha256"`
	TrustIssuedAt       *string `json:"trust_issued_at"`
	State               string  `json:"state"`
	StagedVersion       *string `json:"staged_version"`
	StagedSHA256        *string `json:"staged_sha256"`
	StagedAt            *string `json:"staged_at"`
	InstallTaskID       *string `json:"install_task_id"`
	LastCheckedAt       *string `json:"last_checked_at"`
	LastError           *string `json:"last_error"`
	AutoInstallSecurity int     `json:"auto_install_security"`
}

func toChannelState(st update.State) channelState {
	return channelState{
		Channel:             st.Channel,
		HighestSequence:     st.HighestSequence,
		LatestVersion:       strPtrOrNil(st.LatestVersion),
		LatestSeverity:      strPtrOrNil(st.LatestSeverity),
		LatestPublishedAt:   timePtrOrNil(st.LatestPublishedAt),
		LatestExpiresAt:     timePtrOrNil(st.LatestExpiresAt),
		ManifestSHA256:      strPtrOrNil(st.ManifestSHA256),
		TrustDocSHA256:      strPtrOrNil(st.TrustDocSHA256),
		TrustIssuedAt:       timePtrOrNil(st.TrustIssuedAt),
		State:               st.State,
		StagedVersion:       strPtrOrNil(st.StagedVersion),
		StagedSHA256:        strPtrOrNil(st.StagedSHA256),
		StagedAt:            timePtrOrNil(st.StagedAt),
		InstallTaskID:       strPtrOrNil(st.InstallTaskID),
		LastCheckedAt:       timePtrOrNil(st.LastCheckedAt),
		LastError:           strPtrOrNil(st.LastError),
		AutoInstallSecurity: boolToInt(st.AutoInstallSecurity),
	}
}

func strPtrOrNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func timePtrOrNil(t time.Time) *string {
	if t.IsZero() {
		return nil
	}
	s := t.UTC().Format(dbTimeLayout)
	return &s
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
