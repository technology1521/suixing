package codex

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"codexmobile/internal/rpc"
)

type approval struct {
	approval  rpc.Approval
	requestID json.RawMessage
	turn      string
	item      string
	cwd       string
	changes   []change
}

type event struct {
	ThreadID, TurnID, ItemID, Cwd, Command, Reason, GrantRoot, Kind, EnvironmentID string
	NetworkApprovalContext                                                         *struct{ Host, Protocol string }
	AdditionalPermissions                                                          json.RawMessage
	AvailableDecisions                                                             []json.RawMessage
	RequestID                                                                      json.RawMessage
	Turn                                                                           turn
	Item                                                                           item
	Changes                                                                        []change
}

// Requests are tied to the exact JSON-RPC callback, not the item ID. A
// command can require several distinct callbacks during one execution.
const (
	commandRequest = "item/commandExecution/requestApproval"
	fileRequest    = "item/fileChange/requestApproval"
)

func (c *Client) notify(p packet) {
	switch p.Method {
	case "turn/started", "turn/completed", "thread/closed", "serverRequest/resolved", "item/started", "item/fileChange/patchUpdated", "item/completed":
	default:
		return
	}
	var e event
	if json.Unmarshal(p.Params, &e) != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	a := c.active[e.ThreadID]
	if a == nil || !a.starting {
		return
	}
	switch p.Method {
	case "turn/started":
		if a.turn == "" {
			a.turn = e.Turn.ID
		}
	case "turn/completed":
		if e.Turn.ID == a.turn || a.turn == "" {
			delete(c.active, e.ThreadID)
		}
	case "thread/closed":
		delete(c.active, e.ThreadID)
	case "serverRequest/resolved":
		for id, v := range a.pending {
			if string(v.requestID) == string(e.RequestID) {
				delete(a.pending, id)
			}
		}
	case "item/started", "item/fileChange/patchUpdated":
		if e.TurnID == "" || e.TurnID != a.turn {
			return
		}
		if p.Method == "item/started" {
			a.remember(e.Item, false)
			if e.Item.Type != "fileChange" {
				return
			}
			e.ItemID, e.Changes = e.Item.ID, e.Item.Changes
		}
		if len(a.changes) < 8 && len(e.Changes) <= 64 && len(p.Params) < 12<<10 {
			a.changes[e.ItemID] = e.Changes
		} else {
			delete(a.changes, e.ItemID)
		}
	case "item/completed":
		if e.TurnID == a.turn {
			a.remember(e.Item, true)
			delete(a.changes, e.Item.ID)
		}
	}
}

// App-server can notify clients before an item is persisted. Keep only a
// short window of public progress for the live turn. Do not stream raw
// output, partial answers, or any other unmoderated deltas.
func (a *run) remember(i item, completed bool) {
	m, ok := i.message()
	if !ok || m.Role != "action" && (m.Role != "progress" || !completed) {
		return
	}
	m.ID = a.turn + "/" + m.ID
	m.Text = clipped(m.Text, 2048)
	for n, prev := range a.recent {
		if prev.ID == m.ID {
			a.recent[n] = m
			return
		}
	}
	if len(a.recent) == 6 {
		a.recent = a.recent[1:]
	}
	a.recent = append(a.recent, m)
}

func (c *Client) request(p packet) {
	var e event
	var reply object
	// The desktop service can broadcast pending approvals to every client.
	// Never answer another client's request, even with a decline.
	if c.sharedHome != "" {
		if json.Unmarshal(p.Params, &e) != nil || e.ThreadID == "" || e.TurnID == "" {
			return
		}
		c.mu.Lock()
		a := c.active[e.ThreadID]
		owned := a != nil && a.committed && a.turn == e.TurnID
		c.mu.Unlock()
		if !owned {
			return
		}
	}
	if p.Method == commandRequest || p.Method == fileRequest {
		if json.Unmarshal(p.Params, &e) == nil && c.record(p, e) {
			return
		}
		reply = decision(p.ID, false)
	} else {
		// No raw tool, token, permissions, terminal-input or MCP forwarding.
		reply = object{"id": p.ID, "error": object{"code": -32601, "message": "Unsupported request"}}
	}
	ctx, cancel := context.WithTimeout(c.ctx, time.Second)
	defer cancel()
	if c.write(ctx, reply) != nil {
		c.cancel()
	}
}

