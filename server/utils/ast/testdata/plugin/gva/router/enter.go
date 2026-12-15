package router

import "github.com/flipped-aurora/gin-vue-admin/server/plugin/gva/api"

var (
	Router  = new(router)
	apiInfo = api.Api.Info
)

type router struct{ Info info }
