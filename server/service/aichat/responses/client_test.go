package responses

import (
	"context"
	"fmt"
	"testing"
)

// seedAction records a pending client action and returns its action_id.
func seedAction(mem *Memory, threadID int64, responseID, name string) string {
	actionID, err := mem.Create(context.Background(), ClientActionInput{
		ThreadID:   threadID,
		ResponseID: responseID,
		Name:       name,
		Arguments:  map[string]any{"variant_id": int64(1)},
		StateJSON:  `{"history":[],"agent":{"candidates":[],"presented":[],"followups":[],"terms":[],"sources":{},"images":[],"expanded":false,"output_index":0,"version_confirmed":false},"calls":1,"tool_call_id":"c1","request":{"movie":{},"context":{},"client_tools":["open_player"],"client_context":{}}}`,
		CreatedAt:  "2026-01-01 00:00:00",
	})
	if err != nil {
		panic(err)
	}
	return actionID
}

func TestClientToolResultsHappyPath(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	svc := newTestService(mem, fixedConfig(nil), &fakeRecall{}, nil)

	owner := ThreadOwner{ClientID: "client_12345"}
	turn, err := svc.Prepare(ctx, owner, Request{Input: "x", SearchMode: ModeFast})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	actionID := seedAction(mem, turn.ThreadID, turn.ResponseID, "open_player")

	body := fmt.Sprintf(`{"response_id":"%s","action_id":"%s","action":"open_player","ok":true}`, turn.ResponseID, actionID)
	resume, err := svc.ClientToolResults(ctx, owner, []byte(body))
	if err != nil {
		t.Fatalf("ClientToolResults: %v", err)
	}
	if resume.Resume == nil {
		t.Fatal("expected a resume turn")
	}
	if resume.ThreadID != turn.ThreadID {
		t.Fatalf("resume thread = %d, want %d", resume.ThreadID, turn.ThreadID)
	}
	if resume.LedgerID != 0 {
		t.Fatalf("resume must not charge quota, ledger=%d", resume.LedgerID)
	}
	if resume.Resume.PreviousResponseID != turn.ResponseID {
		t.Fatalf("previous_response_id = %q, want %q", resume.Resume.PreviousResponseID, turn.ResponseID)
	}

	if a := mem.Action(actionID); a == nil || a.Status != 2 {
		t.Fatalf("action not consumed, status=%v", a)
	}
}

func TestClientToolResultsConsumed409(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	svc := newTestService(mem, fixedConfig(nil), &fakeRecall{}, nil)

	owner := ThreadOwner{ClientID: "client_12345"}
	turn, _ := svc.Prepare(ctx, owner, Request{Input: "x", SearchMode: ModeFast})
	actionID := seedAction(mem, turn.ThreadID, turn.ResponseID, "open_player")
	body := fmt.Sprintf(`{"response_id":"%s","action_id":"%s","action":"open_player","ok":true}`, turn.ResponseID, actionID)

	if _, err := svc.ClientToolResults(ctx, owner, []byte(body)); err != nil {
		t.Fatalf("first consume: %v", err)
	}
	if _, err := svc.ClientToolResults(ctx, owner, []byte(body)); Code(err) != CodeClientActionConsumed {
		t.Fatalf("second consume err = %v, want ai_client_action_consumed", err)
	}
}

func TestClientToolResultsOtherOwner404(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	svc := newTestService(mem, fixedConfig(nil), &fakeRecall{}, nil)

	owner := ThreadOwner{ClientID: "client_12345"}
	turn, _ := svc.Prepare(ctx, owner, Request{Input: "x", SearchMode: ModeFast})
	actionID := seedAction(mem, turn.ThreadID, turn.ResponseID, "open_player")
	body := fmt.Sprintf(`{"response_id":"%s","action_id":"%s","action":"open_player","ok":true}`, turn.ResponseID, actionID)

	_, err := svc.ClientToolResults(ctx, ThreadOwner{ClientID: "other_12345"}, []byte(body))
	if Code(err) != CodeNotFound {
		t.Fatalf("err = %v, want not_found", err)
	}
}

func TestClientToolResultsActionMismatch422(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	svc := newTestService(mem, fixedConfig(nil), &fakeRecall{}, nil)

	owner := ThreadOwner{ClientID: "client_12345"}
	turn, _ := svc.Prepare(ctx, owner, Request{Input: "x", SearchMode: ModeFast})
	actionID := seedAction(mem, turn.ThreadID, turn.ResponseID, "open_player")
	body := fmt.Sprintf(`{"response_id":"%s","action_id":"%s","action":"play_episode","ok":true}`, turn.ResponseID, actionID)

	_, err := svc.ClientToolResults(ctx, owner, []byte(body))
	if Code(err) != CodeValidationFailed {
		t.Fatalf("err = %v, want validation_failed", err)
	}
}

