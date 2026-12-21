package main

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"codexmobile/internal/endpoint"
	"codexmobile/internal/link"
)

func TestSiteAndProjectBoundaries(t *testing.T) {
	for _, site := range []string{"http://dev.example", "ws://localhost", "https://a:b@example.com", "https://a.local/test", "https://site:0", "https://site:66000", "https://demo?token=123", "https://demo#fragment", "http://localhost.example.org", "https://host%2f", "https://a\x1b[2J", "", "https://"} {
		if _, err := origin(site); err == nil {
			t.Errorf("accepted %q", site)
		}
	}
	for input, want := range map[string]string{"example.org": "https://example.org", "http://127.0.0.1:8080/": "http://127.0.0.1:8080", "HTTPS://Example.ORG/": "https://example.org", "http://[::1]:8090": "http://[::1]:8090"} {
		if got, err := origin(input); err != nil || got != want {
			t.Errorf("%q => %q (%v)", input, got, err)
		}
	}
	dir := t.TempDir()
	root := filepath.VolumeName(dir) + string(filepath.Separator)
	paths, err := projectPaths([]string{dir, dir})
	if err != nil || len(paths) != 1 {
		t.Fatalf("duplicate directories: %v %v", paths, err)
	}
	for _, p := range []string{root, "*", filepath.Join(dir, "missing")} {
		if _, err := projectPaths([]string{p}); err == nil {
			t.Errorf("accepted unsafe project %q", p)
		}
	}
	if runtime.GOOS == "linux" {
		symlink := filepath.Join(dir, "root-link")
		if err := os.Symlink(root, symlink); err != nil {
			t.Fatal(err)
		}
		if _, err := projectPaths([]string{symlink}); err == nil {
			t.Fatal("authorized link to root")
		}
	}
}

func TestConsoleAndProjectOverrides(t *testing.T) {
	var out bytes.Buffer
	input := bufio.NewScanner(strings.NewReader("123456\n"))
	cmd := console{input, &out}
	ctx := context.Background()
	prev, err := prepare(ctx, options{}, nil, cmd)
	if err != nil || prev.Direct || prev.Server != defaultRelay || !strings.HasPrefix(prev.Server, "https://") || !prev.followsCodex() || !input.Scan() || input.Text() != "123456" {
		t.Fatalf("setup must leave the confirmation code untouched: %v", err)
	}
	if _, err := prepare(ctx, options{server: "changed.example"}, prev, cmd); err == nil {
		t.Fatal("allowed silent server change")
	}
	dir := t.TempDir()
	chosen, err := chooseLAN(ctx, console{bufio.NewScanner(strings.NewReader("99\n2\n")), io.Discard}, []string{"10.0.0.3:18859", "192.168.1.2:18859"})
	if err != nil || chosen != "192.168.1.2:18859" {
		t.Fatal("LAN selection")
	}
	s, err := prepare(ctx, options{projects: []string{dir}}, prev, cmd)
	if err != nil || len(s.Projects) != 1 {
		t.Fatal("project grant failed")
	}
	s, err = prepare(ctx, options{}, s, cmd)
	if err != nil || s.followsCodex() || len(s.Projects) != 1 {
		t.Fatal("lost explicit project scope")
	}
	s, err = prepare(ctx, options{projects: []string{""}}, s, cmd)
	if err != nil || len(s.Projects) != 0 || !s.ReadOnly || s.followsCodex() {
		t.Fatal("project revocation failed")
	}
	s, err = prepare(ctx, options{}, s, cmd)
	if err != nil || !s.ReadOnly || s.followsCodex() {
		t.Fatal("read-only must persist")
	}
	s, err = prepare(ctx, options{follow: true}, s, cmd)
	if err != nil || !s.followsCodex() || s.ID != prev.ID {
		t.Fatal("cannot restore automatic mode")
	}
	if runtime.GOOS == "linux" {
		other := t.TempDir()
		child := filepath.Join(dir, "project")
		if os.Mkdir(child, 0700) != nil {
			t.Fatal("mkdir")
		}
		prev.Projects = []string{child}
		if os.Remove(child) != nil || os.Symlink(other, child) != nil {
			t.Fatal("cannot set up changed symlink")
		}
		if _, err = prepare(ctx, options{}, prev, cmd); err == nil {
			t.Fatal("followed changed symlink")
		}
	}
}

