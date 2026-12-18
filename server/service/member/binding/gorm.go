package binding

import (
	"context"
	"time"

	"gorm.io/gorm"
)

// dtLayout is v11's second-precision SQL datetime layout for the
// user.updated_at stamp carried by every write this adapter issues (v11
// date('Y-m-d H:i:s')). The column is TEXT in SQLite and DATETIME in MySQL;
// both accept this literal, and the migration layer owns the real column type.
const dtLayout = "2006-01-02 15:04:05"

// GormStore is the production Store adapter over the v11 `user` table's
// phone/email contact columns. It implements Store so binding.Service's
// TransferContact and Unbind run against real rows:
//
//   - RunInTx wraps the two writes of TransferContact (clear every holder of
//     value, then set it on the actor) in one gorm.Transaction, so a failure
//     of the second write rolls the first back — both parties are left
//     unchanged (G07 write-interruption branch);
//   - ClearOwnContact is unbind's single write.
//
// Each write stamps updated_at with one second-precision timestamp. RunInTx
// computes it once per transaction and reuses it for both statements, exactly
// like v11 UserBindService::transferContact's single `$now`; ClearOwnContact
// computes its own (v11 unbind calls date() per update). The adapter touches
// only these columns — the migration layer owns the real `user` schema and the
// full row shape.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore { return &GormStore{db: db} }

var _ Store = (*GormStore)(nil)

// RunInTx implements Store. It executes fn inside one gorm.Transaction carrying
// ctx; the transaction commits only when fn returns nil, otherwise every write
// issued through the callback's Tx is rolled back.
func (g *GormStore) RunInTx(ctx context.Context, fn func(tx Tx) error) error {
	return g.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return fn(&gormTx{tx: tx, now: time.Now().Format(dtLayout)})
	})
}

// ClearOwnContact implements Store: unbind's single write. It sets the given
// column to the empty string on the row with id userID and stamps updated_at.
// An unknown id updates zero rows and still succeeds, matching v11 unbind's
// idempotent no-op.
func (g *GormStore) ClearOwnContact(ctx context.Context, userID uint64, column string) error {
	col, err := contactColumn(column)
	if err != nil {
		return err
	}
	return g.db.WithContext(ctx).
		Exec(`UPDATE user SET `+col+` = '', updated_at = ? WHERE id = ?`,
			time.Now().Format(dtLayout), userID).Error
}

// gormTx is the transaction-scoped writer handed to RunInTx's callback. It
// carries the transaction handle and the single now timestamp shared by both
// statements (v11 transferContact computes one `$now` before the transaction).
type gormTx struct {
	tx  *gorm.DB
	now string
}

// ClearContact implements Tx: v11 transferContact's first write. It sets the
// column to the empty string on every row currently holding value, with no
// id <> userID filter — clearing every holder, including the actor, who is then
// written back by SetContact.
func (t *gormTx) ClearContact(column, value string) error {
	col, err := contactColumn(column)
	if err != nil {
		return err
	}
	return t.tx.Exec(`UPDATE user SET `+col+` = '', updated_at = ? WHERE `+col+` = ?`, t.now, value).Error
}

// SetContact implements Tx: UPDATE user SET col=value WHERE id=userID — v11
// transferContact's second write, stamped with the same now as ClearContact.
func (t *gormTx) SetContact(userID uint64, column, value string) error {
	col, err := contactColumn(column)
	if err != nil {
		return err
	}
	return t.tx.Exec(`UPDATE user SET `+col+` = ?, updated_at = ? WHERE id = ?`, value, t.now, userID).Error
}

// contactColumn maps a validated channel to its SQL column literal on the user
// table. It returns ErrValidationFailed for any other string — the same gate
// binding.Service applies via ValidateChannel — so a caller can never smuggle
// SQL through the column argument (the column literal is always one of the two
// fixed identifiers).
func contactColumn(channel string) (string, error) {
	switch channel {
	case ChannelPhone:
		return "phone", nil
	case ChannelEmail:
		return "email", nil
	default:
		return "", ErrValidationFailed
	}
}