func TestClientToolResultsSnapshotInvalid422(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	svc := newTestService(mem, fixedConfig(nil), &fakeRecall{}, nil)

	owner := ThreadOwner{ClientID: "client_12345"}
	turn, _ := svc.Prepare(ctx, owner, Request{Input: "x", SearchMode: ModeFast})
	actionID := seedAction(mem, turn.ThreadID, turn.ResponseID, "open_player")
	// Empty fakeVariants → any variant_id is invalid.
	body := fmt.Sprintf(`{"response_id":"%s","action_id":"%s","action":"open_player","ok":true,"snapshot":{"variant_id":999}}`, turn.ResponseID, actionID)

	_, err := svc.ClientToolResults(ctx, owner, []byte(body))
	if Code(err) != CodeClientSnapshotInvalid {
		t.Fatalf("err = %v, want ai_client_snapshot_invalid", err)
	}
	// The action stays pending (v11: snapshot mismatch keeps it claimable).
	if a := mem.Action(actionID); a.Status != 1 {
		t.Fatalf("action must stay pending on snapshot failure, status=%d", a.Status)
	}
}

func TestClientToolResultsMessageLimit409(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	svc := newTestService(mem, fixedConfig(nil), &fakeRecall{}, nil)

	owner := ThreadOwner{ClientID: "client_12345"}
	turn, _ := svc.Prepare(ctx, owner, Request{Input: "x", SearchMode: ModeFast})
	actionID := seedAction(mem, turn.ThreadID, turn.ResponseID, "open_player")
	for i := 0; i < 20; i++ {
		if err := mem.AppendTurn(ctx, turn.ThreadID, fmt.Sprintf("resp_fill_%d", i), "u", "a", nil, ModeFast); err != nil {
			t.Fatalf("AppendTurn: %v", err)
		}
	}
	body := fmt.Sprintf(`{"response_id":"%s","action_id":"%s","action":"open_player","ok":true}`, turn.ResponseID, actionID)
	_, err := svc.ClientToolResults(ctx, owner, []byte(body))
	if Code(err) != CodeThreadMessageLimit {
		t.Fatalf("err = %v, want ai_thread_message_limit", err)
	}
}

func TestFeedbackHappyPathAndResubmit(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	recall := &fakeRecall{result: RecallResult{Cards: []Card{card(1, "a", "b")}, Sources: map[string]any{"meili": "hit"}}}
	svc := newTestService(mem, fixedConfig(nil), recall, nil)

	owner := ThreadOwner{ClientID: "client_12345"}
	turn, _ := svc.Prepare(ctx, owner, Request{Input: "x", SearchMode: ModeFast})
	svc.Run(ctx, turn, &captureWriter{})

	row, err := svc.Feedback(ctx, owner, turn.ResponseID, []byte(`{"kind":"feedback","rating":"up","reason":"好"}`))
	if err != nil {
		t.Fatalf("Feedback: %v", err)
	}
	if row.Kind != KindFeedback || row.Rating != "up" || row.Reason != "好" {
		t.Fatalf("row mismatch: %#v", row)
	}

	row2, err := svc.Feedback(ctx, owner, turn.ResponseID, []byte(`{"kind":"feedback","rating":"down"}`))
	if err != nil {
		t.Fatalf("resubmit: %v", err)
	}
	if row2.Rating != "down" {
		t.Fatalf("rating = %q, want down", row2.Rating)
	}
	if len(mem.FeedbackRows()) != 1 {
		t.Fatalf("feedback rows = %d, want 1 (update not insert)", len(mem.FeedbackRows()))
	}
}

