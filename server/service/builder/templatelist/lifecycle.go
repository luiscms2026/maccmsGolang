package templatelist

import (
	"context"
	"errors"
	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg/storage"
	"gorm.io/gorm"
	"slices"
	"strings"
)

var ErrInvalidPack = errors.New("template_invalid")
var ErrBuiltin = errors.New("template_builtin_undeletable")
var ErrNotBuiltin = errors.New("template_clear_builtin_only")
var ErrInUse = errors.New("template_in_use")
var ErrEmpty = errors.New("template_site_data_empty")

func (service *Service) Remove(ctx context.Context, db *gorm.DB, dir string, restore bool) (int, error) {
	if !isValidName(dir) {
		return 0, ErrInvalidPack
	}
	builtin := slices.Contains(BuiltinThemes, dir)
	if !restore && builtin {
		return 0, ErrBuiltin
	}
	if restore && !builtin {
		return 0, ErrNotBuiltin
	}
	if !restore {
		var active int64
		if err := db.WithContext(ctx).Table("config").Where("scope=? AND name IN ? AND JSON_UNQUOTE(value)=?", "template", []string{"active", "mobile_active"}, dir).Count(&active).Error; err != nil {
			return 0, err
		}
		if active > 0 {
			return 0, ErrInUse
		}
		if err := db.WithContext(ctx).Table("site").Where("template_dir=? OR mob_template_dir=?", dir, dir).Count(&active).Error; err != nil {
			return 0, err
		}
		if active > 0 {
			return 0, ErrInUse
		}
	}
	prefix := storage.DirPrefix(dir) + "/"
	keys, err := service.store.List(ctx, prefix)
	if err != nil {
		return 0, err
	}
	if len(keys) == 0 {
		if restore {
			return 0, ErrEmpty
		}
		return 0, ErrInvalidPack
	}
	for _, key := range keys {
		if !strings.HasPrefix(key, prefix) {
			return 0, ErrInvalidPack
		}
	}
	for index, key := range keys {
		if err := service.store.Delete(ctx, key); err != nil {
			return index, err
		}
	}
	return len(keys), nil
}
