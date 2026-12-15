package sites

import "time"

// Domain is one `domain` table row (migration 20260919000303_create_domain_table.php).
// It is the whitelist the DomainResolver trusts: `domain` stores the
// normalized value (lowercase, no trailing dot, no port, IDN→punycode) and is
// protected by the `uk_domain` unique index; `bind_id` is nullable with no
// foreign key (existence is checked in the service before write).
type Domain struct {
	ID        int64     `gorm:"column:id;primaryKey;autoIncrement"`
	Domain    string    `gorm:"column:domain;size:255;not null;uniqueIndex:uk_domain"`
	BindType  string    `gorm:"column:bind_type;size:10;not null"`
	BindID    *int64    `gorm:"column:bind_id"`
	Status    uint8     `gorm:"column:status;not null"`
	Sort      uint16    `gorm:"column:sort;not null"`
	CreatedAt time.Time `gorm:"column:created_at"`
	UpdatedAt time.Time `gorm:"column:updated_at"`
}

// TableName returns the literal v11 table name.
func (Domain) TableName() string { return "domain" }

// Site is one `site` table row (migration 20260924000601_create_site_table.php).
// It carries the site-level attributes that are not domain strings: the PC/WAP
// domain ownership is expressed entirely through the `domain` table's
// bind_type=site/mobile rows, never through a column here.
type Site struct {
	ID             int64     `gorm:"column:id;primaryKey;autoIncrement"`
	Name           string    `gorm:"column:name;size:100;not null;default:''"`
	Keywords       string    `gorm:"column:keywords;size:200;not null;default:''"`
	Description    string    `gorm:"column:description;size:300;not null;default:''"`
	TemplateDir    string    `gorm:"column:template_dir;size:60;not null;default:''"`
	MobTemplateDir string    `gorm:"column:mob_template_dir;size:60;not null;default:''"`
	AdsDir         string    `gorm:"column:ads_dir;size:190;not null;default:''"`
	MapDir         string    `gorm:"column:map_dir;size:190;not null;default:''"`
	HTMLDir        string    `gorm:"column:html_dir;size:190;not null;default:''"`
	Status         uint8     `gorm:"column:status;not null"`
	Sort           uint16    `gorm:"column:sort;not null"`
	CreatedAt      time.Time `gorm:"column:created_at"`
	UpdatedAt      time.Time `gorm:"column:updated_at"`
}

// TableName returns the literal v11 table name.
func (Site) TableName() string { return "site" }
