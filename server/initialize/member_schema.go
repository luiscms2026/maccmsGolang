package initialize

import (
	imagesyncfailure "github.com/flipped-aurora/gin-vue-admin/server/service/schema/image_sync_failure"
	userschema "github.com/flipped-aurora/gin-vue-admin/server/service/schema/user"
	usergroupmapschema "github.com/flipped-aurora/gin-vue-admin/server/service/schema/user_group_map"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// memberSchemaMigrations returns the re-versioned D07/D08 member tables and the
// D15 image_sync_failure table the MOD01 actor browse/admin paths read, so a
// fresh install provisions them. Each schema slice's own Version predates (or
// collides with) the already-applied ledger head, so the integrator assigns a
// strictly-greater version while reusing the slice's exact Up/Down DDL and
// migration name (编号保留给整合人, same convention as user_group's seed).
func memberSchemaMigrations() []versionledger.Migration {
	user := userschema.Migrations()[0]
	user.Version = 20261222000001
	userMap := usergroupmapschema.Migrations()[0]
	userMap.Version = 20261222000002
	syncFail := imagesyncfailure.Migrations()[0]
	syncFail.Version = 20261222000003
	return []versionledger.Migration{user, userMap, syncFail}
}
