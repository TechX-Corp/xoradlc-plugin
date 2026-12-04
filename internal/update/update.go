package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/TechX-Corp/xoradlc-plugin/internal/api"
	"github.com/TechX-Corp/xoradlc-plugin/internal/cli"
	"github.com/TechX-Corp/xoradlc-plugin/internal/config"
	"github.com/TechX-Corp/xoradlc-plugin/internal/fsutil"
	"github.com/TechX-Corp/xoradlc-plugin/internal/installs"
	"github.com/TechX-Corp/xoradlc-plugin/internal/pack"
	"github.com/TechX-Corp/xoradlc-plugin/internal/setup"
	"github.com/TechX-Corp/xoradlc-plugin/internal/tui"
)

// CmdUpdate replaces the binary from GitHub Releases (no main fallback) and reapplys setups.
func CmdUpdate(argv []string) error {
	if len(argv) > 0 {
		return cli.Usage("update takes no options.")
	}
	ref := os.Getenv("XDLC_REF")
	pluginDir := os.Getenv("XDLC_PLUGIN_DIR")
	if pluginDir != "" {
		if _, err := pack.EnsureBundle(); err != nil {
			return err
		}
		fmt.Printf("%s %s (%s).\n", tui.Ok("Updated"), tui.Em("xdlc"), tui.Em("local pack"))
		return execReapply("")
	}
	if ref != "" {
		if err := installPackFromRef(ref); err != nil {
			return err
		}
		fmt.Printf("%s %s and plugin (%s).\n", tui.Ok("Updated"), tui.Em("xdlc"), tui.Em(ref))
		return execReapply("")
	}
	tag := api.LatestReleaseNewerThan(config.Version)
	if tag == "" {
		return cli.Fail("No release newer than " + config.Version + " yet. Wait for a GitHub release (vX.Y.Z) with a binary for " + runtime.GOOS + "/" + runtime.GOARCH + ".")
	}
	unlock, ok := lockUpdate()
	if !ok {
		return cli.Fail("Another xdlc update is running. Try again in a minute.")
	}
	target, err := installRelease(tag)
	unlock()
	if err != nil {
		return err
	}
	fmt.Printf("%s %s and plugin (%s).\n", tui.Ok("Updated"), tui.Em("xdlc"), tui.Em(tag))
	fmt.Println(tui.Dim("Reinstalling into existing setups:"))
	return execReapply(target)
}

// installRelease downloads tag's binary, checks it against SHA256SUMS, makes sure it runs, then swaps it in.
func installRelease(tag string) (string, error) {
	bin, err := downloadReleaseBinary(tag)
	if err != nil {
		return "", err
	}
	target := setup.XdlcArgv()[0]
	tmp := target + ".new"
	if err := writeExecutable(bin, tmp); err != nil {
		return "", err
	}
	if err := selfTest(tmp, tag); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	if err := swapBinary(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return target, nil
}

// selfTest runs `bin version` so a truncated download or a proxy's HTML page never replaces a working xdlc.
func selfTest(bin, tag string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "version").Output()
	want := strings.TrimPrefix(tag, "v")
	if err != nil || !strings.Contains(string(out), " "+want) {
		return cli.Fail(fmt.Sprintf("Downloaded xdlc %s does not run on this machine; keeping %s.", tag, config.Version))
	}
	return nil
}

// swapBinary moves tmp onto target. Windows cannot overwrite a running .exe but can rename it aside.
func swapBinary(tmp, target string) error {
	if runtime.GOOS != "windows" {
		return os.Rename(tmp, target)
	}
	old := target + ".old"
	_ = os.Remove(old)
	if _, err := os.Stat(target); err == nil {
		if err := os.Rename(target, old); err != nil {
			return err
		}
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Rename(old, target)
		return err
	}
	_ = os.Remove(old) // fails while an older xdlc (e.g. MCP) still runs; retried on the next update
	return nil
}

