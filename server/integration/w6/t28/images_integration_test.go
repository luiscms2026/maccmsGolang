// Package t28 is the D10「图片更新策略」cross-package integration slice. It
// wires the read-only service/collect/images slice to the read-only
// service/collect/updates slice — the two real packages that each own half of
// the v11 cover-update pipeline — and drives them as one flow:
//
//	updates.FilterUprule / updates.PlanVodUpdate (the `j` uprule gate and the
//	picReplaceable update decision, producing plan.pic / plan.pic_changed)
//	    -> the v11 ingest result shape {outcome, id, mid, pic_url}
//	    -> images.SyncPolicy / images.Dispatcher (per-type global gate,
//	       sync_pic_opt 1/2 override, http(s) final gate, collect.image enqueue)
//
// It also cross-checks the duplicated PicReplaceable rule in both read-only
// modules and the shared numeric mid contract, so a divergence between the
// update planner and the image dispatcher is caught before wiring.
//
// Everything is synthetic: the collect-scope flags and the collect.image queue
// are in-memory stand-ins for ConfigService::get('collect') and think-queue's
// ImageJob driver. No database, cache, network or external service is touched.
package t28

import (
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/images"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/updates"
)

// ---- synthetic adapters (fixtures) ---------------------------------------

// mapConfig is a synthetic collect-scope config: key -> bool, matching
// images.Config.Bool (absent key defaults to false, as in v11's `?? false`).
type mapConfig map[string]bool

func (m mapConfig) Bool(key string) bool { return m[key] }

// recordingQueue records every collect.image enqueue payload for assertions.
type recordingQueue struct {
	pushes []images.ImageJobData
}

func (q *recordingQueue) PushImage(d images.ImageJobData) { q.pushes = append(q.pushes, d) }

func intPtr(v int) *int       { return &v }
func strPtr(v string) *string { return &v }

// newPipeline wires the real SyncPolicy and Dispatcher over the synthetic
// adapters, mirroring the production ConfigService + queue driver wiring.
func newPipeline(cfg mapConfig) (*images.Dispatcher, *recordingQueue) {
	policy := images.NewSyncPolicy(cfg)
	q := &recordingQueue{}
	return images.NewDispatcher(policy, q), q
}

// wantJob is the expected enqueue payload for one dispatched cover.
func wantJob(mid, id int, url string) images.ImageJobData {
	return images.ImageJobData{Mid: mid, ID: id, Field: "pic", URL: url}
}

// assertSinglePush fails unless the queue received exactly one enqueue whose
// payload equals want.
func assertSinglePush(t *testing.T, q *recordingQueue, want images.ImageJobData) {
	t.Helper()
	if len(q.pushes) != 1 {
		t.Fatalf("enqueued %d jobs, want 1 (pushes=%+v)", len(q.pushes), q.pushes)
	}
	if q.pushes[0] != want {
		t.Fatalf("enqueue = %+v, want %+v", q.pushes[0], want)
	}
}

// planVodUpdateResult drives the real updates.PlanVodUpdate for a matched vod
// and converts its pic plan into the v11 updateExisting ingest-result shape:
// pic_url is present only when plan.pic_changed is true and the incoming pic is
// non-empty (CollectIngestService.php:511). That conversion is the contract
// glue between the two packages, not a re-implementation of either rule.
func planVodUpdateResult(itemPic, oldPic string, configuredUprule []string) (updates.Plan, images.IngestResult) {
	plan := updates.PlanVodUpdate(updates.UpdateInput{
		Letters: updates.FilterUprule(updates.MidVOD, configuredUprule),
		Item:    updates.Item{"pic": itemPic},
		Detail:  updates.Detail{Pic: oldPic},
	})

	res := images.IngestResult{
		Outcome: images.OutcomeUpdated,
		ID:      intPtr(3),
		Mid:     intPtr(updates.MidVOD),
	}
	if plan.PicChanged && itemPic != "" {
		res.PicURL = strPtr(itemPic)
	}
	return plan, res
}

// ---- D10 domain entry -----------------------------------------------------

// TestD10 is the domain-10 integration entry; G04 is the v11 图片同步门控
// acceptance (CollectImageSyncPolicy + CollectImageDispatcher + picReplaceable).
func TestD10(t *testing.T) {
	t.Run("G04", func(t *testing.T) {
		t.Run("pic_replaceable_cross_package_parity", testD10G04PicReplaceableParity)
		t.Run("upstream_uprule_plan_gates_dispatch", testD10G04UpstreamPlanGatesDispatch)
		t.Run("insert_and_outcome_contract_across_mids", testD10G04InsertAndOutcomeContract)
		t.Run("run_override_and_final_http_gate", testD10G04RunOverrideAndFinalHTTPGate)
	})
}

