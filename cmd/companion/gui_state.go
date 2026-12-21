package main

import (
	"bytes"
	"io"
	"strings"
	"sync"
	"time"

	qrcode "github.com/skip2/go-qrcode"
)

type guiStage int

const (
	guiConnecting guiStage = iota
	guiScan
	guiVerify
	guiUpgrade
	guiOnline
	guiOffline
	guiRetry
)

// The console emits some prompts without a newline. Split at the prompt
// terminator, too, so the next state never depends on user input arriving.
type guiStream struct {
	mu   sync.Mutex
	buf  []byte
	emit func(string)
}

func (g *guiStream) Write(p []byte) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.buf = append(g.buf, p...)
	for len(g.buf) > 0 {
		end := bytes.IndexByte(g.buf, '\n') + 1
		if n := bytes.Index(g.buf, []byte(" > ")); n >= 0 && (end == 0 || n+3 < end) {
			end = n + 3
		}
		if end == 0 {
			if len(g.buf) > 65536 {
				g.buf = nil
				return 0, io.ErrShortBuffer
			}
			break
		}
		line := strings.TrimSpace(string(g.buf[:end]))
		g.buf = g.buf[end:]
		if line != "" {
			g.emit(line)
		}
	}
	if len(g.buf) == 0 {
		g.buf = nil
	}
	return len(p), nil
}

type guiStatus struct {
	stage                       guiStage
	device, site, access, issue string
	until                       time.Time
	qr                          [][]bool
	desktopAvailable, desktop   bool
}

func (s *guiStatus) accept(line string, now time.Time) {
	switch {
	case strings.HasPrefix(line, "设备 "):
		title, site, ok := strings.Cut(strings.TrimPrefix(line, "设备 "), " · ")
		if ok {
			s.device, s.site = title, site
		}
	case strings.HasPrefix(line, "https://") && strings.Contains(line, "#") &&
		(strings.Contains(line, "#code=") || strings.Contains(line, "&code=")):
		q, err := qrcode.New(pairingLink(line), qrcode.Medium)
		if err == nil {
			s.qr = q.Bitmap()
		}
		s.until = now.Add(3 * time.Minute)
		s.stage = guiScan
	case strings.HasPrefix(line, "上一张码已过期"), strings.HasPrefix(line, "收到手机配对请求"):
		s.stage = guiConnecting
		s.qr = nil
	case strings.HasPrefix(line, "已跟随 Codex"):
		s.access = "跟随 Codex 信任的项目"
	case strings.HasPrefix(line, "允许手机在以下项目"):
		s.access = "限定项目"
	case strings.HasPrefix(line, "当前为只读"):
		s.access = "仅查看会话"
	case strings.HasPrefix(line, "请输入自己手机显示的 6 位核对码"):
		s.qr = nil
		s.stage = guiVerify
		s.until = now.Add(2 * time.Minute)
	case strings.HasPrefix(line, "输入 1 并按回车开启"):
		s.stage = guiUpgrade
	case strings.HasPrefix(line, "已连接。"):
		s.stage = guiOnline
	case strings.HasPrefix(line, "需要桌面任务时输入 2"):
		s.desktopAvailable = true
	case strings.HasPrefix(line, "桌面任务已开启"):
		s.desktop = true
	case strings.HasPrefix(line, "连接中断"):
		s.stage = guiOffline
	}
}

func (s *guiStatus) stop(err error) {
	s.stage = guiRetry
	s.desktop = false
	s.desktopAvailable = false
	s.qr = nil
	s.issue = "请重新连接电脑。"
	if err != nil {
		s.issue = err.Error()
	}
}

func guiValidCode(code string) bool {
	if len(code) != 6 {
		return false
	}
	for _, c := range code {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}
