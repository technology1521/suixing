package codex

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"codexmobile/internal/link"
	"codexmobile/internal/rpc"
)

const (
	maxAttachment = 10 << 20
	maxChunk      = 30 << 10
	uploadIdle    = 10 * time.Minute
)

// One client belongs to one paired computer/phone. Staging never touches a
// filesystem, and a failed/cancelled transfer cannot appear in a chat.
type upload struct {
	name, digest string
	size         int
	data         []byte
	last         time.Time
}
type uploadStore struct {
	mu     sync.Mutex
	files  map[string]*upload
	timer  *time.Timer
	closed bool
}

func (s *uploadStore) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.timer != nil {
		s.timer.Stop()
	}
	clear(s.files)
}

func (s *uploadStore) expire() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, f := range s.files {
		if time.Since(f.last) >= uploadIdle {
			delete(s.files, id)
		}
	}
	if !s.closed && len(s.files) > 0 {
		s.timer.Reset(time.Minute)
	} else {
		s.timer = nil
	}
}

func validFileName(name string) bool {
	return strings.TrimSpace(name) != "" && len(name) <= 180 &&
		name != "." && name != ".." && !strings.ContainsAny(name, "/\\:") &&
		utf8.ValidString(name) && strings.IndexFunc(name, func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029'
	}) < 0
}

func (s *uploadStore) receive(r rpc.Request) rpc.Response {
	if !link.ID.MatchString(r.Upload) || r.Attachment != "" || r.Archived || r.Allow ||
		r.Thread != "" || r.Text != "" || r.Project != "" || r.Search != "" || r.Cursor != "" || r.Turn != "" || r.Approval != "" {
		return failed(invalid)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return failed(offline)
	}
	if r.Op == "cancelUpload" {
		delete(s.files, r.Upload)
		return rpc.Response{}
	}
	if r.Size < 1 || r.Size > maxAttachment {
		return failed("请选择不超过 10 MB 的非空文件")
	}
	if !validFileName(r.Name) {
		return failed("请缩短文件名并移除路径或特殊字符")
	}
	if len(r.SHA256) != 64 || len(r.Data) > base64.StdEncoding.EncodedLen(maxChunk) || r.Offset < 0 || r.Offset >= r.Size {
		return failed(invalid)
	}
	digest, err := hex.DecodeString(r.SHA256)
	if err != nil {
		return failed(invalid)
	}
	data, err := base64.StdEncoding.Strict().DecodeString(r.Data)
	if err != nil || len(data) == 0 || len(data) > maxChunk || len(data) > r.Size-r.Offset {
		return failed(invalid)
	}
	f := s.files[r.Upload]
	if f == nil {
		if r.Offset != 0 {
			return failed("附件传输已中断，请重新发送")
		}
		if len(s.files) >= 3 {
			return failed("待发送附件过多，请取消其他上传后重试")
		}
		if s.files == nil {
			s.files = make(map[string]*upload)
		}
		if s.timer == nil {
			s.timer = time.AfterFunc(time.Minute, s.expire)
		}
		f = &upload{name: r.Name, digest: r.SHA256, size: r.Size}
		s.files[r.Upload] = f
	}
	if f.name != r.Name || f.size != r.Size || f.digest != r.SHA256 || len(f.data) != r.Offset {
		return failed("附件内容或进度不一致，请重新选择文件")
	}
	f.data = append(f.data, data...)
	f.last = time.Now()
	if len(f.data) == f.size {
		sum := sha256.Sum256(f.data)
		if !bytes.Equal(sum[:], digest) {
			delete(s.files, r.Upload)
			return failed("文件校验失败，请重新选择文件")
		}
	}
	return rpc.Response{Received: len(f.data)}
}

func (s *uploadStore) take(id string) *upload {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.files[id]
	if f == nil || len(f.data) != f.size || time.Since(f.last) >= uploadIdle {
		return nil
	}
	delete(s.files, id)
	return f
}
