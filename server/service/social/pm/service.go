package pm

import (
	"context"
	"sort"
	"time"
)

// Repository is the persistence boundary for the one-sided deletion and
// visibility slice. A GORM adapter implements it against the `user_pm` table;
// the in-memory implementation in pm_test.go backs tests and local dev.
//
// The visibility predicate (Message.VisibleTo) is owned by the service, so the
// adapter returns raw, unfiltered rows for a user's conversations and the
// service applies the per-side rule in Go. The write operations below carry
// their v11 WHERE clauses exactly.
type Repository interface {
	// ListForUser returns every user_pm row the given user participates in
	// (from_uid=userID OR to_uid=userID), unfiltered by visibility. Order is
	// unspecified; the service sorts and filters.
	ListForUser(ctx context.Context, userID int64) ([]Message, error)

	// DeleteForSender marks deleted_by_from=1 on rows where from_uid=fromUID
	// and to_uid=toUID (the sender hides messages they sent to toUID).
	DeleteForSender(ctx context.Context, fromUID, toUID int64) error

	// DeleteForRecipient marks deleted_by_to=1 on rows where from_uid=fromUID
	// and to_uid=toUID (the recipient hides messages they received from
	// fromUID).
	DeleteForRecipient(ctx context.Context, fromUID, toUID int64) error

	// MarkRead sets is_read=1 on rows where to_uid=toUID and from_uid=fromUID
	// that are still unread and not deleted by the recipient
	// (is_read=0 AND deleted_by_to=0), mirroring PmService::markRead. It
	// returns the number of rows changed.
	MarkRead(ctx context.Context, toUID, fromUID int64) (int, error)
}

// Service implements the D11 pm one-sided deletion visibility slice.
type Service struct {
	repo Repository
}

// New returns a Service backed by repo.
func New(repo Repository) *Service {
	return &Service{repo: repo}
}

// DeleteConversation soft-deletes the conversation between userID and peerID
// for userID only, mirroring PmService::deleteConversation: it marks the
// caller's sent messages (deleted_by_from=1) and the caller's received
// messages (deleted_by_to=1). The peer's view is untouched. It is idempotent:
// re-deleting an already-deleted conversation changes nothing.
func (s *Service) DeleteConversation(ctx context.Context, userID, peerID int64) error {
	if err := s.repo.DeleteForSender(ctx, userID, peerID); err != nil {
		return err
	}
	return s.repo.DeleteForRecipient(ctx, peerID, userID)
}

// UnreadCount returns the number of messages the user has received, not yet
// read, not deleted on their side and not blocked, mirroring the v11
// PmService::unreadCount WHERE clause literally
// (to_uid=userID AND is_read=0 AND deleted_by_to=0 AND status=1).
//
// It intentionally does not reuse VisibleTo: VisibleTo encodes the two-way OR
// of the visibility clause, which for an abnormal self-message row
// (from_uid==to_uid, deleted_by_to=1, deleted_by_from=0) would still match via
// the from_uid branch and over-count. v11 unreadCount requires deleted_by_to=0
// unconditionally, so this method asserts the recipient-side flag directly.
func (s *Service) UnreadCount(ctx context.Context, userID int64) (int, error) {
	rows, err := s.repo.ListForUser(ctx, userID)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, m := range rows {
		if m.ToUID == userID && !m.IsRead && !m.DeletedByTo && m.Status == StatusNormal {
			n++
		}
	}
	return n, nil
}

// MarkRead marks as read every unread, not-deleted-by-recipient message from
// peerID to userID, mirroring PmService::markRead, and returns the number of
// rows changed. Messages the user already deleted on their side are not
// touched.
func (s *Service) MarkRead(ctx context.Context, userID, peerID int64) (int, error) {
	return s.repo.MarkRead(ctx, userID, peerID)
}

// Conversation summarizes one peer from the caller's perspective: the last
// visible message and the number of unread visible messages from that peer.
type Conversation struct {
	PeerID      int64
	LastMessage string    // content of the latest visible message; "" if none
	LastAt      time.Time // created_at of the latest visible message; zero if none
	UnreadCount int
}

// ConversationPage is a paginated conversation list. Page is 1-based.
type ConversationPage struct {
	Items   []Conversation
	Total   int
	Page    int
	PerPage int
}

