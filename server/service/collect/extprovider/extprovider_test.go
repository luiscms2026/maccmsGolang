package extprovider

import (
	"context"
	"errors"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/dedupe"
)

// --- pointer helpers for test payloads ---

func strp(v string) *string { return &v }
func intp(v int) *int       { return &v }

func confWrite(url string, mid int) *ConfWrite {
	return &ConfWrite{URL: strp(url), Mid: intp(mid)}
}

// validWrite returns a minimal valid create payload for an api provider.
func validWrite() Write {
	return Write{
		Code: strp("acme"),
		Name: strp("ACME 数据源"),
		Type: strp(TypeAPI),
		Conf: confWrite("http://api.acme.test/api.php/provide/vod/?ac=list", int(dedupe.MidVod)),
	}
}

func newService() (*Service, *MemoryStore) {
	store := NewMemoryStore()
	return New(store), store
}

// seedProvider inserts a provider and returns its id (fails the test on error).
func seedProvider(t *testing.T, svc *Service, w Write) int64 {
	t.Helper()
	item, err := svc.Create(context.Background(), w)
	if err != nil {
		t.Fatalf("seed Create: %v", err)
	}
	return item.ID
}

// 验收：api 保存成功，落库且回显掩码 appkey。
func TestCreateAPISavesSuccessfully(t *testing.T) {
	svc, store := newService()
	ctx := context.Background()

	w := validWrite()
	w.Conf.AppKey = strp("secret-key-123")
	item, err := svc.Create(ctx, w)
	if err != nil {
		t.Fatalf("Create err = %v, want nil", err)
	}
	if item.ID == 0 {
		t.Fatalf("item.ID = 0, want assigned id")
	}
	if item.Code != "acme" || item.Name != "ACME 数据源" || item.Type != TypeAPI {
		t.Fatalf("item = %+v, want code/name/type echoed", item)
	}
	if item.Enabled != 1 {
		t.Fatalf("item.Enabled = %d, want default 1", item.Enabled)
	}
	if item.Conf.Mid != int(dedupe.MidVod) {
		t.Fatalf("item.Conf.Mid = %d, want %d", item.Conf.Mid, dedupe.MidVod)
	}
	if item.Conf.CollectType != ConfCollectTypeJSON {
		t.Fatalf("item.Conf.CollectType = %d, want default 1", item.Conf.CollectType)
	}
	if item.Conf.AppKey != SecretMask {
		t.Fatalf("item.Conf.AppKey = %q, want masked %q", item.Conf.AppKey, SecretMask)
	}

	// 落库断言：store 里应恰有一行，且存的是明文 appkey。
	rows, total, err := store.List(ctx, 1, 20)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if total != 1 || len(rows) != 1 {
		t.Fatalf("List total=%d len=%d, want 1 row", total, len(rows))
	}
	if rows[0].Conf.AppKey != "secret-key-123" {
		t.Fatalf("stored appkey = %q, want plaintext", rows[0].Conf.AppKey)
	}
}

// 验收：scrape/federation 保存 422 ext_provider_type_unsupported 且不落库。
func TestCreateScrapeAndFederationUnsupportedNotPersisted(t *testing.T) {
	ctx := context.Background()

	for _, typ := range []string{TypeScrape, TypeFederation} {
		svc, store := newService()
		w := validWrite()
		w.Type = strp(typ)

		_, err := svc.Create(ctx, w)
		if err == nil {
			t.Fatalf("type=%s: Create err = nil, want ErrTypeUnsupported", typ)
		}
		if !errors.Is(err, ErrTypeUnsupported) {
			t.Fatalf("type=%s: err = %v, want ErrTypeUnsupported", typ, err)
		}
		if Code(err) != CodeTypeUnsupported {
			t.Fatalf("type=%s: Code = %q, want %q", typ, Code(err), CodeTypeUnsupported)
		}

		// 不落库断言。
		_, total, err := store.List(ctx, 1, 20)
		if err != nil {
			t.Fatalf("type=%s: List: %v", typ, err)
		}
		if total != 0 {
			t.Fatalf("type=%s: total=%d, want 0 (must not persist)", typ, total)
		}
	}
}

