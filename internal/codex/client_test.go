package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"codexmobile/internal/rpc"
)

// pipeServer exercises the stdio protocol, including interleaved callbacks.
// No Codex executable, account, user history or network is used.
type pipeServer struct {
	t       *testing.T
	client  *Client
	ctx     context.Context
	send    *io.PipeWriter
	got     chan packet
	project string
}

func setup(t *testing.T, writable bool) *pipeServer {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	root := directory(t.TempDir())
	var roots []string
	if writable {
		roots = []string{root}
	}
	projects, err := checkRoots(roots)
	if err != nil {
		t.Fatal(err)
	}
	c := newClient(ctx, cancel, projects)
	in, write := io.Pipe()
	read, out := io.Pipe()
	s := &pipeServer{t, c, ctx, out, make(chan packet, 16), root}
	go func() {
		defer close(c.done)
		c.pump(write, read)
	}()
	go func() {
		defer close(s.got)
		defer in.Close()
		scan := bufio.NewScanner(in)
		for scan.Scan() {
			var p packet
			if err := json.Unmarshal(scan.Bytes(), &p); err != nil {
				return
			}
			select {
			case s.got <- p:
			case <-ctx.Done():
				return
			}
		}
	}()
	t.Cleanup(func() { s.send.Close(); c.Close() })
	init := make(chan error, 1)
	go func() { init <- c.initialize() }()
	initParams := s.reply("initialize", object{"userAgent": "fixture"})
	if initParams["capabilities"].(object)["experimentalApi"] != true {
		t.Fatal("Codex requires the experimental capability for workspace overrides")
	}
	s.take("initialized")
	if err := <-init; err != nil {
		t.Fatal(err)
	}
	return s
}

func (s *pipeServer) request(q rpc.Request) <-chan rpc.Response {
	reply := make(chan rpc.Response, 1)
	go func() { reply <- s.client.Handle(s.ctx, q) }()
	return reply
}

func (s *pipeServer) take(method string) packet {
	s.t.Helper()
	select {
	case p, ok := <-s.got:
		if !ok || p.Method != method {
			s.t.Fatalf("expected %q, received %q (channel open %v)", method, p.Method, ok)
		}
		return p
	case <-s.ctx.Done():
		s.t.Fatalf("timeout waiting for %s", method)
	}
	return packet{}
}

func (s *pipeServer) emit(v any) {
	s.t.Helper()
	if err := json.NewEncoder(s.send).Encode(v); err != nil {
		s.t.Fatal(err)
	}
}

func (s *pipeServer) reply(method string, val object) object {
	s.t.Helper()
	p := s.take(method)
	s.emit(object{"id": p.ID, "result": val})
	var params object
	if err := json.Unmarshal(p.Params, &params); err != nil {
		s.t.Fatal(err)
	}
	return params
}

func (s *pipeServer) thread() object {
	return object{"id": "thread", "name": "示例", "cwd": s.project, "status": object{"type": "notLoaded"}, "updatedAt": 12345}
}

func (s *pipeServer) lookup(t object) {
	s.t.Helper()
	params := s.reply("thread/list", object{"data": []object{t}})
	if fmt.Sprint(params["includedThreadIds"]) != "[thread]" {
		s.t.Fatal("lookup did not use thread membership")
	}
}

func (s *pipeServer) latest(status string) {
	s.t.Helper()
	s.reply("thread/turns/list", object{"data": []object{{"id": "old", "status": status}}})
}

func (s *pipeServer) items(v []object) object {
	return s.reply("thread/items/list", object{"data": v, "nextCursor": "older"})
}

func (s *pipeServer) resume() object {
	return object{"thread": s.thread(), "cwd": s.project, "approvalPolicy": "on-request", "approvalsReviewer": "user", "sandbox": object{"type": "workspaceWrite", "networkAccess": false, "writableRoots": []string{}}}
}

