package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"codexmobile/internal/endpoint"
	"codexmobile/internal/link"
)

type state struct {
	Version                  int
	Server, Name, ID, Secret string
	Direct                   bool
	Certificate, PrivateKey  []byte
	// Owner is the phone's opaque random pairing identifier.
	Owner    int64
	Keys     endpoint.Keys
	Projects []string
	// Legacy v2 files have neither flag. Empty roots then mean read-only
	// until the desktop owner chooses a mode, even after restart.
	ReadOnly    bool
	FollowCodex bool
}

const stateVersion = 2
const maxState = 256 << 10

var (
	errServer  = errors.New("请填写中继域名或 HTTPS 地址，不要带路径或参数。本机测试可用回环 HTTP 地址")
	errProject = errors.New("请选择已存在的项目文件夹，不能授权整个磁盘")
	errConfig  = errors.New("无法读取配对文件，请检查文件权限或使用 -state 指定新的私密文件")
	errSave    = errors.New("无法安全保存配对文件，请检查目录和写入权限")
)

func cleanText(s string) bool {
	return utf8.ValidString(s) && strings.IndexFunc(s, func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029'
	}) == -1
}

// Accept a bare site name for the console prompt. Never send the reconnect
// credential to an arbitrary path, scheme, redirect or non-loopback HTTP host.
func origin(input string) (string, error) {
	s := strings.TrimSpace(input)
	if s == "" || len(s) > 2048 || !cleanText(s) || strings.ContainsAny(s, "?#%\\") {
		return "", errServer
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Opaque != "" || u.Path != "" && u.Path != "/" || strings.HasSuffix(u.Host, ":") {
		return "", errServer
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return "", errServer
		}
	}
	host := strings.ToLower(u.Hostname())
	if u.Scheme != "https" && !(u.Scheme == "http" && (host == "localhost" || net.ParseIP(host).IsLoopback())) {
		return "", errServer
	}
	u.Host = strings.ToLower(u.Host)
	u.Path = ""
	return u.String(), nil
}

func projectPaths(inputs []string) ([]string, error) {
	if len(inputs) > 64 {
		return nil, errProject
	}
	var out []string
	seen := map[string]bool{}
	for _, s := range inputs {
		if s == "" && len(inputs) == 1 {
			break
		}
		if s == "" || !cleanText(s) || s == "*" {
			return nil, errProject
		}
		p, err := filepath.Abs(s)
		if err != nil {
			return nil, errProject
		}
		p, err = filepath.EvalSymlinks(p)
		if err != nil || !cleanText(p) || filepath.Dir(p) == p {
			return nil, errProject
		}
		info, err := os.Stat(p)
		if err != nil || !info.IsDir() {
			return nil, errProject
		}
		if !seen[p] {
			out = append(out, p)
			seen[p] = true
		}
	}
	return out, nil
}

func validName(name string) bool {
	return strings.TrimSpace(name) != "" && utf8.RuneCountInString(name) <= 64 && cleanText(name)
}

func (s *state) followsCodex() bool {
	return s.FollowCodex && !s.ReadOnly && len(s.Projects) == 0
}

func (s *state) valid() bool {
	if s.ReadOnly && s.FollowCodex || len(s.Projects) != 0 && (s.ReadOnly || s.FollowCodex) {
		return false
	}
	server, err := origin(s.Server)
	if err != nil || s.Server != server || !validName(s.Name) || s.Version != stateVersion ||
		!link.ID.MatchString(s.ID) || len(s.Secret) != 64 || !link.ID.MatchString(s.Secret[:32]) || !link.ID.MatchString(s.Secret[32:]) ||
		len(s.Keys.Up) != 32 || len(s.Keys.Down) != 32 || s.Owner <= 0 || len(s.Projects) > 64 {
		return false
	}
	if s.Direct {
		if _, err := directAddress(s.Server); err != nil || len(s.Certificate) == 0 || len(s.PrivateKey) == 0 {
			return false
		}
	} else if len(s.Certificate) > 0 || len(s.PrivateKey) > 0 {
		return false
	}
	for _, dir := range s.Projects {
		if !filepath.IsAbs(dir) || !cleanText(dir) || filepath.Dir(dir) == dir {
			return false
		}
	}
	return true
}

func statePath(path string) (string, error) {
	if path == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return "", errConfig
		}
		path = filepath.Join(base, "suixing", "companion.state")
	}
	path, err := filepath.Abs(path)
	if err != nil || !cleanText(path) || filepath.Dir(path) == path {
		return "", errConfig
	}
	if os.MkdirAll(filepath.Dir(path), 0700) != nil {
		return "", errConfig
	}
	return path, nil
}

func loadState(path string) (*state, error) {
	st, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !st.Mode().IsRegular() || !private(st) || st.Size() > maxState {
		return nil, errConfig
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, errConfig
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !os.SameFile(st, info) || !private(info) {
		return nil, errConfig
	}
	data, err := io.ReadAll(io.LimitReader(file, maxState+1))
	if err != nil || len(data) > maxState {
		return nil, errConfig
	}
	data, err = unprotect(data)
	if err != nil {
		return nil, errConfig
	}
	defer clear(data)
	var s state
	if json.Unmarshal(data, &s) != nil || !s.valid() {
		return nil, errConfig
	}
	return &s, nil
}

// fsync before rename so interrupted writes cannot corrupt the previous pairing.
func saveState(path string, s *state) error {
	if !s.valid() {
		return errSave
	}
	plain, err := json.Marshal(s)
	if err != nil {
		return errSave
	}
	defer clear(plain)
	data, err := protect(plain)
	if err != nil || len(data) > maxState {
		return errSave
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".companion-*")
	if err != nil {
		return errSave
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return errSave
	}
	if os.Rename(f.Name(), path) != nil {
		return errSave
	}
	return nil
}

func (s *state) permissions(out io.Writer) {
	fmt.Fprintln(out, "手机可以查看当前电脑用户的 Codex 会话和归档。")
	if s.followsCodex() {
		fmt.Fprintln(out, "已跟随 Codex 项目权限。手机可在已信任的项目中继续会话、发起任务和处理审批。")
		fmt.Fprintln(out, "未信任的项目和归档仅供浏览。需要全部只读时可用 -read-only 启动。")
		return
	}
	if len(s.Projects) == 0 {
		fmt.Fprintln(out, "当前为只读模式。如需跟随 Codex 已信任的项目，请用 -follow-codex 启动。")
		return
	}
	fmt.Fprintln(out, "允许手机在以下项目及其子目录续聊、发起任务并处理审批")
	for _, dir := range s.Projects {
		fmt.Fprintf(out, "  · %s\n", dir)
	}
}
