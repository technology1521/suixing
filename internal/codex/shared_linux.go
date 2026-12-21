package codex

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/coder/websocket"
)

// Use the official local daemon of this account only. Its control socket may
// be a symlink for long paths. Check the actual peer before sending any data.
func desktopConnection(ctx context.Context, projects []project, follow bool) *Client {
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		user, err := os.UserHomeDir()
		if err != nil {
			return nil
		}
		home = filepath.Join(user, ".codex")
	}
	home = directory(home)
	if home == "" {
		return nil
	}
	socket := filepath.Join(home, "app-server-control", "app-server-control.sock")
	st, err := os.Stat(socket)
	if err != nil || st.Mode()&os.ModeSocket == 0 || st.Mode().Perm()&0077 != 0 {
		return nil
	}
	uid := uint32(os.Geteuid())
	if st.Sys().(*syscall.Stat_t).Uid != uid {
		return nil
	}
	httpClient := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{DialContext: func(dialCtx context.Context, _, _ string) (net.Conn, error) {
			conn, err := new(net.Dialer).DialContext(dialCtx, "unix", socket)
			if err != nil {
				return nil, err
			}
			raw, err := conn.(*net.UnixConn).SyscallConn()
			var peer *syscall.Ucred
			if err == nil {
				err = raw.Control(func(fd uintptr) {
					peer, _ = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
				})
			}
			if err != nil || peer == nil || peer.Uid != uid {
				conn.Close()
				return nil, errOffline
			}
			return conn, nil
		}},
	}
	dial, stop := context.WithTimeout(ctx, 3*time.Second)
	defer stop()
	ws, _, err := websocket.Dial(dial, "ws://localhost/", &websocket.DialOptions{HTTPClient: httpClient})
	if err != nil {
		return nil
	}
	ws.SetReadLimit(64 << 20)
	lifetime, cancel := context.WithCancel(ctx)
	c := newClient(lifetime, cancel, projects)
	c.follow, c.sharedHome = follow, home
	go func() {
		defer close(c.done)
		defer ws.CloseNow()
		defer cancel()
		go func() {
			for {
				select {
				case <-lifetime.Done():
					return
				case data := <-c.sendQ:
					if ws.Write(lifetime, websocket.MessageText, data) != nil {
						cancel()
						return
					}
				}
			}
		}()
		for {
			kind, data, err := ws.Read(lifetime)
			if err != nil || kind != websocket.MessageText {
				return
			}
			c.receive(data)
		}
	}()
	if c.initialize() != nil {
		c.Close()
		return nil
	}
	return c
}
