package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"codexmobile/internal/endpoint"
	"codexmobile/internal/link"
	"codexmobile/internal/rpc"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func bridge(t *testing.T, run func(*websocket.Conn, link.Frame) error) string {
	t.Helper()
	finished := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mobile/api/connect" {
			finished <- errors.New("unexpected path")
			w.WriteHeader(400)
			return
		}
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			finished <- err
			return
		}
		defer ws.CloseNow()
		var hello link.Frame
		if err := wsjson.Read(r.Context(), ws, &hello); err != nil {
			finished <- err
			return
		}
		finished <- run(ws, hello)
	}))
	t.Cleanup(func() {
		server.Close()
		select {
		case err := <-finished:
			if err != nil {
				t.Errorf("bridge: %v", err)
			}
		case <-time.After(time.Second):
			t.Error("bridge timeout")
		}
	})
	return server.URL
}

func TestPair(t *testing.T) {
	for _, mode := range []string{"ok", "wrong-code", "unexpected-owner"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			r, w := io.Pipe()
			defer r.Close()
			defer w.Close()
			var log bytes.Buffer
			client := agent{path: filepath.Join(t.TempDir(), "pair.state"), state: testState(), console: console{bufio.NewScanner(r), &log}}
			client.Owner = 0
			client.Keys = endpoint.Keys{}
			checkCh := make(chan string, 1)
			client.Server = bridge(t, func(ws *websocket.Conn, hello link.Frame) error {
				if hello.Type != "pair" || !link.ID.MatchString(hello.ID) || !link.ID.MatchString(hello.Session) {
					return errors.New("invalid intro")
				}
				key, err := ecdh.P256().GenerateKey(rand.Reader)
				if err != nil {
					return err
				}
				keys, check, err := endpoint.Derive(key, hello.Public, hello.ID, 53)
				if err != nil {
					return err
				}
				checkCh <- check
				if err := send(ctx, ws, link.Frame{Type: "code", Code: "123456789012"}); err != nil {
					return err
				}
				claim := link.Frame{Type: "claim", Owner: 53, Public: base64.StdEncoding.EncodeToString(key.PublicKey().Bytes())}
				if err := send(ctx, ws, claim); err != nil {
					return err
				}
				var confirmation link.Frame
				read := make(chan error, 1)
				go func() { read <- wsjson.Read(ctx, ws, &confirmation) }()
				if err := ws.Ping(ctx); err != nil {
					return err
				}
				if mode == "wrong-code" {
					check = "00000x"
				}
				if _, err := io.WriteString(w, check+"\n"); err != nil {
					return err
				}
				err = <-read
				if mode == "wrong-code" {
					if err == nil {
						return errors.New("sent confirm after wrong code")
					}
					return nil
				}
				if err != nil {
					return err
				}
				if confirmation.Type != "confirm" || confirmation.Owner != 53 {
					return errors.New("invalid confirm")
				}
				saved, err := loadState(client.path)
				if err != nil || saved == nil || !bytes.Equal(saved.Keys.Up, keys.Up) || saved.Owner != 53 {
					return errors.New("state missing before confirmation")
				}
				if mode == "unexpected-owner" {
					return send(ctx, ws, link.Frame{Type: "ready", Owner: 55})
				}
				if err := send(ctx, ws, link.Frame{Type: "ready", Owner: 53}); err != nil {
					return err
				}
				return send(ctx, ws, link.Frame{Type: "revoked"})
			})
			ready, err := client.connect(ctx)
			if ready != (mode == "ok") {
				t.Errorf("unexpected online flag %t", ready)
			}
			expected := map[string]error{"wrong-code": errCode, "unexpected-owner": errIdentity, "ok": errRevoked}[mode]
			if !errors.Is(err, expected) {
				t.Errorf("got %v, want %v", err, expected)
			}
			if mode == "wrong-code" {
				if _, err := os.Stat(client.path); !os.IsNotExist(err) {
					t.Fatal("wrong code stored keys")
				}
			}
			select {
			case check := <-checkCh:
				line := "配对码 1234 5678 9012\n" + client.Server + "#code=123456789012\n"
				if !strings.Contains(log.String(), line) || strings.Contains(strings.ReplaceAll(log.String(), line, ""), check) || strings.Contains(log.String(), client.Secret) {
					t.Error("invalid or sensitive console output")
				}
			default:
				t.Error("no challenge")
			}
		})
	}
}

func TestRejectRedirect(t *testing.T) {
	var changed atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { changed.Store(true) }))
	defer target.Close()
	origin := httptest.NewServer(http.RedirectHandler(target.URL, 307))
	defer origin.Close()
	if _, err := dial(context.Background(), origin.URL); err == nil || changed.Load() {
		t.Fatal("followed a redirect")
	}
}

func TestRejectUnsupportedOrUntrustedInput(t *testing.T) {
	a := agent{state: testState(), handle: func(context.Context, rpc.Request) rpc.Response { t.Fatal("reached Codex"); return rpc.Response{} }}
	a.ReadOnly = true
	for _, req := range []string{
		`{"op":"upload","data":"YQ=="}`, `{"op":"cancelUpload"}`, `{"op":"send","attachment":"a"}`,
		`{"op":"create","text":"hello"}`, `{"op":"projects"}`, `{"op":"create","cwd":"/tmp","text":"hi"}`,
		`{"op":"send","text":"hello"}`, `{"op":"stop"}`, `{"op":"decide"}`, `{"op":"command"}`,
		`{"op":"read","cwd":"/"}`, `{"op":"read"}{}`, `{"op":"read"`, `null`,
	} {
		if res := a.dispatch(context.Background(), []byte(req)); res.Error == "" {
			t.Errorf("accepted %q", req)
		}
	}
}
