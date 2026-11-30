package update

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func TestVerifySHA256(t *testing.T) {
	data := []byte("xdlc binary")
	sum := sha256.Sum256(data)
	sums := []byte(hex.EncodeToString(sum[:]) + "  xdlc-linux-amd64\n" +
		"0000000000000000000000000000000000000000000000000000000000000000 *xdlc-darwin-arm64\n")

	if err := verifySHA256(sums, "xdlc-linux-amd64", data); err != nil {
		t.Fatalf("matching checksum rejected: %v", err)
	}
	if err := verifySHA256(sums, "xdlc-darwin-arm64", data); err == nil {
		t.Fatal("mismatched checksum accepted")
	}
	if err := verifySHA256(sums, "xdlc-windows-amd64.exe", data); err == nil {
		t.Fatal("missing entry accepted")
	}
	if err := verifySHA256([]byte("<html>login</html>"), "xdlc-linux-amd64", data); err == nil {
		t.Fatal("garbage SHA256SUMS accepted")
	}
}

func TestSwapBinary(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "xdlc")
	tmp := target + ".new"
	if err := os.WriteFile(target, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tmp, []byte("new"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := swapBinary(tmp, target); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(target); string(b) != "new" {
		t.Fatalf("target = %q", b)
	}
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Fatal("tmp left behind")
	}
}

func TestLockUpdate(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	unlock, ok := lockUpdate()
	if !ok {
		t.Fatal("first lock failed")
	}
	if _, ok := lockUpdate(); ok {
		t.Fatal("second lock acquired while held")
	}
	unlock()
	unlock2, ok := lockUpdate()
	if !ok {
		t.Fatal("lock not released")
	}
	unlock2()
}

func TestMaybeAutoUpdateSkipsUninstalledBinary(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDLC_BIN_DIR", filepath.Join(home, "bin"))
	t.Setenv("XDLC_PLUGIN_DIR", "")
	t.Setenv("XDLC_REF", "")
	MaybeAutoUpdate() // the test binary is not config.BinPath()
	if _, err := os.Stat(filepath.Join(home, ".xdlc", "update-check")); !os.IsNotExist(err) {
		t.Fatal("auto-update ran for a binary that is not the installed xdlc")
	}
}
