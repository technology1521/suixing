// Package update verifies signed releases for the local connector. It never
// takes an origin, filename or signing key from the relay or a paired phone.
package update

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const Version = "1.5.1"
const Build = 8
const base = "https://suixing.codex666ai.com/mobile/"
const maxDownload = 96 << 20

//go:embed update-public.der
var publicKey []byte

type File struct {
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}
type Manifest struct {
	Version string          `json:"version"`
	Build   int             `json:"build"`
	Notes   string          `json:"notes"`
	Files   map[string]File `json:"files"`
}
type envelope struct {
	Payload   []byte `json:"payload"`
	Signature []byte `json:"signature"`
}

var (
	errSignature = errors.New("更新签名无效，已停止更新")
	errFormat    = errors.New("更新清单无效，请稍后重试")
	errHash      = errors.New("更新包校验失败，已保留当前版本")
	errNetwork   = errors.New("无法连接更新服务，请检查网络后重试")
	errFile      = errors.New("无法写入程序目录，请检查目录权限和可用空间")
)

func Filename() string {
	name := "companion-" + runtime.GOOS + "-" + runtime.GOARCH
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return name
}

func parseVersion(v string) (parts [3]int, ok bool) {
	fields := strings.Split(v, ".")
	if len(fields) != 3 {
		return parts, false
	}
	for i, s := range fields {
		n, e := strconv.ParseUint(s, 10, 24)
		if e != nil || strconv.FormatUint(n, 10) != s {
			return parts, false
		}
		parts[i] = int(n)
	}
	return parts, true
}

func (m Manifest) Newer() bool {
	if m.Build <= Build {
		return false
	}
	v, ok := parseVersion(m.Version)
	if !ok {
		return false
	}
	now, _ := parseVersion(Version)
	for i := range v {
		if v[i] != now[i] {
			return v[i] > now[i]
		}
	}
	return false
}

func parse(data, key []byte) (Manifest, error) {
	var signed envelope
	var m Manifest
	if len(data) > 64<<10 || json.Unmarshal(data, &signed) != nil {
		return m, errFormat
	}
	k, e := x509.ParsePKIXPublicKey(key)
	pub, ok := k.(*rsa.PublicKey)
	if e != nil || !ok || pub.N.BitLen() < 2048 {
		return m, errSignature
	}
	sum := sha256.Sum256(signed.Payload)
	if rsa.VerifyPKCS1v15(pub, crypto.SHA256, sum[:], signed.Signature) != nil {
		return m, errSignature
	}
	if json.Unmarshal(signed.Payload, &m) != nil {
		return Manifest{}, errFormat
	}
	if _, valid := parseVersion(m.Version); !valid || m.Build < 1 || len(m.Notes) > 4096 {
		return Manifest{}, errFormat
	}
	file := m.Files[Filename()]
	digest, e := hex.DecodeString(file.SHA256)
	if e != nil || len(digest) != sha256.Size || file.Size <= 0 || file.Size > maxDownload {
		return Manifest{}, errFormat
	}
	return m, nil
}

func get(ctx context.Context, path string, timeout time.Duration) (*http.Response, error) {
	client := &http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
	if err != nil {
		return nil, errNetwork
	}
	req.Header.Set("Cache-Control", "no-cache")
	res, err := client.Do(req)
	if err != nil {
		return nil, errNetwork
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, errNetwork
	}
	return res, nil
}

func Check(ctx context.Context) (Manifest, error) {
	res, e := get(ctx, "updates.json", 15*time.Second)
	if e != nil {
		return Manifest{}, e
	}
	defer res.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(res.Body, (64<<10)+1))
	if e != nil {
		return Manifest{}, errNetwork
	}
	return parse(raw, publicKey)
}

