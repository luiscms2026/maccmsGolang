package oauth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type States struct{ Client redis.Cmdable }

func (states States) Create(ctx context.Context, provider string) (string, error) {
	var nonce [32]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return "", err
	}
	state := hex.EncodeToString(nonce[:])
	ok, err := states.Client.SetNX(ctx, "oauth:state:"+state, provider, 5*time.Minute).Result()
	if err != nil {
		return "", err
	}
	if !ok {
		return "", ErrStateInvalid
	}
	return state, nil
}
func (states States) Consume(ctx context.Context, state string) (string, bool, error) {
	if len(state) != 64 {
		return "", false, nil
	}
	if _, err := hex.DecodeString(state); err != nil {
		return "", false, nil
	}
	provider, err := states.Client.GetDel(ctx, "oauth:state:"+state).Result()
	if errors.Is(err, redis.Nil) {
		return "", false, nil
	}
	return provider, err == nil, err
}

type MemberStore struct{ DB *gorm.DB }

func (store MemberStore) findUser(ctx context.Context, filter string, value any) (*User, error) {
	var user User
	err := store.DB.WithContext(ctx).Table("user").Select("id,status").Where(filter, value).Take(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &user, err
}
func (store MemberStore) FindUserByID(ctx context.Context, id uint32) (*User, error) {
	return store.findUser(ctx, "id=?", id)
}
func (store MemberStore) FindUserByEmail(ctx context.Context, email string) (*User, error) {
	return store.findUser(ctx, "email=?", email)
}
func (store MemberStore) FindBinding(ctx context.Context, provider, openid string) (*Binding, error) {
	var binding Binding
	err := store.DB.WithContext(ctx).Table("user_oauth").Select("id,uid,provider,openid AS open_id,created_at").Where("provider=? AND openid=?", provider, openid).Take(&binding).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &binding, err
}
func (store MemberStore) ListBindings(ctx context.Context, uid uint32) ([]Binding, error) {
	var bindings []Binding
	err := store.DB.WithContext(ctx).Table("user_oauth").Select("id,uid,provider,created_at").Where("uid=?", uid).Order("id DESC").Find(&bindings).Error
	return bindings, err
}
func (store MemberStore) RunInTx(ctx context.Context, do func(Tx) error) error {
	return store.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error { return do(MemberStore{DB: tx}) })
}
func (store MemberStore) InsertUser(ctx context.Context, member NewUser) (uint32, error) {
	row := struct {
		ID                              uint32
		Name, Password, NickName, Email string
		Status                          uint8
		CreatedAt, UpdatedAt            time.Time
	}{Name: member.Name, Password: member.Password, NickName: member.NickName, Email: member.Email, Status: member.Status}
	if err := store.DB.WithContext(ctx).Table("user").Create(&row).Error; err != nil {
		return 0, err
	}
	err := store.DB.WithContext(ctx).Exec("INSERT INTO user_group_map(user_id,group_id,sort) VALUES(?,2,0)", row.ID).Error
	return row.ID, err
}
func (store MemberStore) InsertBinding(ctx context.Context, uid uint32, provider, openid string) (uint64, error) {
	row := struct {
		ID               uint64
		UID              uint32
		Provider, Openid string
		CreatedAt        time.Time
	}{UID: uid, Provider: provider, Openid: openid}
	err := store.DB.WithContext(ctx).Table("user_oauth").Create(&row).Error
	var duplicate *mysql.MySQLError
	if errors.Is(err, gorm.ErrDuplicatedKey) || errors.As(err, &duplicate) && duplicate.Number == 1062 {
		return 0, ErrBindingDuplicate
	}
	return row.ID, err
}
func (store MemberStore) LockedBindingIDs(ctx context.Context, uid uint32) ([]uint64, error) {
	var ids []uint64
	err := store.DB.WithContext(ctx).Table("user_oauth").Clauses(clause.Locking{Strength: "UPDATE"}).Where("uid=?", uid).Order("id").Pluck("id", &ids).Error
	return ids, err
}
func (store MemberStore) UserPassword(ctx context.Context, uid uint32) (string, error) {
	var row struct{ Password string }
	err := store.DB.WithContext(ctx).Table("user").Select("password").Clauses(clause.Locking{Strength: "UPDATE"}).Where("id=?", uid).Take(&row).Error
	return row.Password, err
}
func (store MemberStore) DeleteBinding(ctx context.Context, id uint64) error {
	return store.DB.WithContext(ctx).Exec("DELETE FROM user_oauth WHERE id=?", id).Error
}
