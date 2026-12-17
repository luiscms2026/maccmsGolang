package responses

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// TestD14 is the domain-14 entry for this slice. It groups the G05 streaming/
// session-ownership acceptance cases under stable sub-test names so
// `go test -run '^TestD14$'` selects every case below instead of matching zero
// tests (防空跑).
func TestD14(t *testing.T) {
	t.Run("G05", func(t *testing.T) {
		t.Run("guest_first_request_generates_client_id_and_streams", testG05GuestFirstRequest)
		t.Run("other_client_id_cannot_see_thread", testG05OtherClient404)
		t.Run("message_limit_409", testG05MessageLimit)
	})
}

func testG05GuestFirstRequest(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	recall := &fakeRecall{result: RecallResult{
		Cards:          []Card{card(1, "星际穿越", "马修"), card(2, "银翼杀手", "哈里森")},
		CandidateCount: 2,
		Sources:        map[string]any{"meili": "hit"},
	}}
	svc := newTestService(mem, fixedConfig(nil), recall, nil)

	req, err := ParseRequest([]byte(`{"input":"找部科幻片","metadata":{"search_mode":"fast"}}`))
	if err != nil {
		t.Fatalf("ParseRequest: %v", err)
	}

	turn, err := svc.Prepare(ctx, ThreadOwner{}, req)
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	// First request without X-Client-Id must generate a well-formed client id.
	if !ValidClientID(turn.Owner.ClientID) {
		t.Fatalf("generated client id %q is not well-formed", turn.Owner.ClientID)
	}
	if !turn.IsNewThread {
		t.Fatalf("expected a new thread")
	}

	cw := &captureWriter{}
	svc.Run(ctx, turn, cw)

	created := mustFind(t, cw, EventResponseCreated)
	resp := asMapVal(t, created, "response")
	if strFieldVal(t, resp, "client_id") != turn.Owner.ClientID {
		t.Fatalf("response.created client_id = %q, want %q", strFieldVal(t, resp, "client_id"), turn.Owner.ClientID)
	}
	if strFieldVal(t, resp, "status") != "in_progress" {
		t.Fatalf("response.created status = %q, want in_progress", strFieldVal(t, resp, "status"))
	}
	if strFieldVal(t, resp, "thread_id") != turn.ThreadUID {
		t.Fatalf("response.created thread_id = %q, want %q", strFieldVal(t, resp, "thread_id"), turn.ThreadUID)
	}

	completed := mustFind(t, cw, EventCompleted)
	cresp := asMapVal(t, completed, "response")
	if strFieldVal(t, cresp, "status") != "completed" {
		t.Fatalf("status = %q, want completed", strFieldVal(t, cresp, "status"))
	}
	if strFieldVal(t, cresp, "output_text") != "找到 2 部相关影片" {
		t.Fatalf("output_text = %q", strFieldVal(t, cresp, "output_text"))
	}
	movies, ok := cresp["movies"].([]Card)
	if !ok || len(movies) != 2 {
		t.Fatalf("movies = %#v, want 2 cards", cresp["movies"])
	}

	// The session is now visible to the generated client id.
	got, err := mem.OwnedByID(ctx, turn.Owner, turn.ThreadID)
	if err != nil || got == nil {
		t.Fatalf("thread not visible to generated owner: %v", err)
	}
	if mem.MessageCount(turn.ThreadID) != 2 {
		t.Fatalf("message count = %d, want 2", mem.MessageCount(turn.ThreadID))
	}
}

func testG05OtherClient404(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	recall := &fakeRecall{result: RecallResult{Sources: map[string]any{}}}
	svc := newTestService(mem, fixedConfig(nil), recall, nil)

	turn, err := svc.Prepare(ctx, ThreadOwner{}, Request{Input: "hi", SearchMode: ModeFast})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}

	// Another guest client id must not see the thread (indistinguishable from
	// missing → 404).
	_, err = svc.Prepare(ctx, ThreadOwner{ClientID: "other_client_12345"}, Request{Input: "hi", SearchMode: ModeFast, ThreadID: turn.ThreadUID})
	if Code(err) != CodeNotFound {
		t.Fatalf("cross-client Prepare error = %v, want not_found", err)
	}
}

