package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"sitka/internal/daemon"
)

// Browsers on Linux do not look at the certificates of the system: Chrome and Chromium
// have a list for each user, Firefox for each profile. The service cannot reach them,
// so this program changes the lists of the user who runs it.
var (
	chromeLists = []string{".pki/nssdb", ".local/share/pki/nssdb", "snap/chromium/current/.pki/nssdb", ".var/app/*/.pki/nssdb", ".var/app/*/data/pki/nssdb"}
	firefoxDirs = []string{".mozilla/firefox", ".config/mozilla/firefox", "snap/firefox/common/.mozilla/firefox", ".var/app/org.mozilla.firefox/.mozilla/firefox", ".var/app/org.mozilla.firefox/config/mozilla/firefox"}
)

const noCertutil = "the system trusts the sites now, but Chrome, Chromium and Firefox have their own lists. " +
	"Install certutil (the package libnss3-tools on Debian and Ubuntu, nss-tools on Fedora) and run: sitka trust"

// ours recognises entries that this program made. Each authority has a different name.
var ours = regexp.MustCompile(`^(Sitka .* [0-9a-f]{8})\s+\S*,\S*,\S*$`)

func browserLists(home string) (lists []string) {
	for _, pattern := range chromeLists {
		found, _ := filepath.Glob(filepath.Join(home, pattern, "cert9.db"))
		lists = append(lists, found...)
	}
	for _, dir := range firefoxDirs {
		found, _ := filepath.Glob(filepath.Join(home, dir, "*", "cert9.db"))
		lists = append(lists, found...)
	}
	for i := range lists {
		lists[i] = filepath.Dir(lists[i])
	}
	return lists
}

// syncBrowsers makes browsers of this user trust the same authorities as the system.
func syncBrowsers(trusted []daemon.Authority) error {
	home, err := os.UserHomeDir()
	if err != nil || os.Geteuid() == 0 {
		return nil // a server, or sudo: browsers belong to somebody else
	}
	lists := browserLists(home)
	if _, err := exec.LookPath("certutil"); err != nil {
		if len(trusted) == 0 {
			return nil
		}
		return errors.New(noCertutil)
	}
	if len(trusted) > 0 && !slices.ContainsFunc(lists, func(l string) bool { return strings.HasSuffix(l, "nssdb") }) {
		// Chrome has not needed a list yet, but it will read this one.
		list := filepath.Join(home, chromeLists[0])
		if err := os.MkdirAll(list, 0o700); err != nil {
			return err
		}
		if _, err := certutil(list, nil, "-N", "--empty-password"); err != nil {
			return err
		}
		lists = append(lists, list)
	}
	want := map[string]string{}
	for _, a := range trusted {
		name, err := daemon.AuthorityName(a.Certificate)
		if err != nil {
			return err
		}
		want[name] = a.Certificate
	}
	var problems error
	for _, list := range lists {
		if err := syncList(list, want); err != nil {
			problems = errors.Join(problems, err)
		}
	}
	return problems
}

func syncList(list string, want map[string]string) error {
	out, err := certutil(list, nil, "-L")
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for line := range strings.Lines(string(out)) {
		m := ours.FindStringSubmatch(strings.TrimRightFunc(line, unicode.IsSpace))
		if m == nil {
			continue
		}
		if want[m[1]] != "" {
			have[m[1]] = true
		} else if _, err := certutil(list, nil, "-D", "-n", m[1]); err != nil {
			return err
		}
	}
	for name, text := range want {
		if have[name] {
			continue
		}
		// C: vouches for sites. Nothing for mail and programs.
		if _, err := certutil(list, []byte(text), "-A", "-a", "-t", "C,,", "-n", name); err != nil {
			return err
		}
	}
	return nil
}

func certutil(list string, input []byte, args ...string) ([]byte, error) {
	cmd := exec.Command("certutil", append(args, "-d", "sql:"+list)...)
	cmd.Stdin = bytes.NewReader(input)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("the list of certificates in %s: %w: %s", list, err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}
