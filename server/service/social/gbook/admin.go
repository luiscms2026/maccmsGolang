package gbook

import "context"

// Reply writes the admin reply on a gbook row, touching only reply/replied_at.
// It mirrors v11 GbookService::reply()/adminUpdate(): the reply is XSS-filtered
// (mac_filter_xss) and must fit the reply column width; a non-empty reply
// (other than the literal "0") stamps replied_at with the current time. The
// content (正文) is never modified — the admin reply cannot edit the body, so a
// non-admin or an admin alike has no path through this slice to rewrite it. A
// missing id returns ErrNotFound.
//
// The "reply is required" shape rule lives in the HTTP validate layer (v11
// GbookReplyValidate `require|max:1000`); like v11 adminUpdate this service
// accepts an empty reply and clears it (leaving replied_at untouched), so the
// adapter must reject the empty case before calling.
func (s *Service) Reply(ctx context.Context, id int64, reply string) (*DTO, error) {
	if _, found, err := s.store.GetByID(ctx, id); err != nil {
		return nil, err
	} else if !found {
		return nil, ErrNotFound
	}

	stored, err := assertFits(FilterXss(reply), ContentColLen)
	if err != nil {
		return nil, err
	}
	var repliedAt *string
	if stored != "" && stored != "0" {
		ts := s.now().Format("2006-01-02 15:04:05")
		repliedAt = &ts
	}

	updated, err := s.store.UpdateReply(ctx, id, stored, repliedAt)
	if err != nil {
		return nil, err
	}
	return readDTO(updated), nil
}

// Approve sets status=1 on the given pending (status=0) rows and returns the
// number of rows actually changed. Ids already approved or missing are no-ops,
// so a repeated call returns 0 (idempotent), mirroring v11 approve()'s
// conditional `where status=0`.
func (s *Service) Approve(ctx context.Context, ids []int64) (int, error) {
	return s.store.Approve(ctx, ids)
}

// Reject sets status=0 on the given visible (status=1) rows and returns the
// number of rows actually changed. It covers both "驳回一条待审留言" and
// "撤回一条已通过留言" because gbook.status has only two states; a repeated
// call returns 0 (idempotent), mirroring v11 reject()'s conditional
// `where status=1`.
func (s *Service) Reject(ctx context.Context, ids []int64) (int, error) {
	return s.store.Reject(ctx, ids)
}

// Delete physically deletes the given rows and returns the number deleted. A
// nil ids deletes every row (v11 一键清空, `all=1`). The HTTP adapter validates
// ids are non-empty positive ints (<=1000) before this call.
func (s *Service) Delete(ctx context.Context, ids []int64) (int, error) {
	return s.store.Delete(ctx, ids)
}

// readDTO builds the read-path DTO of a persisted row: content and reply are
// restored one level (safe to render raw), replied_at is "" when null. Unlike
// toDTO (the submit path), user_name is the stored name snapshot and reply is
// the stored reply rather than the always-empty submit reply.
func readDTO(row *Row) *DTO {
	dto := &DTO{
		ID:        row.ID,
		RID:       row.RID,
		UserID:    row.UserID,
		UserName:  row.Name,
		Content:   Restore(row.Content),
		Status:    row.Status,
		Reply:     Restore(row.Reply),
		CreatedAt: row.CreatedAt,
	}
	if row.RepliedAt != nil {
		dto.RepliedAt = *row.RepliedAt
	}
	return dto
}
