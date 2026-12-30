package contentbatch

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/content"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ops/audit"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type SheetActor interface {
	Resolve(*gin.Context) (uint, *permissions.Set, error)
}
type SheetCreate func(context.Context, content.SheetRow) error

func RegisterSheet(group *gin.RouterGroup, resource string, db *gorm.DB, actor SheetActor, inv content.WriteInvalidator, create SheetCreate) {
	fail := func(request *gin.Context, status int, code string) {
		request.AbortWithStatusJSON(status, response.Response{Code: response.ERROR, Data: gin.H{"error": code}, Msg: http.StatusText(status)})
	}
	for _, method := range []string{"GET", "POST"} {
		operation := "export"
		if method == "POST" {
			operation = "import"
		}
		path := resource + "s/" + operation
		group.Handle(method, path, func(request *gin.Context) {
			admin, grants, err := actor.Resolve(request)
			if err != nil || !grants.Allows(permissions.Action{Path: "/admin/" + path, Method: method}) {
				fail(request, 403, "forbidden")
				return
			}
			ctx := request.Request.Context()
			if method == "GET" {
				format := "csv"
				limit := 5000
				query := db.WithContext(ctx).Table(resource).Select("id,name,type_id").Where("recycled_at IS NULL")
				for key, values := range request.Request.URL.Query() {
					if len(values) != 1 {
						fail(request, 422, "validation_failed")
						return
					}
					value := values[0]
					switch key {
					case "format":
						format = value
						if format != "csv" && format != "xlsx" {
							fail(request, 422, "validation_failed")
							return
						}
					case "max":
						number, err := strconv.Atoi(value)
						if err != nil {
							fail(request, 422, "validation_failed")
							return
						}
						limit = min(10000, max(1, number))
					case "type_id", "status":
						number, err := strconv.ParseUint(value, 10, 16)
						if err != nil || key == "status" && number > 4 {
							fail(request, 422, "validation_failed")
							return
						}
						query = query.Where(key+"=?", number)
					default:
						fail(request, 422, "validation_failed")
						return
					}
				}
				var rows []content.SheetRow
				if err := query.Order("id DESC").Limit(limit).Find(&rows).Error; err != nil {
					fail(request, 500, "internal_error")
					return
				}
				data, err := content.EncodeSheet(resource, format, rows)
				if err != nil {
					fail(request, 500, "internal_error")
					return
				}
				summary, _ := json.Marshal(gin.H{"format": format, "rows": len(rows)})
				if err := audit.NewGormStore(db).Insert(ctx, &audit.Row{AdminID: uint64(admin), Action: resource + "/export", TargetResource: &resource, RequestSummary: string(summary), Success: 1, CreatedAt: time.Now().Format("2006-01-02 15:04:05")}); err != nil {
					fail(request, 500, "audit_failed")
					return
				}
				mime := "text/csv; charset=utf-8"
				if format == "xlsx" {
					mime = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
				}
				request.Header("Content-Disposition", "attachment; filename="+resource+"."+format)
				request.Header("Cache-Control", "no-store")
				request.Data(200, mime, data)
				return
			}
			request.Request.Body = http.MaxBytesReader(request.Writer, request.Request.Body, content.MaxSheetBytes+65536)
			file, header, err := request.Request.FormFile("file")
			if err != nil {
				fail(request, 422, "validation_failed")
				return
			}
			defer file.Close()
			data, err := io.ReadAll(io.LimitReader(file, content.MaxSheetBytes+1))
			if err != nil {
				fail(request, 422, "validation_failed")
				return
			}
			extension := strings.TrimPrefix(strings.ToLower(filepath.Ext(header.Filename)), ".")
			result, err := content.ImportSheet(resource, extension, data, func(row content.SheetRow) error {
				if row.ID == 0 {
					return create(ctx, row)
				}
				return content.UpdateSheetRow(ctx, db, inv, resource, row)
			})
			if err != nil {
				fail(request, 422, "validation_failed")
				return
			}
			response.OkWithData(result, request)
		})
	}
}
