package codex

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"

	"codexmobile/internal/rpc"
)

const desktopTitle = "Windows 桌面"
const desktopUnavailable = "请用当前登录的 Windows 账号打开随行连接器，输入 2 并按回车开启桌面任务，再重新打开会话"
const desktopMismatch = "当前 Codex 未提供可核实的 Windows 本机环境，请更新 Codex CLI 并检查沙箱设置"

// Only the connector's local console can enable this. Nothing in the pairing
// state or in an incoming request can turn desktop support on.
func (c *Client) EnableWindowsDesktop() bool {
	if runtime.GOOS != "windows" || !c.follow || len(c.projects) != 0 || c.sharedHome != "" {
		return false
	}
	c.desktopEnabled.Store(true)
	return true
}

func (c *Client) desktopAllowed() bool {
	return c.desktopEnabled.Load() && c.follow && len(c.projects) == 0 && c.sharedHome == ""
}

func desktopPath() string {
	base, err := os.UserCacheDir()
	if err != nil || !filepath.IsAbs(base) {
		return ""
	}
	return localPath(filepath.Join(base, "suixing", "windows-desktop"))
}

func isDesktop(path string) bool {
	root := desktopPath()
	return root != "" && samePath(localPath(path), root)
}

func desktopChoice() rpc.Project {
	sum := sha256.Sum256([]byte("suixing/windows-desktop/v1"))
	return rpc.Project{ID: hex.EncodeToString(sum[:]), Path: desktopTitle}
}

func (c *Client) desktopGrant(create bool) (project, bool) {
	if !c.desktopAllowed() {
		return project{}, false
	}
	path := desktopPath()
	if path == "" {
		return project{}, false
	}
	if create {
		parent := filepath.Dir(path)
		if os.MkdirAll(parent, 0700) != nil || !samePath(directory(parent), parent) {
			return project{}, false
		}
		if err := os.Mkdir(path, 0700); err != nil && !os.IsExist(err) {
			return project{}, false
		}
	}
	dir := directory(path)
	st, err := os.Lstat(path)
	if err != nil || !st.IsDir() || !samePath(dir, path) {
		return project{}, false
	}
	return project{path: dir, info: st}, true
}

// Inform the model about the console opt-in. This does not grant shell access.
// Codex still controls approvals and the local user can decline every request.
func desktopContext() object {
	return object{"suixing_windows_desktop": object{
		"kind":  "application",
		"value": "当前为随行 Windows 桌面会话，连接器在用户登录的电脑上运行。仅按用户明确请求操作相应应用。普通沙箱与交互桌面隔离，能找到进程不代表能看到窗口。若确需查看或操作可见窗口，请使用 Codex 单次命令审批，明确说明目标窗口、所需信息和操作，等待用户核对。使用范围最小、可读的命令，不申请永久许可。若被拒绝或系统策略限制，停止相关操作。不要读取凭据、后台数据库或其他窗口，不主动发送消息。只报告实际看到的结果。如遇锁屏、登录页或无法访问，请明确说明。",
	}}
}

func onlyLocal(t thread, cwd string) bool {
	if len(t.Environments) != 1 {
		return false
	}
	env := t.Environments[0]
	return env.EnvironmentID == "local" && samePath(directory(localPath(env.Cwd)), cwd)
}
