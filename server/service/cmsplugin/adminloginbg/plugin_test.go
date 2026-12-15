package adminloginbg

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/hooks"
)

func TestPluginMetadata(t *testing.T) {
	p := NewPlugin(nil)
	if p.Slug() != "adminloginbg" {
		t.Fatalf("Slug() = %q, want adminloginbg", p.Slug())
	}
	if !reflect.DeepEqual(p.Hooks(), []string{hooks.HookAdminLoginPageData}) {
		t.Fatalf("Hooks() = %v, want [%s]", p.Hooks(), hooks.HookAdminLoginPageData)
	}
}

func TestHandleContributesExt(t *testing.T) {
	p := NewPlugin(func(context.Context) (Result, error) {
		return Result{Images: []Image{{URL: "http://x/a.jpg", Copyright: "c"}}}, nil
	})

	out, drop, err := p.Handle(testCtx(), hooks.HookAdminLoginPageData, map[string]any{"seed": 1})
	if err != nil || drop {
		t.Fatalf("Handle() = drop %v err %v, want neither", drop, err)
	}

	ext, ok := out["ext"].(map[string]any)
	if !ok {
		t.Fatalf("out[ext] = %T, want map", out["ext"])
	}
	bg, ok := ext["adminloginbg"].(map[string]any)
	if !ok {
		t.Fatalf("ext[adminloginbg] = %T, want map", ext["adminloginbg"])
	}
	images, ok := bg["images"].([]Image)
	if !ok || len(images) != 1 || images[0].URL != "http://x/a.jpg" || images[0].Copyright != "c" {
		t.Fatalf("ext.adminloginbg.images = %#v, want one image", bg["images"])
	}
}

func TestHandlePreservesExistingExtKeys(t *testing.T) {
	p := NewPlugin(func(context.Context) (Result, error) {
		return Result{Images: []Image{{URL: "u", Copyright: "c"}}}, nil
	})

	markerKey := "s18b_hook_merge_marker"
	payload := map[string]any{
		"ext": map[string]any{markerKey: "marker-value"},
	}

	out, _, err := p.Handle(testCtx(), hooks.HookAdminLoginPageData, payload)
	if err != nil {
		t.Fatal(err)
	}

	ext := out["ext"].(map[string]any)
	if ext[markerKey] != "marker-value" {
		t.Fatalf("existing ext key %q was dropped: %v", markerKey, ext)
	}
	if _, ok := ext["adminloginbg"]; !ok {
		t.Fatalf("adminloginbg key missing: %v", ext)
	}
}

func TestHandleNonMapExtTreatedEmpty(t *testing.T) {
	p := NewPlugin(func(context.Context) (Result, error) {
		return Result{Images: []Image{}}, nil
	})

	// ext present but not a map: v11 treats it as [].
	out, _, err := p.Handle(testCtx(), hooks.HookAdminLoginPageData, map[string]any{"ext": "not-a-map"})
	if err != nil {
		t.Fatal(err)
	}
	ext := out["ext"].(map[string]any)
	if len(ext) != 1 {
		t.Fatalf("ext = %v, want exactly the adminloginbg key", ext)
	}
	if _, ok := ext["adminloginbg"]; !ok {
		t.Fatalf("ext missing adminloginbg: %v", ext)
	}
}

func TestHandleEmptyImagesStillAddsKey(t *testing.T) {
	p := NewPlugin(func(context.Context) (Result, error) {
		return Result{Images: []Image{}}, nil
	})
	out, _, err := p.Handle(testCtx(), hooks.HookAdminLoginPageData, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	ext := out["ext"].(map[string]any)
	bg := ext["adminloginbg"].(map[string]any)
	images := bg["images"].([]Image)
	if images == nil || len(images) != 0 {
		t.Fatalf("images = %#v, want non-nil empty slice", images)
	}
}

func TestHandleWrongHookReturnsNoContribution(t *testing.T) {
	called := false
	p := NewPlugin(func(context.Context) (Result, error) { called = true; return Result{}, nil })

	out, drop, err := p.Handle(testCtx(), hooks.HookVodBeforeSave, map[string]any{"ext": map[string]any{}})
	if err != nil || drop {
		t.Fatalf("Handle() = drop %v err %v, want neither", drop, err)
	}
	if out != nil {
		t.Fatalf("out = %v, want nil for a non-matching hook", out)
	}
	if called {
		t.Fatal("present was called for a non-matching hook")
	}
}

func TestHandlePresentErrorPropagates(t *testing.T) {
	boom := errors.New("present failed")
	p := NewPlugin(func(context.Context) (Result, error) { return Result{}, boom })
	if _, _, err := p.Handle(testCtx(), hooks.HookAdminLoginPageData, nil); !errors.Is(err, boom) {
		t.Fatalf("Handle() err = %v, want the present error", err)
	}
}

func TestHandleNilPresentYieldsEmptyImages(t *testing.T) {
	p := NewPlugin(nil)
	out, drop, err := p.Handle(testCtx(), hooks.HookAdminLoginPageData, map[string]any{})
	if err != nil || drop {
		t.Fatalf("Handle() = drop %v err %v, want neither", drop, err)
	}
	ext := out["ext"].(map[string]any)
	bg := ext["adminloginbg"].(map[string]any)
	images := bg["images"].([]Image)
	if images == nil || len(images) != 0 {
		t.Fatalf("images = %#v, want non-nil empty slice", images)
	}
}

// TestPluginIntegratesWithDispatcher proves the merge contract end-to-end: a
// demo-style listener writes an unrelated ext key first, and the adminloginbg
// plugin must preserve it while adding its own.
func TestPluginIntegratesWithDispatcher(t *testing.T) {
	d := &hooks.Dispatcher{Enabled: func() ([]hooks.Plugin, error) {
		return []hooks.Plugin{
			demoPlugin{},
			NewPlugin(func(context.Context) (Result, error) {
				return Result{Images: []Image{{URL: "u", Copyright: "c"}}}, nil
			}),
		}, nil
	}}

	res, err := d.Filter(testCtx(), hooks.HookAdminLoginPageData, map[string]any{"ext": map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	ext := res.Payload["ext"].(map[string]any)
	if ext["marker"] != "marker-value" {
		t.Fatalf("demo ext key lost: %v", ext)
	}
	bg := ext["adminloginbg"].(map[string]any)
	if bg["images"] == nil {
		t.Fatalf("adminloginbg.images missing: %v", ext)
	}
}

// demoPlugin is a synthetic earlier listener that writes an unrelated ext key,
// standing in for v11's demo fixture in AdminLoginBgHookHttpTest.
type demoPlugin struct{}

func (demoPlugin) Slug() string    { return "demo" }
func (demoPlugin) Hooks() []string { return []string{hooks.HookAdminLoginPageData} }
func (demoPlugin) Handle(_ context.Context, _ string, payload map[string]any) (map[string]any, bool, error) {
	ext := extMap(payload["ext"])
	return map[string]any{"ext": mergeExt(ext, "marker", "marker-value")}, false, nil
}