func testG05MessageLimit(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	recall := &fakeRecall{result: RecallResult{Sources: map[string]any{}}}
	svc := newTestService(mem, fixedConfig(nil), recall, nil)

	owner := ThreadOwner{ClientID: "client_12345"}
	turn, err := svc.Prepare(ctx, owner, Request{Input: "hi", SearchMode: ModeFast})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	// Fill to exactly 40 messages (20 turns).
	for i := 0; i < 20; i++ {
		if err := mem.AppendTurn(ctx, turn.ThreadID, "resp_fill_"+string(rune('a'+i)), "u", "a", nil, ModeFast); err != nil {
			t.Fatalf("AppendTurn: %v", err)
		}
	}
	if mem.MessageCount(turn.ThreadID) != 40 {
		t.Fatalf("message count = %d, want 40", mem.MessageCount(turn.ThreadID))
	}

	_, err = svc.Prepare(ctx, owner, Request{Input: "again", SearchMode: ModeFast, ThreadID: turn.ThreadUID})
	if Code(err) != CodeThreadMessageLimit {
		t.Fatalf("full-thread Prepare error = %v, want ai_thread_message_limit", err)
	}
}

func TestEnabled(t *testing.T) {
	svc := New(Deps{Config: func() Config { return Config{Enabled: true, ResponsesEnabled: true} }})
	if !svc.Enabled() {
		t.Fatal("Enabled() = false, want true")
	}
	svc = New(Deps{Config: func() Config { return Config{Enabled: true, ResponsesEnabled: false} }})
	if svc.Enabled() {
		t.Fatal("Enabled() = true, want false (responses_enabled off)")
	}
}

func TestParseRequestValidation(t *testing.T) {
	var tooManyExclude strings.Builder
	tooManyExclude.WriteString(`{"input":"x","movie":{"exclude_ids":[`)
	for i := 0; i < 201; i++ {
		if i > 0 {
			tooManyExclude.WriteString(",")
		}
		tooManyExclude.WriteString("1")
	}
	tooManyExclude.WriteString(`]}}`)

	cases := []struct {
		name string
		body string
	}{
		{"unknown_top_key", `{"input":"x","extra":1}`},
		{"input_not_string", `{"input":1}`},
		{"bad_search_mode", `{"input":"x","metadata":{"search_mode":"weird"}}`},
		{"bad_thread_id", `{"input":"x","metadata":{"thread_id":"nope"}}`},
		{"bad_previous_response_id", `{"input":"x","previous_response_id":"nope"}}`},
		{"bad_tool_name", `{"input":"x","tools":["not_a_tool"]}`},
		{"bad_tool_shape", `{"input":"x","tools":[{"type":"server","name":"open_player"}]}`},
		{"bad_client_context_key", `{"input":"x","client_context":{"wat":1}}`},
		{"non_string_thread_id", `{"input":"x","metadata":{"thread_id":123}}`},
		{"non_string_previous_response_id", `{"input":"x","previous_response_id":123}}`},
		{"empty_search_mode", `{"input":"x","metadata":{"search_mode":""}}`},
		{"non_string_search_mode", `{"input":"x","metadata":{"search_mode":123}}`},
		{"non_string_tool_type", `{"input":"x","tools":[{"type":123,"name":"open_player"}]}`},
		{"client_context_non_string_page", `{"input":"x","client_context":{"page":123}}`},
		{"exclude_ids_fractional", `{"input":"x","movie":{"exclude_ids":[1.5]}}`},
		{"movie_non_scalar", `{"input":"x","movie":{"year":{"a":1}}}`},
		{"movie_unknown_key", `{"input":"x","movie":{"bogus":1}}`},
		{"exclude_ids_over_cap", tooManyExclude.String()},
	}
	for _, c := range cases {
		if _, err := ParseRequest([]byte(c.body)); Code(err) != CodeValidationFailed {
			t.Errorf("%s: err = %v, want validation_failed", c.name, err)
		}
	}

	// A valid body parses.
	req, err := ParseRequest([]byte(`{"input":" 找片 ","metadata":{"search_mode":"thinking","thread_id":"thr_` + "000000000000000000000000" + `"},"movie":{"year":2025,"playable":true},"tools":["open_player"]}`))
	if err != nil {
		t.Fatalf("valid body: %v", err)
	}
	if req.Input != "找片" || req.SearchMode != ModeThinking || req.ThreadID == "" {
		t.Fatalf("parsed request mismatch: %#v", req)
	}
	if req.Filter.Year != 2025 || !req.Filter.Playable {
		t.Fatalf("filter mismatch: %#v", req.Filter)
	}
	if len(req.ClientTools) != 1 || req.ClientTools[0] != "open_player" {
		t.Fatalf("client tools mismatch: %#v", req.ClientTools)
	}

	// Shape guards that v11 accepts (previously over-rejected): an int 0 in
	// exclude_ids, null page/playback (isset → absent), and null search_mode.
	valid := []struct {
		name string
		body string
	}{
		{"exclude_ids_zero", `{"input":"x","movie":{"exclude_ids":[0]}}`},
		{"client_context_null_page", `{"input":"x","client_context":{"page":null}}`},
		{"client_context_null_playback", `{"input":"x","client_context":{"playback":null}}`},
		{"null_search_mode", `{"input":"x","metadata":{"search_mode":null}}`},
	}
	for _, c := range valid {
		if _, err := ParseRequest([]byte(c.body)); err != nil {
			t.Errorf("%s: err = %v, want nil", c.name, err)
		}
	}
}

