package cursor

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseNewTurnEnded(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "t.jsonl")
	body := `{"role":"user","message":{}}
{"role":"assistant","message":{}}
{"type":"turn_ended","status":"success"}
{"role":"user","message":{}}
{"type":"turn_ended","status":"success"}
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	var h Host
	recs, last, err := h.ParseNew("s1", path, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 2 || last != "s1:turn-2" {
		t.Fatalf("got %d recs, last=%q", len(recs), last)
	}
	recs, last, err = h.ParseNew("s1", path, false, "s1:turn-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 || last != "s1:turn-2" || recs[0].TurnID != "s1:turn-2" {
		t.Fatalf("after cursor: %d recs last=%q", len(recs), last)
	}
	other, _, _ := h.ParseNew("s2", path, false, "")
	if other[0].TurnID == "s1:turn-1" {
		t.Fatalf("turn ids must differ across sessions: %q", other[0].TurnID)
	}
}