func TestFeedbackBugReportCap(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	recall := &fakeRecall{result: RecallResult{Cards: []Card{card(1, "a", "b")}, Sources: map[string]any{"meili": "hit"}}}
	svc := newTestService(mem, fixedConfig(nil), recall, nil)

	owner := ThreadOwner{ClientID: "client_12345"}
	turn, _ := svc.Prepare(ctx, owner, Request{Input: "x", SearchMode: ModeFast})
	svc.Run(ctx, turn, &captureWriter{})

	for i := 0; i < MaxBugReports; i++ {
		if _, err := svc.Feedback(ctx, owner, turn.ResponseID, []byte(`{"kind":"bug_report","reason":"r"}`)); err != nil {
			t.Fatalf("bug report %d: %v", i, err)
		}
	}
	if _, err := svc.Feedback(ctx, owner, turn.ResponseID, []byte(`{"kind":"bug_report","reason":"r"}`)); Code(err) != CodeFeedbackLimit {
		t.Fatalf("cap err = %v, want ai_feedback_limit", err)
	}
}

func TestFeedbackOtherOwner404(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	recall := &fakeRecall{result: RecallResult{Cards: []Card{card(1, "a", "b")}, Sources: map[string]any{"meili": "hit"}}}
	svc := newTestService(mem, fixedConfig(nil), recall, nil)

	owner := ThreadOwner{ClientID: "client_12345"}
	turn, _ := svc.Prepare(ctx, owner, Request{Input: "x", SearchMode: ModeFast})
	svc.Run(ctx, turn, &captureWriter{})

	_, err := svc.Feedback(ctx, ThreadOwner{ClientID: "other_12345"}, turn.ResponseID, []byte(`{"kind":"feedback","rating":"up"}`))
	if Code(err) != CodeNotFound {
		t.Fatalf("err = %v, want not_found", err)
	}
}

func TestFeedbackValidation(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	recall := &fakeRecall{result: RecallResult{Cards: []Card{card(1, "a", "b")}, Sources: map[string]any{"meili": "hit"}}}
	svc := newTestService(mem, fixedConfig(nil), recall, nil)

	owner := ThreadOwner{ClientID: "client_12345"}
	turn, _ := svc.Prepare(ctx, owner, Request{Input: "x", SearchMode: ModeFast})
	svc.Run(ctx, turn, &captureWriter{})

	cases := []string{
		`{"kind":"weird"}`,
		`{"kind":"feedback","rating":"meh"}`,
		`{"kind":"feedback"}`, // no rating and no reason
		`{"kind":"feedback","detail":{"a":{"b":1}}}`,
		`{"kind":"feedback","rating":"up","extra":1}`,
	}
	for _, body := range cases {
		if _, err := svc.Feedback(ctx, owner, turn.ResponseID, []byte(body)); Code(err) != CodeValidationFailed {
			t.Errorf("body %s: err = %v, want validation_failed", body, err)
		}
	}
}

// TestClientToolResultsSnapshotInvalidValues locks the P1 fix: a snapshot field
// that is present with an invalid value (non-digit string, 0, negative,
// fractional) is rejected with ai_client_snapshot_invalid and the action stays
// pending — never silently treated as "not provided".
func TestClientToolResultsSnapshotInvalidValues(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	svc := newTestService(mem, fixedConfig(nil), &fakeRecall{}, nil)

	owner := ThreadOwner{ClientID: "client_12345"}
	turn, _ := svc.Prepare(ctx, owner, Request{Input: "x", SearchMode: ModeFast})
	actionID := seedAction(mem, turn.ThreadID, turn.ResponseID, "open_player")

	for _, snapshot := range []string{
		`{"variant_id":"abc"}`,
		`{"variant_id":0}`,
		`{"variant_id":1.5}`,
		`{"variant_id":-1}`,
		`{"variant_id":10,"playback_group_id":"abc"}`,
		`{"variant_id":10,"playback_group_id":0}`,
		`{"variant_id":10,"episode":1.5}`,
	} {
		body := fmt.Sprintf(`{"response_id":"%s","action_id":"%s","action":"open_player","ok":true,"snapshot":%s}`, turn.ResponseID, actionID, snapshot)
		if _, err := svc.ClientToolResults(ctx, owner, []byte(body)); Code(err) != CodeClientSnapshotInvalid {
			t.Errorf("snapshot %s: err = %v, want ai_client_snapshot_invalid", snapshot, err)
		}
		if a := mem.Action(actionID); a.Status != 1 {
			t.Fatalf("snapshot %s: action must stay pending, status=%d", snapshot, a.Status)
		}
	}
}

