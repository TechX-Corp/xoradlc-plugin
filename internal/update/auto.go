package update

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/TechX-Corp/xoradlc-plugin/internal/api"
	"github.com/TechX-Corp/xoradlc-plugin/internal/config"
)

const autoCheckEvery = 24 * time.Hour

// MaybeAutoUpdate starts a detached `xdlc _autoupdate` at most once per autoCheckEvery.
// It never prints: callers are agent hooks and the MCP server, whose stdout belongs to the agent.
// Only the installed binary updates itself, so dev builds and XDLC_PLUGIN_DIR / XDLC_REF runs are left alone.
func MaybeAutoUpdate() {
	if os.Getenv("XDLC_PLUGIN_DIR") != "" || os.Getenv("XDLC_REF") != "" || !runningInstalled() {
		return
	}
	stamp := filepath.Join(config.XDLC(), "update-check")
	if st, err := os.Stat(stamp); err == nil && time.Since(st.ModTime()) < autoCheckEvery {
		return
	}
	if err := os.MkdirAll(config.XDLC(), 0o755); err != nil {
		return
	}
	if err := os.WriteFile(stamp, nil, 0o644); err != nil {
		return
	}
	now := time.Now()
	_ = os.Chtimes(stamp, now, now)

	logf, err := os.Create(filepath.Join(config.XDLC(), "update.log"))
	if err != nil {
		return
	}
	defer logf.Close()
	cmd := exec.Command(config.BinPath(), "_autoupdate")
	cmd.Stdout, cmd.Stderr = logf, logf
	detach(cmd)
	if cmd.Start() == nil {
		_ = cmd.Process.Release()
	}
}

func runningInstalled() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	a, err := os.Stat(exe)
	if err != nil {
		return false
	}
	b, err := os.Stat(config.BinPath())
	return err == nil && os.SameFile(a, b)
}

// CmdAutoUpdate hidden: background half of MaybeAutoUpdate; output goes to ~/.xdlc/update.log.
func CmdAutoUpdate(argv []string) error {
	unlock, ok := lockUpdate()
	if !ok {
		return nil
	}
	defer unlock()
	fmt.Printf("%s checking for a release newer than %s\n", time.Now().Format(time.RFC3339), config.Version)
	tag := api.LatestReleaseNewerThan(config.Version)
	if tag == "" {
		fmt.Println("up to date")
		return nil
	}
	target, err := installRelease(tag)
	if err != nil {
		return err
	}
	fmt.Printf("updated xdlc %s -> %s; reinstalling into existing setups\n", config.Version, tag)
	c := exec.Command(target, "_reapply")
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	return c.Run()
}
