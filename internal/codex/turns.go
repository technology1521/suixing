package codex

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"codexmobile/internal/rpc"
)

const (
	readOnly     = "此会话仅供浏览，请确认电脑上的 Codex 已信任该项目，并检查连接器权限"
	trustChanged = "项目目录或 Codex 信任状态已变化，请重新打开会话"
	otherProject = "恢复后的项目与原会话不一致，请在电脑上确认项目目录"
	otherRoots   = "旧会话还带有其他工作目录，请更新电脑上的 Codex CLI 后重试"
	otherPolicy  = "Codex 未使用本人按需审批，已取消发送。请检查电脑端审批设置"
	otherSandbox = "Codex 未能限制文件或网络权限，已取消发送。请检查电脑端沙箱设置"
	chatOnlyNote = "电脑上的 Codex 仅提供只读沙箱，这一轮可以聊天，不能改文件。请在电脑端设置好沙箱后重启连接器。"
	stale        = "该任务已结束或由其他客户端发起，请刷新会话"
)

// Pin the selected directory identity. A removed and replaced project or a
// symlink retargeted after pairing cannot expand the original selection.
type project struct {
	path string
	info os.FileInfo
}

func directory(path string) string {
	if !filepath.IsAbs(path) {
		return ""
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return ""
	}
	info, err := os.Stat(real)
	if err != nil || !info.IsDir() {
		return ""
	}
	return real
}

func checkRoots(roots []string) ([]project, error) {
	var approved []project
	for _, p := range roots {
		path := directory(p)
		if path == "" || filepath.Dir(path) == path {
			return nil, errors.New("请选择现有项目目录，不能授权整个磁盘")
		}
		st, err := os.Stat(path)
		if err != nil {
			return nil, errors.New(readOnly)
		}
		approved = append(approved, project{path, st})
	}
	return approved, nil
}

func within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}

func (c *Client) workspace(path string) string {
	if len(c.projects) == 0 {
		return ""
	}
	canonical := directory(path)
	if canonical == "" {
		return ""
	}
	for _, pr := range c.projects {
		if !within(pr.path, canonical) {
			continue
		}
		current, err := os.Stat(pr.path)
		if err == nil && os.SameFile(pr.info, current) {
			return canonical
		}
	}
	return ""
}

type resumed struct {
	Thread                                 thread
	Cwd, ApprovalPolicy, ApprovalsReviewer string
	Sandbox                                struct {
		Type          string
		NetworkAccess bool
		WritableRoots []string
	}
	AdditionalWritableRoots []string
	RuntimeWorkspaceRoots   []string
}

// Resuming an already loaded desktop thread returns its current settings,
// ignoring resume overrides. For a local workspace, turn/start replaces the
// old roots and sandbox together. It must retain the desktop reviewer.
func (c *Client) localDesktop(v resumed, cwd string) bool {
	if c.sharedHome == "" || v.Thread.Status.Type != "idle" ||
		v.Thread.CanAcceptDirectInput == nil || !*v.Thread.CanAcceptDirectInput ||
		len(v.Thread.Environments) != 1 || isDirect(cwd) {
		return false
	}
	return onlyLocal(v.Thread, cwd)
}

