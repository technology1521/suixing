package endpoint

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"testing"
	"time"

	"codexmobile/internal/link"
)

func TestOnlyPairedPeerCanOpenOnce(t *testing.T) {
	phone, _ := ecdh.P256().GenerateKey(rand.Reader)
	device, _ := ecdh.P256().GenerateKey(rand.Reader)
	pub := func(k *ecdh.PrivateKey) string { return base64.StdEncoding.EncodeToString(k.PublicKey().Bytes()) }
	id, session := link.Random(16), link.Random(16)
	p, code, err := Derive(phone, pub(device), id, 2)
	if err != nil || len(code) != 6 {
		t.Fatal("derivation failed")
	}
	d, check, err := Derive(device, pub(phone), id, 2)
	if err != nil || code != check {
		t.Fatal("check mismatch")
	}
	w := Window{ID: id, Session: session, Keys: d}
	req, err := seal(p.Up, link.Frame{Type: "request", ID: id, Session: session, RID: link.Random(16), At: time.Now().Unix()}, []byte("hello"))
	if err != nil {
		t.Fatal(err)
	}
	other, _, _ := Derive(phone, pub(device), id, 3)
	if _, err := openBox(other.Up, req); err == nil {
		t.Fatal("wrong account accepted")
	}
	tampered := req
	tampered.RID = link.Random(16)
	if _, ok := w.Receive(tampered); ok {
		t.Fatal("altered header accepted")
	}
	if text, ok := w.Receive(req); !ok || string(text) != "hello" {
		t.Fatal("could not decrypt")
	}
	if _, ok := w.Receive(req); ok {
		t.Fatal("replay")
	}
	reply, err := w.Reply(req, []byte("reply"))
	if err != nil {
		t.Fatal(err)
	}
	if b, err := openBox(p.Down, reply); err != nil || string(b) != "reply" {
		t.Fatal("bad reply")
	}
	if _, err := openBox(p.Up, reply); err == nil {
		t.Fatal("direction key reused")
	}
	next := Window{ID: id, Session: link.Random(16), Keys: d}
	if _, ok := next.Receive(req); ok {
		t.Fatal("replay after reconnect")
	}
	req.At -= 300
	req.RID = link.Random(16)
	expired, _ := seal(p.Up, req, []byte("hello"))
	if _, ok := w.Receive(expired); ok {
		t.Fatal("stale message accepted")
	}
}
