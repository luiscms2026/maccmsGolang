package initialize

import (
	artschema "github.com/flipped-aurora/gin-vue-admin/server/service/schema/art"
	arti18n "github.com/flipped-aurora/gin-vue-admin/server/service/schema/art_i18n"
	contentrelation "github.com/flipped-aurora/gin-vue-admin/server/service/schema/content_relation"
	contentunlock "github.com/flipped-aurora/gin-vue-admin/server/service/schema/content_unlock"
	"github.com/flipped-aurora/gin-vue-admin/server/service/schema/versionledger"
)

// artSchemaMigrations returns the re-versioned ART01 article tables the
// artpage / catalog/art slices read/write: art (main table), art_i18n
// (translations) and content_relation (article relations). Their schema-slice
// Versions predate the already-applied ledger head, so the integrator assigns
// strictly-greater versions while reusing each slice's exact Up/Down DDL and
// migration name (编号保留给整合人, same convention as memberSchemaMigrations).
func artSchemaMigrations() []versionledger.Migration {
	art := artschema.Migrations()[0]
	art.Version = 20261222000004
	i18n := arti18n.Migrations()[0]
	i18n.Version = 20261222000005
	rel := contentrelation.Migrations()[0]
	rel.Version = 20261222000006
	unlock := contentunlock.Migrations()[0]
	unlock.Version = 20261222000007
	return []versionledger.Migration{art, i18n, rel, unlock}
}