// lockUpdate keeps a manual `xdlc update` and a background auto-update from swapping the binary at once.
func lockUpdate() (func(), bool) {
	p := filepath.Join(config.XDLC(), "update.lock")
	if err := os.MkdirAll(config.XDLC(), 0o755); err != nil {
		return nil, false
	}
	if st, err := os.Stat(p); err == nil && time.Since(st.ModTime()) > 10*time.Minute {
		_ = os.Remove(p)
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, false
	}
	_ = f.Close()
	return func() { _ = os.Remove(p) }, true
}

// CmdUninstall removes all setups and ~/.xdlc.
func CmdUninstall(argv []string) error {
	if len(argv) > 0 {
		return cli.Usage("uninstall takes no options.")
	}
	items := installs.Load()
	fmt.Printf("%s all of %s from this machine:\n\n", tui.Bold("Will remove"), tui.Em("Xora DLC"))
	for _, r := range items {
		fmt.Printf("  - %s: %s\n", tui.Bold("setup"), strings.TrimSpace(installs.Label(r)))
	}
	fmt.Printf("  - %s: login token, work order maps, and plugin bundle (%s)\n", tui.Bold("data"), fsutil.Short(config.XDLC()))
	fmt.Printf("  - %s: %s\n", tui.Bold("command"), fsutil.Short(config.BinPath()))
	fmt.Println()
	ok, err := tui.Confirm("Continue?")
	if err != nil {
		return err
	}
	if !ok {
		return cli.Cancel("Cancelled.")
	}
	fmt.Println()
	for _, r := range items {
		sr := installs.ToSetupRecord(r)
		switch r.Agent {
		case "kiro":
			_ = setup.RemoveKiro(sr, true)
		case "claude":
			_ = setup.RemoveClaude(sr, true)
		}
		fmt.Printf("%s %s\n", tui.Ok("Removed"), strings.TrimSpace(installs.Label(r)))
	}
	removeDataDir(config.XDLC())
	removeInstalledBinary(config.BinPath())
	fmt.Println()
	fmt.Printf("%s %s.\n", tui.Ok("Removed"), tui.Em("Xora DLC"))
	fmt.Println(tui.Dim("Reinstall: " + config.InstallCmd()))
	return nil
}

func removeDataDir(dir string) {
	if dir == "" {
		return
	}
	if runtime.GOOS == "windows" {
		_ = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
			if err == nil && info != nil && !info.IsDir() {
				_ = os.Chmod(path, 0o666)
			}
			return nil
		})
	}
	_ = os.RemoveAll(dir)
}

// removeInstalledBinary deletes the on-disk xdlc command. On Windows a running
// .exe cannot be unlinked, but it can be renamed aside so the PATH name is gone.
func removeInstalledBinary(bin string) {
	st, err := os.Stat(bin)
	if err != nil || st.IsDir() {
		return
	}
	if err := os.Remove(bin); err == nil {
		return
	}
	if runtime.GOOS != "windows" {
		return
	}
	old := bin + ".old"
	_ = os.Remove(old)
	if err := os.Rename(bin, old); err != nil {
		return
	}
	_ = os.Remove(old) // may still be locked until this process exits; name xdlc.exe is gone
}

// CmdReapply hidden command after update. It runs in the freshly installed binary, so it writes
// that binary's embedded pack first (the previous binary only knew its own) unless a dev pack is in use.
func CmdReapply(argv []string) error {
	if os.Getenv("XDLC_PLUGIN_DIR") == "" && os.Getenv("XDLC_REF") == "" {
		if err := pack.MaterializeEmbed(true); err != nil {
			return err
		}
	}
	return installs.Reapply(installs.Load(), false)
}

// execReapply hands off to exe (default: this process) for `_reapply`.
func execReapply(exe string) error {
	if exe == "" {
		var err error
		if exe, err = os.Executable(); err != nil {
			return installs.Reapply(installs.Load(), false)
		}
	}
	argv := []string{exe, "_reapply"}
	if runtime.GOOS == "windows" {
		c := exec.Command(exe, argv[1:]...)
		c.Stdin = os.Stdin
		c.Stdout = os.Stdout
		c.Stderr = os.Stderr
		return c.Run()
	}
	return syscall.Exec(exe, argv, os.Environ())
}

