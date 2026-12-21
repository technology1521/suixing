// Package endpoint handles cryptography on the companion. The JS peer uses
// WebCrypto. P-256 ECDH, HKDF-SHA256 and AES-256-GCM use no third-party code.
package endpoint

import (
	"codexmobile/internal/link"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"time"
)

type Keys struct {
	Up   []byte
	Down []byte
}

func Derive(key *ecdh.PrivateKey, peer, id string, owner int64) (Keys, string, error) {
	pub, err := link.Public(peer)
	if err != nil {
		return Keys{}, "", err
	}
	shared, err := key.ECDH(pub)
	if err != nil {
		return Keys{}, "", err
	}
	// RFC 5869 with one 32-byte output block per purpose.
	extract := hmac.New(sha256.New, []byte(fmt.Sprintf("mobile-v1|%d|%s", owner, id)))
	extract.Write(shared)
	expand := func(info string) []byte {
		h := hmac.New(sha256.New, extract.Sum(nil))
		h.Write(append([]byte(info), 1))
		return h.Sum(nil)
	}
	code := binary.BigEndian.Uint32(expand("check")) % 1000000
	return Keys{Up: expand("up"), Down: expand("down")}, fmt.Sprintf("%06d", code), nil
}

func additional(f link.Frame) []byte {
	return []byte(fmt.Sprintf("v1|%s|%s|%s|%s|%d", f.Type, f.ID, f.Session, f.RID, f.At))
}
func newGCM(key []byte) (cipher.AEAD, error) {
	if len(key) != 32 {
		return nil, errors.New("invalid key")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
func seal(key []byte, f link.Frame, plain []byte) (link.Frame, error) {
	a, err := newGCM(key)
	if err != nil {
		return f, err
	}
	iv := make([]byte, a.NonceSize())
	if _, err = rand.Read(iv); err != nil {
		return f, err
	}
	f.Box = base64.StdEncoding.EncodeToString(a.Seal(iv, iv, plain, additional(f)))
	return f, nil
}
func openBox(key []byte, f link.Frame) ([]byte, error) {
	a, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	b, err := base64.StdEncoding.DecodeString(f.Box)
	n := a.NonceSize()
	if err != nil || len(b) < n+a.Overhead() {
		return nil, errors.New("bad data")
	}
	return a.Open(nil, b[:n], b[n:], additional(f))
}

// Only called by the single reader for this connection. A fresh session
// nonce on every reconnect prevents replay across process restarts.
type Window struct {
	ID      string
	Session string
	Keys    Keys
	seen    map[string]int64
}

func (w *Window) Receive(f link.Frame) ([]byte, bool) {
	now := time.Now().Unix()
	if f.Type != "request" || f.ID != w.ID || f.Session != w.Session || !link.ID.MatchString(f.RID) || f.At < now-90 || f.At > now+90 || len(f.Box) > link.MaxRequest {
		return nil, false
	}
	if w.seen == nil {
		w.seen = make(map[string]int64)
	}
	if _, ok := w.seen[f.RID]; ok {
		return nil, false
	}
	plain, err := openBox(w.Keys.Up, f)
	if err != nil {
		return nil, false
	}
	if len(w.seen) >= 4096 {
		for rid, at := range w.seen {
			if at < now-90 {
				delete(w.seen, rid)
			}
		}
		if len(w.seen) >= 4096 {
			return nil, false
		}
	}
	w.seen[f.RID] = f.At
	return plain, true
}

func (w *Window) Reply(req link.Frame, b []byte) (link.Frame, error) {
	return seal(w.Keys.Down, link.Frame{Type: "response", ID: w.ID, Session: w.Session, RID: req.RID, At: req.At}, b)
}
