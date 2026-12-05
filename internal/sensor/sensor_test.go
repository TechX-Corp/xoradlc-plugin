package sensor

import "testing"

func TestParseFindings(t *testing.T) {
	for _, raw := range []string{
		`{"findings":[{"file":"A.java"}]}`,
		`[{"file":"A.java"}]`,
	} {
		found, err := parseFindings([]byte(raw))
		if err != nil || len(found) != 1 {
			t.Fatalf("%s: got %v, %v", raw, found, err)
		}
	}
	if found, _ := parseFindings([]byte(`{"x":1}`)); len(found) != 0 {
		t.Fatalf("want empty, got %v", found)
	}
	if _, err := parseFindings([]byte(`nope`)); err == nil {
		t.Fatal("want error")
	}
}