func TestPrepareFastGuestNoQuotaCharge(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	svc := newTestService(mem, fixedConfig(nil), &fakeRecall{}, nil)

	turn, err := svc.Prepare(ctx, ThreadOwner{}, Request{Input: "hi", SearchMode: ModeFast})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if turn.LedgerID != 0 {
		t.Fatalf("fast guest must not charge quota, ledger=%d", turn.LedgerID)
	}
}

func TestPrepareThinkingMemberChargesQuota(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	mem.SetQuota(7, 5)
	svc := newTestService(mem, fixedConfig(nil), &fakeRecall{}, nil)

	turn, err := svc.Prepare(ctx, ThreadOwner{UserID: 7}, Request{Input: "hi", SearchMode: ModeThinking})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if turn.LedgerID == 0 {
		t.Fatal("thinking member must charge quota")
	}
	if mem.UsedQuota(7) != 1 {
		t.Fatalf("used quota = %d, want 1", mem.UsedQuota(7))
	}
}

func TestPrepareQuotaExceededDiscardsEmptyThread(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	mem.SetQuota(7, 0) // no credit
	svc := newTestService(mem, fixedConfig(nil), &fakeRecall{}, nil)

	_, err := svc.Prepare(ctx, ThreadOwner{UserID: 7}, Request{Input: "hi", SearchMode: ModeThinking})
	if Code(err) != CodeMemberQuotaExceeded {
		t.Fatalf("err = %v, want ai_member_quota_exceeded", err)
	}
	if mem.ThreadCount() != 0 {
		t.Fatalf("empty thread must be discarded on charge failure, threads=%d", mem.ThreadCount())
	}
}

func TestRunFastSingleToolStep(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	recall := &fakeRecall{result: RecallResult{Cards: []Card{card(1, "a", "b")}, CandidateCount: 1, Sources: map[string]any{"meili": "hit"}}}
	svc := newTestService(mem, fixedConfig(nil), recall, nil)

	turn, err := svc.Prepare(ctx, ThreadOwner{}, Request{Input: "x", SearchMode: ModeFast})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	cw := &captureWriter{}
	svc.Run(ctx, turn, cw)

	want := []string{
		EventResponseCreated, EventRunEventCreated, EventOutputItemAdded,
		EventMovieToolProgress, EventOutputItemDone, EventOutputTextDelta,
		EventMoviePreviewCreated, EventCompleted,
	}
	got := cw.types()
	if len(got) != len(want) {
		t.Fatalf("frame sequence = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("frame[%d] = %q, want %q (full: %v)", i, got[i], want[i], got)
		}
	}

	added := mustFind(t, cw, EventOutputItemAdded)
	item := asMapVal(t, added, "item")
	if strFieldVal(t, item, "name") != "catalog_recall" {
		t.Fatalf("tool name = %q, want catalog_recall", strFieldVal(t, item, "name"))
	}

	progress := mustFind(t, cw, EventMovieToolProgress)
	prog := asMapVal(t, progress, "progress")
	if strFieldVal(t, prog, "strategy") != StrategyFast {
		t.Fatalf("strategy = %q, want %q", strFieldVal(t, prog, "strategy"), StrategyFast)
	}
	if recall.calls != 1 {
		t.Fatalf("recall calls = %d, want 1", recall.calls)
	}
	if recall.lastRerank {
		t.Fatal("fast mode must not rerank")
	}
}

