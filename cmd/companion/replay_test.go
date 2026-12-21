package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync/atomic"
	"testing"
	"time"

	"codexmobile/internal/link"
	"codexmobile/internal/rpc"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// Act as a paired phone. Authentication must cover the connection, request
// id, timestamp and direction, even when all traffic goes through one relay.
func phoneAAD(f link.Frame) []byte {
	return []byte(fmt.Sprintf("v1|%s|%s|%s|%s|%d", f.Type, f.ID, f.Session, f.RID, f.At))
}

func phoneGCM(key []byte) cipher.AEAD {
	block, err := aes.NewCipher(key)
	if err != nil {
		panic(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		panic(err)
	}
	return gcm
}

func phoneRequest(s *state, session string) link.Frame {
	gcm := phoneGCM(s.Keys.Up)
	nonce := make([]byte, gcm.NonceSize())
	rand.Read(nonce)
	f := link.Frame{Type: "request", ID: s.ID, Session: session, RID: link.Random(16), At: time.Now().Unix()}
	body := []byte(`{"op":"send","thread":"abc","text":"continue"}`)
	f.Box = base64.StdEncoding.EncodeToString(gcm.Seal(nonce, nonce, body, phoneAAD(f)))
	return f
}

func readReply(ctx context.Context, ws *websocket.Conn, s *state, req link.Frame) error {
	var frame link.Frame
	if err := wsjson.Read(ctx, ws, &frame); err != nil {
		return err
	}
	if frame.RID != req.RID || frame.Session != req.Session || frame.Type != "response" || frame.ID != s.ID {
		return errors.New("wrong response frame")
	}
	b, err := base64.StdEncoding.DecodeString(frame.Box)
	if err != nil {
		return err
	}
	gcm := phoneGCM(s.Keys.Down)
	n := gcm.NonceSize()
	if len(b) < n {
		return errors.New("missing nonce")
	}
	plain, err := gcm.Open(nil, b[:n], b[n:], phoneAAD(frame))
	if err != nil {
		return err
	}
	var resp rpc.Response
	if json.Unmarshal(plain, &resp) != nil || resp.Turn != "abc" {
		return errors.New("unexpected response")
	}
	return nil
}

func TestReconnectAndReplay(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	s := testState()
	s.Projects = []string{t.TempDir()}
	var calls atomic.Int32
	client := agent{state: s, console: console{out: io.Discard}, slots: make(chan struct{}, 8),
		handle: func(ctx context.Context, r rpc.Request) rpc.Response {
			calls.Add(1)
			return rpc.Response{Turn: r.Thread}
		}}
	previous := make(chan link.Frame, 1)
	for round := 0; round < 2; round++ {
		s.Server = bridge(t, func(ws *websocket.Conn, hello link.Frame) error {
			if hello.Type != "hello" || hello.ID != s.ID || hello.Secret != s.Secret || hello.Public != "" || !link.ID.MatchString(hello.Session) {
				return errors.New("incorrect reconnection handshake")
			}
			if err := send(ctx, ws, link.Frame{Type: "ready", Owner: s.Owner}); err != nil {
				return err
			}
			req := phoneRequest(s, hello.Session)
			if round == 0 {
				previous <- req
			} else {
				replay := <-previous
				if replay.Session == req.Session {
					return errors.New("session id reused")
				}
				if err := send(ctx, ws, replay); err != nil {
					return err
				}
				replay.Session = req.Session
				if err := send(ctx, ws, replay); err != nil {
					return err
				}
			}
			// Authentication failure must not consume the real request's RID.
			bad := req
			bad.At--
			if err := send(ctx, ws, bad); err != nil {
				return err
			}
			if err := send(ctx, ws, req); err != nil {
				return err
			}
			if err := readReply(ctx, ws, s, req); err != nil {
				return err
			}
			if err := send(ctx, ws, req); err != nil {
				return err
			}
			fresh := phoneRequest(s, hello.Session)
			if err := send(ctx, ws, fresh); err != nil {
				return err
			}
			if err := readReply(ctx, ws, s, fresh); err != nil {
				return err
			}
			if round == 1 {
				return send(ctx, ws, link.Frame{Type: "revoked"})
			}
			return nil
		})
		ready, err := client.connect(ctx)
		if !ready || round == 0 && !errors.Is(err, errNetwork) || round == 1 && !errors.Is(err, errRevoked) {
			t.Fatalf("round %d returned %v, %v", round, ready, err)
		}
	}
	if calls.Load() != 4 {
		t.Fatalf("executed %d requests instead of 4", calls.Load())
	}
}
