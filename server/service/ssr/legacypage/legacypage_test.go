package legacypage

import "testing"

func TestClassify(t *testing.T) {
	on := func(string) bool { return true }
	off := func(string) bool { return false }

	if k := Classify("comment", "ajax", off); k != KindClose {
		t.Fatalf("disabled -> %d, want KindClose", k)
	}
	if CloseText("comment") != "comment is close" {
		t.Fatalf("CloseText = %q", CloseText("comment"))
	}
	if k := Classify("comment", "ajax", on); k != KindAjax {
		t.Fatalf("ajax -> %d, want KindAjax", k)
	}
	if k := Classify("gbook", "report", on); k != KindReport {
		t.Fatalf("gbook report -> %d, want KindReport", k)
	}
	if k := Classify("comment", "savedata", on); k != KindWrite {
		t.Fatalf("comment savedata -> %d, want KindWrite", k)
	}
	if k := Classify("gbook", "index", on); k != KindWrite {
		t.Fatalf("gbook index -> %d, want KindWrite", k)
	}
}
