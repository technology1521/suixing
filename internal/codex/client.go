// Package codex connects a paired phone to the current user's Codex app-server.
// It exposes only the operations in rpc.Request, never raw JSON-RPC.
package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"codexmobile/internal/rpc"
)

const (
	offline = "无法连接电脑上的 Codex，请检查安装或重启连接器"
	timeout = "电脑上的 Codex 未及时响应，请刷新会话确认进度"
	refused = "Codex 未能处理请求，请检查电脑上的会话和 Codex 版本"
	invalid = "请求无效，请刷新后重试"
	busy    = "会话正在运行，请稍后再发送"
)

var errOffline = errors.New(offline)

type object = map[string]any

// Client owns one transport and only the turns it started there.
type Client struct {
	sharedHome     string // set only for a verified local daemon
	ctx            context.Context
	cancel         context.CancelFunc
	done           chan struct{}
	sendQ          chan []byte
	projects       []project
	follow         bool
	desktopEnabled atomic.Bool // local, process-only opt-in
	uploads        uploadStore
	attachments    attachmentCache

	mu        sync.Mutex
	nextID    uint64
	pending   map[string]chan packet
	active    map[string]*run
	chatTurns map[string]string // most recent phone turns limited to chat
}
type packet struct {
	ID                    json.RawMessage
	Method                string
	Params, Result, Error json.RawMessage
}

// Prefer the local desktop daemon when available, otherwise use private stdio.
func New(ctx context.Context, roots []string, follow bool) (*Client, error) {
	if follow && len(roots) != 0 {
		return nil, errors.New(invalid)
	}
	projects, err := checkRoots(roots)
	if err != nil {
		return nil, err
	}
	if c := desktopConnection(ctx, projects, follow); c != nil {
		return c, nil
	}
	path, args, err := binary()
	if err != nil {
		return nil, errOffline
	}
	lifetime, cancel := context.WithCancel(ctx)
	args = append(args, "app-server", "--listen", "stdio://",
		"-c", "sandbox_mode=\"workspace-write\"",
		"-c", "approval_policy=\"on-request\"",
		"-c", "approvals_reviewer=\"user\"",
		"-c", "sandbox_workspace_write.network_access=false",
		"-c", "sandbox_workspace_write.writable_roots=[]",
		"-c", "sandbox_workspace_write.exclude_tmpdir_env_var=true",
		"-c", "sandbox_workspace_write.exclude_slash_tmp=true")
	cmd := exec.CommandContext(lifetime, path, args...)
	configureChild(cmd)
	in, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, errOffline
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		in.Close()
		return nil, errOffline
	}
	// The npm launcher may have spawned another process with inherited pipes.
	// Closing stdin gives both the launcher and the native binary an EOF.
	cmd.Cancel = in.Close
	cmd.WaitDelay = 3 * time.Second
	if cmd.Start() != nil {
		cancel()
		in.Close()
		out.Close()
		return nil, errOffline
	}
	c := newClient(lifetime, cancel, projects)
	c.follow = follow
	go func() {
		defer close(c.done)
		c.pump(in, out)
		cmd.Wait()
	}()
	if err := c.initialize(); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

func binary() (string, []string, error) {
	path, err := exec.LookPath("codex")
	if err != nil {
		return "", nil, err
	}
	if runtime.GOOS == "windows" && !strings.EqualFold(filepath.Ext(path), ".exe") {
		// Run npm's JS entry point directly. Never interpret a .cmd using a shell.
		script := filepath.Join(filepath.Dir(path), "node_modules", "@openai", "codex", "bin", "codex.js")
		if info, err := os.Stat(script); err != nil || !info.Mode().IsRegular() {
			return "", nil, errOffline
		}
		node, err := exec.LookPath("node.exe")
		return node, []string{script}, err
	}
	return path, nil, nil
}

func newClient(ctx context.Context, cancel context.CancelFunc, projects []project) *Client {
	return &Client{ctx: ctx, cancel: cancel, done: make(chan struct{}), sendQ: make(chan []byte, 32), projects: projects,
		pending: make(map[string]chan packet), active: make(map[string]*run), chatTurns: make(map[string]string)}
}

func (c *Client) initialize() error {
	limit := 20 * time.Second
	if c.sharedHome != "" {
		limit = 4 * time.Second
	}
	ctx, cancel := context.WithTimeout(c.ctx, limit)
	defer cancel()
	var hello struct{ CodexHome string }
	if err := c.call(ctx, "initialize", object{
		"clientInfo": object{"name": "codex_mobile", "title": "Codex Mobile", "version": "1.0"},
		// Both resume and start need runtimeWorkspaceRoots. Without it Codex
		// restores additional roots saved by other clients on the thread.
		"capabilities": object{"experimentalApi": true, "optOutNotificationMethods": []string{
			"item/reasoning/textDelta", "item/reasoning/summaryTextDelta", "item/reasoning/summaryPartAdded",
			"item/commandExecution/outputDelta", "item/fileChange/outputDelta", "item/agentMessage/delta",
		}},
	}, &hello); err != nil {
		return err
	}
	if c.sharedHome != "" && directory(hello.CodexHome) != c.sharedHome {
		return errOffline
	}
	return c.write(ctx, object{"method": "initialized"})
}

func (c *Client) Close() {
	c.cancel()
	c.uploads.close()
	<-c.done
	c.attachments.close()
}

