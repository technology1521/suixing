//go:build linux

package codex

import (
	"codexmobile/internal/rpc"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Opt into a temporary, mock-model test only. The shipped Linux connector
// never advertises the Windows option.
func TestDesktopOnLocalServer(t *testing.T) {
	if os.Getenv("SUIXING_ISOLATED_DESKTOP_TEST") != "yes" {
		t.Skip("run via test/desktop.py")
	}
	root := os.Getenv("XDG_CACHE_HOME")
	if root == "" || filepath.Dir(root) != os.Getenv("HOME") || os.Getenv("CODEX_HOME") != filepath.Join(filepath.Dir(root), "codex-home") {
		t.Fatal("fixture paths not isolated")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 32*time.Second)
	defer cancel()
	c, err := New(ctx, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if c.sharedHome != "" {
		t.Fatal("fixture requires private stdio")
	}
	c.desktopEnabled.Store(true)
	list := c.Handle(ctx, rpc.Request{Op: "projects"})
	if len(list.Projects) == 0 || list.Projects[0] != desktopChoice() {
		t.Fatal("missing desktop choice")
	}
	proof := filepath.Join(desktopPath(), "local-approval-proof.txt")
	for _, allow := range []bool{false, true} {
		result := c.Handle(ctx, rpc.Request{Op: "create", Project: list.Projects[0].ID, Text: "test local approval"})
		if result.Error != "" || result.Thread == nil {
			t.Fatal("create: " + result.Error)
		}
		tid := result.Thread.ID
		handled, done := false, false
		for i := 0; i < 120; i++ {
			time.Sleep(60 * time.Millisecond)
			v := c.Handle(ctx, rpc.Request{Op: "read", Thread: tid})
			if v.Error != "" || v.Thread == nil {
				t.Fatal("read: " + v.Error)
			}
			if len(v.Approvals) != 0 {
				if handled || len(v.Approvals) != 1 || v.Turn == "" || !strings.Contains(v.Approvals[0].Detail, "local-approval-proof.txt") {
					t.Fatal("wrong prompt")
				}
				if _, err := os.Stat(proof); !os.IsNotExist(err) {
					t.Fatal("executed before consent")
				}
				req := rpc.Request{Op: "decide", Thread: tid, Turn: v.Turn, Approval: v.Approvals[0].ID, Allow: allow}
				if res := c.Handle(ctx, req); res.Error != "" {
					t.Fatal(res.Error)
				}
				if res := c.Handle(ctx, req); res.Error == "" {
					t.Fatal("accepted twice")
				}
				handled = true
			}
			if v.CanSend && !v.Thread.Running {
				done = true
				break
			}
		}
		if !handled || !done {
			t.Fatalf("approval returned=%v, done=%v", handled, done)
		}
		data, err := os.ReadFile(proof)
		if allow && (err != nil || string(data) != "desktop-test-only") || !allow && !os.IsNotExist(err) {
			t.Fatalf("wrong outcome allow=%v", allow)
		}
		t.Logf("consent=%v, result verified", allow)
	}
}