// TestPrepareClientCallControlPlayerSeconds locks the control_player seconds
// guard: 0 is allowed, a string or an out-of-range value is rejected (v11
// is_int && 0..86400).
func TestPrepareClientCallControlPlayerSeconds(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	svc := newTestService(mem, fixedConfig(nil), &fakeRecall{}, nil)
	declared := []string{"control_player"}

	pc, err := svc.prepareClientCall(ctx, "control_player", `{"command":"seek","seconds":0}`, false, declared)
	if err != nil {
		t.Fatalf("seconds:0 err = %v", err)
	}
	if pc.Action != "control_player" || pc.Arguments["seconds"] != int64(0) {
		t.Fatalf("seconds:0 → %#v, want control_player with seconds 0", pc)
	}

	for _, args := range []string{
		`{"command":"seek","seconds":"5"}`,
		`{"command":"seek","seconds":-1}`,
		`{"command":"seek","seconds":86401}`,
		`{"command":"seek","seconds":1.5}`,
	} {
		pc, _ = svc.prepareClientCall(ctx, "control_player", args, false, declared)
		if pc.Result == "" {
			t.Errorf("%s → %#v, want invalid_target", args, pc)
		}
	}
}

// TestFeedbackEmptyDetailIsObject locks the present() detail shape: an empty
// detail serializes as an empty object ({}), never null; and a JSON [] detail
// is accepted as "no detail" (v11 detail()/present()).
func TestFeedbackEmptyDetailIsObject(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	recall := &fakeRecall{result: RecallResult{Cards: []Card{card(1, "a", "b")}, Sources: map[string]any{"meili": "hit"}}}
	svc := newTestService(mem, fixedConfig(nil), recall, nil)

	owner := ThreadOwner{ClientID: "client_12345"}
	turn, _ := svc.Prepare(ctx, owner, Request{Input: "x", SearchMode: ModeFast})
	svc.Run(ctx, turn, &captureWriter{})

	row, err := svc.Feedback(ctx, owner, turn.ResponseID, []byte(`{"kind":"feedback","rating":"up","detail":[]}`))
	if err != nil {
		t.Fatalf("detail:[] feedback: %v", err)
	}
	if row.Detail == nil || len(row.Detail) != 0 {
		t.Fatalf("detail = %#v, want empty non-nil map (JSON {})", row.Detail)
	}
}

// TestFeedbackNullRatingTreatedAsAbsent locks the isset() semantics: a null
// rating/reason is treated as absent, not a 422.
func TestFeedbackNullRatingTreatedAsAbsent(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	recall := &fakeRecall{result: RecallResult{Cards: []Card{card(1, "a", "b")}, Sources: map[string]any{"meili": "hit"}}}
	svc := newTestService(mem, fixedConfig(nil), recall, nil)

	owner := ThreadOwner{ClientID: "client_12345"}
	turn, _ := svc.Prepare(ctx, owner, Request{Input: "x", SearchMode: ModeFast})
	svc.Run(ctx, turn, &captureWriter{})

	row, err := svc.Feedback(ctx, owner, turn.ResponseID, []byte(`{"kind":"feedback","rating":null,"reason":"好"}`))
	if err != nil {
		t.Fatalf("rating:null feedback: %v", err)
	}
	if row.Rating != "" {
		t.Fatalf("rating = %q, want empty (null → absent)", row.Rating)
	}
}

// TestFeedbackResubmitKeepsCreatedAt locks the present() created_at semantics:
// a resubmit updates the row but returns the original created_at.
func TestFeedbackResubmitKeepsCreatedAt(t *testing.T) {
	ctx := context.Background()
	mem := NewMemory()
	recall := &fakeRecall{result: RecallResult{Cards: []Card{card(1, "a", "b")}, Sources: map[string]any{"meili": "hit"}}}
	svc := newTestService(mem, fixedConfig(nil), recall, nil)

	owner := ThreadOwner{ClientID: "client_12345"}
	turn, _ := svc.Prepare(ctx, owner, Request{Input: "x", SearchMode: ModeFast})
	svc.Run(ctx, turn, &captureWriter{})

	row1, err := svc.Feedback(ctx, owner, turn.ResponseID, []byte(`{"kind":"feedback","rating":"up"}`))
	if err != nil {
		t.Fatalf("first feedback: %v", err)
	}
	row2, err := svc.Feedback(ctx, owner, turn.ResponseID, []byte(`{"kind":"feedback","rating":"down"}`))
	if err != nil {
		t.Fatalf("resubmit: %v", err)
	}
	if row1.ID != row2.ID {
		t.Fatalf("ids differ: %d vs %d", row1.ID, row2.ID)
	}
	if row2.CreatedAt != row1.CreatedAt {
		t.Fatalf("CreatedAt = %q, want original %q", row2.CreatedAt, row1.CreatedAt)
	}
}