func (c *Client) pump(in io.WriteCloser, out io.ReadCloser) {
	defer c.cancel()
	closePipes := context.AfterFunc(c.ctx, func() { in.Close(); out.Close() })
	defer func() {
		if closePipes() {
			in.Close()
			out.Close()
		}
	}()
	go func() {
		for {
			select {
			case <-c.ctx.Done():
				return
			case b := <-c.sendQ:
				if _, err := in.Write(b); err != nil {
					c.cancel()
					return
				}
			}
		}
	}()
	scan := bufio.NewScanner(out)
	scan.Buffer(make([]byte, 64<<10), 64<<20)
	for scan.Scan() {
		c.receive(scan.Bytes())
	}
}

func (c *Client) receive(data []byte) {
	var p packet
	if json.Unmarshal(data, &p) != nil {
		return
	}
	if p.Method != "" {
		if len(p.ID) > 0 {
			c.request(p)
		} else {
			c.notify(p)
		}
		return
	}
	c.mu.Lock()
	ch := c.pending[string(p.ID)]
	delete(c.pending, string(p.ID))
	c.mu.Unlock()
	if ch != nil {
		ch <- p
	}
}

func (c *Client) write(ctx context.Context, v object) error {
	b, err := json.Marshal(v)
	if err != nil {
		return errors.New(invalid)
	}
	if c.ctx.Err() != nil {
		return errOffline
	}
	if ctx.Err() != nil {
		return errors.New(timeout)
	}
	select {
	case c.sendQ <- append(b, '\n'):
		return nil
	case <-ctx.Done():
		return errors.New(timeout)
	case <-c.ctx.Done():
		return errOffline
	}
}

func (c *Client) call(ctx context.Context, method string, params object, result any) error {
	ch := make(chan packet, 1)
	c.mu.Lock()
	c.nextID++
	id := c.nextID
	key := strconv.FormatUint(id, 10)
	c.pending[key] = ch
	c.mu.Unlock()
	defer func() { c.mu.Lock(); delete(c.pending, key); c.mu.Unlock() }()
	if err := c.write(ctx, object{"method": method, "params": params, "id": id}); err != nil {
		return err
	}
	select {
	case p := <-ch:
		if len(p.Error) > 0 && string(p.Error) != "null" || len(p.Result) == 0 {
			if method == "thread/resume" {
				var fault struct{ Message string }
				_ = json.Unmarshal(p.Error, &fault)
				if strings.Contains(strings.ToLower(fault.Message), "active writer") {
					return errors.New("另一个 Codex 进程仍占用这条会话，消息未发送。请等任务结束并退出那个窗口后重试")
				}
				return errors.New("电脑上的 Codex 没能恢复原会话，请检查项目是否还在并更新 Codex CLI")
			}
			return errors.New(refused)
		}
		if result != nil && json.Unmarshal(p.Result, result) != nil {
			return errors.New(refused)
		}
		return nil
	case <-ctx.Done():
		return errors.New(timeout)
	case <-c.ctx.Done():
		return errOffline
	}
}

func failed(msg string) rpc.Response { return rpc.Response{Error: msg} }

// Handle accepts fixed operations only. Phone-supplied strings never become
// method names, executable arguments, config, or filesystem paths.
func (c *Client) Handle(ctx context.Context, r rpc.Request) rpc.Response {
	if c.ctx.Err() != nil {
		return failed(offline)
	}
	if r.Op == "upload" || r.Op == "cancelUpload" {
		if !c.follow && len(c.projects) == 0 {
			return failed(readOnly)
		}
		return c.uploads.receive(r)
	}
	if r.Upload != "" || r.Data != "" || r.Name != "" || r.SHA256 != "" || r.Offset != 0 || r.Size != 0 || r.Attachment != "" && r.Op != "create" && r.Op != "send" {
		return failed(invalid)
	}
	withoutThread := r.Op == "list" || r.Op == "projects" || r.Op == "create"
	if len(r.Cursor) > 4096 || len(r.Search) > 512 || len(r.Text) > 64<<10 ||
		len(r.Thread) > 128 || withoutThread != (r.Thread == "") ||
		(r.Project != "" && (r.Op != "create" || len(r.Project) != 64)) {
		return failed(invalid)
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	var file *upload
	if r.Attachment != "" {
		if !c.follow && len(c.projects) == 0 || r.Archived {
			return failed(readOnly)
		}
		file = c.uploads.take(r.Attachment)
		if file == nil {
			return failed("附件尚未传完或已过期，请重新选择文件")
		}
		if strings.TrimSpace(r.Text) == "" {
			r.Text = "请查看附件。"
		}
	}
	switch r.Op {
	case "list":
		return c.list(ctx, r)
	case "projects", "create":
		if !c.follow && len(c.projects) == 0 {
			return failed(readOnly)
		}
		if r.Archived || r.Cursor != "" || r.Search != "" || r.Turn != "" || r.Approval != "" || r.Allow {
			return failed(invalid)
		}
		if r.Op == "projects" {
			choices, err := c.projectChoices(ctx)
			if err != nil {
				return failed(err.Error())
			}
			return rpc.Response{Projects: choices}
		}
		return c.create(ctx, r, file)
	case "read":
		return c.read(ctx, r)
	case "send":
		return c.start(ctx, r, file)
	case "stop":
		return c.stop(ctx, r)
	case "decide":
		return c.decide(ctx, r)
	default:
		return failed(invalid)
	}
}
