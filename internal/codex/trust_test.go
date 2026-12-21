package codex

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"codexmobile/internal/rpc"
)

func (s *pipeServer) trust(level string) {
	s.t.Helper()
	args := s.reply("config/read", object{"config": object{"projects": object{s.project: object{"trust_level": level}}}})
	if len(args) != 0 {
		s.t.Fatal("project settings should not feed trust decisions")
	}
}

func TestTrustFollowsExistingThreadAndRechecks(t *testing.T) {
	s := setup(t, false)
	s.client.follow = true
	for _, level := range []string{"untrusted", "trusted", "untrusted"} {
		r := s.request(rpc.Request{Op: "read", Thread: "thread"})
		s.lookup(s.thread())
		s.latest("completed")
		s.items(nil)
		s.trust(level)
		result := <-r
		if result.Error != "" || result.CanSend != (level == "trusted") {
			t.Fatalf("read level %s: %+v", level, result)
		}
	}
	r := s.request(rpc.Request{Op: "send", Thread: "thread", Text: "continue"})
	s.lookup(s.thread())
	s.trust("trusted")
	s.latest("completed")
	s.reply("thread/resume", s.resume())
	s.latest("completed")
	s.trust("untrusted")
	if result := <-r; result.Error != trustChanged {
		t.Fatal("accepted revocation during resume")
	}
	r = s.request(rpc.Request{Op: "send", Thread: "thread", Text: "continue"})
	s.lookup(s.thread())
	s.trust("untrusted")
	if result := <-r; result.Error != readOnly {
		t.Fatal("untrusted project accepted")
	}
	r = s.request(rpc.Request{Op: "read", Thread: "thread"})
	s.lookup(s.thread())
	s.latest("completed")
	s.items(nil)
	q := s.take("config/read")
	s.emit(object{"id": q.ID, "error": object{"code": -32601, "message": "unsupported"}})
	if result := <-r; result.CanSend || result.Error != "" {
		t.Fatal("failure must preserve browsing only")
	}
}

func TestTrustScopeAndDirectoryIdentity(t *testing.T) {
	dir := directory(t.TempDir())
	child := filepath.Join(dir, "src")
	nested := filepath.Join(child, "nested")
	if err := os.MkdirAll(nested, 0700); err != nil {
		t.Fatal(err)
	}
	type level = struct {
		Level string `json:"trust_level"`
	}
	var cfg trustConfig
	cfg.Config.Projects = map[string]level{dir: {"trusted"}}
	if !cfg.permits(dir) || cfg.permits(child) {
		t.Fatal("plain parent scope mismatch")
	}
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	if !cfg.permits(child) {
		t.Fatal("trusted repository scope missing")
	}
	cfg.Config.Projects[child] = level{"untrusted"}
	if cfg.permits(child) || cfg.permits(nested) {
		t.Fatal("untrusted override ignored")
	}
	delete(cfg.Config.Projects, child)
	if err := os.Mkdir(filepath.Join(nested, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	if cfg.permits(nested) {
		t.Fatal("nested repository inherited trust")
	}
	if localPath(".") != "" || localPath(filepath.VolumeName(dir)+string(filepath.Separator)) != "" {
		t.Fatal("whole volume or relative path accepted")
	}
	other := directory(t.TempDir())
	link := filepath.Join(dir, "link")
	if err := os.Symlink(other, link); err == nil {
		cfg.Config.Projects[link] = level{"trusted"}
		if cfg.permits(link) || cfg.permits(other) {
			t.Fatal("symlink became trusted")
		}
	}
}

func TestRevokeWhileApprovalIsPending(t *testing.T) {
	s := setup(t, false)
	s.client.follow = true
	resp := s.request(rpc.Request{Op: "send", Thread: "thread", Text: "test"})
	s.lookup(s.thread())
	s.trust("trusted")
	s.latest("completed")
	s.reply("thread/resume", s.resume())
	s.latest("completed")
	s.trust("trusted")
	s.reply("turn/start", object{"turn": object{"id": "mine", "status": "inProgress"}})
	if r := <-resp; r.Turn != "mine" {
		t.Fatal("trusted turn not started")
	}
	s.emit(object{"id": "approval", "method": commandRequest, "params": object{"threadId": "thread", "turnId": "mine", "itemId": "item", "command": "go test", "cwd": s.project}})
	page := s.read()
	if len(page.Approvals) != 1 {
		t.Fatal("approval not delivered")
	}
	ack := s.request(rpc.Request{Op: "decide", Thread: "thread", Turn: "mine", Approval: page.Approvals[0].ID, Allow: true})
	s.trust("untrusted")
	if r := <-ack; r.Error == "" || !strings.Contains(string(s.take("").Result), "decline") {
		t.Fatal("revoked trust did not decline pending approval")
	}
}