// 验收：code 重复拒绝（422 validation_failed），且不产生第二行。
func TestCreateDuplicateCodeRejected(t *testing.T) {
	svc, store := newService()
	ctx := context.Background()

	seedProvider(t, svc, validWrite())

	w := validWrite()
	w.Name = strp("另一个源")
	_, err := svc.Create(ctx, w)
	if err == nil {
		t.Fatalf("Create err = nil, want duplicate rejection")
	}
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("err = %v, want ErrValidation", err)
	}
	if Code(err) != CodeValidation {
		t.Fatalf("Code = %q, want %q", Code(err), CodeValidation)
	}

	_, total, err := store.List(ctx, 1, 20)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if total != 1 {
		t.Fatalf("total=%d, want 1 (duplicate must not insert)", total)
	}
}

// 验收：conf 缺 url/mid 拒绝（422 validation_failed）且不落库。
func TestCreateConfMissingURLOrMidRejected(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name string
		mut  func(*ConfWrite)
	}{
		{"missing url", func(c *ConfWrite) { c.URL = nil }},
		{"missing mid", func(c *ConfWrite) { c.Mid = nil }},
		{"empty url", func(c *ConfWrite) { c.URL = strp("") }},
		{"invalid mid 0", func(c *ConfWrite) { c.Mid = intp(0) }},
		{"invalid mid 3", func(c *ConfWrite) { c.Mid = intp(3) }},
		{"invalid mid 13", func(c *ConfWrite) { c.Mid = intp(13) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, store := newService()
			w := validWrite()
			tc.mut(w.Conf)

			_, err := svc.Create(ctx, w)
			if err == nil {
				t.Fatalf("Create err = nil, want ErrValidation")
			}
			if !errors.Is(err, ErrValidation) {
				t.Fatalf("err = %v, want ErrValidation", err)
			}
			if Code(err) != CodeValidation {
				t.Fatalf("Code = %q, want %q", Code(err), CodeValidation)
			}

			_, total, err := store.List(ctx, 1, 20)
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			if total != 0 {
				t.Fatalf("total=%d, want 0 (must not persist)", total)
			}
		})
	}
}

// 验收：conf 缺 url 但 mid 在合法集内仍拒绝（url 是硬必填）。
func TestCreateConfMissingURLWithValidMidRejected(t *testing.T) {
	svc, _ := newService()
	ctx := context.Background()

	w := validWrite()
	w.Conf.URL = nil
	w.Conf.Mid = intp(int(dedupe.MidManga))

	if _, err := svc.Create(ctx, w); !errors.Is(err, ErrValidation) {
		t.Fatalf("err = %v, want ErrValidation (url required)", err)
	}
}

// 未知 type 是 validation_failed（不是 ext_provider_type_unsupported）。
func TestCreateUnknownTypeIsValidationFailed(t *testing.T) {
	svc, _ := newService()
	ctx := context.Background()

	for _, typ := range []string{"", "rest", "webhook", "API"} {
		w := validWrite()
		w.Type = strp(typ)
		_, err := svc.Create(ctx, w)
		if err == nil {
			t.Fatalf("type=%q: Create err = nil, want ErrValidation", typ)
		}
		if !errors.Is(err, ErrValidation) {
			t.Fatalf("type=%q: err = %v, want ErrValidation", typ, err)
		}
		if Code(err) != CodeValidation {
			t.Fatalf("type=%q: Code = %q, want %q", typ, Code(err), CodeValidation)
		}
	}
}

