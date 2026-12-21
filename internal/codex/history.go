package codex

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"codexmobile/internal/rpc"
)

type thread struct {
	ID, Name, Preview, Cwd, ThreadSource, ParentThreadID string
	UpdatedAt                                            int64
	Status                                               struct{ Type string }
	CanAcceptDirectInput                                 *bool
	Environments                                         []struct{ EnvironmentID, Cwd string }
	Ephemeral                                            bool
}

type turn struct{ ID, Status string }

type item struct {
	ID, Type, Text, Status, Phase string
	Content                       json.RawMessage
	Moderation                    *struct {
		Moderated bool
		Display   *struct{ Mode string }
	}
	Changes []change
}

type change struct {
	Path, Diff string
	Kind       struct {
		Type     string
		MovePath string `json:"move_path"`
	}
}

func clipped(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	for !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit] + "…（已截短，可在电脑查看全文）"
}

func (t thread) visible() bool {
	if t.ID == "" || t.ParentThreadID != "" || t.Ephemeral {
		return false
	}
	switch strings.ToLower(t.ThreadSource) {
	case "subagent", "guardian_review", "guardianreview":
		return false
	}
	return true
}

func (c *Client) summary(t thread, archived bool) rpc.Thread {
	name := strings.TrimSpace(t.Name)
	if name == "" {
		name = strings.TrimSpace(attachmentSummary(t.Preview))
	}
	if name == "" {
		name = "未命名会话"
	}
	c.mu.Lock()
	running := c.active[t.ID] != nil
	c.mu.Unlock()
	return rpc.Thread{ID: t.ID, Title: clipped(name, 512), Project: projectLabel(t.Cwd), Updated: t.UpdatedAt,
		Archived: archived, Running: running || t.Status.Type == "active"}
}

type page struct {
	Data       []thread
	NextCursor string
}

func listParams(archived bool) object {
	return object{
		"limit": 30, "sortKey": "updated_at", "sortDirection": "desc", "archived": archived,
		"modelProviders": []string{}, "sourceKinds": []string{"cli", "vscode", "appServer", "exec", "unknown"},
	}
}

func (c *Client) list(ctx context.Context, r rpc.Request) rpc.Response {
	params := listParams(r.Archived)
	if r.Cursor != "" {
		params["cursor"] = r.Cursor
	}
	if term := strings.TrimSpace(r.Search); term != "" {
		params["searchTerm"] = term
	}
	var result page
	if err := c.call(ctx, "thread/list", params, &result); err != nil {
		return failed(err.Error())
	}
	resp := rpc.Response{Next: result.NextCursor}
	for _, t := range result.Data {
		if t.visible() {
			resp.Threads = append(resp.Threads, c.summary(t, r.Archived))
		}
	}
	return resp
}

// thread/read does not say whether a thread is archived. Resolve membership
// independently of the phone's filter and never permit writes to an archive.
func (c *Client) lookup(ctx context.Context, id string) (thread, bool, error) {
	for _, archived := range []bool{false, true} {
		p := listParams(archived)
		p["includedThreadIds"] = []string{id}
		p["limit"] = 1
		var found page
		if err := c.call(ctx, "thread/list", p, &found); err != nil {
			return thread{}, false, err
		}
		if len(found.Data) == 1 && found.Data[0].ID == id && found.Data[0].visible() {
			return found.Data[0], archived, nil
		}
	}
	return thread{}, false, errors.New("未找到可访问的会话，请刷新列表")
}

// A different app-server can report notLoaded for a running desktop thread.
// Check the most recent persisted turn in addition to runtime metadata.
func (c *Client) latest(ctx context.Context, id string) (turn, error) {
	var result struct{ Data []turn }
	err := c.call(ctx, "thread/turns/list", object{
		"threadId": id, "limit": 1, "sortDirection": "desc", "itemsView": "notLoaded",
	}, &result)
	if err != nil {
		return turn{}, err
	}
	if len(result.Data) == 0 {
		return turn{}, nil
	}
	return result.Data[0], nil
}

