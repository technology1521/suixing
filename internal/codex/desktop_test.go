package codex

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"codexmobile/internal/rpc"
)

func TestDesktopPromptOnlyForChosenLocalSession(t *testing.T) {
	root := directory(t.TempDir())
	t.Setenv("XDG_CACHE_HOME", root)
	t.Setenv("LocalAppData", root)
	s := setup(t, false)
	choice := desktopChoice()
	create := rpc.Request{Op: "create", Project: choice.ID, Text: "打开计算器"}
	if s.client.EnableWindowsDesktop() || s.client.Handle(s.ctx, create).Error != readOnly {
		t.Fatal("read-only pairing requested desktop")
	}
	s.client.follow = true
	if s.client.Handle(s.ctx, create).Error != desktopUnavailable {
		t.Fatal("phone opted itself in")
	}
	s.client.desktopEnabled.Store(true)
	list := s.request(rpc.Request{Op: "projects"})
	s.trust("untrusted")
	choices := (<-list).Projects
	if len(choices) != 1 || choices[0] != choice {
		t.Fatalf("missing project-free option: %+v", choices)
	}
	cwd := desktopPath()
	msg := s.request(create)
	th := s.thread()
	th["cwd"] = cwd
	th["environments"] = []object{{"environmentId": "local", "cwd": cwd}}
	info := s.resume()
	info["thread"], info["cwd"] = th, cwd
	info["sandbox"] = object{"type": "readOnly", "networkAccess": false}
	info["runtimeWorkspaceRoots"] = []string{cwd}
	start := s.reply("thread/start", info)
	if start["cwd"] != cwd || start["sandbox"] != "read-only" {
		t.Fatal("unexpected desktop start")
	}
	params := s.reply("turn/start", object{"turn": object{"id": "mine", "status": "inProgress"}})
	if params["approvalPolicy"] != "on-request" || params["approvalsReviewer"] != "user" || params["sandboxPolicy"].(object)["type"] != "readOnly" ||
		params["environments"] != nil || params["additionalContext"] == nil {
		t.Fatal("invalid desktop execution policy")
	}
	s.lookup(th)
	if result := <-msg; result.Error != "" || result.Thread == nil || result.Thread.Project != desktopTitle {
		t.Fatalf("failed to open desktop %+v", result)
	}
	send := func(fields object) {
		body := object{"threadId": "thread", "turnId": "mine", "itemId": "cmd", "kind": "command", "command": "check test window", "cwd": cwd, "environmentId": "local", "availableDecisions": []string{"accept", "cancel"}}
		for k, v := range fields {
			body[k] = v
		}
		s.emit(object{"id": "desktop-request", "method": commandRequest, "params": body})
	}
	for _, bad := range []object{
		{"environmentId": "remote"}, {"environmentId": ""}, {"cwd": root}, {"kind": "writeStdin"}, {"turnId": "foreign"},
		{"availableDecisions": []string{"acceptForSession", "cancel"}}, {"additionalPermissions": object{"network": object{"enabled": true}}},
		{"networkApprovalContext": object{"host": "example.invalid", "protocol": "https"}},
	} {
		send(bad)
		if reply := s.take(""); !strings.Contains(string(reply.Result), "decline") {
			t.Fatalf("unsafe request allowed %v", bad)
		}
	}
	for _, allow := range []bool{false, true} {
		send(nil)
		result := s.request(rpc.Request{Op: "read", Thread: "thread"})
		s.lookup(th)
		s.latest("inProgress")
		s.items(nil)
		v := <-result
		if len(v.Approvals) != 1 || !strings.Contains(v.Approvals[0].Detail, "check test window") || !strings.Contains(v.Approvals[0].Detail, "Windows 桌面") {
			t.Fatal("approval not visible")
		}
		req := rpc.Request{Op: "decide", Thread: "thread", Turn: "mine", Approval: v.Approvals[0].ID, Allow: allow}
		if s.client.Handle(s.ctx, req).Error != "" {
			t.Fatal("could not decide")
		}
		var got struct{ Decision string }
		expected := "decline"
		if allow {
			expected = "accept"
		}
		if json.Unmarshal(s.take("").Result, &got) != nil || got.Decision != expected {
			t.Fatalf("wrong decision %s", got.Decision)
		}
		if s.client.Handle(s.ctx, req).Error == "" {
			t.Fatal("approval reused")
		}
	}
	s.client.desktopEnabled.Store(false)
	if _, ok := s.client.conversationGrant(s.ctx, cwd); ok {
		t.Fatal("desktop grant survived revocation")
	}
}

func TestRejectDesktopDirectoryRedirection(t *testing.T) {
	root := directory(t.TempDir())
	t.Setenv("XDG_CACHE_HOME", root)
	t.Setenv("LocalAppData", root)
	s := setup(t, false)
	s.client.follow = true
	s.client.desktopEnabled.Store(true)
	path := desktopPath()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(s.project, path); err != nil {
		t.Skip(err)
	}
	if _, ok := s.client.desktopGrant(true); ok {
		t.Fatal("redirected grant")
	}
}
