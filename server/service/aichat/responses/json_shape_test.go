package responses

import (
	"context"
	"strings"
	"testing"
)

// strPtr returns a pointer to s (helper for the nullable ImageTask fields).
func strPtr(s string) *string { return &s }

// TestVariantJSONShape locks the v11 snake_case JSON contract of the catalog
// variant (AiClientTools::variantsNamed): variant_id/title/year/area/
// playback_groups. It is the shape serialized into the compare_candidates tool
// result and the confirm_version client-action candidates.
func TestVariantJSONShape(t *testing.T) {
	variants := []Variant{{VariantID: 10, Title: "星际穿越", Year: 2020, Area: "大陆", PlaybackGroups: 2}}
	got := jsonString(variants)
	want := `[{"variant_id":10,"title":"星际穿越","year":2020,"area":"大陆","playback_groups":2}]`
	if got != want {
		t.Fatalf("Variant JSON = %s\nwant %s", got, want)
	}
	for _, banned := range []string{`"VariantID"`, `"Title"`, `"Year"`, `"Area"`, `"PlaybackGroups"`} {
		if strings.Contains(got, banned) {
			t.Fatalf("Variant JSON %s must not contain %s", got, banned)
		}
	}
}

// TestImageTaskJSONShape locks the v11 snake_case public view of a member image
// task (MemberAiImageService::statuses): id/status/url/error/thread_id/
// created_at, with url/error/thread_id nullable.
func TestImageTaskJSONShape(t *testing.T) {
	task := ImageTask{ID: 1, Status: "queued", URL: strPtr("https://example.test/p.png"), Error: nil, ThreadID: strPtr("thr_x"), CreatedAt: "2026-01-01T00:00:00+00:00"}
	got := jsonString(task)
	want := `{"id":1,"status":"queued","url":"https://example.test/p.png","error":null,"thread_id":"thr_x","created_at":"2026-01-01T00:00:00+00:00"}`
	if got != want {
		t.Fatalf("ImageTask JSON = %s\nwant %s", got, want)
	}

	// Absent nullable fields serialize as null (v11 `string|null`), never "".
	empty := jsonString(ImageTask{ID: 2, Status: "queued"})
	if !strings.Contains(empty, `"url":null`) || !strings.Contains(empty, `"error":null`) || !strings.Contains(empty, `"thread_id":null`) {
		t.Fatalf("ImageTask absent nullable fields = %s, want url/error/thread_id null", empty)
	}
	for _, banned := range []string{`"ID"`, `"Status"`, `"URL"`, `"ThreadID"`, `"CreatedAt"`} {
		if strings.Contains(got, banned) {
			t.Fatalf("ImageTask JSON %s must not contain %s", got, banned)
		}
	}
}

// TestCompareCandidatesToolResultSnakeCase locks the compare_candidates tool
// result handed back to the model: the candidates carry the snake_case variant
// contract, not Go field names.
func TestCompareCandidatesToolResultSnakeCase(t *testing.T) {
	ctx := context.Background()
	variants := &fakeVariants{sameName: map[int64][]Variant{
		10: {{VariantID: 10, Title: "星际穿越", Year: 2020, Area: "大陆", PlaybackGroups: 2}},
	}}
	svc := New(Deps{Threads: NewMemory(), Variants: variants})
	state := NewAgentState()
	out, err := svc.runTool(ctx, &ResponseTurn{Request: Request{Input: "星际"}}, &captureWriter{}, &state, svc.toolDefinitions(false), "compare_candidates", `{"variant_id":10}`)
	if err != nil {
		t.Fatalf("runTool: %v", err)
	}
	want := `{"candidates":[{"variant_id":10,"title":"星际穿越","year":2020,"area":"大陆","playback_groups":2}]}`
	if out != want {
		t.Fatalf("compare_candidates tool result = %s\nwant %s", out, want)
	}
}

// TestConfirmVersionClientActionSnakeCase locks the confirm_version client
// action arguments: candidates are the snake_case variant contract (v11
// AiClientTools::prepareCall → response.client_action.created).
func TestConfirmVersionClientActionSnakeCase(t *testing.T) {
	ctx := context.Background()
	variants := &fakeVariants{
		targets: map[int64]*PlaybackTarget{1: {VariantID: 1, Title: "星际穿越"}},
		sameName: map[int64][]Variant{1: {
			{VariantID: 1, Title: "星际穿越", Year: 2020, Area: "大陆", PlaybackGroups: 2},
			{VariantID: 2, Title: "星际穿越", Year: 2021, Area: "港台", PlaybackGroups: 1},
		}},
	}
	svc := New(Deps{Variants: variants})

	pc, err := svc.prepareClientCall(ctx, "open_player", `{"variant_id":1}`, false, []string{"open_player", "confirm_version"})
	if err != nil {
		t.Fatalf("prepareClientCall: %v", err)
	}
	if pc.Action != "confirm_version" {
		t.Fatalf("action = %q, want confirm_version", pc.Action)
	}
	js := jsonString(pc.Arguments)
	for _, banned := range []string{`"VariantID"`, `"PlaybackGroups"`, `"PlaybackGroupID"`} {
		if strings.Contains(js, banned) {
			t.Fatalf("confirm_version arguments %s must not contain %s", js, banned)
		}
	}
	for _, want := range []string{`"variant_id":1`, `"candidates"`, `"playback_groups":2`, `"requested_action":"open_player"`} {
		if !strings.Contains(js, want) {
			t.Fatalf("confirm_version arguments %s must contain %s", js, want)
		}
	}
}

// TestCompletedImagesSnakeCase locks the response.completed images payload:
// the member image tasks use the snake_case public view (id/status/url/error/
// thread_id/created_at), not Go field names.
func TestCompletedImagesSnakeCase(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	mem.SetQuota(7, 5)
	img := &fakeImage{
		enabled: true,
		statuses: map[int64]ImageTask{
			1: {ID: 1, Status: "queued", ThreadID: strPtr("thr_x"), CreatedAt: "2026-01-01T00:00:00+00:00"},
		},
	}
	driver := &fakeDriver{results: []DriverResult{
		{ToolCalls: []ToolCall{{ID: "c1", Name: "image_generation", Arguments: `{"prompt":"海报"}`}}},
		{Text: "已开始生成"},
	}}
	svc := New(Deps{
		Config: fixedConfig(nil), Threads: mem, Quota: mem, Actions: mem, Feedback: mem,
		Recall: &fakeRecall{}, Expand: &fakeExpander{}, Rerank: &fakeReranker{}, Federation: &fakeFederation{},
		Image: img, Driver: driver, Variants: &fakeVariants{},
	})

	turn, err := svc.Prepare(ctx, ThreadOwner{UserID: 7}, Request{Input: "x", SearchMode: ModeThinking})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	cw := &captureWriter{}
	svc.Run(ctx, turn, cw)

	completed := mustFind(t, cw, EventCompleted)
	cresp := asMapVal(t, completed, "response")
	imagesJSON := jsonString(cresp["images"])
	want := `[{"id":1,"status":"queued","url":null,"error":null,"thread_id":"thr_x","created_at":"2026-01-01T00:00:00+00:00"}]`
	if imagesJSON != want {
		t.Fatalf("completed images = %s\nwant %s", imagesJSON, want)
	}
}
