package update

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func releaseFile(contents string) File {
	return File{int64(len(contents)), fmt.Sprintf("%x", sha256.Sum256([]byte(contents)))}
}

func TestSignedManifest(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	encode := func(v any) []byte {
		data, e := json.Marshal(v)
		if e != nil {
			t.Fatal(e)
		}
		return data
	}
	sign := func(m Manifest) envelope {
		p := encode(m)
		sum := sha256.Sum256(p)
		sig, e := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
		if e != nil {
			t.Fatal(e)
		}
		return envelope{p, sig}
	}
	files := map[string]File{Filename(): releaseFile("binary")}
	m := Manifest{"999.0.0", Build + 1, "新版本", files}
	signed := sign(m)
	valid, err := parse(encode(signed), pub)
	if err != nil || !valid.Newer() || valid.Notes != m.Notes {
		t.Fatal(valid, err)
	}
	if _, e := parse(encode(signed), publicKey); !errors.Is(e, errSignature) {
		t.Fatal("accepted test signer as production key", e)
	}
	signed.Payload[0] ^= 1
	if _, e := parse(encode(signed), pub); !errors.Is(e, errSignature) {
		t.Fatal("accepted altered payload", e)
	}
	for _, v := range []string{"0.9.0", Version, "1.5", "01.5.1", "2.1.1-beta"} {
		vtest := m
		vtest.Version = v
		if vtest.Newer() {
			t.Fatal("invalid upgrade", v)
		}
	}
	replay := m
	replay.Build = Build
	if replay.Newer() {
		t.Fatal("accepted recycled build")
	}
	delete(files, Filename())
	files["different_os"] = releaseFile("wrong OS")
	if _, err := parse(encode(sign(m)), pub); !errors.Is(err, errFormat) {
		t.Fatal("wrong platform", err)
	}
	for _, f := range []File{{-1, releaseFile("x").SHA256}, {maxDownload + 1, releaseFile("x").SHA256}, {5, "bad"}} {
		files[Filename()] = f
		if _, err := parse(encode(sign(m)), pub); !errors.Is(err, errFormat) {
			t.Fatal("bad metadata", err)
		}
	}
}

func TestReplace(t *testing.T) {
	for _, tc := range []struct {
		name, body                   string
		cancel, failStart, ok, linux bool
	}{
		{"modified", "xxx", false, false, false, false},
		{"truncated", "ne", false, false, false, false},
		{"oversized", "new!", false, false, false, false},
		{"cancelled", "new", true, false, false, false},
		{"rollback", "new", false, true, false, false},
		{"relaunch", "new", false, false, true, false},
		{"in-place", "new", false, false, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			exe := filepath.Join(dir, "随行.exe")
			if err := os.WriteFile(exe, []byte("old"), 0750); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			last := -1
			progress := func(n int) {
				if n <= last || n > 100 {
					t.Fatalf("unexpected progress %d", n)
				}
				last = n
				if tc.cancel {
					cancel()
				}
			}
			started := false
			restart := func(path, backup string) error {
				started = true
				data, _ := os.ReadFile(path)
				prev, _ := os.ReadFile(filepath.Join(dir, backup, filepath.Base(exe)))
				if string(data) != "new" || string(prev) != "old" || path != exe {
					t.Fatal("wrong staged executable")
				}
				if tc.failStart {
					return errors.New("failed to start")
				}
				return nil
			}
			if tc.linux {
				restart = nil
			}
			err := replace(ctx, exe, strings.NewReader(tc.body), releaseFile("new"), progress, restart)
			if (err == nil) != tc.ok || (last == 100) != tc.ok || started != (!tc.linux && (tc.failStart || tc.ok)) {
				t.Fatal(err, last, started)
			}
			data, _ := os.ReadFile(exe)
			want := "old"
			if tc.ok {
				want = "new"
			}
			entries, e := os.ReadDir(dir)
			if string(data) != want || e != nil || len(entries) != 1 {
				t.Fatal(string(data), entries, e)
			}
		})
	}
}

func TestCleanupConfined(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "app.exe")
	target := filepath.Join(dir, "other", "app.exe")
	if err := os.Mkdir(filepath.Dir(target), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"other", previousPrefix + "100/../other", previousPrefix + "301/../../other"} {
		CleanupPrevious(exe, name)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatal(err)
	}
	backup, err := os.MkdirTemp(dir, previousPrefix+"*")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(target, filepath.Join(backup, "app.exe")); err != nil {
		t.Fatal(err)
	}
	CleanupPrevious(exe, filepath.Base(backup))
	if _, err := os.Stat(backup); !os.IsNotExist(err) {
		t.Fatal("stale backup", err)
	}
}