// conf 其它字段校验：collect_type 越界、url 非 http(s)、超长 name。
func TestCreateConfFieldValidation(t *testing.T) {
	ctx := context.Background()

	t.Run("collect_type out of range", func(t *testing.T) {
		svc, _ := newService()
		w := validWrite()
		w.Conf.CollectType = intp(3)
		if _, err := svc.Create(ctx, w); !errors.Is(err, ErrValidation) {
			t.Fatalf("err = %v, want ErrValidation", err)
		}
	})
	t.Run("collect_type xml accepted", func(t *testing.T) {
		svc, _ := newService()
		w := validWrite()
		w.Conf.CollectType = intp(ConfCollectTypeXML)
		item, err := svc.Create(ctx, w)
		if err != nil {
			t.Fatalf("err = %v, want nil", err)
		}
		if item.Conf.CollectType != ConfCollectTypeXML {
			t.Fatalf("CollectType = %d, want %d", item.Conf.CollectType, ConfCollectTypeXML)
		}
	})
	t.Run("url not http(s)", func(t *testing.T) {
		svc, _ := newService()
		w := validWrite()
		w.Conf.URL = strp("ftp://api.acme.test/vod")
		if _, err := svc.Create(ctx, w); !errors.Is(err, ErrValidation) {
			t.Fatalf("err = %v, want ErrValidation", err)
		}
	})
	t.Run("url relative", func(t *testing.T) {
		svc, _ := newService()
		w := validWrite()
		w.Conf.URL = strp("relative/path")
		if _, err := svc.Create(ctx, w); !errors.Is(err, ErrValidation) {
			t.Fatalf("err = %v, want ErrValidation", err)
		}
	})
	t.Run("name empty", func(t *testing.T) {
		svc, _ := newService()
		w := validWrite()
		w.Name = strp("   ")
		if _, err := svc.Create(ctx, w); !errors.Is(err, ErrValidation) {
			t.Fatalf("err = %v, want ErrValidation", err)
		}
	})
	t.Run("name missing on create", func(t *testing.T) {
		svc, _ := newService()
		w := validWrite()
		w.Name = nil
		if _, err := svc.Create(ctx, w); !errors.Is(err, ErrValidation) {
			t.Fatalf("err = %v, want ErrValidation", err)
		}
	})
	t.Run("code malformed", func(t *testing.T) {
		svc, _ := newService()
		w := validWrite()
		w.Code = strp("bad code!")
		if _, err := svc.Create(ctx, w); !errors.Is(err, ErrValidation) {
			t.Fatalf("err = %v, want ErrValidation", err)
		}
	})
	t.Run("enabled out of range", func(t *testing.T) {
		svc, _ := newService()
		w := validWrite()
		w.Enabled = intp(2)
		if _, err := svc.Create(ctx, w); !errors.Is(err, ErrValidation) {
			t.Fatalf("err = %v, want ErrValidation", err)
		}
	})
}

// 部分更新：只改提交的键，其余（含 conf）保持不变。
func TestPartialUpdateKeepsUntouchedFields(t *testing.T) {
	svc, _ := newService()
	ctx := context.Background()

	w := validWrite()
	w.Conf.AppKey = strp("real-key")
	w.Conf.Param = strp("extra=1")
	id := seedProvider(t, svc, w)

	// 只改 name，不提交 conf —— conf 原样保留。
	item, err := svc.Update(ctx, id, Write{Name: strp("新名称")})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if item.Name != "新名称" {
		t.Fatalf("Name = %q, want 新名称", item.Name)
	}
	if item.Code != "acme" || item.Type != TypeAPI {
		t.Fatalf("code/type changed: %+v", item)
	}

	row, err := svc.store.Find(ctx, id)
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	if row.Conf.AppKey != "real-key" {
		t.Fatalf("stored appkey = %q, want unchanged real-key", row.Conf.AppKey)
	}
	if row.Conf.Param != "extra=1" {
		t.Fatalf("stored param = %q, want unchanged extra=1", row.Conf.Param)
	}
}

// conf 整体回写（含必填 url/mid）时，占位 appkey 按"未修改"处理，不覆盖真实 key。
func TestAppKeyPlaceholderDoesNotOverwrite(t *testing.T) {
	svc, _ := newService()
	ctx := context.Background()

	w := validWrite()
	w.Conf.AppKey = strp("real-key")
	id := seedProvider(t, svc, w)

	conf := confWrite("http://api.acme.test/api.php/provide/vod/?ac=list", int(dedupe.MidVod))
	conf.AppKey = strp(SecretMask)
	item, err := svc.Update(ctx, id, Write{Conf: conf})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if item.Conf.AppKey != SecretMask {
		t.Fatalf("回显 appkey = %q, want masked %q", item.Conf.AppKey, SecretMask)
	}

	row, err := svc.store.Find(ctx, id)
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	if row.Conf.AppKey != "real-key" {
		t.Fatalf("stored appkey = %q, want real-key (placeholder must not overwrite)", row.Conf.AppKey)
	}
}

