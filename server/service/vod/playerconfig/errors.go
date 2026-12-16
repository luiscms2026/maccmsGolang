package playerconfig

import "errors"

// Machine codes carried by this package's errors. They match the v11 error
// strings (app/common/enum/ErrorCode.php) so the HTTP adapter can map them 1:1
// to status codes: validation_failed 422, not_found 404, the three
// *code_duplicate and *in_use pairs 422.
const (
	CodeValidationFailed        = "validation_failed"
	CodeNotFound                = "not_found"
	CodePlayerCodeDuplicate     = "player_code_duplicate"
	CodePlayerInUse             = "player_in_use"
	CodePlayServerCodeDuplicate = "play_server_code_duplicate"
	CodePlayServerInUse         = "play_server_in_use"
	CodeDownloaderCodeDuplicate = "downloader_code_duplicate"
	CodeDownloaderInUse         = "downloader_in_use"
)

// Service-level sentinel errors. They are returned directly (unwrapped) so
// callers can use errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrValidationFailed = errors.New("playerconfig: validation_failed")
	ErrNotFound         = errors.New("playerconfig: not_found")

	ErrPlayerCodeDuplicate     = errors.New("playerconfig: player_code_duplicate")
	ErrPlayerInUse             = errors.New("playerconfig: player_in_use")
	ErrPlayServerCodeDuplicate = errors.New("playerconfig: play_server_code_duplicate")
	ErrPlayServerInUse         = errors.New("playerconfig: play_server_in_use")
	ErrDownloaderCodeDuplicate = errors.New("playerconfig: downloader_code_duplicate")
	ErrDownloaderInUse         = errors.New("playerconfig: downloader_in_use")
)

// ErrCodeConflict is the store-level duplicate-key conflict surfaced by
// Store.Insert when the uk_code unique index fires (the in-memory analogue of
// MySQL 1062). The service maps it to the kind's *code_duplicate error, exactly
// like v11 insertRow() catching DuplicateException.
var ErrCodeConflict = errors.New("playerconfig: store uk_code conflict")

// duplicateCode maps a kind's ErrCodeConflict to its v11 duplicate machine code.
func (k Kind) duplicateCode() string {
	switch k {
	case KindPlayer:
		return CodePlayerCodeDuplicate
	case KindPlayServer:
		return CodePlayServerCodeDuplicate
	case KindDownloader:
		return CodeDownloaderCodeDuplicate
	}
	return CodeValidationFailed
}

// duplicateErr maps a kind's ErrCodeConflict to its duplicate sentinel error.
func (k Kind) duplicateErr() error {
	switch k {
	case KindPlayer:
		return ErrPlayerCodeDuplicate
	case KindPlayServer:
		return ErrPlayServerCodeDuplicate
	case KindDownloader:
		return ErrDownloaderCodeDuplicate
	}
	return ErrValidationFailed
}

// inUseErr returns the kind's in-use sentinel error (delete rejected because a
// vod line still references the code).
func (k Kind) inUseErr() error {
	switch k {
	case KindPlayer:
		return ErrPlayerInUse
	case KindPlayServer:
		return ErrPlayServerInUse
	case KindDownloader:
		return ErrDownloaderInUse
	}
	return ErrValidationFailed
}

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrPlayerCodeDuplicate):
		return CodePlayerCodeDuplicate
	case errors.Is(err, ErrPlayerInUse):
		return CodePlayerInUse
	case errors.Is(err, ErrPlayServerCodeDuplicate):
		return CodePlayServerCodeDuplicate
	case errors.Is(err, ErrPlayServerInUse):
		return CodePlayServerInUse
	case errors.Is(err, ErrDownloaderCodeDuplicate):
		return CodeDownloaderCodeDuplicate
	case errors.Is(err, ErrDownloaderInUse):
		return CodeDownloaderInUse
	default:
		return ""
	}
}
