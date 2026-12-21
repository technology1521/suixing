//go:build !linux

package codex

import "context"

func desktopConnection(context.Context, []project, bool) *Client { return nil }
