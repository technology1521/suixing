//go:build !windows

package codex

import "os/exec"

func configureChild(*exec.Cmd) {}
