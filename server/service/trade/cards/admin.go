package cards

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"math/big"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
)

// Admin permission points consumed by this slice. Registering them is the
// integrator's wiring-phase job (this package never mutates the shared
// permission catalog, menus or routes); the mapping below mirrors v11
// app/admin/route/route.php (card.manage for batch generation, card.read for
// list/export, card.delete for delete):
//
//	card.manage — POST   /admin/cards/batch   (BatchCreate)
//	card.read   — GET    /admin/cards         (List)
//	card.read   — GET    /admin/cards/export  (ExportCsv)
//	card.delete — DELETE /admin/cards         (DeleteMany / DeleteAll)
const (
	PermCardManage = "card.manage"
	PermCardRead   = "card.read"
	PermCardDelete = "card.delete"
)

// noCharsets mirrors v11 CardService::NO_CHARSETS — the candidate card-number
// charsets for no_charset=letter/number. "mixed" (default, "" equivalent) is
// not in this map and falls through to randomToken, keeping the pre-existing
// uppercase-hex default byte-for-byte unchanged.
var noCharsets = map[string]string{
	"letter": "ABCDEFGHIJKLMNOPQRSTUVWXYZ",
	"number": "0123456789",
}

// pwdCharsetSpec mirrors v11 CardService::PWD_CHARSETS — the password charset
// and length per pwd_charset. Lengths keep the password entropy at ≥96 bits
// (letter 26^21 ≈ 2^98.7, number 10^29 ≈ 2^96.3); "mixed" (default) falls
// through to randomToken(24) — 24 uppercase hex chars = 96 bits.
type pwdCharsetSpec struct {
	charset string
	length  int
}

var pwdCharsets = map[string]pwdCharsetSpec{
	"letter": {charset: "ABCDEFGHIJKLMNOPQRSTUVWXYZ", length: 21},
	"number": {charset: "0123456789", length: 29},
}

// BatchCard is one generated card as returned by BatchCreate. Password is the
// plaintext — v11 returns it exactly once, in the generation response; the
// stored card.password holds only its sha256 hash, so no later read (list,
// export, redeem) can ever recover it.
type BatchCard struct {
	No       string
	Password string
	Money    string
	Points   int64
}

// AdminCard is the admin list row. It deliberately carries no password hash —
// v11 list()/exportCsv() never echo the stored hash (no practical use, only a
// larger exposure surface).
type AdminCard struct {
	ID         int64
	No         string
	Money      string
	Points     int64
	UseStatus  int8
	SaleStatus int8
	UserID     uint64
	UsedAt     string
	CreatedAt  string
}

// CardFilters are the list/export filters, mirroring v11 CardService::applyFilter.
// Nil pointers mean "no filter on that key"; Time is one of "", "latest",
// "today", "week", "month".
type CardFilters struct {
	SaleStatus *int8
	UseStatus  *int8
	Time       string
	Wd         string
	UserID     *uint64
}

// AdminService implements the D09 卡密后台运营 slice (card.manage/read/delete):
// batch generation, list, export CSV and delete, over the v11 `card` table.
// It shares the cardRow mapping with GormStore and reuses HashPassword for the
// sha256 storage digest.
type AdminService struct {
	db  *gorm.DB
	now func() time.Time
}

// NewAdminService returns an AdminService backed by db.
func NewAdminService(db *gorm.DB) *AdminService {
	return &AdminService{db: db, now: time.Now}
}

