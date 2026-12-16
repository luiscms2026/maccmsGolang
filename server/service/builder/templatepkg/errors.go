package templatepkg

import "errors"

// Error is a v11 machine-code error, mirroring the pattern used across the
// server/service packages (e.g. builder/templatepkg/storage.Error and
// points/ledger.Error). Code(err) is the assertion hook for tests and HTTP
// adapters; Detail(err) carries the gate's human-readable rejection reasons.
type Error struct {
	Code string
	Msg  string
}

func (e *Error) Error() string {
	if e.Msg != "" {
		return e.Code + ": " + e.Msg
	}
	return e.Code
}

// Code returns the v11 machine code of err, or "" if err is not a templatepkg
// Error (possibly wrapped).
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// Detail returns the human-readable detail of err (the gate's rejection
// reasons), or "" when there is none.
func Detail(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Msg
	}
	return ""
}

// Sentinel failures carrying the v11 ErrorCode machine strings.
var (
	// ErrValidation mirrors `validation_failed` (422): invalid dir name or
	// relpath (path traversal / extension outside the editable whitelist), or a
	// non-17-digit history timestamp.
	ErrValidation = &Error{Code: "validation_failed"}
	// ErrNotFound mirrors `not_found` (404): the file or history snapshot does
	// not exist.
	ErrNotFound = &Error{Code: "not_found"}
	// ErrTemplateInvalid mirrors `template_invalid` (422): the package dir does
	// not exist (no current pointer and no installed version).
	ErrTemplateInvalid = &Error{Code: "template_invalid"}
	// ErrTemplateFileRejected mirrors `template_file_rejected` (422): the content
	// was rejected by the ThemeGate equivalent (or the server-code guard for
	// non-twig files). Use rejected(detail) to carry the rejection reasons.
	ErrTemplateFileRejected = &Error{Code: "template_file_rejected"}
)

// rejected returns a template_file_rejected error carrying the gate's reasons.
func rejected(detail string) *Error {
	return &Error{Code: "template_file_rejected", Msg: detail}
}