func (s *pipeServer) start() <-chan rpc.Response {
	s.t.Helper()
	resp := s.request(rpc.Request{Op: "send", Thread: "thread", Text: "继续"})
	s.lookup(s.thread())
	s.latest("completed")
	params := s.reply("thread/resume", s.resume())
	if params["cwd"] != s.project || params["sandbox"] != "workspace-write" || params["approvalPolicy"] != "on-request" {
		s.t.Fatal("missing resume constraints")
	}
	s.latest("completed")
	return resp
}

func (s *pipeServer) running() {
	s.t.Helper()
	resp := s.start()
	m := s.take("turn/start")
	s.emit(object{"method": "turn/started", "params": object{"threadId": "thread", "turn": object{"id": "mine", "status": "inProgress"}}})
	s.emit(object{"id": m.ID, "result": object{"turn": object{"id": "mine", "status": "inProgress"}}})
	var params struct {
		ThreadID, Cwd, ApprovalPolicy, ApprovalsReviewer string
		Input                                            []struct{ Type, Text string }
		SandboxPolicy                                    struct {
			Type                                                string
			NetworkAccess, ExcludeSlashTmp, ExcludeTmpdirEnvVar bool
			WritableRoots                                       []string
		}
	}
	if json.Unmarshal(m.Params, &params) != nil || params.ThreadID != "thread" || params.Cwd != s.project || params.ApprovalPolicy != "on-request" || params.ApprovalsReviewer != "user" ||
		len(params.Input) != 1 || params.Input[0].Type != "text" || params.Input[0].Text != "继续" ||
		params.SandboxPolicy.Type != "workspaceWrite" || params.SandboxPolicy.NetworkAccess || !params.SandboxPolicy.ExcludeSlashTmp || !params.SandboxPolicy.ExcludeTmpdirEnvVar || len(params.SandboxPolicy.WritableRoots) != 0 {
		s.t.Fatal("unconstrained turn/start")
	}
	if r := <-resp; r.Turn != "mine" || r.Error != "" {
		s.t.Fatalf("start failed: %+v", r)
	}
}

func (s *pipeServer) read() rpc.Response {
	s.t.Helper()
	resp := s.request(rpc.Request{Op: "read", Thread: "thread"})
	s.lookup(s.thread())
	s.latest("inProgress")
	s.items(nil)
	return <-resp
}

func TestHistoryAndArchive(t *testing.T) {
	s := setup(t, true)
	resp := s.request(rpc.Request{Op: "list", Search: "示例", Cursor: "older", Archived: true})
	params := s.reply("thread/list", object{"data": []object{s.thread(), {"id": "private", "threadSource": "subagent"}, {"id": "guardian", "threadSource": "guardian_review"}}, "nextCursor": "next"})
	list := <-resp
	if params["archived"] != true || params["searchTerm"] != "示例" || params["cursor"] != "older" || len(list.Threads) != 1 || list.Next != "next" || list.Threads[0].Updated != 12345 || !list.Threads[0].Archived {
		t.Fatalf("bad list %+v", list)
	}

	resp = s.request(rpc.Request{Op: "read", Thread: "thread", Cursor: "previous"})
	s.reply("thread/list", object{"data": []object{}})
	s.lookup(s.thread())
	s.latest("completed")
	history := []object{
		{"id": "a", "type": "agentMessage", "text": "完成", "phase": "final_answer", "memoryCitation": "private"},
		{"id": "b", "type": "reasoning", "content": []string{"private"}},
		{"id": "h", "type": "agentMessage", "text": "private", "moderation": object{"display": object{"mode": "hide"}}},
		{"id": "c", "type": "commandExecution", "command": "private", "aggregatedOutput": "private"},
		{"id": "d", "type": "agentMessage", "phase": "commentary", "text": "正在检查"},
		{"id": "e", "type": "functionCallOutput", "output": "private"},
		{"id": "f", "type": "userMessage", "content": []object{{"type": "text", "text": "你好"}, {"type": "image", "url": "private"}}},
	}
	for n, v := range history {
		history[n] = object{"turnId": "old", "item": v}
	}
	params = s.items(history)
	page := <-resp
	b, _ := json.Marshal(page)
	if strings.Contains(string(b), "private") || params["cursor"] != "previous" || params["sortDirection"] != "desc" || len(page.Messages) != 4 || page.CanSend || !page.Thread.Archived || page.Next != "older" {
		t.Fatalf("bad history %s", b)
	}
	for n, role := range []string{"user", "progress", "action", "assistant"} {
		if page.Messages[n].Role != role {
			t.Fatalf("order index %d is %v", n, page.Messages[n])
		}
	}

	resp = s.request(rpc.Request{Op: "send", Thread: "thread", Text: "继续"})
	s.reply("thread/list", object{"data": []object{}})
	s.lookup(s.thread())
	if r := <-resp; r.Error == "" {
		t.Fatal("archived thread accepted")
	}
}

