package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"sitka/internal/daemon"
)

func TestBrowserLists(t *testing.T) {
	home := t.TempDir()
	for _, dir := range []string{".pki/nssdb", ".mozilla/firefox/abc.default", "snap/firefox/common/.mozilla/firefox/x", ".mozilla/firefox/Crash Reports"} {
		if err := os.MkdirAll(filepath.Join(home, dir), 0o700); err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(dir, "Reports") {
			_ = os.WriteFile(filepath.Join(home, dir, "cert9.db"), nil, 0o600)
		}
	}
	if got := browserLists(home); len(got) != 3 {
		t.Errorf("found %q", got)
	}
}

func TestSyncList(t *testing.T) {
	if _, err := exec.LookPath("certutil"); err != nil {
		t.Skip("needs certutil")
	}
	list, authority := t.TempDir(), func(file string) string {
		b, err := os.ReadFile(filepath.Join("testdata", file))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	run := func(args ...string) string {
		out, err := certutil(list, []byte(authority("a.crt")), args...)
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	run("-N", "--empty-password")
	want := map[string]string{}
	for _, f := range []string{"a.crt", "b.crt"} {
		name, err := daemon.AuthorityName(authority(f))
		if err != nil {
			t.Fatal(err)
		}
		want[name] = authority(f)
	}
	check := func(count int) {
		t.Helper()
		for range 2 { // repeating changes nothing
			if err := syncList(list, want); err != nil {
				t.Fatal(err)
			}
		}
		if got := strings.Count(run("-L"), "C,,"); got != count {
			t.Errorf("%d authorities, not %d:\n%s", got, count, run("-L"))
		}
	}
	check(2)
	clear(want)
	check(0)
	run("-A", "-a", "-t", "C,,", "-n", "My own Sitka") // not ours
	check(1)
}