func TestRunFastNoMatch(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	recall := &fakeRecall{result: RecallResult{Cards: []Card{}, Sources: map[string]any{"meili": "miss", "sql": "ok"}}}
	svc := newTestService(mem, fixedConfig(nil), recall, nil)

	turn, _ := svc.Prepare(ctx, ThreadOwner{}, Request{Input: "x", SearchMode: ModeFast})
	cw := &captureWriter{}
	svc.Run(ctx, turn, cw)

	if hasFrame(cw, EventMoviePreviewCreated) {
		t.Fatal("no cards must not emit movie_preview")
	}
	completed := mustFind(t, cw, EventCompleted)
	cresp := asMapVal(t, completed, "response")
	if cresp["empty_reason"] != "no_match" {
		t.Fatalf("empty_reason = %v, want no_match", cresp["empty_reason"])
	}
}

func TestRunFastRecallErrorFailsInternalError(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	recall := &fakeRecall{err: errors.New("db down")}
	svc := newTestService(mem, fixedConfig(nil), recall, nil)

	turn, _ := svc.Prepare(ctx, ThreadOwner{}, Request{Input: "x", SearchMode: ModeFast})
	cw := &captureWriter{}
	svc.Run(ctx, turn, cw)

	failed := mustFind(t, cw, EventFailed)
	fresp := asMapVal(t, failed, "response")
	errMap := asMapVal(t, fresp, "error")
	if strFieldVal(t, errMap, "code") != CodeInternalError {
		t.Fatalf("code = %q, want internal_error", strFieldVal(t, errMap, "code"))
	}
	if errMap["retryable"] != true {
		t.Fatalf("retryable = %v, want true", errMap["retryable"])
	}
	// rollback: no messages written, empty new thread discarded.
	if mem.MessageCount(turn.ThreadID) != 0 {
		t.Fatalf("messages written on failure, count=%d", mem.MessageCount(turn.ThreadID))
	}
	if mem.ThreadCount() != 0 {
		t.Fatalf("empty thread not discarded on failure, threads=%d", mem.ThreadCount())
	}
}

func TestRunThinkingUnavailableRollsBack(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	mem.SetQuota(9, 5)
	cfg := fixedConfig(func(c *Config) { c.Provider = "anthropic" })
	svc := newTestService(mem, cfg, &fakeRecall{}, nil)

	turn, err := svc.Prepare(ctx, ThreadOwner{UserID: 9}, Request{Input: "x", SearchMode: ModeThinking})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if mem.UsedQuota(9) != 1 {
		t.Fatalf("used quota = %d, want 1 before run", mem.UsedQuota(9))
	}

	cw := &captureWriter{}
	svc.Run(ctx, turn, cw)

	failed := mustFind(t, cw, EventFailed)
	errMap := asMapVal(t, asMapVal(t, failed, "response"), "error")
	if strFieldVal(t, errMap, "code") != CodeUnavailable {
		t.Fatalf("code = %q, want ai_chat_unavailable", strFieldVal(t, errMap, "code"))
	}
	if errMap["retryable"] != false {
		t.Fatalf("retryable = %v, want false", errMap["retryable"])
	}
	// rollback: quota refunded, thread discarded, no messages.
	if mem.UsedQuota(9) != 0 {
		t.Fatalf("used quota = %d, want 0 after rollback", mem.UsedQuota(9))
	}
	if mem.ThreadCount() != 0 {
		t.Fatalf("thread not discarded, threads=%d", mem.ThreadCount())
	}
}

func TestRunClientDisconnectRollsBack(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	recall := &fakeRecall{result: RecallResult{Cards: []Card{card(1, "a", "b")}, Sources: map[string]any{}}}
	svc := newTestService(mem, fixedConfig(nil), recall, nil)

	turn, _ := svc.Prepare(ctx, ThreadOwner{}, Request{Input: "x", SearchMode: ModeFast})
	cw := &captureWriter{abortAt: 2} // disconnect on the second frame
	svc.Run(ctx, turn, cw)

	if hasFrame(cw, EventFailed) {
		t.Fatal("disconnect must not emit response.failed")
	}
	if mem.ThreadCount() != 0 {
		t.Fatalf("empty thread not discarded on disconnect, threads=%d", mem.ThreadCount())
	}
}