func (c *Client) record(p packet, e event) bool {
	c.mu.Lock()
	a := c.active[e.ThreadID]
	if a == nil || !a.starting || a.stopping || a.chatOnly || e.ItemID == "" || e.TurnID == "" || a.turn != e.TurnID || len(a.pending) >= 8 {
		c.mu.Unlock()
		return false
	}
	changes, cwd := a.changes[e.ItemID], a.cwd
	c.mu.Unlock()
	if !a.grant.current() || e.GrantRoot != "" || (e.EnvironmentID != "" && (e.EnvironmentID != "local" || !a.local || e.Cwd == "")) {
		return false
	}

	if a.desktop && (p.Method != commandRequest || !c.desktopAllowed() || !a.local || e.EnvironmentID != "local" || e.Cwd == "" || e.NetworkApprovalContext != nil) {
		return false
	}
	if len(e.AdditionalPermissions) > 0 && string(e.AdditionalPermissions) != "null" {
		return false
	}
	var detail, kind string
	if p.Method == commandRequest {
		if e.AvailableDecisions != nil && !slices.ContainsFunc(e.AvailableDecisions, func(v json.RawMessage) bool { return string(v) == "\"accept\"" }) {
			return false
		}
		if e.Cwd != "" {
			e.Cwd = localPath(e.Cwd)
			if e.Cwd == "" {
				return false
			}
		}
		if e.Kind != "" && e.Kind != "command" || strings.TrimSpace(e.Command) == "" || e.Cwd != "" && !within(cwd, directory(e.Cwd)) {
			return false
		}
		kind = "command"
		detail = "请核对完整命令，允许后可能在沙箱外运行。\n" + e.Cwd + "\n" + e.Command
		if a.desktop {
			detail = "Windows 桌面 · 仅本次命令\n允许后命令可能访问当前登录账号的桌面和文件，请先核对。\n" + e.Cwd + "\n" + e.Command
		}
		if network := e.NetworkApprovalContext; network != nil {
			detail += "\n网络访问 " + network.Protocol + " " + network.Host
		}
	} else {
		if len(changes) == 0 {
			return false
		}
		kind = "file"
		detail = "本次文件改动"
		for _, v := range changes {
			if !localFile(cwd, v.Path) {
				return false
			}
			detail += "\n" + v.Path
			if v.Kind.MovePath != "" {
				if !localFile(cwd, v.Kind.MovePath) {
					return false
				}
				detail += " → " + v.Kind.MovePath
			}
			switch v.Kind.Type {
			case "add":
				detail += "（新增）"
			case "delete":
				detail += "（删除）"
			case "update":
				detail += "（修改）"
			default:
				return false
			}
			detail += "\n" + v.Diff
		}
	}
	if e.Reason != "" {
		detail += "\n请求原因 " + e.Reason
	}
	// Do not truncate a human decision, or accept direction overrides or
	// control characters that could hide the action presented for approval.
	if len(detail) > 12<<10 || strings.ContainsAny(detail, "\x00\x1b\r\u202a\u202b\u202c\u202d\u202e\u2066\u2067\u2068\u2069") {
		return false
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return false
	}
	token := hex.EncodeToString(random[:])
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.active[e.ThreadID] != a || a.turn != e.TurnID || a.stopping {
		return false
	}
	a.pending[token] = approval{
		approval:  rpc.Approval{ID: token, Kind: kind, Detail: detail},
		requestID: p.ID, turn: e.TurnID, item: e.ItemID, cwd: e.Cwd, changes: changes,
	}
	return true
}

// Check existing targets as well as the nearest existing parent of new
// files. A dangling symlink is never treated as a new file.
func localFile(root, path string) bool {
	if path == "" || path != filepath.Clean(path) {
		return false
	}
	if !filepath.IsAbs(path) {
		if !filepath.IsLocal(path) {
			return false
		}
		path = filepath.Join(root, path)
	}
	if !within(root, path) || path == root {
		return false
	}
	for {
		_, err := os.Lstat(path)
		if err == nil {
			real, err := filepath.EvalSymlinks(path)
			return err == nil && real == path && within(root, real)
		}
		if !os.IsNotExist(err) || path == root || filepath.Dir(path) == path {
			return false
		}
		path = filepath.Dir(path)
	}
}

func decision(id json.RawMessage, allow bool) object {
	value := "decline"
	if allow {
		value = "accept"
	}
	return object{"id": id, "result": object{"decision": value}}
}

// A file can turn into a symlink while a phone displays an approval.
// Validate the exact patch again at the point of acceptance.
func (c *Client) stillValid(ctx context.Context, v approval, grant project) bool {
	cwd := grant.path
	if !c.authorized(ctx, grant) || v.cwd != "" && !within(cwd, directory(v.cwd)) {
		return false
	}
	for _, file := range v.changes {
		if !localFile(cwd, file.Path) || file.Kind.MovePath != "" && !localFile(cwd, file.Kind.MovePath) {
			return false
		}
	}
	return true
}

func (c *Client) decide(ctx context.Context, r rpc.Request) rpc.Response {
	c.mu.Lock()
	a := c.active[r.Thread]
	if a == nil || !a.committed || a.stopping || r.Turn != "" && r.Turn != a.turn {
		c.mu.Unlock()
		return failed(stale)
	}
	v, ok := a.pending[r.Approval]
	if !ok || v.turn != a.turn {
		c.mu.Unlock()
		return failed("审批请求已失效，请刷新会话")
	}
	if ctx.Err() != nil {
		c.mu.Unlock()
		return failed(timeout)
	}
	unchanged := v.approval.Kind != "file" || slices.Equal(v.changes, a.changes[v.item])
	delete(a.pending, r.Approval)
	c.mu.Unlock()
	// A decision consumed above should not leave a pending app-server
	// callback if the phone disconnects after the user taps a button.
	reject := r.Allow && (!unchanged || !c.stillValid(ctx, v, a.grant))
	local, cancel := context.WithTimeout(c.ctx, 2*time.Second)
	defer cancel()
	if reject {
		c.write(local, decision(v.requestID, false))
		return failed("目录或文件改动已变化，本次审批已拒绝")
	}
	if err := c.write(local, decision(v.requestID, r.Allow)); err != nil {
		return failed(err.Error())
	}
	return rpc.Response{}
}
