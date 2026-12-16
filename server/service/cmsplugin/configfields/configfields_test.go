package configfields

import (
	"context"
	"errors"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/config"
)

// TestD07 is the D07 domain entry point for this slice. It runs the acceptance
// assertions of the compile-time configFields registry (07-plugin.md §A2/A5):
// the seven slugs with faithful field counts, all declared types inside the
// eight-type vocabulary, the aivideo secret flags and their masked echo through
// config.Service, unknown-slug not_found, and rejection of a declaration with a
// type outside the vocabulary.
func TestD07(t *testing.T) {
	t.Run("A2_seven_slugs_field_counts", TestBuiltinSlugsAndFieldCounts)
	t.Run("A2_all_types_in_vocabulary", TestAllDeclaredTypesInVocabulary)
	t.Run("A5_aivideo_secrets_masked", TestAivideoSecretsMaskedThroughService)
	t.Run("A2_unknown_slug_not_found", TestUnknownSlugNotFound)
	t.Run("A2_unknown_declared_type_rejected", TestUnknownDeclaredTypeRejected)
	t.Run("A2_faithful_defaults", TestFaithfulDefaults)
}

func TestBuiltinSlugsAndFieldCounts(t *testing.T) {
	reg := Builtin()
	if got := len(reg.Slugs()); got != 7 {
		t.Fatalf("len(Slugs()) = %d, want 7", got)
	}
	want := map[string]int{
		"aivideo":      19,
		"adminloginbg": 3,
		"aicontent":    2,
		"mpt":          0,
		"kanjutheme":   20,
		"lulutheme":    26,
		"socialws":     6,
	}
	seen := map[string]bool{}
	for _, slug := range reg.Slugs() {
		if seen[slug] {
			t.Fatalf("duplicate slug %q in order", slug)
		}
		seen[slug] = true
		fields, err := reg.Fields(slug)
		if err != nil {
			t.Fatalf("Fields(%q): %v", slug, err)
		}
		if n, ok := want[slug]; !ok {
			t.Fatalf("unexpected slug %q", slug)
		} else if len(fields) != n {
			t.Fatalf("Fields(%q) = %d fields, want %d", slug, len(fields), n)
		}
	}
	for slug := range want {
		if !seen[slug] {
			t.Fatalf("slug %q missing from Slugs()", slug)
		}
	}
	// mpt legitimately declares an empty field set (v11 MptPlugin::configFields
	// returns []; pricing lives in plugin_mpt_rule rows).
	if fields, _ := reg.Fields("mpt"); len(fields) != 0 {
		t.Fatalf("mpt should have an empty field set, got %d", len(fields))
	}
}

func TestAllDeclaredTypesInVocabulary(t *testing.T) {
	reg := Builtin()
	for _, slug := range reg.Slugs() {
		fields, err := reg.Fields(slug)
		if err != nil {
			t.Fatalf("Fields(%q): %v", slug, err)
		}
		for _, f := range fields {
			if !config.IsKnownFieldType(f.Type) {
				t.Fatalf("slug %q field %q declares type %q outside the eight-type vocabulary",
					slug, f.Key, f.Type)
			}
		}
	}
}

// TestAivideoSecretsMaskedThroughService proves the positive acceptance: the
// two aivideo secret fields are declared Secret=true and, once a value is
// stored, the admin read through config.Service echoes the fixed mask, never
// the real value.
func TestAivideoSecretsMaskedThroughService(t *testing.T) {
	reg := Builtin()
	fields, err := reg.Fields("aivideo")
	if err != nil {
		t.Fatalf("Fields(aivideo): %v", err)
	}
	idx := indexFields(fields)
	for _, key := range []string{"api_key", "cron_token"} {
		f, ok := idx[key]
		if !ok {
			t.Fatalf("aivideo field %q missing", key)
		}
		if f.Type != config.TypeString {
			t.Fatalf("%q type = %q, want string", key, f.Type)
		}
		if !f.Secret {
			t.Fatalf("%q Secret = false, want true", key)
		}
	}
	// No other aivideo field may be marked secret.
	for _, f := range fields {
		if f.Secret && f.Key != "api_key" && f.Key != "cron_token" {
			t.Fatalf("unexpected secret field %q", f.Key)
		}
	}

	store := config.NewMemoryStore()
	store.Seed(config.Scope("aivideo"), "api_key", "synthetic-api-key")
	store.Seed(config.Scope("aivideo"), "cron_token", "synthetic-cron-token")
	svc := config.New(reg, store)

	cfg, err := svc.GetConfig(context.Background(), "aivideo")
	if err != nil {
		t.Fatalf("GetConfig(aivideo): %v", err)
	}
	if got := cfg.Values["api_key"]; got != config.SecretMask {
		t.Fatalf("masked api_key = %v, want %q", got, config.SecretMask)
	}
	if got := cfg.Values["cron_token"]; got != config.SecretMask {
		t.Fatalf("masked cron_token = %v, want %q", got, config.SecretMask)
	}
}

