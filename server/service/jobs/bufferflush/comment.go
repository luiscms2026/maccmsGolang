package bufferflush

import (
	"context"
	"errors"
	"gorm.io/gorm"
	"strconv"
)

type replyFlusher struct{}

func (replyFlusher) Name() string { return "comment_reply_count" }
func (replyFlusher) UpsertChunk(ctx context.Context, tx *gorm.DB, rows map[string]map[string]uint32) error {
	for member, fields := range rows {
		id, err := strconv.ParseUint(member, 10, 64)
		if err != nil || id == 0 {
			return errors.New("invalid comment counter member")
		}
		if delta := fields["reply_count"]; delta > 0 {
			if err := tx.WithContext(ctx).Table("comment").Where("id=?", id).UpdateColumn("reply_count", gorm.Expr("LEAST(reply_count+?,16777215)", delta)).Error; err != nil {
				return err
			}
		}
	}
	return nil
}
