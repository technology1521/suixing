// Package link contains only the public routing envelope shared by the
// desktop and the relay. The relay never receives the conversation key.
package link

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"math/big"
	"regexp"
)

type Frame struct {
	Type    string `json:"type"`
	ID      string `json:"id,omitempty"`
	Name    string `json:"name,omitempty"`
	OS      string `json:"os,omitempty"`
	Code    string `json:"code,omitempty"`
	Owner   int64  `json:"owner,omitempty"`
	Public  string `json:"public,omitempty"`
	Secret  string `json:"secret,omitempty"`
	Session string `json:"session,omitempty"`
	RID     string `json:"rid,omitempty"`
	At      int64  `json:"at,omitempty"`
	Box     string `json:"box,omitempty"`
}

const MaxRequest = 64 << 10
const MaxResponse = 3 << 20

var ID = regexp.MustCompile("^[a-f0-9]{32}$")
var Code = regexp.MustCompile("^[0-9]{12}$")

func Random(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func NewCode() string {
	n, err := rand.Int(rand.Reader, big.NewInt(1000000000000))
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf("%012d", n.Int64())
}

func Public(s string) (*ecdh.PublicKey, error) {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, err
	}
	return ecdh.P256().NewPublicKey(b)
}