// code 是主键语义：更新提交不同 code 是 validation_failed，且不落库。
func TestUpdateCodeImmutable(t *testing.T) {
	svc, _ := newService()
	ctx := context.Background()

	id := seedProvider(t, svc, validWrite())

	_, err := svc.Update(ctx, id, Write{Code: strp("other")})
	if err == nil {
		t.Fatalf("Update err = nil, want ErrValidation")
	}
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("err = %v, want ErrValidation", err)
	}
	if Code(err) != CodeValidation {
		t.Fatalf("Code = %q, want %q", Code(err), CodeValidation)
	}

	row, err := svc.store.Find(ctx, id)
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	if row.Code != "acme" {
		t.Fatalf("stored code = %q, want unchanged acme", row.Code)
	}
}

// 更新时 type=scrape 同样 422 且不改现有行的 type。
func TestUpdateTypeUnsupportedDoesNotChangeStored(t *testing.T) {
	svc, _ := newService()
	ctx := context.Background()

	id := seedProvider(t, svc, validWrite())

	_, err := svc.Update(ctx, id, Write{Type: strp(TypeScrape)})
	if !errors.Is(err, ErrTypeUnsupported) {
		t.Fatalf("err = %v, want ErrTypeUnsupported", err)
	}

	row, err := svc.store.Find(ctx, id)
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	if row.Type != TypeAPI {
		t.Fatalf("stored type = %q, want unchanged api", row.Type)
	}
}

// 详情/删除/列表/404。
func TestDetailDeleteListAndNotFound(t *testing.T) {
	svc, _ := newService()
	ctx := context.Background()

	id := seedProvider(t, svc, validWrite())

	item, err := svc.Detail(ctx, id)
	if err != nil {
		t.Fatalf("Detail: %v", err)
	}
	if item.Code != "acme" {
		t.Fatalf("Detail code = %q", item.Code)
	}

	// 列表按 id asc，且 appkey 掩码。
	page, err := svc.List(ctx, 1, 20)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if page.Total != 1 || len(page.Items) != 1 {
		t.Fatalf("List total=%d len=%d, want 1", page.Total, len(page.Items))
	}

	if err := svc.Delete(ctx, id); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := svc.Detail(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Detail after delete err = %v, want ErrNotFound", err)
	}
	if err := svc.Delete(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Delete missing err = %v, want ErrNotFound", err)
	}
	if _, err := svc.Detail(ctx, 9999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Detail missing err = %v, want ErrNotFound", err)
	}
	if _, err := svc.Update(ctx, 9999, Write{Name: strp("x")}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Update missing err = %v, want ErrNotFound", err)
	}
}

// Code() 对未知错误返回空串。
func TestCodeUnknownError(t *testing.T) {
	if got := Code(errors.New("boom")); got != "" {
		t.Fatalf("Code = %q, want \"\"", got)
	}
	if got := Code(nil); got != "" {
		t.Fatalf("Code(nil) = %q, want \"\"", got)
	}
}

// 类型白名单：scrape/federation 属已登记词汇（IsAllowedType 语义通过
// AllowedTypes 覆盖），确保只拒绝"保存"而非"词汇"。
func TestAllowedTypesVocabulary(t *testing.T) {
	want := []string{TypeAPI, TypeScrape, TypeFederation}
	if len(AllowedTypes) != len(want) {
		t.Fatalf("AllowedTypes = %v, want %v", AllowedTypes, want)
	}
	for i, v := range want {
		if AllowedTypes[i] != v {
			t.Fatalf("AllowedTypes[%d] = %q, want %q", i, AllowedTypes[i], v)
		}
		if !isAllowedType(v) {
			t.Fatalf("isAllowedType(%q) = false, want true", v)
		}
	}
	if isAllowedType("rest") {
		t.Fatalf("isAllowedType(rest) = true, want false")
	}
}

// AllowedMids 覆盖 [1,2,8,9,11,12]，不含伪 mid 13。
func TestAllowedMidsSet(t *testing.T) {
	want := []int{1, 2, 8, 9, 11, 12}
	for _, mid := range want {
		if !isAllowedMid(mid) {
			t.Fatalf("isAllowedMid(%d) = false, want true", mid)
		}
	}
	for _, mid := range []int{0, 3, 7, 10, 13, 100, -1} {
		if isAllowedMid(mid) {
			t.Fatalf("isAllowedMid(%d) = true, want false", mid)
		}
	}
}