// BatchCreate generates count cards and inserts them, returning each card with
// its plaintext password (the only time it is ever visible). It mirrors v11
// CardService::batchCreate: no is 16 chars (uppercase hex for mixed, or the
// chosen charset), password is 24 uppercase hex (mixed) or the chosen charset
// at its ≥96-bit length, both drawn from the CSPRNG; the stored password is
// sha256(password) only. money is the decimal(12,2) face-value reference and
// points the value credited on redeem.
//
// v11 additionally stores an AES-256-GCM encrypted_password copy for the mall
// card_mode=assign transfer (issue #729); that cipher lives outside this
// package and the assign flow is a separate slice, so this adapter writes no
// encrypted_password column. The base migration has no such column.
func (a *AdminService) BatchCreate(ctx context.Context, count int, money string, points int64, noCharset, pwdCharset string) ([]BatchCard, error) {
	if count <= 0 {
		return nil, errors.New("cards: batchCreate count must be positive")
	}

	ct := a.now()
	cards := make([]BatchCard, 0, count)
	for i := 0; i < count; i++ {
		no := randomCardNo(noCharset)
		password := randomCardPassword(pwdCharset)

		row := cardRow{
			No:         no,
			Password:   HashPassword(password),
			Money:      money,
			Points:     points,
			UseStatus:  0,
			SaleStatus: 0,
			UserID:     0,
			CreatedAt:  &ct,
		}
		if err := a.db.WithContext(ctx).Table("card").Create(&row).Error; err != nil {
			return nil, err
		}
		cards = append(cards, BatchCard{No: no, Password: password, Money: money, Points: points})
	}
	return cards, nil
}

// List returns the filtered, id-descending page of cards and the total count.
// It mirrors v11 CardService::list (no password hash, no user-name attachment
// — the user_name enrichment is a cross-domain concern left to the integrator's
// adminList wrapper). page/perPage are 1-based; page<1 or perPage<1 falls back
// to the defaults (1 and 20).
func (a *AdminService) List(ctx context.Context, filters CardFilters, page, perPage int) ([]AdminCard, int64, error) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 20
	}
	threshold, err := a.timeThreshold(ctx, filters.Time)
	if err != nil {
		return nil, 0, err
	}
	build := func() *gorm.DB {
		q := a.db.WithContext(ctx).Table("card")
		return applyCardFilters(q, filters, threshold)
	}

	var total int64
	if err := build().Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var rows []cardRow
	if err := build().Order("id DESC").
		Offset((page - 1) * perPage).Limit(perPage).Find(&rows).Error; err != nil {
		return nil, 0, err
	}

	items := make([]AdminCard, 0, len(rows))
	for _, r := range rows {
		items = append(items, r.toAdminCard())
	}
	return items, total, nil
}

// ExportCsv returns all filtered rows (no pagination) as a v11-format CSV. The
// columns are exactly no/money/points/created_at — v10 also exported the
// plaintext card_pwd, but v11 stores only the hash, so the export (like every
// later read) can never contain a password; this is the deliberate v11
// divergence. The header line and the `="..."` no wrapping are v10/V11 verbatim.
func (a *AdminService) ExportCsv(ctx context.Context, filters CardFilters) (string, error) {
	threshold, err := a.timeThreshold(ctx, filters.Time)
	if err != nil {
		return "", err
	}

	var rows []cardRow
	q := applyCardFilters(a.db.WithContext(ctx).Table("card"), filters, threshold)
	if err := q.Order("id DESC").Find(&rows).Error; err != nil {
		return "", err
	}

	lines := make([]string, 0, len(rows)+1)
	lines = append(lines, "卡号导入格式：卡号,面值,积分,生成时间（本文件不含口令，明文口令只在生成时返回一次）")
	for _, r := range rows {
		lines = append(lines, `="`+r.No+`",`+r.Money+`,`+strconv.FormatInt(r.Points, 10)+`,`+formatTime(r.CreatedAt))
	}
	return strings.Join(lines, "\n") + "\n", nil
}

