package codex

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"codexmobile/internal/rpc"
)

func TestNewChatDoesNotDependOnAFolder(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("AppData", t.TempDir())
	s := setup(t, false)
	if got := s.client.Handle(s.ctx, rpc.Request{Op: "create", Text: "hello"}); got.Error != readOnly {
		t.Fatal("read-only pairing created a thread")
	}
	s.client.follow = true
	r := s.request(rpc.Request{Op: "create", Text: "first message"})
	cwd := directPath()
	thread := s.thread()
	delete(thread, "name") // A new chat does not yet have a desktop title.
	thread["cwd"] = cwd
	info := s.resume()
	info["thread"], info["cwd"] = thread, cwd
	info["sandbox"] = object{"type": "readOnly", "networkAccess": false}
	params := s.reply("thread/start", info)
	if params["sandbox"] != "read-only" || params["cwd"] != cwd {
		t.Fatal("wrong direct chat settings")
	}
	params = s.reply("turn/start", object{"turn": object{"id": "first", "status": "inProgress"}})
	if params["sandboxPolicy"].(object)["type"] != "readOnly" || len(params["environments"].([]any)) != 0 {
		t.Fatal("direct chat got an execution environment")
	}
	s.reply("thread/list", object{"data": []object{}})
	s.reply("thread/list", object{"data": []object{thread}})
	resp := <-r
	if resp.Error != "" || resp.Thread == nil || resp.Thread.Project != directTitle || resp.Thread.Title != "first message" || resp.Turn != "first" {
		t.Fatalf("unexpected result %+v", resp)
	}
	s.emit(object{"id": "deny", "method": commandRequest, "params": object{"threadId": "thread", "itemId": "x", "turnId": "first", "command": "test"}})
	if !strings.Contains(string(s.take("").Result), "decline") {
		t.Fatal("direct chat forwarded an approval")
	}
}

func TestProjectIDsOnlyResolveWithinCurrentGrants(t *testing.T) {
	s := setup(t, true)
	choices := s.client.Handle(s.ctx, rpc.Request{Op: "projects"}).Projects
	if len(choices) != 1 || choices[0].Path != s.project || len(choices[0].ID) != 64 {
		t.Fatalf("unexpected choices %+v", choices)
	}
	for _, bad := range []rpc.Request{
		{Op: "create", Project: s.project, Text: "hello"},
		{Op: "create", Project: strings.Repeat("e", 64), Text: "hello"},
		{Op: "create", Project: choices[0].ID, Thread: "old", Text: "hello"},
		{Op: "create", Project: choices[0].ID, Text: "   "},
		{Op: "create", Archived: true, Text: "hello"},
	} {
		if got := s.client.Handle(s.ctx, bad); got.Error == "" {
			t.Fatal("invalid creation accepted")
		}
	}
	r := s.request(rpc.Request{Op: "create", Project: choices[0].ID, Text: "hello"})
	v := s.resume()
	v["runtimeWorkspaceRoots"] = []string{s.project, t.TempDir()}
	s.reply("thread/start", v)
	if got := <-r; got.Error != otherRoots {
		t.Fatal("accepted unexpected writable root on creation")
	}
}

func TestDirectChatDirectoryIsNotRedirectable(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("AppData", t.TempDir())
	root := directPath()
	if root == "" {
		t.Skip("no local app data")
	}
	if err := os.MkdirAll(filepath.Dir(root), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), root); err != nil {
		t.Skip("symlinks unavailable")
	}
	if _, ok := directGrant(true); ok {
		t.Fatal("redirected chat directory was accepted")
	}
}