// testD10G04PicReplaceableParity cross-checks the two independent read-only
// implementations of v11 CollectIngestService::picReplaceable: the one used by
// the update planner (updates) and the one used by the image sync slice
// (images). They must agree on every boundary case, otherwise the update plan
// and the enqueue decision disagree about whether a cover changed.
func testD10G04PicReplaceableParity(t *testing.T) {
	cases := []struct {
		name       string
		newPic     string
		oldPic     string
		wantShared bool // anchors that both sides must produce the v11 value
	}{
		{"localised_old_blocks", "http://a/c.jpg", "collect/1/202501/x.jpg", false},
		{"empty_old_allows", "http://a/c.jpg", "", true},
		{"err_marker_allows_retry", "http://a/b.jpg", "http://a/b.jpg#err", true},
		{"same_remote_url_blocks", "http://a/b.jpg", "http://a/b.jpg", false},
		{"different_remote_url_allows", "http://a/c.jpg", "http://a/b.jpg", true},
		{"empty_new_blocks", "", "http://a/b.jpg", false},
		{"uppercase_old_prefix_is_localised", "http://a/c.jpg", "HTTP://a/b.jpg", false},
		{"https_old_is_remote", "https://a/c.jpg", "https://a/b.jpg", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotImages := images.PicReplaceable(tc.newPic, tc.oldPic)
			gotUpdates := updates.PicReplaceable(tc.newPic, tc.oldPic)
			if gotImages != gotUpdates {
				t.Fatalf("PicReplaceable divergence: images=%v updates=%v (new=%q old=%q)", gotImages, gotUpdates, tc.newPic, tc.oldPic)
			}
			if gotImages != tc.wantShared {
				t.Fatalf("shared PicReplaceable(%q, %q) = %v, want %v", tc.newPic, tc.oldPic, gotImages, tc.wantShared)
			}
		})
	}
}

// testD10G04UpstreamPlanGatesDispatch is the cross-package core of G.4: the
// real updates.PlanVodUpdate decides whether the pic changes under the
// configured uprule, its pic_changed flag builds the ingest result, and the
// real images.Dispatcher decides whether to enqueue the collect.image job.
// It covers the uprule `j` gate, the cover-guard cases and the policy gates.
func testD10G04UpstreamPlanGatesDispatch(t *testing.T) {
	cfg := mapConfig{"sync_pic_vod": true}
	disp, q := newPipeline(cfg)

	cases := []struct {
		name       string
		uprule     []string
		newPic     string
		oldPic     string
		wantPlan   bool
		wantQueued bool
	}{
		// uprule `j` selected: the replaceable decision drives pic_changed.
		{"j_localised_old_not_overwritten", []string{"j"}, "http://a/c.jpg", "collect/1/202501/x.jpg", false, false},
		{"j_empty_old_dispatches", []string{"j"}, "http://a/c.jpg", "", true, true},
		{"j_err_marker_old_retries", []string{"j"}, "http://a/c.jpg", "http://a/b.jpg#err", true, true},
		{"j_empty_new_never_replaces", []string{"j"}, "", "http://a/b.jpg", false, false},
		// uprule without `j`: pic must remain untouched even when replaceable.
		{"uprule_without_j_blocks", []string{"g"}, "http://a/c.jpg", "", false, false},
		// invalid/empty uprule also filters out `j`.
		{"invalid_uprule_letter_blocks", []string{"z"}, "http://a/c.jpg", "", false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q.pushes = nil
			plan, res := planVodUpdateResult(tc.newPic, tc.oldPic, tc.uprule)
			if plan.PicChanged != tc.wantPlan {
				t.Fatalf("plan.PicChanged = %v, want %v (plan.Pic=%v)", plan.PicChanged, tc.wantPlan, plan.Pic)
			}
			if got := disp.DispatchIngestResult(0, res); got != tc.wantQueued {
				t.Fatalf("DispatchIngestResult = %v, want %v (pic_url=%v)", got, tc.wantQueued, res.PicURL)
			}
			if tc.wantQueued {
				assertSinglePush(t, q, wantJob(updates.MidVOD, 3, tc.newPic))
			} else if len(q.pushes) != 0 {
				t.Fatalf("enqueued %d jobs, want 0", len(q.pushes))
			}
		})
	}

	t.Run("policy_off_blocks_planned_pic_change", func(t *testing.T) {
		q.pushes = nil
		plan, res := planVodUpdateResult("http://a/c.jpg", "", []string{"j"})
		if !plan.PicChanged {
			t.Fatal("precondition: plan.PicChanged = false, want true")
		}
		offDisp, offQ := newPipeline(mapConfig{"sync_pic_vod": false})
		if got := offDisp.DispatchIngestResult(0, res); got != false {
			t.Fatalf("DispatchIngestResult(global off) = %v, want false", got)
		}
		if len(offQ.pushes) != 0 {
			t.Fatalf("global off enqueued %d jobs, want 0", len(offQ.pushes))
		}
		if got := disp.DispatchIngestResult(2, res); got != false {
			t.Fatalf("DispatchIngestResult(opt=2) = %v, want false", got)
		}
		if len(q.pushes) != 0 {
			t.Fatalf("opt=2 enqueued %d jobs, want 0", len(q.pushes))
		}
	})
}