func (c *Client) resumeProblem(v resumed, id, cwd string) string {
	matches := func(path string) bool {
		// Codex uses both ordinary and verbatim drive paths on Windows.
		path = localPath(path)
		real := directory(path)
		if real == cwd {
			return true
		}
		if !samePath(real, cwd) {
			return false
		}
		a, ea := os.Stat(real)
		b, eb := os.Stat(cwd)
		return ea == nil && eb == nil && os.SameFile(a, b)
	}
	if v.Thread.ID != id || !v.Thread.visible() || !matches(v.Thread.Cwd) || !matches(v.Cwd) {
		return otherProject
	}
	if isDesktop(cwd) && (!c.desktopAllowed() || !onlyLocal(v.Thread, cwd) || v.Sandbox.Type != "readOnly") {
		return desktopMismatch
	}
	desktop := c.localDesktop(v, cwd)
	if c.sharedHome != "" && v.Sandbox.Type == "workspaceWrite" && !desktop {
		return otherProject
	}
	if v.ApprovalPolicy != "on-request" || (v.ApprovalsReviewer != "user" && !(desktop && v.ApprovalsReviewer == "auto_review")) {
		return otherPolicy
	}
	if v.Sandbox.NetworkAccess || (v.Sandbox.Type != "workspaceWrite" && v.Sandbox.Type != "readOnly") {
		return otherSandbox
	}
	if len(v.AdditionalWritableRoots) != 0 || v.Sandbox.Type == "readOnly" && len(v.Sandbox.WritableRoots) != 0 {
		return otherRoots
	}
	if desktop && v.Sandbox.Type == "workspaceWrite" {
		return ""
	}
	for _, roots := range [][]string{v.RuntimeWorkspaceRoots, v.Sandbox.WritableRoots} {
		for _, path := range roots {
			if !matches(path) {
				return otherRoots
			}
		}
	}
	return ""
}

type run struct {
	grant                         project
	cwd, turn                     string
	starting, committed, stopping bool
	chatOnly                      bool
	local, desktop                bool
	pending                       map[string]approval
	changes                       map[string][]change
	recent                        []rpc.Message
}

func (c *Client) start(ctx context.Context, r rpc.Request, file *upload) rpc.Response {
	if strings.TrimSpace(r.Text) == "" {
		return failed("请输入消息")
	}
	if !c.follow && len(c.projects) == 0 || r.Archived {
		return failed(readOnly)
	}
	// Reserve before the first round-trip. turn/start could otherwise steer a
	// running desktop turn or enqueue the same work twice.
	id := r.Thread
	a := &run{pending: make(map[string]approval), changes: make(map[string][]change)}
	c.mu.Lock()
	if c.active[id] != nil {
		c.mu.Unlock()
		return failed(busy)
	}
	c.active[id] = a
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		if !a.committed && c.active[id] == a {
			delete(c.active, id)
		}
		c.mu.Unlock()
	}()
	t, archived, err := c.lookup(ctx, id)
	if err != nil {
		return failed(err.Error())
	}
	if archived {
		return failed("归档会话仅供浏览，请先在电脑上恢复会话")
	}
	if isDesktop(t.Cwd) && !c.desktopAllowed() {
		return failed(desktopUnavailable)
	}
	grant, ok := c.conversationGrant(ctx, t.Cwd)
	if !ok {
		return failed(readOnly)
	}
	cwd := grant.path
	last, err := c.latest(ctx, id)
	if err != nil {
		return failed(err.Error())
	}
	if !idle(t, last) {
		return failed(busy)
	}

	var loaded resumed
	// A saved thread may carry other roots even when writable_roots is
	// cleared. Replace them before Codex restores the old workspace.
	params := threadOptions(cwd)
	params["threadId"], params["excludeTurns"] = id, true
	if err = c.call(ctx, "thread/resume", params, &loaded); err != nil {
		return failed(err.Error())
	}
	if problem := c.resumeProblem(loaded, id, cwd); problem != "" {
		return failed(problem)
	}
	// Recheck after loading. Never interrupt, adopt or steer someone else's turn.
	now, err := c.latest(ctx, id)
	if err != nil {
		return failed(err.Error())
	}
	if now != last || !idle(loaded.Thread, now) {
		return failed(busy)
	}
	return c.beginTurn(ctx, r.Text, a, loaded, grant, last, file)
}

