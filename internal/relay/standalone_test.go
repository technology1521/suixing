package relay

import (
	"bytes"
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"codexmobile/internal/link"
)

func TestPhoneIsolationAndLocalPolicy(t *testing.T) {
	token := "sx2_" + link.Random(32)
	p, ok := identify("Bearer " + token)
	numeric, _ := strconv.ParseInt(tokenHash(token)[:13], 16, 64)
	if !ok || p.label != numeric+1 || p.hash != tokenHash(token) {
		t.Fatal("cross-platform identity mismatch")
	}
	id := link.Random(16)
	h, err := newHub(filepath.Join(t.TempDir(), "devices.json"))
	if err != nil {
		t.Fatal(err)
	}
	// The short numeric label is never sufficient to query or remove devices.
	h.registry.devices[id] = device{ID: id, Owner: p.label, Phone: p.hash, OS: "linux", Name: "test", Hash: tokenHash(link.Random(32))}
	collision := phone{label: p.label, hash: tokenHash("different")}
	if len(h.list(collision)) != 0 || h.forget(context.Background(), collision, id) != 404 {
		t.Fatal("label collision changed ownership")
	}
	if len(h.list(p)) != 1 {
		t.Fatal("missing confirmed connection")
	}
	h.localID = link.Random(16)
	if len(h.list(p)) != 0 || h.forget(context.Background(), p, id) != 404 {
		t.Fatal("crossed direct profile")
	}
	if _, err := New(Options{Site: "http://192.168.1.1", Store: "state"}); err == nil {
		t.Fatal("insecure transport")
	}
	store := filepath.Join(t.TempDir(), "legacy.json")
	if err := os.WriteFile(store, []byte("{\"old\":{\"owner\":1}}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadRegistry(store); err == nil {
		t.Fatal("read an incompatible registration")
	}
}

func TestStandaloneAPI(t *testing.T) {
	const site = "https://relay.test"
	h, err := New(Options{Site: site, Store: filepath.Join(t.TempDir(), "s.json"), LocalID: link.Random(16)})
	if err != nil {
		t.Fatal(err)
	}
	request := func(target, source, origin, token, body string) int {
		r := httptest.NewRequest("POST", "/mobile/api/"+target, bytes.NewBufferString(body))
		r.RemoteAddr = source
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("unexpected caching")
		}
		return w.Code
	}
	token := "sx2_" + link.Random(32)
	source := "192.168.1.2:1000"
	for _, w := range []struct {
		method, origin, who, body string
		code                      int
	}{
		{"devices", site, token, "{}", 200},
		{"devices", "https://other.test", token, "{}", 403},
		{"devices", site, "sx1_" + link.Random(32), "{}", 401},
		{"devices", site, "", "{}", 401},
		{"devices", site, token, "{\"owner\":1}", 400},
		{"devices", site, token, "{} {}", 400},
		{"devices", site, token, strings.Repeat(" ", 1300) + "{}", 400},
		{"account", site, token, "{}", 404},
		{"native/start", site, token, "{}", 404},
		{"devices?token=ignored", site, token, "{}", 400},
	} {
		if got := request(w.method, source, w.origin, w.who, w.body); got != w.code {
			t.Errorf("%s got %d, want %d", w.method, got, w.code)
		}
	}
	for i := 0; i < 30; i++ {
		if request("claim", source, site, "sx2_"+link.Random(32), "{}") != 400 {
			t.Fatal("rate budget too short")
		}
	}
	if request("claim", source, site, "sx2_"+link.Random(32), "{}") != 429 {
		t.Fatal("unlimited attempts from one network")
	}
	if request("claim", "192.168.1.3:1000", site, token, "{}") != 400 {
		t.Fatal("blocked unrelated network")
	}
	for _, url := range []string{"/mobile/api/connect", "/", "/mobile/downloads/Suixing.apk"} {
		r := httptest.NewRequest("GET", url, nil)
		r.RemoteAddr = source
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 403 && w.Code != 404 {
			t.Fatal("unexpected local route", url, w.Code)
		}
	}
}