// Install rechecks the release used by the confirmation dialog. Only a
// complete, signed, newer build for this OS and architecture can be installed.
func Install(ctx context.Context, version string, progress func(int), restart func(string, string) error) error {
	m, err := Check(ctx)
	if err != nil {
		return err
	}
	if m.Version != version || !m.Newer() {
		return errors.New("可用版本已变化，请重新检查更新")
	}
	exe, err := os.Executable()
	if err != nil {
		return errFile
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil || !filepath.IsAbs(exe) {
		return errFile
	}
	file := m.Files[Filename()]
	res, err := get(ctx, "downloads/"+Filename(), 4*time.Minute)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.ContentLength >= 0 && res.ContentLength != file.Size {
		return errHash
	}
	return replace(ctx, exe, res.Body, file, progress, restart)
}

const previousPrefix = ".suixing-previous-"

// The previous executable can stay locked until Windows releases its image.
// Only accept a temporary directory created for this executable, never a path.
func CleanupPrevious(exe, dirName string) {
	suffix, found := strings.CutPrefix(dirName, previousPrefix)
	if !found || len(suffix) == 0 || len(suffix) > 10 || strings.Trim(suffix, "0123456789") != "" {
		return
	}
	dir := filepath.Join(filepath.Dir(exe), dirName)
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return
	}
	old := filepath.Join(dir, filepath.Base(exe))
	if info, err := os.Lstat(old); err == nil && info.Mode().IsRegular() {
		if os.Remove(old) == nil {
			_ = os.Remove(dir)
		}
	}
}

func replace(ctx context.Context, exe string, body io.Reader, file File, progress func(int), restart func(string, string) error) error {
	info, err := os.Lstat(exe)
	if err != nil || !info.Mode().IsRegular() {
		return errFile
	}
	dir := filepath.Dir(exe)
	tmp, err := os.CreateTemp(dir, ".suixing-update-*")
	if err != nil {
		return errFile
	}
	name := tmp.Name()
	defer os.Remove(name)
	defer tmp.Close()
	hash := sha256.New()
	reader := io.LimitReader(body, file.Size+1)
	buf := make([]byte, 64<<10)
	var n int64
	last := -1
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		size, e := reader.Read(buf)
		if size > 0 {
			n += int64(size)
			if n > file.Size {
				return errHash
			}
			if _, err = tmp.Write(buf[:size]); err != nil {
				return errFile
			}
			hash.Write(buf[:size])
			percent := int(n * 99 / file.Size)
			if progress != nil && percent != last {
				progress(percent)
				last = percent
			}
		}
		if e == io.EOF {
			break
		}
		if e != nil {
			return errNetwork
		}
	}
	if n != file.Size || hex.EncodeToString(hash.Sum(nil)) != file.SHA256 {
		return errHash
	}
	if tmp.Chmod(info.Mode().Perm()) != nil || tmp.Sync() != nil || tmp.Close() != nil {
		return errFile
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	now, e := os.Lstat(exe)
	if e != nil || !os.SameFile(info, now) {
		return errFile
	}
	// On Linux a single atomic rename is enough, even for a running binary.
	if restart == nil && runtime.GOOS == "linux" {
		if os.Rename(name, exe) != nil {
			return errFile
		}
		if progress != nil {
			progress(100)
		}
		return nil
	}
	backup, err := os.MkdirTemp(dir, previousPrefix+"*")
	if err != nil {
		return errFile
	}
	defer os.Remove(backup)
	old := filepath.Join(backup, filepath.Base(exe))
	if err = os.Rename(exe, old); err != nil {
		return errors.New("程序正被占用，或当前目录不可写。请关闭其他实例后重试")
	}
	rollback := func() error {
		if os.Rename(old, exe) != nil {
			return fmt.Errorf("恢复失败，原程序保存在 %s", old)
		}
		return errors.New("安装未完成，已恢复原版本")
	}
	if os.Rename(name, exe) != nil {
		return rollback()
	}
	if restart != nil {
		if restart(exe, filepath.Base(backup)) != nil {
			if os.Rename(exe, name) != nil {
				return fmt.Errorf("无法启动新版，原程序保存在 %s", old)
			}
			return rollback()
		}
	}
	_ = os.Remove(old)
	if progress != nil {
		progress(100)
	}
	return nil
}