func (c *Client) read(ctx context.Context, r rpc.Request) rpc.Response {
	t, archived, err := c.lookup(ctx, r.Thread)
	if err != nil {
		return failed(err.Error())
	}
	last, err := c.latest(ctx, t.ID)
	if err != nil {
		return failed(err.Error())
	}
	params := object{"threadId": t.ID, "sortDirection": "desc", "limit": 32}
	if r.Cursor != "" {
		params["cursor"] = r.Cursor
	}
	var history struct {
		Data []struct {
			TurnID string
			Item   item
		}
		NextCursor string
	}
	if err := c.call(ctx, "thread/items/list", params, &history); err != nil {
		return failed(err.Error())
	}
	info := c.summary(t, archived)
	resp := rpc.Response{Thread: &info, Next: history.NextCursor}
	for _, entry := range history.Data {
		if m, ok := entry.Item.message(); ok {
			m.ID = entry.TurnID + "/" + m.ID
			resp.Messages = append(resp.Messages, m)
		}
	}
	slices.Reverse(resp.Messages)
	if r.Cursor == "" {
		var note string
		switch last.Status {
		case "failed":
			note = "本次任务失败，请在电脑上查看详情"
		case "interrupted":
			note = "本次任务已停止"
		}
		if note != "" {
			resp.Messages = append(resp.Messages, rpc.Message{ID: last.ID + "/status", Role: "error", Text: note})
		}
	}
	info.Running = info.Running || last.Status == "inProgress"
	c.mu.Lock()
	if turnID := c.chatTurns[t.ID]; r.Cursor == "" && turnID != "" && turnID == last.ID {
		resp.Messages = append(resp.Messages, rpc.Message{ID: turnID + "/sandbox", Role: "action", Text: chatOnlyNote})
	}
	if a := c.active[t.ID]; a != nil {
		info.Running = true
		if a.committed {
			resp.Turn = a.turn
			if r.Cursor == "" {
				mergeRecent(&resp, a.recent)
			}
			for _, v := range a.pending {
				if v.turn == a.turn {
					resp.Approvals = append(resp.Approvals, v.approval)
				}
			}
			slices.SortFunc(resp.Approvals, func(a, b rpc.Approval) int { return strings.Compare(a.ID, b.ID) })
		}
	}
	c.mu.Unlock()
	if !info.Running && !archived && idle(t, last) {
		_, resp.CanSend = c.conversationGrant(ctx, t.Cwd)
	}
	// Bound the envelope after JSON escaping. Keep every visible message on
	// the page and shorten only unusually long bodies, with an explicit notice.
	if b, _ := json.Marshal(resp); len(b) > 1900<<10 {
		for n := range resp.Messages {
			m := &resp.Messages[n]
			m.Text = clipped(m.Text, 5500)
		}
	}
	return resp
}

func mergeRecent(resp *rpc.Response, recent []rpc.Message) {
	for _, m := range recent {
		found := false
		for n, old := range resp.Messages {
			if old.ID == m.ID {
				if old.Role == "action" && strings.HasSuffix(old.Text, "进行中") {
					resp.Messages[n] = m
				}
				found = true
				break
			}
		}
		if !found {
			resp.Messages = append(resp.Messages, m)
		}
	}
}

func idle(t thread, last turn) bool {
	if t.CanAcceptDirectInput != nil && !*t.CanAcceptDirectInput {
		return false
	}
	if t.Status.Type != "idle" && t.Status.Type != "notLoaded" {
		return false
	}
	switch last.Status {
	case "completed", "interrupted", "failed":
		return true
	default:
		return last == (turn{})
	}
}

// Only user input and public agent text are carried through verbatim. Tool
// arguments, stdout, reasoning, memory citations and protocol data stay local.
func (i item) message() (rpc.Message, bool) {
	m := rpc.Message{ID: i.ID}
	switch i.Type {
	case "userMessage":
		var parts []struct{ Type, Text, Name string }
		if json.Unmarshal(i.Content, &parts) != nil {
			return m, false
		}
		m.Role = "user"
		var lines []string
		for _, p := range parts {
			switch p.Type {
			case "text":
				lines = append(lines, attachmentSummary(p.Text))
			case "image", "localImage":
				lines = append(lines, "[图片]")
			case "audio", "localAudio":
				lines = append(lines, "[音频]")
			case "skill", "mention":
				lines = append(lines, p.Name)
			}
		}
		m.Text = strings.Join(lines, "\n")
	case "agentMessage":
		if i.Moderation != nil {
			d := i.Moderation.Display
			if d != nil && d.Mode != "show" || d == nil && i.Moderation.Moderated {
				return m, false
			}
		}
		m.Role = "assistant"
		if i.Phase == "commentary" {
			m.Role = "progress"
		}
		m.Text = i.Text
	case "plan":
		m.Role = "progress"
		m.Text = i.Text
	case "commandExecution", "fileChange", "webSearch", "mcpToolCall", "dynamicToolCall", "collabAgentToolCall", "imageGeneration":
		m.Role = "action"
		m.Text = map[string]string{"commandExecution": "执行命令", "fileChange": "修改文件", "webSearch": "搜索网页", "mcpToolCall": "调用工具", "dynamicToolCall": "调用工具", "collabAgentToolCall": "协作任务", "imageGeneration": "生成图片"}[i.Type]
		switch i.Status {
		case "inProgress":
			m.Text += " · 进行中"
		case "failed", "declined":
			m.Text += " · 未完成"
		case "completed":
			m.Text += " · 已完成"
		}
	default:
		return m, false
	}
	m.Text = clipped(m.Text, 128<<10)
	return m, m.ID != "" && strings.TrimSpace(m.Text) != ""
}
