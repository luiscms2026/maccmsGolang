package mangapage

import "errors"

const (
	CodeNotFound              = "not_found"
	CodeValidationFailed      = "validation_failed"
	CodeForbidden             = "forbidden"
	CodeDependencyUnavailable = "dependency_unavailable"
)

var (
	ErrNotFound              = errors.New("mangapage: not_found")
	ErrValidationFailed      = errors.New("mangapage: validation_failed")
	ErrForbidden             = errors.New("mangapage: forbidden")
	ErrDependencyUnavailable = errors.New("mangapage: dependency_unavailable")
)

func Code(err error) string {
	switch {
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrForbidden):
		return CodeForbidden
	case errors.Is(err, ErrDependencyUnavailable):
		return CodeDependencyUnavailable
	default:
		return ""
	}
}