// Conversations returns the caller's visible conversations grouped by peer,
// ordered by latest-message id descending, mirroring
// PmService::conversations/conversationPage. page/perPage are 1-based and
// clamped to at least 1.
func (s *Service) Conversations(ctx context.Context, userID int64, page, perPage int) (*ConversationPage, error) {
	page, perPage = normalizePage(page, perPage)

	rows, err := s.repo.ListForUser(ctx, userID)
	if err != nil {
		return nil, err
	}

	lastIDByPeer := make(map[int64]int64)
	unreadByPeer := make(map[int64]int)
	for _, m := range rows {
		if !m.VisibleTo(userID) {
			continue
		}
		peer := m.PeerOf(userID)
		if m.ID > lastIDByPeer[peer] {
			lastIDByPeer[peer] = m.ID
		}
		if m.ToUID == userID && !m.IsRead {
			unreadByPeer[peer]++
		}
	}

	peers := make([]int64, 0, len(lastIDByPeer))
	for peer := range lastIDByPeer {
		peers = append(peers, peer)
	}
	sort.SliceStable(peers, func(i, j int) bool {
		return lastIDByPeer[peers[i]] > lastIDByPeer[peers[j]]
	})

	total := len(peers)
	start := (page - 1) * perPage
	if start >= total {
		return &ConversationPage{Items: []Conversation{}, Total: total, Page: page, PerPage: perPage}, nil
	}
	end := start + perPage
	if end > total {
		end = total
	}

	lastByID := make(map[int64]Message)
	for _, m := range rows {
		if m.VisibleTo(userID) {
			lastByID[m.ID] = m
		}
	}

	items := make([]Conversation, 0, end-start)
	for _, peer := range peers[start:end] {
		c := Conversation{
			PeerID:      peer,
			UnreadCount: unreadByPeer[peer],
		}
		if last, ok := lastByID[lastIDByPeer[peer]]; ok {
			c.LastMessage = last.Content
			c.LastAt = last.CreatedAt
		}
		items = append(items, c)
	}

	return &ConversationPage{Items: items, Total: total, Page: page, PerPage: perPage}, nil
}

// MessageItem is the public representation of one message for the
// per-conversation list, mirroring PmService::formatMessage.
type MessageItem struct {
	ID        int64
	FromUID   int64
	ToUID     int64
	Content   string
	IsRead    bool
	Mine      bool // from_uid == viewer
	CreatedAt time.Time
}

// MessagePage is a paginated per-conversation message list. Page is 1-based.
type MessagePage struct {
	Items   []MessageItem
	Total   int
	Page    int
	PerPage int
}

// Messages returns the visible messages between userID and peerID, newest
// first, mirroring PmService::messages (visibleClause AND the two directions,
// order id desc, paginated). page/perPage are 1-based and clamped to at least 1.
func (s *Service) Messages(ctx context.Context, userID, peerID int64, page, perPage int) (*MessagePage, error) {
	page, perPage = normalizePage(page, perPage)

	rows, err := s.repo.ListForUser(ctx, userID)
	if err != nil {
		return nil, err
	}

	items := make([]MessageItem, 0, len(rows))
	for _, m := range rows {
		if !m.VisibleTo(userID) {
			continue
		}
		if !((m.FromUID == userID && m.ToUID == peerID) || (m.FromUID == peerID && m.ToUID == userID)) {
			continue
		}
		items = append(items, toMessageItem(m, userID))
	}
	// v11 orders messages by id desc.
	sort.SliceStable(items, func(i, j int) bool { return items[i].ID > items[j].ID })

	total := len(items)
	start := (page - 1) * perPage
	if start >= total {
		return &MessagePage{Items: []MessageItem{}, Total: total, Page: page, PerPage: perPage}, nil
	}
	end := start + perPage
	if end > total {
		end = total
	}

	return &MessagePage{Items: items[start:end], Total: total, Page: page, PerPage: perPage}, nil
}

// toMessageItem converts a visible Message row to its public DTO.
func toMessageItem(m Message, viewerID int64) MessageItem {
	return MessageItem{
		ID:        m.ID,
		FromUID:   m.FromUID,
		ToUID:     m.ToUID,
		Content:   m.Content,
		IsRead:    m.IsRead,
		Mine:      m.FromUID == viewerID,
		CreatedAt: m.CreatedAt,
	}
}

// normalizePage clamps a 1-based page/perPage pair to at least 1.
func normalizePage(page, perPage int) (int, int) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 1
	}
	return page, perPage
}
