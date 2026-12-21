package relay

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"codexmobile/internal/link"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func TestIndependentRouting(t *testing.T) {
	first, second := "sx2_"+link.Random(32), "sx2_"+link.Random(32)
	identity, valid := identify("Bearer " + first)
	if !valid {
		t.Fatal("test token rejected")
	}
	site := "https://mobile.test"
	store := filepath.Join(t.TempDir(), "devices.json")
	start := func() *httptest.Server {
		srv, err := New(Options{Site: site, Store: store})
		if err != nil {
			t.Fatal(err)
		}
		s := httptest.NewServer(srv)
		t.Cleanup(s.Close)
		return s
	}
	s := start()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	post := func(who, method string, f link.Frame) (int, string) {
		data, _ := json.Marshal(f)
		r, _ := http.NewRequestWithContext(ctx, "POST", s.URL+"/mobile/api/"+method, strings.NewReader(string(data)))
		r.Header.Set("Origin", site)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+who)
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			return 0, err.Error()
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	must := func(who, op string, f link.Frame, expect int) string {
		t.Helper()
		code, b := post(who, op, f)
		if code != expect {
			t.Fatalf("%s %s returned %d expected %d", who, op, code, expect)
		}
		return b
	}
	dial := func(f link.Frame) *websocket.Conn {
		c, _, err := websocket.Dial(ctx, s.URL+"/mobile/api/connect", nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.CloseNow() })
		if err := wsjson.Write(ctx, c, f); err != nil {
			t.Fatal(err)
		}
		return c
	}
	read := func(c *websocket.Conn, kind string) link.Frame {
		t.Helper()
		var got link.Frame
		if err := wsjson.Read(ctx, c, &got); err != nil || got.Type != kind {
			t.Fatalf("want %s: %s %v", kind, got.Type, err)
		}
		return got
	}
	key, _ := ecdh.P256().GenerateKey(rand.Reader)
	pub := base64.StdEncoding.EncodeToString(key.PublicKey().Bytes())
	hello := link.Frame{Type: "pair", Secret: link.Random(32), ID: link.Random(16), OS: "linux", Name: "测试机", Public: pub, Session: link.Random(16)}
	c := dial(hello)
	code := read(c, "code").Code
	claim := link.Frame{Public: pub, Code: code}
	must("unknown", "claim", claim, 401)
	must("disabled", "devices", link.Frame{}, 401)
	must(first, "claim", claim, 200)
	must(second, "claim", claim, 404)
	if read(c, "claim").Owner != identity.label {
		t.Fatal("wrong phone")
	}
	if strings.Contains(must(first, "devices", link.Frame{}, 200), hello.ID) {
		t.Fatal("associated without confirmation")
	}
	if err := wsjson.Write(ctx, c, link.Frame{Type: "confirm", Owner: identity.label}); err != nil {
		t.Fatal(err)
	}
	read(c, "ready")
	if strings.Contains(must(second, "devices", link.Frame{}, 200), hello.ID) {
		t.Fatal("device enumerated by other user")
	}
	if !strings.Contains(must(first, "devices", link.Frame{}, 200), hello.ID) {
		t.Fatal("device missing")
	}
	req := link.Frame{Type: "request", ID: hello.ID, Session: hello.Session, RID: link.Random(16), Box: strings.Repeat("a", 100)}
	must(second, "call", req, 404)
	must(second, "forget", req, 404)
	result := make(chan string, 1)
	go func() { code, b := post(first, "call", req); result <- fmt.Sprint(code) + b }()
	forwarded := read(c, "request")
	if forwarded.Box != req.Box || forwarded.RID != req.RID {
		t.Fatal("wrong envelope")
	}
	forwarded.Type = "response"
	forwarded.Box = "response ciphertext"
	if err := wsjson.Write(ctx, c, forwarded); err != nil {
		t.Fatal(err)
	}
	if v := <-result; !strings.HasPrefix(v, "200") || !strings.Contains(v, forwarded.Box) {
		t.Fatal("response lost")
	}
	b, err := os.ReadFile(store)
	if err != nil || strings.Contains(string(b), first) || strings.Contains(string(b), hello.Secret) || strings.Contains(string(b), pub) || strings.Contains(string(b), forwarded.Box) {
		t.Fatal("unexpected persistence")
	}
	c.CloseNow()
	s = start()
	hello.Type = "hello"
	hello.Session = link.Random(16)
	wrong := hello
	wrong.Secret = link.Random(32)
	read(dial(wrong), "revoked")
	c = dial(hello)
	read(c, "ready")
	must(first, "call", req, 409)
	must(first, "forget", req, 200)
	read(c, "revoked")
	read(dial(hello), "revoked")
}