// FormatBatchCsv renders BatchCreate's just-generated cards (still carrying
// plaintext passwords) as a CSV for the POST /admin/cards/batch format=csv
// response — the single window in the whole flow where plaintext is available.
// no and password are wrapped `="..."` (Excel CSV idiom so number-shaped
// strings are not auto-converted); the header line matches v11 verbatim.
func FormatBatchCsv(cards []BatchCard) string {
	lines := make([]string, 0, len(cards)+1)
	lines = append(lines, "卡号导入格式：卡号,口令,面值,积分（本文件含明文口令，仅本次生成响应可下载一次，此后任何接口都读不到明文，请妥善保存）")
	for _, c := range cards {
		lines = append(lines, `="`+c.No+`",="`+c.Password+`",`+c.Money+`,`+strconv.FormatInt(c.Points, 10))
	}
	return strings.Join(lines, "\n") + "\n"
}

// DeleteMany physically deletes the cards with the given ids (deduplicated,
// non-existing ids ignored) and returns the number of rows actually removed —
// v11 CardService::deleteMany. It mirrors the "ids" branch of DELETE
// /admin/cards (card.delete).
func (a *AdminService) DeleteMany(ctx context.Context, ids []int64) (int64, error) {
	unique := dedupeIDs(ids)
	if len(unique) == 0 {
		return 0, nil
	}

	var existing []int64
	if err := a.db.WithContext(ctx).Table("card").
		Where("id IN ?", unique).Pluck("id", &existing).Error; err != nil {
		return 0, err
	}
	if len(existing) == 0 {
		return 0, nil
	}

	res := a.db.WithContext(ctx).Table("card").Where("id IN ?", existing).Delete(&cardRow{})
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// DeleteAll unconditionally deletes every card (id > 0), ignoring the current
// list filters — v11 CardService::deleteAll (the "all" branch of DELETE
// /admin/cards, gated by the exact confirm field at the HTTP layer). It
// returns the number of rows removed.
func (a *AdminService) DeleteAll(ctx context.Context) (int64, error) {
	res := a.db.WithContext(ctx).Table("card").Where("id > ?", 0).Delete(&cardRow{})
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// toAdminCard converts a scanned row to the admin list view, formatting the
// datetime columns with the same "2006-01-02 15:04:05" layout everywhere.
func (r cardRow) toAdminCard() AdminCard {
	return AdminCard{
		ID:         r.ID,
		No:         r.No,
		Money:      r.Money,
		Points:     r.Points,
		UseStatus:  r.UseStatus,
		SaleStatus: r.SaleStatus,
		UserID:     r.UserID,
		UsedAt:     formatTime(r.UsedAt),
		CreatedAt:  formatTime(r.CreatedAt),
	}
}

// applyCardFilters appends the v11 filter predicates to q (sale_status,
// use_status, user_id, wd LIKE, and the pre-computed time threshold).
func applyCardFilters(q *gorm.DB, f CardFilters, threshold *time.Time) *gorm.DB {
	if f.SaleStatus != nil {
		q = q.Where("sale_status = ?", *f.SaleStatus)
	}
	if f.UseStatus != nil {
		q = q.Where("use_status = ?", *f.UseStatus)
	}
	if f.UserID != nil {
		q = q.Where("user_id = ?", *f.UserID)
	}
	if f.Wd != "" {
		q = q.Where("no LIKE ?", "%"+escapeLike(f.Wd)+"%")
	}
	if threshold != nil {
		q = q.Where("created_at >= ?", *threshold)
	}
	return q
}

// timeThreshold resolves the v11 `time` filter value to a created_at lower
// bound: latest → the most recent created_at (or a future sentinel so an empty
// table yields the empty set), today/week/month → now minus 0/7/30 days at
// 00:00:00. It returns (nil, nil) when Time is empty or unknown (no filter).
func (a *AdminService) timeThreshold(ctx context.Context, t string) (*time.Time, error) {
	switch t {
	case "latest":
		var latest time.Time
		err := a.db.WithContext(ctx).Table("card").
			Select("created_at").Order("created_at DESC").Limit(1).
			Row().Scan(&latest)
		// Row().Scan surfaces sql.ErrNoRows (not gorm.ErrRecordNotFound) on an
		// empty table; v11 returns the future sentinel so the filter yields the
		// empty set instead of an error.
		if errors.Is(err, sql.ErrNoRows) || errors.Is(err, gorm.ErrRecordNotFound) {
			future := time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)
			return &future, nil
		}
		if err != nil {
			return nil, err
		}
		return &latest, nil
	case "today":
		th := startOfDay(a.now(), 0)
		return &th, nil
	case "week":
		th := startOfDay(a.now(), -7)
		return &th, nil
	case "month":
		th := startOfDay(a.now(), -30)
		return &th, nil
	default:
		return nil, nil
	}
}

// startOfDay returns now.AddDate(0,0,days) truncated to 00:00:00 local time,
// matching v11 date('Y-m-d 00:00:00', strtotime('-N day')).
func startOfDay(now time.Time, days int) time.Time {
	d := now.AddDate(0, 0, days)
	return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, d.Location())
}