func writeExecutable(data []byte, path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, data, 0o755); err != nil {
		return err
	}
	return os.Chmod(path, 0o755)
}

func downloadReleaseBinary(tag string) ([]byte, error) {
	apiURL := fmt.Sprintf("https://api.github.com/repos/%s/releases/tags/%s", config.Repo, url.PathEscape(tag))
	status, out := api.Request("GET", apiURL, api.RequestOpts{Timeout: 30 * time.Second})
	if status != 200 {
		return nil, cli.Fail(fmt.Sprintf("Could not load release %s from GitHub (HTTP %d).", tag, status))
	}
	rel, _ := out.(map[string]any)
	assets, _ := rel["assets"].([]any)
	name := releaseAssetName()
	var assetName, downloadURL, sumsURL string
	for _, a := range assets {
		m, _ := a.(map[string]any)
		if m == nil {
			continue
		}
		n := fmt.Sprint(m["name"])
		if n == checksumsAsset {
			sumsURL = fmt.Sprint(m["browser_download_url"])
		} else if downloadURL == "" && (n == name || strings.HasPrefix(n, name+".")) {
			assetName, downloadURL = n, fmt.Sprint(m["browser_download_url"])
		}
	}
	if downloadURL == "" {
		return nil, cli.Fail(fmt.Sprintf("Release %s has no asset %s. Wait for CI to publish platform binaries.", tag, name))
	}
	if sumsURL == "" {
		return nil, cli.Fail(fmt.Sprintf("Release %s has no %s, so its binary cannot be verified. Wait for CI to finish publishing.", tag, checksumsAsset))
	}
	sums, err := download(sumsURL)
	if err != nil {
		return nil, err
	}
	data, err := download(downloadURL)
	if err != nil {
		return nil, err
	}
	if err := verifySHA256(sums, assetName, data); err != nil {
		return nil, err
	}
	if strings.Contains(downloadURL, ".tar.gz") || strings.HasSuffix(name, ".tar.gz") {
		return extractTarGzSingleBin(data)
	}
	return data, nil
}

const checksumsAsset = "SHA256SUMS"

func download(u string) ([]byte, error) {
	client := http.Client{Timeout: 5 * time.Minute}
	resp, err := client.Get(u)
	if err != nil {
		return nil, cli.Fail(err.Error())
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, cli.Fail(fmt.Sprintf("Download failed (HTTP %d).", resp.StatusCode))
	}
	return io.ReadAll(resp.Body)
}

// verifySHA256 checks data against name's line in a `sha256sum` listing.
func verifySHA256(sums []byte, name string, data []byte) error {
	want := ""
	for _, line := range strings.Split(string(sums), "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			want = strings.ToLower(f[0])
			break
		}
	}
	if want == "" {
		return cli.Fail(fmt.Sprintf("%s has no entry for %s.", checksumsAsset, name))
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != want {
		return cli.Fail(fmt.Sprintf("Checksum mismatch for %s; download is corrupted or tampered with.", name))
	}
	return nil
}

func releaseAssetName() string {
	goos := runtime.GOOS
	goarch := runtime.GOARCH
	if goos == "windows" {
		return fmt.Sprintf("xdlc-windows-%s.exe", goarch)
	}
	return fmt.Sprintf("xdlc-%s-%s", goos, goarch)
}

func extractTarGzSingleBin(data []byte) ([]byte, error) {
	gr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer gr.Close()
	tr := tar.NewReader(gr)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag == tar.TypeReg && (h.Name == "xdlc" || strings.HasSuffix(h.Name, "/xdlc") || strings.HasSuffix(h.Name, "xdlc.exe")) {
			return io.ReadAll(tr)
		}
	}
	return nil, cli.Fail("tar.gz did not contain xdlc binary")
}

func installPackFromRef(ref string) error {
	root, tmp, err := fetchGitHubTarball(ref)
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	return installPackDir(root)
}

