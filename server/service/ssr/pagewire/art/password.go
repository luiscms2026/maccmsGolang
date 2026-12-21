package art

import (
	"context"
	"fmt"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/artpage"
	"github.com/redis/go-redis/v9"
)

// passwordUnlock is the production artpage.PasswordUnlock: it checks the
// Valkey unlock evidence the public password-verify endpoint sets (v11
// PasswordUnlockService::isUnlocked, key pwdok:art:view:{id}:{identity}).
// The identity is u:{user_id} for members; a guest (user_id 0) can never hold
// a matching key (the browser's guest evidence is IP-keyed and the internal
// page request carries no client IP), so guests stay locked — fail-closed.
type passwordUnlock struct {
	client redis.UniversalClient
	prefix string
}

// NewPasswordUnlock returns a production PasswordUnlock over client, or nil
// when client is nil (the service then stays fail-closed).
func NewPasswordUnlock(client redis.UniversalClient, prefix string) artpage.PasswordUnlock {
	if client == nil {
		return nil
	}
	return &passwordUnlock{client: client, prefix: prefix}
}

// IsUnlocked implements artpage.PasswordUnlock.
func (p *passwordUnlock) IsUnlocked(ctx context.Context, artID int32, identity artpage.Identity) (bool, error) {
	key := p.prefix + UnlockKey(artID, identity.UserID)
	n, err := p.client.Exists(ctx, key).Result()
	if err != nil {
		// v11 isUnlocked fails closed on a Valkey outage.
		return false, err
	}
	return n > 0, nil
}

// UnlockKey is the Valkey unlock-evidence key for the art password (v11
// PasswordUnlockService::unlockKey with mid=art, type=view and the member
// identity u:{user_id}).
func UnlockKey(artID int32, userID int64) string {
	return fmt.Sprintf("pwdok:art:view:%d:u:%d", artID, userID)
}

// unlockTTL is v11 PasswordUnlockService::UNLOCK_TTL (2h).
const unlockTTL = 7200 * time.Second
