package actor

import (
	"context"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/content"
)

func (manager *Manager) Batch(ctx context.Context, ids []int32, set map[string]any) (content.BatchResult, error) {
	result, err := content.ApplyBatch(ctx, manager.txDB, manager.invalidator, content.Actor, ids, set)
	switch err {
	case content.ErrBatchInvalid:
		err = ErrValidationFailed
	case content.ErrBatchType:
		err = ErrTypeInvalid
	case content.ErrBatchStore:
		err = errMissingDependency
	}
	return result, err
}