func TestUnknownSlugNotFound(t *testing.T) {
	reg := Builtin()
	if _, err := reg.Fields("nope"); !errors.Is(err, config.ErrUnknownPlugin) {
		t.Fatalf("Fields(nope) err = %v, want ErrUnknownPlugin", err)
	}

	// Through the service the unknown slug maps to not_found (404).
	svc := config.New(reg, config.NewMemoryStore())
	_, err := svc.GetConfig(context.Background(), "demo-bad-hook")
	if !errors.Is(err, config.ErrUnknownPlugin) {
		t.Fatalf("GetConfig(demo-bad-hook) err = %v, want ErrUnknownPlugin", err)
	}
	if got := config.Code(err); got != config.CodeNotFound {
		t.Fatalf("machine code = %q, want %q", got, config.CodeNotFound)
	}
}

// TestUnknownDeclaredTypeRejected proves the negative acceptance: a declaration
// whose type is outside the eight-type vocabulary is rejected by the config
// service's loadFields check before any value is read or written.
func TestUnknownDeclaredTypeRejected(t *testing.T) {
	reg := &Registry{bySlug: map[string][]config.Field{
		"bad": {{Key: "x", Type: config.FieldType("multiline_string")}},
	}}
	svc := config.New(reg, config.NewMemoryStore())
	ctx := context.Background()

	if _, err := svc.GetConfig(ctx, "bad"); !errors.Is(err, config.ErrUnknownFieldType) {
		t.Fatalf("GetConfig err = %v, want ErrUnknownFieldType", err)
	}
	if _, err := svc.UpdateConfig(ctx, "bad", map[string]any{"x": "v"}); !errors.Is(err, config.ErrUnknownFieldType) {
		t.Fatalf("UpdateConfig err = %v, want ErrUnknownFieldType", err)
	}
}

// TestFaithfulDefaults spot-checks representative transcriptions so a silent
// drift in a type/default/bound/whitelist is caught.
func TestFaithfulDefaults(t *testing.T) {
	reg := Builtin()

	aivideo := indexFields(mustFields(t, reg, "aivideo"))
	timeout := aivideo["timeout"]
	if timeout.Type != config.TypeInt || timeout.Default != int64(20) ||
		timeout.Min == nil || *timeout.Min != 5 || timeout.Max == nil || *timeout.Max != 60 {
		t.Fatalf("aivideo timeout = %+v, want int default 20 [5,60]", timeout)
	}
	scriptMode := aivideo["script_mode"]
	if scriptMode.Type != config.TypeEnum || scriptMode.Default != "template" ||
		len(scriptMode.Options) != 3 || scriptMode.Options[0] != "template" {
		t.Fatalf("aivideo script_mode = %+v, want enum default template [template llm remote]", scriptMode)
	}
	bgm := aivideo["bgm_type"]
	if bgm.Type != config.TypeEnum || bgm.Default != "random" || len(bgm.Options) != 2 || bgm.Options[1] != "" {
		t.Fatalf("aivideo bgm_type = %+v, want enum default random options [random \"\"]", bgm)
	}

	adminloginbg := indexFields(mustFields(t, reg, "adminloginbg"))
	mode := adminloginbg["mode"]
	if mode.Type != config.TypeEnum || mode.Default != "random" ||
		len(mode.Options) != 3 || mode.Options[0] != "random" || mode.Options[1] != "carousel" || mode.Options[2] != "daily" {
		t.Fatalf("adminloginbg mode = %+v, want enum default random [random carousel daily]", mode)
	}

	aicontent := indexFields(mustFields(t, reg, "aicontent"))
	types := aicontent["types"]
	if types.Type != config.TypeStringList {
		t.Fatalf("aicontent types type = %q, want string_list", types.Type)
	}
	got, ok := types.Default.([]string)
	if !ok || len(got) != 4 || got[0] != "title" || got[1] != "summary" || got[2] != "tag" || got[3] != "body" {
		t.Fatalf("aicontent types default = %#v, want [title summary tag body]", types.Default)
	}

	lulutheme := indexFields(mustFields(t, reg, "lulutheme"))
	live := lulutheme["live_enabled"]
	if live.Type != config.TypeBool || live.Default != true {
		t.Fatalf("lulutheme live_enabled = %+v, want bool default true", live)
	}
	floating := lulutheme["ad_home_floating"]
	if floating.Type != config.TypeMediaRows || floating.MaxItems != 2 {
		t.Fatalf("lulutheme ad_home_floating = %+v, want media_rows MaxItems 2", floating)
	}
	grid := lulutheme["ad_home_grid_h"]
	if grid.Type != config.TypeMediaRows || grid.MaxItems != config.MaxItemsUnlimited {
		t.Fatalf("lulutheme ad_home_grid_h = %+v, want media_rows MaxItemsUnlimited (PHP max_items=0)", grid)
	}

	socialws := indexFields(mustFields(t, reg, "socialws"))
	chatMax := socialws["chat_max"]
	if chatMax.Type != config.TypeInt || chatMax.Default != int64(30) ||
		chatMax.Min == nil || *chatMax.Min != 0 || chatMax.Max == nil || *chatMax.Max != 100000 {
		t.Fatalf("socialws chat_max = %+v, want int default 30 [0,100000]", chatMax)
	}
}

func mustFields(t *testing.T, reg *Registry, slug string) []config.Field {
	t.Helper()
	fields, err := reg.Fields(slug)
	if err != nil {
		t.Fatalf("Fields(%q): %v", slug, err)
	}
	return fields
}

func indexFields(fields []config.Field) map[string]config.Field {
	out := make(map[string]config.Field, len(fields))
	for _, f := range fields {
		out[f.Key] = f
	}
	return out
}
