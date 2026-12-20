package staticbuild

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Command implements the `static:build` command handler (v11
// app/common/command/StaticBuild.php): the real command layer that validates
// the --scope option, resolves the effective --limit (the CLI default-limit
// lookup when the option is omitted), runs the build body (Service.Build) and
// renders the command output. A non-nil Run error maps to a non-zero exit code
// (a visible failure recorded in schedule_run.output), never a silent no-op and
// never a fake success.
//
// The build body lives in Service.Build (this package's service.go), which
// re-validates scope/limit and checks config.static.enabled itself — the v11
// two-layer defense: the command layer and the service layer each guard the
// same invariants independently, so a bug deleting one check still surfaces as
// a clean error rather than an uncaught panic or a silent success.
//
// The two validation error messages are deliberately different so the two
// layers can be told apart: the command layer's carry the `--scope`/`--limit`
// CLI prefixes, the service layer's do not (v11 StaticBuild's documentation).
//
// Scheduler registration is the integrator's serial wiring: this package only
// exposes the handler the schedule command runner dispatches to (and the
// ParseArgs helper for the CLI/manual form `static:build --scope=... --limit=…
// `). static:build is a manual command in v11 (not a scheduled task); whether
// and how it is registered is decided by the 16-jobs integrator, not here.
type Command struct {
	build  *Service
	config Config
}

// NewCommand returns a Command over the same dependencies the Service needs.
// All dependencies are required; Run fails closed (ErrNotWired) when any is
// nil.
func NewCommand(urlRule URLRule, domains DomainProvider, content ContentStore, meta MetaProvider, store ObjectStore, config Config) *Command {
	return &Command{
		build:  New(urlRule, domains, content, meta, store, config),
		config: config,
	}
}

// Run executes static:build and returns its rendered output. scope is the
// parsed --scope value; limit is the parsed --limit value (nil resolves the
// per-scope config.static.default_limit_<scope>). A non-nil error means the
// command failed and the caller must surface a non-zero exit code — never
// treat it as a silent skip. A successful no-op (the "no_domain" skip) returns
// a nil error with the skip message, mirroring v11's exit-0 skip.
func (c *Command) Run(ctx context.Context, scope string, limit *int) (string, error) {
	if c == nil || c.build == nil || c.config == nil {
		return "", ErrNotWired
	}

	// CLI-layer scope validation (v11 StaticBuild::execute, message carries
	// the --scope prefix).
	if !IsValidScope(scope) {
		return "", errors.New("--scope 必须是 home、type、vod 之一")
	}

	// CLI-layer limit resolution (v11 StaticBuild::resolveLimit).
	resolved, err := c.resolveLimit(ctx, scope, limit)
	if err != nil {
		return "", err
	}

	res, err := c.build.Build(ctx, scope, resolved, nil)
	if err != nil {
		return "", err
	}
	return renderOutput(res), nil
}

// resolveLimit applies v11 StaticBuild::resolveLimit: scope=home is always 1
// (the explicit option is ignored); otherwise an explicit --limit wins, else
// config.static.default_limit_type / default_limit_vod. A malformed explicit
// limit (< 1) is a command-layer failure with the --limit prefix (the service
// would reject it too, but the command catches it first).
func (c *Command) resolveLimit(ctx context.Context, scope string, limit *int) (int, error) {
	if scope == ScopeHome {
		return 1, nil
	}
	if limit != nil {
		if *limit < 1 {
			return 0, errors.New("--limit 必须是正整数")
		}
		return *limit, nil
	}

	cfg, err := c.config.StaticConfig(ctx)
	if err != nil {
		return 0, fmt.Errorf("static:build: read static config: %w", err)
	}
	if scope == ScopeType {
		return cfg.DefaultLimitType, nil
	}
	return cfg.DefaultLimitVod, nil
}

// renderOutput renders the v11 command output (StaticBuild::execute's <info>
// lines, console markup stripped — schedule_run.output is plain text). A skip
// reports the reason; otherwise the scope/domain/generated/limit/interrupted
// summary.
func renderOutput(res Result) string {
	if res.SkippedReason != "" {
		return "未生成任何产物：" + res.SkippedReason
	}
	interrupted := "no"
	if res.Interrupted {
		interrupted = "yes"
	}
	return fmt.Sprintf("scope=%s domain=%s generated=%d limit=%d interrupted=%s",
		res.Scope, res.Domain, res.Generated, res.Limit, interrupted)
}

// ParseArgs parses the CLI form `static:build --scope=<home|type|vod>
// [--limit=N]` from a command argument list. It returns:
//
//   - (scope, nil, nil) when --scope is present (and --limit is absent),
//     with scope as the raw string (validated by the command layer);
//   - (scope, &n, nil) when --limit=N is also present and N is an integer
//     (the range is validated by the command/service layers);
//   - ("", nil, error) when --scope is missing, or any option is malformed —
//     a fail-closed parse error, never a silent default.
//
// The Go schedule runner dispatches by registry key with no CLI arguments, so
// the production path supplies scope/limit directly; ParseArgs exists for the
// command-line/manual form and the acceptance tests.
func ParseArgs(args []string) (scope string, limit *int, err error) {
	for _, arg := range args {
		switch {
		case strings.HasPrefix(arg, "--scope="):
			scope = strings.TrimPrefix(arg, "--scope=")
		case arg == "--scope":
			return "", nil, errors.New("static:build: --scope requires a value (--scope=<home|type|vod>)")
		case strings.HasPrefix(arg, "--limit="):
			v := strings.TrimPrefix(arg, "--limit=")
			n, err := strconv.Atoi(v)
			if err != nil {
				return "", nil, fmt.Errorf("static:build: invalid --limit %q: must be an integer", v)
			}
			limit = &n
		case arg == "--limit":
			return "", nil, errors.New("static:build: --limit requires a value (--limit=N)")
		default:
			return "", nil, fmt.Errorf("static:build: unknown argument %q", arg)
		}
	}
	if scope == "" {
		return "", nil, errors.New("static:build: missing --scope (--scope=<home|type|vod>)")
	}
	return scope, limit, nil
}