// testD10G04InsertAndOutcomeContract covers the insert branch and the shared
// mid/config-key contract across the two packages: an inserted result always
// carries pic_url (no replaceable guard), the dispatcher maps each content mid
// (values taken from updates' mid constants) to the collect.sync_pic_<type>
// key, and only inserted/updated outcomes are eligible.
func testD10G04InsertAndOutcomeContract(t *testing.T) {
	cfg := mapConfig{
		"sync_pic_vod":     true,
		"sync_pic_art":     false,
		"sync_pic_manga":   true,
		"sync_pic_actor":   true,
		"sync_pic_role":    false,
		"sync_pic_website": false,
	}
	disp, q := newPipeline(cfg)

	cases := []struct {
		name string
		mid  int
		want bool
	}{
		{"vod on", updates.MidVOD, true},
		{"art off", updates.MidArt, false},
		{"manga on", updates.MidManga, true},
		{"actor on", updates.MidActor, true},
		{"role off", updates.MidRole, false},
		{"website off", updates.MidWebsite, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q.pushes = nil
			res := images.IngestResult{
				Outcome: images.OutcomeInserted,
				ID:      intPtr(7),
				Mid:     intPtr(tc.mid),
				PicURL:  strPtr("http://a/b.jpg"),
			}
			if got := disp.DispatchIngestResult(0, res); got != tc.want {
				t.Fatalf("DispatchIngestResult(mid=%d) = %v, want %v", tc.mid, got, tc.want)
			}
			if tc.want {
				assertSinglePush(t, q, wantJob(tc.mid, 7, "http://a/b.jpg"))
			} else if len(q.pushes) != 0 {
				t.Fatalf("DispatchIngestResult(mid=%d) enqueued %d jobs, want 0", tc.mid, len(q.pushes))
			}
		})
	}

	// Only inserted/updated outcomes are eligible; skipped/failed never
	// dispatch even with an enabled policy and a remote pic_url.
	for _, outcome := range []string{"skipped", "failed", ""} {
		t.Run("outcome_"+outcome, func(t *testing.T) {
			q.pushes = nil
			res := images.IngestResult{
				Outcome: outcome,
				ID:      intPtr(8),
				Mid:     intPtr(updates.MidVOD),
				PicURL:  strPtr("http://a/b.jpg"),
			}
			if got := disp.DispatchIngestResult(0, res); got != false {
				t.Fatalf("DispatchIngestResult(outcome=%q) = %v, want false", outcome, got)
			}
			if len(q.pushes) != 0 {
				t.Fatalf("outcome=%q enqueued %d jobs, want 0", outcome, len(q.pushes))
			}
		})
	}
}

// testD10G04RunOverrideAndFinalHTTPGate verifies the per-run override
// (sync_pic_opt=1 forces on for a globally-off type; =2 forces off for a
// globally-on type) together with the dispatcher's final remote-URL gate: a
// value that the update planner marks replaceable but that is not an http(s)
// URL must still never be enqueued.
func testD10G04RunOverrideAndFinalHTTPGate(t *testing.T) {
	t.Run("opt1_overrides_global_off", func(t *testing.T) {
		disp, q := newPipeline(mapConfig{"sync_pic_art": false})
		// v11 art cover is uprule letter `d`; the art letter table still lists
		// it, while the policy override forces the dispatch regardless.
		if got := append([]string(nil), updates.FilterUprule(updates.MidArt, []string{"d"})...); len(got) != 1 || got[0] != "d" {
			t.Fatalf("FilterUprule(MidArt, [d]) = %v, want [d]", got)
		}
		if got := disp.Dispatch(1, images.MIDArt, 9, "https://a/c.jpg"); got != true {
			t.Fatalf("Dispatch(opt=1, art) = %v, want true", got)
		}
		assertSinglePush(t, q, wantJob(images.MIDArt, 9, "https://a/c.jpg"))
	})

	t.Run("opt2_overrides_global_on", func(t *testing.T) {
		disp, q := newPipeline(mapConfig{"sync_pic_vod": true})
		if got := disp.Dispatch(2, images.MIDVod, 9, "http://a/c.jpg"); got != false {
			t.Fatalf("Dispatch(opt=2, vod) = %v, want false", got)
		}
		if len(q.pushes) != 0 {
			t.Fatalf("opt=2 enqueued %d jobs, want 0", len(q.pushes))
		}
	})

	t.Run("replaceable_non_http_still_blocked", func(t *testing.T) {
		disp, q := newPipeline(mapConfig{"sync_pic_vod": true})
		// A replaceable relative value becomes pic_changed in the plan, so the
		// ingest result carries it; the dispatcher's http(s) gate must still
		// reject it.
		plan, res := planVodUpdateResult("collect/1/202501/x.jpg", "", []string{"j"})
		if !plan.PicChanged {
			t.Fatal("precondition: plan.PicChanged = false, want true")
		}
		if res.PicURL == nil {
			t.Fatal("precondition: ingest result pic_url is nil, want the planned pic")
		}
		if got := disp.DispatchIngestResult(0, res); got != false {
			t.Fatalf("DispatchIngestResult(non-http) = %v, want false", got)
		}
		if len(q.pushes) != 0 {
			t.Fatalf("non-http enqueued %d jobs, want 0", len(q.pushes))
		}
	})
}
