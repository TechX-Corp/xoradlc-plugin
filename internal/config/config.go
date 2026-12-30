package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Version is the last minor or major set by hand; a release build sets its own (scripts/next_tag.sh).
var Version = "0.6.3"

const (
	Repo     = "TechX-Corp/xoradlc-plugin"
	ProdURL  = "https://xoradlc-platform-api.techxcorp.com"
	ClientID = "xora-plugin"
	Server   = "xora-dlc"
	ExcludeEnd = "# xdlc:end"
)

var (
	Agents = map[string]string{
		"kiro":   "Kiro CLI",
		"claude": "Claude Code",
	}
)

const (
	ScopeLocal = "local"
	// ScopeGlobal only appears in installs.json written before 0.4.0; `xdlc update` removes those setups.
	ScopeGlobal = "global"
)

func Home() string {
	h, err := os.UserHomeDir()
	if err != nil || h == "" {
		return "."
	}
	return h
}

func XDLC() string {
	return filepath.Join(Home(), ".xdlc")
}

func Bundle() string {
	return filepath.Join(XDLC(), "plugin")
}

func BinPath() string {
	if d := os.Getenv("XDLC_BIN_DIR"); d != "" {
		if runtime.GOOS == "windows" {
			return filepath.Join(d, "xdlc.exe")
		}
		return filepath.Join(d, "xdlc")
	}
	if runtime.GOOS == "windows" {
		base := os.Getenv("LOCALAPPDATA")
		if base == "" {
			base = filepath.Join(Home(), "AppData", "Local")
		}
		return filepath.Join(base, "Programs", "xdlc", "xdlc.exe")
	}
	return filepath.Join(Home(), ".local", "bin", "xdlc")
}

// BaseURL is the API address: XDLC_API_URL, or production. An address without a scheme gets https://.
func BaseURL() string {
	u := strings.TrimRight(strings.TrimSpace(os.Getenv("XDLC_API_URL")), "/")
	if u == "" {
		return ProdURL
	}
	if !strings.Contains(u, "://") {
		return "https://" + u
	}
	return u
}

func Windows() bool { return runtime.GOOS == "windows" }

// AgentKeys lists setup agent ids.
func AgentKeys() []string {
	out := make([]string, 0, len(Agents))
	for k := range Agents {
		out = append(out, k)
	}
	return out
}

func InstallCmd() string {
	if Windows() {
		return `powershell -ExecutionPolicy ByPass -c "irm https://raw.githubusercontent.com/` + Repo + `/main/install.ps1 | iex"`
	}
	return "curl -fsSL https://raw.githubusercontent.com/" + Repo + "/main/install.sh | sh"
}