func installPackDir(root string) error {
	if st, err := os.Stat(filepath.Join(root, "roles")); err != nil || !st.IsDir() {
		return cli.Fail("roles/ not found in plugin package")
	}
	newDir := filepath.Join(config.XDLC(), "plugin.new")
	oldDir := filepath.Join(config.XDLC(), "plugin.old")
	_ = os.RemoveAll(newDir)
	_ = os.RemoveAll(oldDir)
	if err := copyDir(root, newDir); err != nil {
		return err
	}
	bundle := config.Bundle()
	_ = os.MkdirAll(config.XDLC(), 0o755)
	if _, err := os.Stat(bundle); err == nil {
		_ = os.Rename(bundle, oldDir)
	}
	if err := os.Rename(newDir, bundle); err != nil {
		return err
	}
	_ = os.RemoveAll(oldDir)
	return nil
}

func fetchGitHubTarball(ref string) (root, tmp string, err error) {
	u := fmt.Sprintf("https://codeload.github.com/%s/tar.gz/%s", config.Repo, url.PathEscape(ref))
	resp, err := http.Get(u)
	if err != nil {
		return "", "", cli.Fail(fmt.Sprintf("Could not download the plugin from GitHub (%v).", err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", "", cli.Fail(fmt.Sprintf("Could not download the plugin from GitHub (HTTP %d).", resp.StatusCode))
	}
	tmp, err = os.MkdirTemp("", "xdlc-")
	if err != nil {
		return "", "", err
	}
	gr, err := gzip.NewReader(resp.Body)
	if err != nil {
		return "", tmp, err
	}
	defer gr.Close()
	tr := tar.NewReader(gr)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", tmp, err
		}
		if !strings.HasPrefix(h.Name, filepath.Base(tmp)) && !strings.Contains(h.Name, "..") {
			// safe join below
		}
		target := filepath.Join(tmp, filepath.FromSlash(h.Name))
		if !strings.HasPrefix(target, tmp) {
			continue
		}
		switch h.Typeflag {
		case tar.TypeDir:
			_ = os.MkdirAll(target, 0o755)
		case tar.TypeReg:
			_ = os.MkdirAll(filepath.Dir(target), 0o755)
			f, err := os.Create(target)
			if err != nil {
				continue
			}
			_, _ = io.Copy(f, tr)
			_ = f.Close()
		}
	}
	entries, _ := os.ReadDir(tmp)
	if len(entries) == 1 && entries[0].IsDir() {
		return filepath.Join(tmp, entries[0].Name()), tmp, nil
	}
	return "", tmp, cli.Fail("Downloaded plugin package has the wrong structure.")
}

func copyDir(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		if rel == "." {
			return nil
		}
		if strings.Contains(rel, ".git") || strings.Contains(rel, "__pycache__") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		return fsutilCopy(path, target)
	})
}

func fsutilCopy(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	_ = os.MkdirAll(filepath.Dir(dst), 0o755)
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	_ = out.Close()
	return err
}

// CmdCursorSessionStart hidden: Cursor sessionStart hook → JSON additional_context.
func CmdCursorSessionStart(argv []string) error {
	MaybeAutoUpdate()
	if len(argv) == 0 {
		return cli.Usage("_cursor-session-start needs at least the role AGENTS.md path.")
	}
	var parts []string
	for _, f := range argv {
		if f == "" {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		parts = append(parts, strings.TrimSpace(string(b)))
	}
	ctx := strings.Join(parts, "\n\n")
	if ctx == "" {
		ctx = "Xora DLC role instructions could not be loaded. Run `xdlc setup --agent cursor` in this project."
	}
	out := map[string]string{"additional_context": ctx}
	enc := json.NewEncoder(os.Stdout)
	return enc.Encode(out)
}

// CmdPrint hidden: concatenate files to stdout (Claude hook).
func CmdPrint(argv []string) error {
	for _, f := range argv {
		b, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		_, _ = os.Stdout.Write(b)
		if fi, err := os.Stdout.Stat(); err != nil || (fi.Mode()&os.ModeCharDevice) == 0 {
			_, _ = os.Stdout.Write([]byte{'\n'})
		}
	}
	return nil
}