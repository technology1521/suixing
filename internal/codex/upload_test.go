package codex

import (
	"archive/zip"
	"bytes"
	"codexmobile/internal/rpc"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUploadValidityAndLifetime(t *testing.T) {
	var s uploadStore
	defer s.close()
	blob := bytes.Repeat([]byte("file-data-"), 4500)
	id := strings.Repeat("1", 32)
	req := rpc.Request{Op: "upload", Upload: id, Name: "file.txt", Size: len(blob), SHA256: fmt.Sprintf("%x", sha256.Sum256(blob)), Data: base64.StdEncoding.EncodeToString(blob[:maxChunk])}
	for _, name := range []string{"../unsafe", "..", "data:stream", "folder\\file", ".", "a\nb", "", strings.Repeat("中", 61)} {
		bad := req
		bad.Name = name
		if s.receive(bad).Error == "" {
			t.Fatal("accepted invalid file name")
		}
	}
	for _, change := range []func(*rpc.Request){
		func(r *rpc.Request) { r.Size = maxAttachment + 1 }, func(r *rpc.Request) { r.Offset = 10 },
		func(r *rpc.Request) { r.Size = 5 }, func(r *rpc.Request) { r.Data = "invalid!" },
		func(r *rpc.Request) { r.Upload = "bad" }, func(r *rpc.Request) { r.SHA256 = "bad" },
	} {
		bad := req
		change(&bad)
		if s.receive(bad).Error == "" {
			t.Fatal("accepted invalid chunk")
		}
	}
	if s.receive(req).Received != maxChunk || s.take(id) != nil || s.receive(req).Error == "" {
		t.Fatal("partial or duplicate accepted")
	}
	next := req
	next.Offset = maxChunk
	next.Data = base64.StdEncoding.EncodeToString(blob[maxChunk:])
	changed := next
	changed.Name = "different.txt"
	if s.receive(changed).Error == "" {
		t.Fatal("mixed files")
	}
	if s.receive(next).Received != len(blob) {
		t.Fatal("missing chunk")
	}
	if f := s.take(id); f == nil || !bytes.Equal(f.data, blob) || s.take(id) != nil {
		t.Fatal("single-use attachment failed")
	}
	s.receive(req)
	next.Data = base64.StdEncoding.EncodeToString(make([]byte, len(blob)-maxChunk))
	if s.receive(next).Error == "" || s.take(id) != nil {
		t.Fatal("bad digest accepted")
	}
	s.receive(req)
	s.receive(rpc.Request{Op: "cancelUpload", Upload: id})
	if len(s.files) != 0 {
		t.Fatal("cancel did not remove file")
	}
	s.receive(req)
	s.files[id].last = time.Now().Add(-2 * uploadIdle)
	s.timer.Stop()
	s.expire()
	if len(s.files) != 0 {
		t.Fatal("expired upload retained")
	}
	c := setup(t, false)
	if c.client.Handle(context.Background(), req).Error != readOnly {
		t.Fatal("read-only upload permitted")
	}
}

func TestCacheAndTextBoundaries(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("LocalAppData", t.TempDir())
	var c attachmentCache
	defer c.close()
	blob := []byte{0, 1, 2, 3}
	f := &upload{name: "private.pdf", size: len(blob), data: blob}
	if _, err := c.input(f, "summary", true); err == nil || len(c.files) > 0 {
		t.Fatal("binary attached to chat-only mode")
	}
	info, err := c.input(f, "summary", false)
	if err != nil || len(c.files) != 1 {
		t.Fatalf("missing attachment: %v", err)
	}
	saved := c.files[0]
	if filepath.Base(saved) == f.name || !strings.Contains(info[0]["text"].(string), f.name) {
		t.Fatal("incorrect display name")
	}
	if data, err := os.ReadFile(saved); err != nil || !bytes.Equal(data, blob) {
		t.Fatal("wrong contents")
	}
	if strings.Contains(attachmentSummary(info[0]["text"].(string)), filepath.Base(saved)) {
		t.Fatal("leaked temporary path in UI")
	}
	c.close()
	if _, err = os.Stat(saved); !os.IsNotExist(err) {
		t.Fatal("temporary file retained")
	}
	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)
	w, err := writer.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("<document><p><t>中文 &amp; Codex</t></p></document>"))
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	word := &upload{name: "example.docx", data: buf.Bytes()}
	if word.text() != "中文 & Codex" {
		t.Fatal("missing Word body")
	}
}
