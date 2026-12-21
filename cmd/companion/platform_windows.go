package main

import (
	"os"
	"syscall"
	"unsafe"
)

// crypt32.dll and kernel32.dll are registered system libraries in the Go
// Windows syscall package. DPAPI binds the local state to the current user.
var (
	crypt32 = syscall.NewLazyDLL("crypt32.dll")
	setMode = syscall.NewLazyDLL("kernel32.dll").NewProc("SetConsoleMode")
)

type blob struct {
	size uint32
	ptr  *byte
}

func dpapi(proc string, b []byte) ([]byte, error) {
	if len(b) == 0 {
		return nil, errConfig
	}
	src := blob{uint32(len(b)), &b[0]}
	var dst blob
	const noUI = 1 // CRYPTPROTECT_UI_FORBIDDEN
	result, _, err := crypt32.NewProc(proc).Call(
		uintptr(unsafe.Pointer(&src)), 0, 0, 0, 0, noUI, uintptr(unsafe.Pointer(&dst)))
	if result == 0 {
		return nil, err
	}
	defer syscall.LocalFree(syscall.Handle(unsafe.Pointer(dst.ptr)))
	data := unsafe.Slice(dst.ptr, dst.size)
	defer clear(data)
	return append([]byte(nil), data...), nil
}

func protect(b []byte) ([]byte, error)   { return dpapi("CryptProtectData", b) }
func unprotect(b []byte) ([]byte, error) { return dpapi("CryptUnprotectData", b) }
func private(info os.FileInfo) bool      { return true } // DPAPI enforces user access.

func lockState(path string) (*os.File, error) {
	p, err := syscall.UTF16PtrFromString(path + ".lock")
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), path+".lock"), nil
}

func interactiveConsole() bool {
	var mode uint32
	return syscall.GetConsoleMode(syscall.Handle(os.Stdin.Fd()), &mode) == nil
}

func hideInput() func() {
	fd := os.Stdin.Fd()
	var mode uint32
	if syscall.GetConsoleMode(syscall.Handle(fd), &mode) != nil {
		return func() {}
	}
	const enableEcho = 4
	setMode.Call(fd, uintptr(mode&^enableEcho))
	return func() { setMode.Call(fd, uintptr(mode)) }
}