func testState() *state {
	return &state{Version: stateVersion, Server: "https://site.example", Name: "办公电脑", ID: link.Random(16), Secret: link.Random(32),
		Owner: 53, Keys: endpoint.Keys{Up: bytes.Repeat([]byte{8}, 32), Down: bytes.Repeat([]byte{9}, 32)}}
}

func TestStatePrivacyAndLock(t *testing.T) {
	file := filepath.Join(t.TempDir(), "device.state")
	f, err := lockState(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if other, err := lockState(file); err == nil {
		other.Close()
		t.Fatal("acquired duplicate lock")
	}
	if got, err := loadState(file); err != nil || got != nil {
		t.Fatal("unpaired state")
	}
	s := testState()
	if err := saveState(file, s); err != nil {
		t.Fatal(err)
	}
	saved, err := loadState(file)
	if err != nil || saved.Secret != s.Secret || !bytes.Equal(saved.Keys.Down, s.Keys.Down) {
		t.Fatal("state did not round-trip")
	}
	saved.Owner = 0
	if saveState(file, saved) == nil {
		t.Fatal("overwrote valid pairing with invalid record")
	}
	if _, err = loadState(file); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "linux" {
		alternate := file + ".link"
		if os.Symlink(file, alternate) != nil {
			t.Fatal("cannot link")
		}
		if _, err = loadState(alternate); err == nil {
			t.Fatal("followed symlink")
		}
		if err = os.Chmod(file, 0644); err != nil {
			t.Fatal(err)
		}
		if _, err = loadState(file); err == nil {
			t.Fatal("world-readable state accepted")
		}
	} else if runtime.GOOS == "windows" {
		saved, err := os.ReadFile(file)
		if err != nil || bytes.Contains(saved, []byte(s.Secret)) {
			t.Fatal("plaintext state on Windows")
		}
	}
}

func TestPairedUpgradeAndExplicitReadOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "device.state")
	old := testState()
	if err := saveState(path, old); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args   []string
		follow bool
	}{
		{nil, false}, {[]string{"-read-only"}, false}, {nil, false}, {[]string{"-follow-codex"}, true}, {nil, true},
	} {
		prev, err := loadState(path)
		if err != nil {
			t.Fatal(err)
		}
		opts, err := parse(tc.args, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		next, err := prepare(context.Background(), opts, prev, console{})
		if err != nil || next.followsCodex() != tc.follow || next.Owner != old.Owner || next.ID != old.ID || !bytes.Equal(next.Keys.Up, old.Keys.Up) {
			t.Fatal("lost permissions or pairing")
		}
		if err := saveState(path, next); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"-read-only", "-follow-codex"}, {"-follow-codex", "-project", "."}, {"-read-only", "-project", "."}} {
		opts, err := parse(args, io.Discard)
		if err == nil {
			_, err = prepare(context.Background(), opts, old, console{})
		}
		if err == nil {
			t.Fatal("conflicting permission modes were accepted")
		}
	}
}

func TestLegacyReadOnlyNeedsLocalOptIn(t *testing.T) {
	for _, tc := range []struct {
		answer               string
		follow, locked, fail bool
	}{
		{"", false, false, false}, {"1\n", true, false, false}, {"\n", false, true, false}, {"wrong\n", false, false, true},
	} {
		prev := testState()
		if prev.followsCodex() {
			t.Fatal("legacy state grants execution")
		}
		options := options{}
		out := new(bytes.Buffer)
		con := console{bufio.NewScanner(strings.NewReader(tc.answer)), out}
		err := chooseUpgrade(context.Background(), prev, &options, con)
		if (err != nil) != tc.fail || !strings.Contains(out.String(), "处理审批") {
			t.Fatal("missing or invalid consent prompt")
		}
		next, err := prepare(context.Background(), options, prev, con)
		if err != nil || next.followsCodex() != tc.follow || next.ReadOnly != tc.locked || next.ID != prev.ID {
			t.Fatal("upgrade did not preserve choice and pairing")
		}
		if tc.follow || tc.locked {
			dir := t.TempDir()
			path := filepath.Join(dir, "test.state")
			if saveState(path, next) != nil {
				t.Fatal("could not save choice")
			}
			saved, err := loadState(path)
			if err != nil || saved.followsCodex() != tc.follow || saved.ReadOnly != tc.locked {
				t.Fatal("lost choice on restart")
			}
			if err = chooseUpgrade(context.Background(), saved, &options, console{}); err != nil {
				t.Fatal("unexpected second prompt")
			}
		}
	}
}
