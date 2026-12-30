package config

import "testing"

func TestBaseURL(t *testing.T) {
	for set, want := range map[string]string{
		"":                           ProdURL,
		"api.example.com":            "https://api.example.com",
		" https://api.example.com/ ": "https://api.example.com",
		"http://127.0.0.1:8000":      "http://127.0.0.1:8000",
	} {
		t.Setenv("XDLC_API_URL", set)
		if got := BaseURL(); got != want {
			t.Errorf("XDLC_API_URL=%q: got %q, want %q", set, got, want)
		}
	}
}
