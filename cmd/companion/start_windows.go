package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"

	"codexmobile/internal/update"
)

func platformStart() int {
	if len(os.Args) == 2 && strings.HasPrefix(os.Args[1], "--after-update=") {
		// The old process releases the pairing file and the tray icon on exit.
		h, e := syscall.OpenProcess(syscall.SYNCHRONIZE, false, uint32(os.Getppid()))
		if e == nil {
			result, _ := syscall.WaitForSingleObject(h, 15000)
			syscall.CloseHandle(h)
			if result != syscall.WAIT_OBJECT_0 {
				return 1
			}
		}
		if exe, err := os.Executable(); err == nil {
			update.CleanupPrevious(exe, strings.TrimPrefix(os.Args[1], "--after-update="))
		}
		return guiMain()
	}
	if len(os.Args) == 1 {
		return guiMain()
	}
	// Preserve explicit CLI use from a terminal, including redirected streams.
	if ok, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("AttachConsole").Call(uintptr(^uint32(0))); ok != 0 {
		for i, stream := range []**os.File{&os.Stdin, &os.Stdout, &os.Stderr} {
			if f := *stream; f != nil {
				if _, err := f.Stat(); err == nil {
					continue
				}
			}
			if h, err := syscall.GetStdHandle(syscall.STD_INPUT_HANDLE - i); err == nil && h != 0 && h != syscall.InvalidHandle {
				*stream = os.NewFile(uintptr(h), "console")
			}
		}
	}
	return start()
}

func guiConnect(ctx context.Context, input io.Reader, output io.Writer) error {
	return run(ctx, options{graphical: true}, console{in: bufio.NewScanner(input), out: output})
}
func guiCheckUpdate(ctx context.Context) (string, string, error) {
	m, e := update.Check(ctx)
	if e != nil {
		return "", "", e
	}
	if !m.Newer() {
		return "", "", nil
	}
	return m.Version, m.Notes, nil
}
func guiInstallUpdate(ctx context.Context, version string, progress func(int)) error {
	if version == "" {
		return errors.New("请重新检查更新")
	}
	return update.Install(ctx, version, progress, func(exe, backup string) error {
		cmd := exec.Command(exe, "--after-update="+backup)
		if err := cmd.Start(); err != nil {
			return err
		}
		_ = cmd.Process.Release()
		return nil
	})
}
