package main

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"time"
	"unicode/utf8"

	"codexmobile/internal/endpoint"
	"codexmobile/internal/link"
	"codexmobile/internal/rpc"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

var (
	errNetwork   = errors.New("连接中断")
	errExpired   = errors.New("配对码已过期或连接中断，请重新启动连接器获取新二维码")
	errUnclaimed = errors.New("没有收到手机配对请求")
	errRevoked   = errors.New("配对已失效，请用 -reset 重新配对")
	errIdentity  = errors.New("配对设备信息不匹配，已断开")
	errCode      = errors.New("核对码不匹配，已断开。请重新配对")
)

type agent struct {
	onReady func()
	*state
	path, local string
	console
	slots  chan struct{}
	handle func(context.Context, rpc.Request) rpc.Response
}

func dial(ctx context.Context, server string) (*websocket.Conn, error) {
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	conn, res, err := websocket.Dial(ctx, server+"/mobile/api/connect", &websocket.DialOptions{HTTPClient: client})
	if err != nil {
		if res != nil && res.StatusCode >= 300 && res.StatusCode < 400 {
			return nil, errors.New("中继返回跳转，请直接填写最终 HTTPS 地址")
		}
		return nil, errNetwork
	}
	conn.SetReadLimit(link.MaxRequest + 2048)
	return conn, nil
}

func send(ctx context.Context, ws *websocket.Conn, f link.Frame) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if wsjson.Write(ctx, ws, f) != nil {
		return errNetwork
	}
	return nil
}

// A single reader runs even while waiting for keyboard input. It also
// acknowledges the relay's WebSocket pings throughout the pairing process.
func receive(ctx context.Context, ws *websocket.Conn, frames chan<- link.Frame) {
	defer close(frames)
	for {
		var f link.Frame
		if wsjson.Read(ctx, ws, &f) != nil {
			return
		}
		select {
		case frames <- f:
		case <-ctx.Done():
			return
		}
	}
}

func next(ctx context.Context, frames <-chan link.Frame, max time.Duration) (link.Frame, error) {
	select {
	case f, ok := <-frames:
		if !ok {
			return link.Frame{}, errNetwork
		}
		if f.Type == "revoked" {
			return link.Frame{}, errRevoked
		}
		return f, nil
	case <-ctx.Done():
		return link.Frame{}, ctx.Err()
	case <-time.After(max):
		return link.Frame{}, errNetwork
	}
}

func (a *agent) pair(ctx context.Context, ws *websocket.Conn, frames <-chan link.Frame, session string) error {
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return errors.New("无法初始化配对密钥")
	}
	hello := link.Frame{Type: "pair", ID: a.ID, Name: a.Name, Secret: a.Secret, OS: runtime.GOOS,
		Session: session, Public: base64.StdEncoding.EncodeToString(key.PublicKey().Bytes())}
	if err = send(ctx, ws, hello); err != nil {
		return errExpired
	}
	ticket, err := next(ctx, frames, 15*time.Second)
	if err != nil || ticket.Type != "code" || !link.Code.MatchString(ticket.Code) {
		return errExpired
	}
	code := ticket.Code
	fmt.Fprintln(a.out, "请在 3 分钟内扫码。无法扫码时，在手机上手动粘贴完整连接串。")
	fmt.Fprintf(a.out, "配对码 %s %s %s\n", code[:4], code[4:8], code[8:])
	fmt.Fprintln(a.out, a.connectionString(code))
	printQR(a.out, a.connectionString(code))
	issued := time.Now()
	claim, err := next(ctx, frames, 3*time.Minute)
	if err != nil && ctx.Err() == nil && time.Since(issued) >= 170*time.Second {
		return errUnclaimed
	}
	if err != nil || claim.Type != "claim" || claim.Owner <= 0 {
		return errExpired
	}
	keys, check, err := endpoint.Derive(key, claim.Public, a.ID, claim.Owner)
	if err != nil {
		return errIdentity
	}
	fmt.Fprintln(a.out, "收到手机配对请求。")
	a.permissions(a.out)
	verify, stop := context.WithTimeout(ctx, 2*time.Minute)
	defer stop()
	typed, err := a.ask(verify, "请输入自己手机显示的 6 位核对码，按回车确认授权 > ", true)
	if err != nil {
		return err
	}
	if subtle.ConstantTimeCompare([]byte(typed), []byte(check)) != 1 {
		return errCode
	}
	select {
	case <-frames:
		return errExpired
	case <-ctx.Done():
		return ctx.Err()
	default:
	}
	s := *a.state
	s.Keys = keys
	s.Owner = claim.Owner
	if err = saveState(a.path, &s); err != nil {
		return err
	}
	a.state = &s
	return send(ctx, ws, link.Frame{Type: "confirm", Owner: s.Owner})
}

