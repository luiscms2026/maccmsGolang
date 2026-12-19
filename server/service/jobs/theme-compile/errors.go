package themecompile

import "errors"

// ErrNotWired is returned by Command.Run when a required dependency (the
// template Source) is not wired. It is fail-closed: the command reports a
// visible failure rather than faking a successful empty compile.
var ErrNotWired = errors.New("themecompile: source not wired (missing dependency)")
