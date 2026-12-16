// Package thread implements the D14 AI find-movie conversation thread
// (ai_thread) ownership slice of v11 AiThreadService
// (app/common/service/aichat/AiThreadService.php): the list / show / archive /
// delete operations together with the AiThreadOwner ownership model.
//
// Ownership is the central invariant (issue #1178):
//
//   - a logged-in member owns threads by user_id;
//   - a guest owns threads by client_id (the X-Client-Id header), which must
//     match ^[A-Za-z0-9_-]{8,64}$ — a non-empty value that does not match is
//     422 validation_failed;
//   - a guest without a client id is anonymous and owns nothing (list is empty,
//     every show/archive/delete is 404).
//
// A thread that is not owned by the caller is always 404 not_found — the
// contract deliberately does not distinguish "does not exist" from "not yours"
// (v11 AiThreadService::findOwned). Deletion is a physical delete of the thread
// and all of its messages in one transaction; ai_thread has no soft-delete
// column (migration 20261015117801). Each thread is capped at MaxMessages (40)
// messages; the enforcement point (AiThreadService::resolveForTurn) lives in the
// ResponsesService slice (S1401) and is out of scope here — this package only
// exports the constant, the ai_thread_message_limit sentinel and the
// ExceedsLimit helper.
//
// Persistence is expressed through the Repository interface and backed by
// MemoryStore for tests and local dev; the GORM adapter and the HTTP
// controller/envelope wiring are left to the integrator (as with the sibling
// ai/suggestion slice). No database, network, model or member-image service is
// touched here.
package thread

import (
	"errors"
	"regexp"
)

// ClientIDPattern is the accepted X-Client-Id shape (v11
// AiThreadOwner::CLIENT_ID_PATTERN): 8-64 ASCII letters, digits, underscore or
// hyphen.
var ClientIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

// UIDPattern is the outward thread id shape (v11 AiThreadService::findOwned):
// "thr_" followed by 24 lowercase hex characters.
var UIDPattern = regexp.MustCompile(`^thr_[0-9a-f]{24}$`)

// ValidClientID reports whether s matches the X-Client-Id shape.
func ValidClientID(s string) bool { return ClientIDPattern.MatchString(s) }

// MaxMessages is the per-thread message cap (v11 AiThreadService::MAX_MESSAGES):
// one question+answer turn counts as 2 messages.
const MaxMessages = 40

// ListLimit is the maximum number of threads List returns (v11
// AiThreadService::LIST_LIMIT).
const ListLimit = 20

// Status is the ai_thread.status tinyint (v11 AiThreadService::STATUS_*).
type Status int8

const (
	// StatusActive is 1: 正常（活动）会话.
	StatusActive Status = 1
	// StatusArchived is 2: 已归档会话.
	StatusArchived Status = 2
)

// Valid reports whether s is one of the two defined states.
func (s Status) Valid() bool { return s == StatusActive || s == StatusArchived }

// ThreadOwner is the ownership identity of a thread (v11 AiThreadOwner): a
// member is identified by UserID, a guest by ClientID (the X-Client-Id header).
// Only one is effective; a guest without a client id is anonymous and owns
// nothing.
type ThreadOwner struct {
	UserID   int64
	ClientID string
}

// Member returns a member owner identified by userID.
func Member(userID int64) ThreadOwner {
	return ThreadOwner{UserID: userID}
}

// GuestFromClientID builds a guest owner from the X-Client-Id header value,
// mirroring AiThreadOwner::fromRequest's guest branch: an empty value yields an
// anonymous owner; a value matching ClientIDPattern yields a guest owner; a
// non-empty value that does not match yields ErrValidation (422).
func GuestFromClientID(clientID string) (ThreadOwner, error) {
	if clientID == "" {
		return ThreadOwner{}, nil
	}
	if !ValidClientID(clientID) {
		return ThreadOwner{}, ErrValidation
	}
	return ThreadOwner{ClientID: clientID}, nil
}

// IsMember reports whether the owner is a logged-in member.
func (o ThreadOwner) IsMember() bool { return o.UserID > 0 }

// IsAnonymous reports whether the owner is a guest without a client id (owns
// nothing).
func (o ThreadOwner) IsAnonymous() bool { return o.UserID <= 0 && o.ClientID == "" }

// Thread is one ai_thread row (internal persistence shape). ID is the internal
// auto-increment primary key; UID is the outward id exposed to clients.
type Thread struct {
	ID             int64
	UID            string
	UserID         int64
	ClientID       string
	Title          string
	SearchMode     string
	Status         Status
	MessageCount   int
	LastResponseID string
	CreatedAt      string
	UpdatedAt      string
}

// Message is one ai_thread_message row. Payload and Context hold the raw JSON
// text (nil = NULL).
type Message struct {
	ID         int64
	ThreadID   int64
	ResponseID string
	Role       string
	Content    string
	Payload    *string
	Context    *string
	CreatedAt  string
}

// ThreadView is the outward thread shape (v11 present()): the id is the uid,
// status is folded into the archived boolean, and user_id/client_id are hidden.
type ThreadView struct {
	ID             string
	Title          string
	SearchMode     string
	Archived       bool
	MessageCount   int
	LastResponseID string
	CreatedAt      string
	UpdatedAt      string
}

// MessageView is the outward message shape (v11 show() message mapping).
type MessageView struct {
	ID         int64
	ResponseID string
	Role       string
	Content    string
	Payload    any
	CreatedAt  string
}

// ThreadDetail is Show's return: the thread view plus its messages ordered by
// id ascending.
type ThreadDetail struct {
	ThreadView
	Messages []MessageView
}

// ExceedsLimit reports whether appending `additional` messages to a thread that
// already has messageCount messages would exceed MaxMessages, mirroring v11
// resolveForTurn's `message_count + 2 > MAX_MESSAGES` check.
func ExceedsLimit(messageCount, additional int) bool {
	return messageCount+additional > MaxMessages
}

// Error is a structured thread failure. Code is a v11 ErrorCode machine name so
// the HTTP adapter maps it 1:1 (e.g. not_found → 404).
type Error struct{ Code string }

func (e *Error) Error() string { return e.Code }

// Code returns the machine code of err, or "" if err is not a thread Error
// (possibly wrapped). It is the assertion hook for tests and HTTP adapters.
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// Sentinel failures, each carrying the v11 ErrorCode machine string
// (app/common/enum/ErrorCode.php).
var (
	// ErrValidation mirrors validation_failed (422): a non-empty X-Client-Id
	// that does not match ClientIDPattern.
	ErrValidation = &Error{Code: "validation_failed"}
	// ErrNotFound mirrors not_found (404): anonymous owner, malformed uid, or a
	// thread that is absent or not owned by the caller (indistinguishable).
	ErrNotFound = &Error{Code: "not_found"}
	// ErrMessageLimit mirrors ai_thread_message_limit (409): a thread has hit
	// MaxMessages. The enforcement point (resolveForTurn) is in the
	// ResponsesService slice; this package only exposes the sentinel.
	ErrMessageLimit = &Error{Code: "ai_thread_message_limit"}
)
