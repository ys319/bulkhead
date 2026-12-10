package containers_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// bh-guest env turns the file the host wrote — one NAME=value line each —
// into exports a shell evaluates. Values are text of the user's: nothing in
// them may be run, expanded or cut short.
func TestGuestExportsValuesAsTheyAre(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	root := t.TempDir()
	dir := filepath.Join(root, "etc", "bulkhead", "tokens")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	values := map[string]string{
		"PLAIN":      "abc",
		"QUOTE":      `It's "me" & you`,
		"SPACES":     "two  spaces  here",
		"lower_case": "ok",
		"_UNDER":     "1",
		"DOLLAR":     "$(echo run) `echo run` $HOME ${PATH}",
		"UNICODE":    "日本語 の値",
		"EQUALS":     "a=b=c",
		"QUOTES":     "'''",
		"BACKSLASH":  `a\nb \' c`,
	}
	var file strings.Builder
	for name, value := range values {
		file.WriteString(name + "=" + value + "\n")
	}
	// What must not come through: not a name, a control character, the
	// GitHub token's name.
	file.WriteString("9DIGIT=x\nWITH-DASH=x\nTAB=a\tb\nGH_TOKEN=shadow\nEMPTY=\n")
	if err := os.WriteFile(filepath.Join(dir, "env"), []byte(file.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	clean := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + root, "BULKHEAD_GUEST_ROOT=" + root}
	guest := exec.Command(sh, "dev/bh-guest", "env")
	guest.Env = clean
	exports, err := guest.Output()
	if err != nil {
		t.Fatalf("bh-guest env: %v", err)
	}
	for _, name := range []string{"9DIGIT", "WITH-DASH", "TAB", "GH_TOKEN", "EMPTY"} {
		if strings.Contains(string(exports), "export "+name+"=") {
			t.Errorf("%s was exported:\n%s", name, exports)
		}
	}

	// Evaluated by a shell, each variable is the value, byte for byte.
	for name, want := range values {
		show := exec.Command(sh, "-c", string(exports)+"\nprintf '%s' \"$"+name+"\"")
		if strings.HasPrefix(name, "lower") || strings.HasPrefix(name, "_") {
			show = exec.Command(sh, "-c", string(exports)+"\nprintf '%s' \"${"+name+"}\"")
		}
		show.Env = clean
		got, err := show.Output()
		if err != nil || string(got) != want {
			t.Errorf("%s = %q (%v), want %q", name, got, err, want)
		}
	}
}

// bh-guest gc collects the garbage of the nix store. At boot (--if-due) it
// does so only when the last collection — the time of a file in the nix
// volume — is over a week old, and the time moves only when the collection
// worked.
func TestGuestCollectsGarbageWhenDue(t *testing.T) {
	if runtime.GOOS == "windows" {
		// It runs only in the Linux image; a Windows PATH may find another find.
		t.Skip("bh-guest gc needs a POSIX find")
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	for _, dir := range []string{bin, filepath.Join(root, "nix")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Stands in for zsh, which bh-guest hands the nix command to: it writes
	// down how it was called and talks the way nix-collect-garbage does.
	calls := filepath.Join(root, "calls")
	zsh := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$CALLS\"\n" +
		"echo \"deleting '/nix/store/abc-hello'\" >&2\necho '1 store paths deleted, 0.10 MiB freed'\nexit \"$FAKE_EXIT\"\n"
	if err := os.WriteFile(filepath.Join(bin, "zsh"), []byte(zsh), 0o755); err != nil {
		t.Fatal(err)
	}
	mark := filepath.Join(root, "nix", ".bh-gc")
	run := func(exit string, args ...string) (string, error) {
		guest := exec.Command(sh, append([]string{"dev/bh-guest", "gc"}, args...)...)
		guest.Env = []string{
			"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"),
			"HOME=" + root, "BULKHEAD_GUEST_ROOT=" + root, "CALLS=" + calls, "FAKE_EXIT=" + exit,
		}
		out, err := guest.CombinedOutput()
		return string(out), err
	}
	collections := func() int {
		data, _ := os.ReadFile(calls)
		return strings.Count(string(data), "\n")
	}
	age := func(days int) {
		then := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
		if err := os.Chtimes(mark, then, then); err != nil {
			t.Fatal(err)
		}
	}
	old := func() bool {
		info, err := os.Stat(mark)
		return err != nil || time.Since(info.ModTime()) > time.Hour
	}

	// Never collected: due. The lines for single paths are left out.
	out, err := run("0", "--if-due")
	if err != nil || collections() != 1 || old() {
		t.Fatalf("first boot: %v, %d collections, old mark %v\n%s", err, collections(), old(), out)
	}
	if !strings.Contains(out, "1 store paths deleted, 0.10 MiB freed") || strings.Contains(out, "abc-hello") {
		t.Errorf("output:\n%s", out)
	}
	if data, _ := os.ReadFile(calls); strings.TrimSpace(string(data)) != "-c nix-collect-garbage --delete-older-than 14d" {
		t.Errorf("zsh was called with %q", data)
	}

	// Collected a moment ago, and six days ago: not due, and silent.
	if out, err := run("0", "--if-due"); err != nil || collections() != 1 || out != "" {
		t.Errorf("just collected: %v, %d collections\n%s", err, collections(), out)
	}
	age(6)
	if _, err := run("0", "--if-due"); err != nil || collections() != 1 {
		t.Errorf("six days: %v, %d collections", err, collections())
	}
	// Asked for by hand: now, whatever the time says.
	if _, err := run("0"); err != nil || collections() != 2 || old() {
		t.Errorf("by hand: %v, %d collections, old mark %v", err, collections(), old())
	}

	// Eight days: due. A collection that fails leaves the time alone, so
	// that the next start tries again.
	age(8)
	if out, err := run("1", "--if-due"); err == nil || collections() != 3 || !old() {
		t.Errorf("failing: %v, %d collections, old mark %v\n%s", err, collections(), old(), out)
	}
	if _, err := run("0", "--if-due"); err != nil || collections() != 4 || old() {
		t.Errorf("eight days: %v, %d collections, old mark %v", err, collections(), old())
	}

	// An argument it does not know is a usage error, the status by which
	// the host tells an older image.
	var exit *exec.ExitError
	if _, err := run("0", "--now"); !errors.As(err, &exit) || exit.ExitCode() != 64 || collections() != 4 {
		t.Errorf("unknown argument: %v, %d collections", err, collections())
	}
}