func (a *agent) run(ctx context.Context) error {
	delay := time.Second
	refreshes := 0
	for ctx.Err() == nil {
		ready, err := a.connect(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if errors.Is(err, errUnclaimed) && a.Owner == 0 {
			if refreshes >= 2 {
				return errExpired
			}
			refreshes++
			fmt.Fprintln(a.out, "上一张码已过期，正在生成新二维码。请扫最下方的新码。")
			continue
		}
		if !errors.Is(err, errNetwork) {
			return err
		}
		if a.Owner == 0 {
			if a.Direct {
				return errors.New("无法连接本机直连服务，请重新启动连接器")
			}
			return fmt.Errorf("无法连接随行中继 %s。请检查电脑网络，确认浏览器能打开该地址后重试", a.Server)
		}
		if ready {
			delay = time.Second
		}
		fmt.Fprintf(a.out, "连接中断，%d 秒后自动重连。\n", int(delay.Seconds()))
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
		}
		delay = min(30*time.Second, delay*2)
	}
	return nil
}

func (a *agent) connect(lifetime context.Context) (bool, error) {
	target := a.Server
	if a.Direct {
		if a.local == "" {
			return false, errDirect
		}
		target = a.local
	}
	ws, err := dial(lifetime, target)
	if err != nil {
		return false, err
	}
	defer ws.CloseNow()
	ctx, stop := context.WithCancel(lifetime)
	defer stop()
	frames := make(chan link.Frame, 1)
	go receive(ctx, ws, frames)
	session := link.Random(16)
	if a.Owner == 0 {
		err = a.pair(ctx, ws, frames, session)
	} else {
		err = send(ctx, ws, link.Frame{Type: "hello", ID: a.ID, Secret: a.Secret, Session: session})
	}
	if err != nil {
		return false, err
	}
	f, err := next(ctx, frames, 15*time.Second)
	if err != nil {
		return false, err
	}
	if f.Type != "ready" || f.Owner != a.Owner {
		return false, errIdentity
	}
	fmt.Fprintln(a.out, "已连接。请保留此窗口，关闭窗口或按 Ctrl+C 断开。")
	if a.onReady != nil {
		a.onReady()
		a.onReady = nil
	}
	window := &endpoint.Window{ID: a.ID, Session: session, Keys: a.Keys}
	go heartbeat(ctx, ws, stop)
	for {
		select {
		case <-ctx.Done():
			return true, errNetwork
		case req, ok := <-frames:
			if !ok {
				return true, errNetwork
			}
			if req.Type == "revoked" {
				return true, errRevoked
			}
			plain, ok := window.Receive(req)
			if !ok {
				continue
			}
			select {
			case a.slots <- struct{}{}:
				go func() {
					defer func() { <-a.slots }()
					// An accepted mutation may be in turn/start when Wi-Fi drops. Let
					// it complete on the same app-server; never retry a command here.
					result := a.dispatch(lifetime, plain)
					if ctx.Err() == nil && reply(ctx, ws, window, req, result) != nil {
						stop()
					}
				}()
			default:
				if reply(ctx, ws, window, req, rpc.Response{Error: "电脑忙，请稍后重试"}) != nil {
					return true, errNetwork
				}
			}
		}
	}
}

func heartbeat(ctx context.Context, ws *websocket.Conn, stop context.CancelFunc) {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			ping, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := ws.Ping(ping)
			cancel()
			if err != nil {
				stop()
				return
			}
		}
	}
}

func (a *agent) dispatch(ctx context.Context, b []byte) rpc.Response {
	var req rpc.Request
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if !utf8.Valid(b) || d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF {
		return rpc.Response{Error: "请求格式不正确，请刷新后重试"}
	}
	switch req.Op {
	case "list", "read":
	case "projects", "create", "send", "stop", "decide", "upload", "cancelUpload":
		if !a.followsCodex() && len(a.Projects) == 0 {
			return rpc.Response{Error: "电脑连接器已设为只读"}
		}
		if utf8.RuneCountInString(req.Text) > 4000 {
			return rpc.Response{Error: "每次最多发送 4000 个字符"}
		}
	default:
		return rpc.Response{Error: "不支持此操作，请刷新后重试"}
	}
	return a.handle(ctx, req)
}

func reply(ctx context.Context, ws *websocket.Conn, w *endpoint.Window, req link.Frame, res rpc.Response) error {
	b, err := json.Marshal(res)
	if err != nil || len(b) > 2<<20 {
		b, _ = json.Marshal(rpc.Response{Error: "会话内容过大，请在电脑上查看"})
	}
	frame, err := w.Reply(req, b)
	if err != nil {
		return err
	}
	return send(ctx, ws, frame)
}