func TestLargeHistoryPreservesItems(t *testing.T) {
	s := setup(t, false)
	reply := s.request(rpc.Request{Op: "read", Thread: "thread"})
	s.lookup(s.thread())
	s.latest("completed")
	var entries []object
	for i := 0; i < 32; i++ {
		entries = append(entries, object{"turnId": "turn", "item": object{"type": "agentMessage", "id": fmt.Sprint(i), "text": strings.Repeat("<", 40000)}})
	}
	s.items(entries)
	result := <-reply
	b, _ := json.Marshal(result)
	if len(b) > 2<<20 || len(result.Messages) != 32 || !strings.HasSuffix(result.Messages[0].Text, "全文）") {
		t.Fatalf("size=%d, messages=%d", len(b), len(result.Messages))
	}
}

func TestConcurrentStartAndStopOwnership(t *testing.T) {
	s := setup(t, true)
	s.running()
	for _, req := range []rpc.Request{
		{Op: "send", Thread: "thread", Text: "重复"},
		{Op: "stop", Thread: "thread", Turn: "other"},
		{Op: "stop", Thread: "elsewhere", Turn: "mine"},
		{Op: "thread/shellCommand", Thread: "thread", Text: "other"},
	} {
		if r := s.client.Handle(s.ctx, req); r.Error == "" {
			t.Errorf("accepted %+v", req)
		}
	}
	stop := s.request(rpc.Request{Op: "stop", Thread: "thread", Turn: "mine"})
	params := s.reply("turn/interrupt", object{})
	if r := <-stop; r.Error != "" || params["turnId"] != "mine" || params["threadId"] != "thread" {
		t.Fatal("unexpected interrupt")
	}
	s.emit(object{"method": "turn/completed", "params": object{"threadId": "thread", "turn": object{"id": "mine", "status": "interrupted"}}})
	if read := s.read(); read.Turn != "" || read.CanSend || !read.Thread.Running {
		t.Fatalf("foreign turn exposed to phone %+v", read)
	}
}

func TestDuplicateWhileStarting(t *testing.T) {
	s := setup(t, true)
	first := s.start()
	m := s.take("turn/start")
	var wg sync.WaitGroup
	for n := 0; n < 16; n++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if r := s.client.Handle(s.ctx, rpc.Request{Op: "send", Thread: "thread", Text: "继续"}); r.Error != busy {
				t.Errorf("duplicate %+v", r)
			}
		}()
	}
	wg.Wait()
	s.emit(object{"method": "turn/completed", "params": object{"threadId": "thread", "turn": object{"id": "fast", "status": "completed"}}})
	s.emit(object{"id": m.ID, "result": object{"turn": object{"id": "fast", "status": "inProgress"}}})
	if r := <-first; r.Turn != "" || r.Error != "" {
		t.Fatalf("fast completion retained %+v", r)
	}
}

