package codex

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"codexmobile/internal/rpc"
)

const directTitle = "直接聊天"

// Codex requires a cwd even for chat. This fixed, non-project directory gives
// direct conversations a durable identity after a restart. Never use the
// process cwd (often Downloads on Windows) or a path sent by the phone.
func directPath() string {
	base, err := os.UserConfigDir()
	if err != nil || !filepath.IsAbs(base) {
		return ""
	}
	return localPath(filepath.Join(base, "suixing", "chat"))
}

func isDirect(path string) bool {
	root := directPath()
	return root != "" && samePath(localPath(path), root)
}

func directGrant(create bool) (project, bool) {
	path := directPath()
	if path == "" {
		return project{}, false
	}
	if create {
		if err := os.MkdirAll(path, 0700); err != nil {
			return project{}, false
		}
	}
	real := directory(path)
	if real == "" || !samePath(real, path) {
		return project{}, false
	}
	st, err := os.Lstat(path)
	if err != nil || !st.IsDir() {
		return project{}, false
	}
	return project{real, st}, true
}

func projectLabel(cwd string) string {
	if isDesktop(cwd) {
		return desktopTitle
	}
	if isDirect(cwd) {
		return directTitle
	}
	if clean := localPath(cwd); clean != "" {
		cwd = clean
	}
	return clipped(cwd, 2048)
}

func (c *Client) conversationGrant(ctx context.Context, cwd string) (project, bool) {
	if !c.follow && len(c.projects) == 0 {
		return project{}, false
	}
	if isDesktop(cwd) {
		return c.desktopGrant(false)
	}
	if isDirect(cwd) {
		return directGrant(false)
	}
	return c.workspaceGrant(ctx, cwd)
}

func threadOptions(cwd string) object {
	mode := "workspace-write"
	if isDirect(cwd) || isDesktop(cwd) {
		mode = "read-only"
	}
	return object{
		"cwd": cwd, "sandbox": mode, "runtimeWorkspaceRoots": []string{cwd},
		"approvalPolicy": "on-request", "approvalsReviewer": "user",
		"config": object{"sandbox_workspace_write": object{
			"network_access": false, "writable_roots": []string{}, "exclude_slash_tmp": true, "exclude_tmpdir_env_var": true,
		}},
	}
}

// IDs are selectors, not grants. Regenerate the permitted list at creation,
// then re-check trust and directory identity just before the first turn.
func (c *Client) projectChoices(ctx context.Context) ([]rpc.Project, error) {
	paths := map[string]bool{}
	if c.follow {
		var cfg trustConfig
		if err := c.call(ctx, "config/read", object{}, &cfg); err != nil {
			return nil, err
		}
		for key, value := range cfg.Config.Projects {
			if ctx.Err() != nil {
				return nil, errors.New(timeout)
			}
			if value.Level != "trusted" {
				continue
			}
			path := localPath(key)
			if path == "" || isDirect(path) || isDesktop(path) || len(path) > 2048 {
				continue
			}
			real := localPath(directory(path))
			if real != "" && samePath(path, real) && cfg.permits(real) {
				paths[real] = true
			}
		}
	} else {
		for _, p := range c.projects {
			if p.current() && !isDirect(p.path) && !isDesktop(p.path) && len(p.path) <= 2048 {
				paths[p.path] = true
			}
		}
	}
	result := make([]rpc.Project, 0, len(paths))
	for path := range paths {
		hash := sha256.Sum256([]byte(path))
		result = append(result, rpc.Project{ID: hex.EncodeToString(hash[:]), Path: path})
	}
	slices.SortFunc(result, func(a, b rpc.Project) int { return strings.Compare(a.Path, b.Path) })
	if c.desktopAllowed() {
		result = append([]rpc.Project{desktopChoice()}, result...)
	}
	return result, nil
}

func (c *Client) create(ctx context.Context, r rpc.Request, file *upload) rpc.Response {
	if strings.TrimSpace(r.Text) == "" || utf8.RuneCountInString(r.Text) > 4000 {
		return failed("请输入 1 到 4000 个字符")
	}
	var grant project
	var ok bool
	if r.Project == "" {
		grant, ok = directGrant(true)
		if !ok {
			return failed("无法打开直接聊天，请检查电脑上随行的配置目录")
		}
	} else if r.Project == desktopChoice().ID {
		if !c.desktopAllowed() {
			return failed(desktopUnavailable)
		}
		grant, ok = c.desktopGrant(true)
		if !ok {
			return failed("无法打开随行桌面任务目录，请检查电脑用户缓存目录权限")
		}
	} else {
		choices, err := c.projectChoices(ctx)
		if err != nil {
			return failed(err.Error())
		}
		for _, p := range choices {
			if p.ID == r.Project {
				grant, ok = c.workspaceGrant(ctx, p.Path)
				break
			}
		}
		if !ok {
			return failed("这个文件夹已不可用，请重新选择已授权的项目")
		}
	}
	var loaded resumed
	if err := c.call(ctx, "thread/start", threadOptions(grant.path), &loaded); err != nil {
		return failed(err.Error())
	}
	id := loaded.Thread.ID
	if problem := c.resumeProblem(loaded, id, grant.path); problem != "" {
		return failed(problem)
	}
	if !idle(loaded.Thread, turn{}) {
		return failed(busy)
	}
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
	resp := c.beginTurn(ctx, r.Text, a, loaded, grant, turn{}, file)
	if resp.Error != "" {
		return resp
	}
	// turn/start may acknowledge before the first message enters the list
	// index. Give the new screen a readable thread without replaying the turn.
	c.waitUntilListed(ctx, id)
	thread := loaded.Thread
	thread.Preview = strings.TrimSpace(r.Text)
	if file != nil {
		thread.Preview = file.name + " · " + thread.Preview
	}
	info := c.summary(thread, false)
	info.Running = resp.Turn != ""
	resp.Thread = &info
	return resp
}

func (c *Client) waitUntilListed(ctx context.Context, id string) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	params := listParams(false)
	params["includedThreadIds"] = []string{id}
	params["limit"] = 1
	delay := 35 * time.Millisecond
	for {
		var rows page
		if c.call(ctx, "thread/list", params, &rows) != nil || len(rows.Data) == 1 && rows.Data[0].ID == id {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
			delay = min(delay*2, 300*time.Millisecond)
		}
	}
}