// Both paths send exactly one turn. Only the computer selects its workspace.
func (c *Client) beginTurn(ctx context.Context, text string, a *run, loaded resumed, grant project, last turn, file *upload) rpc.Response {
	id, cwd := loaded.Thread.ID, grant.path
	direct := isDirect(cwd)
	if direct && loaded.Sandbox.Type != "readOnly" {
		return failed(otherSandbox)
	}
	if direct && !grant.current() || !direct && !c.authorized(ctx, grant) {
		return failed(trustChanged)
	}
	input := []object{{"type": "text", "text": text}}
	if file != nil {
		var err error
		input, err = c.attachments.input(file, text, loaded.Sandbox.Type == "readOnly")
		if err != nil {
			return failed(err.Error())
		}
	}
	if c.sharedHome != "" {
		// The desktop may have started a turn or archived the thread during
		// attachment preparation. New threads aren't listed until turn one.
		if last.ID != "" {
			current, archived, err := c.lookup(ctx, id)
			if err != nil || archived || directory(current.Cwd) != cwd {
				return failed(trustChanged)
			}
			if !idle(current, last) {
				return failed(busy)
			}
		}
		var live struct{ Thread thread }
		if err := c.call(ctx, "thread/read", object{"threadId": id, "includeTurns": false}, &live); err != nil {
			return failed(err.Error())
		}
		if live.Thread.ID != id || !live.Thread.visible() || directory(live.Thread.Cwd) != cwd ||
			live.Thread.Status.Type != "idle" || !idle(live.Thread, last) {
			return failed(busy)
		}
		if last.ID != "" {
			now, err := c.latest(ctx, id)
			if err != nil || now != last {
				return failed(busy)
			}
		}
	}
	c.mu.Lock()
	if c.active[id] != a {
		c.mu.Unlock()
		return failed(stale)
	}
	a.grant = grant
	a.cwd = cwd
	a.local = onlyLocal(loaded.Thread, cwd)
	a.desktop = isDesktop(cwd)
	a.chatOnly = loaded.Sandbox.Type == "readOnly" && !a.desktop
	a.starting = true
	c.mu.Unlock()

	params := object{
		"threadId": id, "cwd": cwd,
		"runtimeWorkspaceRoots": []string{cwd},
		"input":                 input,
		"approvalPolicy":        "on-request", "approvalsReviewer": loaded.ApprovalsReviewer,
		"sandboxPolicy": object{"type": "workspaceWrite", "networkAccess": false,
			"writableRoots": []string{}, "excludeSlashTmp": true, "excludeTmpdirEnvVar": true},
	}
	if a.desktop {
		params["sandboxPolicy"] = object{"type": "readOnly", "networkAccess": false}
		params["additionalContext"] = desktopContext()
	} else if a.chatOnly {
		// On Windows Codex can downgrade workspace-write when its sandbox
		// is unavailable. Keep the downgrade and disallow local execution.
		params["sandboxPolicy"] = object{"type": "readOnly", "networkAccess": false}
		params["environments"] = []object{}
	}
	var result struct{ Turn turn }
	err := c.call(ctx, "turn/start", params, &result)
	if err != nil {
		return failed(err.Error())
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if result.Turn.ID == "" || result.Turn.ID == last.ID || a.turn != "" && a.turn != result.Turn.ID {
		return failed(stale)
	}
	if a.chatOnly && !direct {
		c.chatTurns[id] = result.Turn.ID
	} else {
		delete(c.chatTurns, id)
	}
	// A fast turn can complete before its start response reaches this goroutine.
	if c.active[id] != a || result.Turn.Status != "inProgress" {
		return rpc.Response{}
	}
	a.turn = result.Turn.ID
	a.committed = true
	return rpc.Response{Turn: a.turn}
}

func (c *Client) stop(ctx context.Context, r rpc.Request) rpc.Response {
	c.mu.Lock()
	a := c.active[r.Thread]
	if a == nil || !a.committed || a.turn != r.Turn || a.stopping {
		c.mu.Unlock()
		return failed(stale)
	}
	a.stopping = true
	c.mu.Unlock()
	err := c.call(ctx, "turn/interrupt", object{"threadId": r.Thread, "turnId": r.Turn}, nil)
	if err != nil {
		c.mu.Lock()
		a.stopping = false
		c.mu.Unlock()
		return failed(err.Error())
	}
	return rpc.Response{}
}