func TestSafetyChecks(t *testing.T) {
	s := setup(t, true)
	for _, v := range []struct{ status, latest string }{{"active", "completed"}, {"notLoaded", "inProgress"}, {"systemError", "completed"}} {
		req := s.request(rpc.Request{Op: "send", Thread: "thread", Text: "继续"})
		tr := s.thread()
		tr["status"] = object{"type": v.status}
		s.lookup(tr)
		s.latest(v.latest)
		if r := <-req; r.Error != busy {
			t.Errorf("accepted occupied thread %+v", r)
		}
	}
	for _, check := range []struct {
		change func(object)
		want   string
	}{
		{func(v object) { v["sandbox"] = object{"type": "dangerFullAccess"} }, otherSandbox},
		{func(v object) { v["sandbox"].(object)["networkAccess"] = true }, otherSandbox},
		{func(v object) { v["sandbox"].(object)["writableRoots"] = []string{t.TempDir()} }, otherRoots},
		{func(v object) { v["additionalWritableRoots"] = []string{t.TempDir()} }, otherRoots},
		{func(v object) { v["runtimeWorkspaceRoots"] = []string{s.project, t.TempDir()} }, otherRoots},
		{func(v object) { v["approvalsReviewer"] = "auto_review" }, otherPolicy},
		{func(v object) { v["approvalPolicy"] = "never" }, otherPolicy},
		{func(v object) { v["cwd"] = t.TempDir() }, otherProject},
		{func(v object) { v["thread"].(object)["cwd"] = t.TempDir() }, otherProject},
		{func(v object) { v["sandbox"] = object{"type": "readOnly", "networkAccess": true} }, otherSandbox},
		{func(v object) { v["sandbox"] = object{"type": "readOnly", "writableRoots": []string{s.project}} }, otherRoots},
	} {
		req := s.request(rpc.Request{Op: "send", Thread: "thread", Text: "继续"})
		s.lookup(s.thread())
		s.latest("completed")
		v := s.resume()
		check.change(v)
		s.reply("thread/resume", v)
		if r := <-req; r.Error != check.want {
			t.Errorf("unsafe resume accepted %+v", r)
		}
	}
	req := s.request(rpc.Request{Op: "send", Thread: "thread", Text: "继续"})
	s.lookup(s.thread())
	s.latest("completed")
	s.reply("thread/resume", s.resume())
	s.latest("inProgress")
	if r := <-req; r.Error != busy {
		t.Error("failed to detect desktop started a turn during resume")
	}
}

func TestResumeRestrictedToChat(t *testing.T) {
	s := setup(t, false)
	s.client.follow = true
	resp := s.request(rpc.Request{Op: "send", Thread: "thread", Text: "继续"})
	s.lookup(s.thread())
	s.trust("trusted")
	s.latest("completed")
	v := s.resume()
	v["sandbox"] = object{"type": "readOnly", "networkAccess": false}
	v["runtimeWorkspaceRoots"] = []string{s.project}
	resume := s.reply("thread/resume", v)
	s.latest("completed")
	s.trust("trusted")
	start := s.reply("turn/start", object{"turn": object{"id": "mine", "status": "inProgress"}})
	if r := <-resp; r.Turn != "mine" || r.Error != "" {
		t.Fatalf("chat-only send failed: %+v", r)
	}
	for _, p := range []object{resume, start} {
		roots, ok := p["runtimeWorkspaceRoots"].([]any)
		if !ok || len(roots) != 1 || roots[0] != s.project || p["cwd"] != s.project {
			t.Fatal("missing or incorrect workspace override")
		}
	}
	sandbox := start["sandboxPolicy"].(object)
	env, ok := start["environments"].([]any)
	if sandbox["type"] != "readOnly" || sandbox["networkAccess"] != false || !ok || len(env) != 0 {
		t.Fatal("read-only mode expanded")
	}
	s.emit(object{"id": "deny", "method": commandRequest, "params": object{"threadId": "thread", "turnId": "mine", "itemId": "x", "command": "test"}})
	if !strings.Contains(string(s.take("").Result), "decline") {
		t.Fatal("command approval forwarded in chat-only mode")
	}
	s.emit(object{"method": "turn/completed", "params": object{"threadId": "thread", "turn": object{"id": "mine", "status": "completed"}}})
	r := s.request(rpc.Request{Op: "read", Thread: "thread"})
	s.lookup(s.thread())
	s.reply("thread/turns/list", object{"data": []object{{"id": "mine", "status": "completed"}}})
	s.items(nil)
	s.trust("trusted")
	if page := <-r; !page.CanSend || len(page.Messages) != 1 || page.Messages[0].Text != chatOnlyNote {
		t.Fatal("missing chat-only notice")
	}
}