// escapeLike escapes MySQL LIKE wildcards (\ % _) so a user-supplied wd is
// matched literally — v11 CardService::escapeLike (backslash is MySQL's
// default LIKE escape character).
func escapeLike(value string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(value)
}

// randomCardNo returns a 16-char card number: the chosen charset, or
// uppercase hex (randomToken) for "mixed" (default).
func randomCardNo(noCharset string) string {
	if charset, ok := noCharsets[noCharset]; ok {
		return randomCode(charset, 16)
	}
	return randomToken(16)
}

// randomCardPassword returns the password per pwdCharset. "number" passwords
// that start with '0' get the leading digit replaced with 1-9 (v10
// mac_get_rndstr: no leading zero in spreadsheet exports); the default
// uppercase-hex randomToken(24) is untouched.
func randomCardPassword(pwdCharset string) string {
	if spec, ok := pwdCharsets[pwdCharset]; ok {
		pwd := randomCode(spec.charset, spec.length)
		if pwdCharset == "number" && pwd[0] == '0' {
			pwd = string('1'+byte(randomInt(9))) + pwd[1:]
		}
		return pwd
	}
	return randomToken(24)
}

// randomToken returns `length` uppercase hex characters drawn from the CSPRNG,
// mirroring v11 randomToken() = strtoupper(bin2hex(random_bytes(...))).
func randomToken(length int) string {
	if length <= 0 {
		return ""
	}
	b := make([]byte, (length+1)/2)
	if _, err := rand.Read(b); err != nil {
		// crypto/rand.Read only fails on entropy exhaustion; fail hard like
		// v11 random_bytes() rather than silently emitting weak values.
		panic(err)
	}
	return strings.ToUpper(hex.EncodeToString(b))[:length]
}

// randomCode returns `length` characters sampled uniformly from charset using
// rejection sampling (reject bytes >= the largest multiple of len(charset)
// below 256), so the distribution is unbiased — unlike a naive
// byte % len(charset).
func randomCode(charset string, length int) string {
	if length <= 0 || charset == "" {
		return ""
	}
	n := len(charset)
	limit := 256 - (256 % n)
	b := make([]byte, 1)
	out := make([]byte, 0, length)
	for i := 0; i < length; i++ {
		for {
			if _, err := rand.Read(b); err != nil {
				panic(err)
			}
			if int(b[0]) < limit {
				break
			}
		}
		out = append(out, charset[int(b[0])%n])
	}
	return string(out)
}

// randomInt returns a CSPRNG integer in [0, max).
func randomInt(max int) int {
	n, err := rand.Int(rand.Reader, big.NewInt(int64(max)))
	if err != nil {
		panic(err)
	}
	return int(n.Int64())
}

// dedupeIDs deduplicates ids in place-order (v11 array_unique + array_map
// intval).
func dedupeIDs(ids []int64) []int64 {
	seen := make(map[int64]struct{}, len(ids))
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// formatTime renders a nullable datetime as "2006-01-02 15:04:05" (empty when
// nil), the v11 created_at/used_at string form.
func formatTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format("2006-01-02 15:04:05")
}
