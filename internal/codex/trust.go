package codex

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Only use Codex's global project decisions. Passing a cwd to config/read
// would allow the repository's own .codex/config.toml to add trusted entries.
type trustConfig struct {
	Config struct {
		Projects map[string]struct {
			Level string `json:"trust_level"`
		}
	}
}

// Windows Codex may use a verbatim drive path while the app-server reports
// a regular drive path. Do not probe network paths or device namespaces.
func localPath(path string) string {
	if runtime.GOOS == "windows" {
		path = filepath.FromSlash(path)
		if strings.HasPrefix(path, `\\?\`) {
			path = path[4:]
		}
		if len(filepath.VolumeName(path)) != 2 || len(path) < 3 || path[1] != ':' {
			return ""
		}
	}
	if !filepath.IsAbs(path) {
		return ""
	}
	path = filepath.Clean(path)
	if filepath.Dir(path) == path {
		return ""
	}
	return path
}

func samePath(a, b string) bool {
	return a == b || runtime.GOOS == "windows" && strings.EqualFold(a, b)
}

// Match the session directory or the nearest Git root, never an arbitrary
// parent. An explicit negative decision wins over inherited trust.
func (cfg *trustConfig) permits(cwd string) bool {
	for dir := cwd; dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		trusted := false
		for key, decision := range cfg.Config.Projects {
			entry := localPath(key)
			if entry == "" || !samePath(entry, dir) {
				continue
			}
			if decision.Level != "trusted" || !samePath(directory(entry), dir) {
				return false
			}
			// Case-sensitive directories on Windows can share a folded name.
			if entry != dir {
				a, ea := os.Stat(entry)
				b, eb := os.Stat(dir)
				if ea != nil || eb != nil || !os.SameFile(a, b) {
					return false
				}
			}
			trusted = true
		}
		if dir == cwd && trusted {
			return true
		}
		marker, err := os.Lstat(filepath.Join(dir, ".git"))
		if err == nil {
			return trusted && (marker.IsDir() || marker.Mode().IsRegular())
		}
		if !os.IsNotExist(err) {
			return false
		}
	}
	return false
}

// Pin the physical session directory for this turn. Re-read the policy
// before starting it and before applying a subsequent approval.
func (c *Client) workspaceGrant(ctx context.Context, path string) (project, bool) {
	var cwd string
	if c.follow {
		path = localPath(path)
		cwd = localPath(directory(path))
		if cwd == "" || !samePath(path, cwd) {
			return project{}, false
		}
		var cfg trustConfig
		if c.call(ctx, "config/read", object{}, &cfg) != nil || !cfg.permits(cwd) {
			return project{}, false
		}
	} else {
		cwd = c.workspace(path)
		if cwd == "" {
			return project{}, false
		}
	}
	st, err := os.Stat(cwd)
	if err != nil || !st.IsDir() {
		return project{}, false
	}
	return project{cwd, st}, true
}

func (p project) current() bool {
	if p.info == nil {
		return false
	}
	st, err := os.Stat(p.path)
	return err == nil && os.SameFile(p.info, st) && directory(p.path) == p.path
}

func (c *Client) authorized(ctx context.Context, p project) bool {
	if isDesktop(p.path) {
		now, ok := c.desktopGrant(false)
		return ok && ctx.Err() == nil && p.current() && os.SameFile(p.info, now.info)
	}
	if !p.current() {
		return false
	}
	again, ok := c.workspaceGrant(ctx, p.path)
	return ok && again.path == p.path && os.SameFile(p.info, again.info)
}