func TestScopes(t *testing.T) {
	s := setup(t, false)
	if s.client.Handle(s.ctx, rpc.Request{Op: "send", Thread: "thread", Text: "继续"}).Error != readOnly {
		t.Fatal("read-only client could write")
	}
	for _, v := range []string{"*", ".", filepath.VolumeName(s.project) + string(filepath.Separator)} {
		if _, err := checkRoots([]string{v}); err == nil {
			t.Errorf("unsafe root %s", v)
		}
	}
	s = setup(t, true)
	outside := t.TempDir()
	link := filepath.Join(s.project, "linked")
	if err := os.Symlink(outside, link); err != nil {
		t.Skip("symlink unavailable")
	}
	if !localFile(s.project, "src/main.go") || localFile(s.project, filepath.Join(link, "new")) || localFile(s.project, "../other") || s.client.workspace(link) != "" {
		t.Fatal("symlink escaped workspace")
	}
	req := s.request(rpc.Request{Op: "send", Thread: "thread", Text: "继续"})
	tr := s.thread()
	tr["cwd"] = link
	s.lookup(tr)
	if r := <-req; r.Error != readOnly {
		t.Fatal("allowed outside root")
	}
	old := filepath.Join(t.TempDir(), "old")
	if err := os.Rename(s.project, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(s.project, 0700); err != nil {
		t.Fatal(err)
	}
	if s.client.workspace(s.project) != "" {
		t.Fatal("replaced root accepted")
	}
}

func TestCallbacksAreScopedOneTime(t *testing.T) {
	s := setup(t, true)
	s.running()
	for _, kind := range []string{"command", "file"} {
		params := object{"threadId": "thread", "turnId": "mine", "itemId": "item", "cwd": s.project}
		method := commandRequest
		want := "go test"
		if kind == "file" {
			method = fileRequest
			want = "main.go"
			s.emit(object{"method": "item/started", "params": object{"threadId": "thread", "turnId": "mine", "item": object{"type": "fileChange", "id": "item", "changes": []object{{"kind": object{"type": "add"}, "path": "main.go", "diff": "+package main"}}}}})
		} else {
			params["command"] = "go test ."
		}
		s.emit(object{"method": method, "id": "server-id", "params": params})
		read := s.read()
		if len(read.Approvals) != 1 || read.Approvals[0].Kind != kind || !strings.Contains(read.Approvals[0].Detail, want) {
			t.Fatalf("bad approval %+v", read)
		}
		token := read.Approvals[0].ID
		if token == "server-id" {
			t.Fatal("exposed server ID")
		}
		req := rpc.Request{Op: "decide", Thread: "elsewhere", Turn: "mine", Approval: token, Allow: kind == "command"}
		if s.client.Handle(s.ctx, req).Error == "" {
			t.Fatal("accepted unrelated thread")
		}
		req.Thread = "thread"
		if s.client.Handle(s.ctx, req).Error != "" {
			t.Fatal("lost approval")
		}
		decision := s.take("")
		var got struct{ Decision string }
		expected := "accept"
		if !req.Allow {
			expected = "decline"
		}
		if string(decision.ID) != "\"server-id\"" || json.Unmarshal(decision.Result, &got) != nil || got.Decision != expected {
			t.Fatalf("bad decision %s", decision.Result)
		}
		if s.client.Handle(s.ctx, req).Error == "" {
			t.Fatal("replayed decision")
		}
	}
	for _, params := range []object{
		{"threadId": "thread", "turnId": "foreign", "itemId": "item", "command": "go test"},
		{"threadId": "thread", "turnId": "mine", "itemId": "item", "kind": "writeStdin", "command": "go test"},
		{"threadId": "thread", "turnId": "mine", "itemId": "item", "command": "go test", "grantRoot": "broader"},
	} {
		s.emit(object{"method": commandRequest, "id": 9, "params": params})
		if reply := s.take(""); !strings.Contains(string(reply.Result), "decline") {
			t.Fatal("unsafe approval accepted")
		}
	}
}

func TestLiveUpdatesBeforePersistence(t *testing.T) {
	s := setup(t, true)
	s.running()
	emit := func(method, turn string, it object) {
		s.emit(object{"method": method, "params": object{"threadId": "thread", "turnId": turn, "item": it}})
	}
	emit("item/started", "mine", object{"id": "one", "type": "commandExecution", "status": "inProgress", "command": "private"})
	emit("item/completed", "other", object{"id": "other", "type": "agentMessage", "phase": "commentary", "text": "private"})
	emit("item/completed", "mine", object{"id": "two", "type": "reasoning", "content": "private"})
	page := s.read()
	if len(page.Messages) != 1 || page.Messages[0].Text != "执行命令 · 进行中" {
		t.Fatalf("missing live action %+v", page)
	}
	emit("item/completed", "mine", object{"id": "one", "type": "commandExecution", "status": "completed", "aggregatedOutput": "private"})
	emit("item/completed", "mine", object{"id": "three", "type": "agentMessage", "phase": "commentary", "text": "继续测试"})
	reply := s.request(rpc.Request{Op: "read", Thread: "thread"})
	s.lookup(s.thread())
	s.latest("inProgress")
	s.items([]object{{"turnId": "mine", "item": object{"id": "one", "type": "commandExecution", "status": "inProgress"}}})
	page = <-reply
	if len(page.Messages) != 2 || page.Messages[0].Text != "执行命令 · 已完成" || page.Messages[1].Text != "继续测试" {
		t.Fatalf("bad merge %+v", page)
	}
}

func TestRejectChangedFileApproval(t *testing.T) {
	s := setup(t, true)
	s.running()
	sendPatch := func(diff string) {
		s.emit(object{"method": "item/fileChange/patchUpdated", "params": object{
			"threadId": "thread", "turnId": "mine", "itemId": "item",
			"changes": []object{{"kind": object{"type": "add"}, "path": "pending/main.go", "diff": diff}},
		}})
	}
	for _, scenario := range []string{"changed", "symlink"} {
		sendPatch("+package main")
		s.emit(object{"method": fileRequest, "id": "request", "params": object{
			"threadId": "thread", "turnId": "mine", "itemId": "item",
		}})
		page := s.read()
		if len(page.Approvals) != 1 {
			t.Fatal("expected one pending change")
		}
		if scenario == "symlink" {
			if err := os.Symlink(t.TempDir(), filepath.Join(s.project, "pending")); err != nil {
				t.Skip("symlink unavailable")
			}
		} else {
			sendPatch("+package secret")
			s.read() // flush notification before deciding
		}
		resp := s.client.Handle(s.ctx, rpc.Request{Op: "decide", Thread: "thread", Turn: "mine", Approval: page.Approvals[0].ID, Allow: true})
		if resp.Error == "" || !strings.Contains(string(s.take("").Result), "decline") {
			t.Fatalf("approval succeeded despite %s", scenario)
		}
	}
}

func TestErrorRedactionAndClose(t *testing.T) {
	s := setup(t, false)
	resp := s.request(rpc.Request{Op: "list"})
	m := s.take("thread/list")
	s.emit(object{"id": m.ID, "error": object{"message": "private token"}})
	if r := <-resp; r.Error != refused {
		t.Fatalf("upstream leaked %+v", r)
	}
	resp = s.request(rpc.Request{Op: "list"})
	s.take("thread/list")
	s.client.Close()
	if r := <-resp; r.Error == "" {
		t.Fatal("pending call left open")
	}
	if r := s.client.Handle(context.Background(), rpc.Request{Op: "list"}); r.Error != offline {
		t.Fatal("missing offline state")
	}
}
