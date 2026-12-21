package main

import (
	"context"
	"fmt"
	"io"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// All HWNDs and application state belong to the thread that owns the message
// loop. Workers post a wake-up, never a Go pointer, across the Win32 boundary.
const (
	wmResult   = 0x8001
	wmTray     = 0x8002
	idInput    = 100
	idAction   = 101
	idReadOnly = 102
	idUpdate   = 103
	idExit     = 104
	idShow     = 105
	winWidth   = 440
	winHeight  = 544
	appWindow  = "Suixing.Codex.Companion"
	appName    = "随行 · Codex 电脑连接器"
)

var (
	guiUser       = syscall.NewLazyDLL("user32.dll")
	guiGDI        = syscall.NewLazyDLL("gdi32.dll")
	guiNotify     = syscall.NewLazyDLL("shell32.dll").NewProc("Shell_NotifyIconW")
	guiPost       = guiUser.NewProc("PostMessageW")
	guiSend       = guiUser.NewProc("SendMessageW")
	guiShow       = guiUser.NewProc("ShowWindow")
	guiInvalidate = guiUser.NewProc("InvalidateRect")
	guiDefProc    = guiUser.NewProc("DefWindowProcW")
	guiCreate     = guiUser.NewProc("CreateWindowExW")
	guiSetText    = guiUser.NewProc("SetWindowTextW")
)

type guiRect struct{ left, top, right, bottom int32 }
type guiPoint struct{ x, y int32 }

type guiMessage struct {
	window         uintptr
	message        uint32
	wparam, lparam uintptr
	time           uint32
	point          guiPoint
	private        uint32
}

type guiClass struct {
	style                              uint32
	proc                               uintptr
	clsExtra, winExtra                 int32
	instance, icon, cursor, background uintptr
	menu, name                         *uint16
}

type guiWindow struct {
	hwnd, instance, brand, smallIcon          uintptr
	entry, action, readonly, update, exit     uintptr
	titleFont, headerFont, bodyFont, codeFont uintptr
	taskbarCreated                            uintptr
	tray, modal                               bool
	dpi                                       int

	ctx                  context.Context
	cancel               context.CancelFunc
	pending              chan func()
	done                 chan struct{}
	pipe                 *io.PipeWriter
	state                guiStatus
	version, notes       string
	checking, installing bool
	progress             int
}

func guiWide(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(strings.ReplaceAll(s, "\x00", ""))
	return p
}

func (w *guiWindow) px(n int) int { return (n*w.dpi + 48) / 96 }

func (w *guiWindow) dialog(title, text string, flags uintptr) bool {
	if w.modal {
		return false
	}
	w.modal = true
	defer func() { w.modal = false }()
	response, _, _ := guiUser.NewProc("MessageBoxW").Call(w.hwnd, uintptr(unsafe.Pointer(guiWide(text))), uintptr(unsafe.Pointer(guiWide(title))), flags)
	return response == 6 // IDYES
}

func (w *guiWindow) dispatch(fn func()) {
	select {
	case w.pending <- fn:
		guiPost.Call(w.hwnd, wmResult, 0, 0)
	case <-w.ctx.Done():
	}
}

func (w *guiWindow) connect() {
	w.state = guiStatus{}
	w.refresh()
	reader, writer := io.Pipe()
	w.pipe = writer
	done := make(chan struct{})
	w.done = done
	go func() {
		defer close(done)
		ctx, cancel := context.WithCancel(w.ctx)
		defer cancel()
		stream := &guiStream{emit: func(line string) {
			now := time.Now()
			w.dispatch(func() {
				if w.pipe != writer {
					return
				}
				w.state.accept(line, now)
				w.refresh()
			})
		}}
		err := guiConnect(ctx, reader, stream)
		reader.Close()
		writer.Close()
		w.dispatch(func() {
			w.pipe = nil
			w.state.stop(err)
			w.refresh()
		})
	}()
}

func (w *guiWindow) reply(value string) {
	writer := w.pipe
	if writer == nil {
		return
	}
	if w.state.stage == guiOnline {
		w.state.desktopAvailable = false
	} else {
		w.state.stage = guiConnecting
	}
	w.refresh()
	go func() { _, _ = io.WriteString(writer, value+"\n") }()
}

func (w *guiWindow) check(manual bool) {
	if w.installing || w.checking || w.modal {
		return
	}
	if manual && w.version != "" {
		w.install()
		return
	}
	w.checking = true
	w.refreshUpdate()
	go func() {
		ctx, cancel := context.WithTimeout(w.ctx, 20*time.Second)
		defer cancel()
		v, notes, err := guiCheckUpdate(ctx)
		w.dispatch(func() {
			w.checking = false
			if err == nil {
				w.version, w.notes = v, notes
			}
			w.refreshUpdate()
			if !manual {
				return
			}
			switch {
			case err != nil:
				w.dialog("检查更新失败", err.Error(), 0x30)
			case v == "":
				w.dialog("检查更新", "随行已经是最新版本。", 0x40)
			default:
				w.install()
			}
		})
	}()
}

func (w *guiWindow) install() {
	version := w.version
	if !w.dialog("随行有新版本", "更新到 "+version+"？\n\n"+w.notes+"\n\n更新完成后，连接器将重启，手机会短暂断开。请先等待正在执行的任务完成。", 0x124) {
		return
	}
	w.installing = true
	w.progress = 0
	w.refreshUpdate()
	go func() {
		ctx, cancel := context.WithTimeout(w.ctx, 10*time.Minute)
		defer cancel()
		err := guiInstallUpdate(ctx, version, func(n int) {
			w.dispatch(func() { w.progress = min(100, max(0, n)); w.refreshUpdate() })
		})
		w.dispatch(func() {
			if err == nil {
				guiUser.NewProc("DestroyWindow").Call(w.hwnd)
				return
			}
			w.installing = false
			w.version, w.notes = "", ""
			w.refreshUpdate()
			w.dialog("更新未完成", err.Error(), 0x30)
		})
	}()
}

func (w *guiWindow) refreshUpdate() {
	label := "检查更新"
	switch {
	case w.installing:
		label = fmt.Sprintf("正在更新  %d%%", w.progress)
	case w.checking:
		label = "正在检查…"
	case w.version != "":
		label = "更新至 " + w.version
	}
	guiSetText.Call(w.update, uintptr(unsafe.Pointer(guiWide(label))))
	enable := guiUser.NewProc("EnableWindow")
	enable.Call(w.update, guiBool(!w.installing && !w.checking))
	enable.Call(w.exit, guiBool(!w.installing))
	w.redraw()
}

func guiBool(value bool) uintptr {
	if value {
		return 1
	}
	return 0
}

func (w *guiWindow) refresh() {
	label := ""
	s := w.state
	switch s.stage {
	case guiVerify:
		label = "确认配对"
	case guiUpgrade:
		label = "跟随 Codex"
	case guiRetry:
		label = "重新连接"
	case guiOnline:
		if s.desktopAvailable && !s.desktop {
			label = "开启 Windows 桌面任务"
		}
	}
	guiShow.Call(w.entry, guiBool(s.stage == guiVerify))
	if s.stage == guiVerify {
		guiUser.NewProc("SetFocus").Call(w.entry)
	} else {
		guiSetText.Call(w.entry, uintptr(unsafe.Pointer(guiWide(""))))
	}
	if label != "" {
		guiSetText.Call(w.action, uintptr(unsafe.Pointer(guiWide(label))))
	}
	guiShow.Call(w.action, guiBool(label != ""))
	guiShow.Call(w.readonly, guiBool(s.stage == guiUpgrade))
	w.redraw()
}

func (w *guiWindow) redraw() { guiInvalidate.Call(w.hwnd, 0, 0) }

func (w *guiWindow) command(id uintptr) {
	if w.modal {
		return
	}
	switch id {
	case idAction:
		switch w.state.stage {
		case guiVerify:
			var input [8]uint16
			guiUser.NewProc("GetWindowTextW").Call(w.entry, uintptr(unsafe.Pointer(&input[0])), uintptr(len(input)))
			code := syscall.UTF16ToString(input[:])
			clear(input[:])
			if !guiValidCode(code) {
				w.dialog("核对码", "请输入手机上显示的 6 位数字。", 0x30)
				guiUser.NewProc("SetFocus").Call(w.entry)
				return
			}
			if w.state.stage == guiVerify {
				w.reply(code)
			}
		case guiUpgrade:
			w.reply("1")
		case guiRetry:
			w.connect()
		case guiOnline:
			writer := w.pipe
			if w.state.desktopAvailable && !w.state.desktop &&
				w.dialog("允许手机发起 Windows 桌面任务？", "请确认配对手机仍由自己使用。获准的命令可访问当前登录用户的程序和文件。\n\n仅本次运行有效。关闭窗口会继续在托盘运行，退出随行才会停用。", 0x134) &&
				w.pipe == writer && w.state.stage == guiOnline {
				w.reply("2")
			}
		}
	case idReadOnly:
		if w.state.stage == guiUpgrade {
			w.reply("")
		}
	case idShow:
		w.restore()
	case idUpdate:
		w.restore()
		w.check(true)
	case idExit:
		if !w.installing {
			guiUser.NewProc("DestroyWindow").Call(w.hwnd)
		}
	}
}

func (w *guiWindow) restore() {
	guiShow.Call(w.hwnd, 9) // SW_RESTORE
	guiUser.NewProc("SetForegroundWindow").Call(w.hwnd)
}

// NOTIFYICONDATAW for the shell on Windows 10 and later.
type guiTrayIcon struct {
	size                uint32
	window              uintptr
	id, flags, callback uint32
	icon                uintptr
	tip                 [128]uint16
	state, mask         uint32
	info                [256]uint16
	timeout             uint32
	title               [64]uint16
	infoFlags           uint32
	guid                [16]byte
	balloon             uintptr
}

func (w *guiWindow) notify(operation uintptr) {
	n := guiTrayIcon{window: w.hwnd, id: 1, flags: 7, callback: wmTray, icon: w.smallIcon}
	n.size = uint32(unsafe.Sizeof(n))
	tip, _ := syscall.UTF16FromString(appName)
	copy(n.tip[:], tip)
	result, _, _ := guiNotify.Call(operation, uintptr(unsafe.Pointer(&n)))
	w.tray = operation == 0 && result != 0
	if !w.tray && operation == 0 {
		w.restore()
	}
	w.redraw()
}

func (w *guiWindow) menu() {
	menu, _, _ := guiUser.NewProc("CreatePopupMenu").Call()
	if menu == 0 {
		return
	}
	defer guiUser.NewProc("DestroyMenu").Call(menu)
	add := func(id uintptr, title string, disabled bool) {
		guiUser.NewProc("AppendMenuW").Call(menu, guiBool(disabled), id, uintptr(unsafe.Pointer(guiWide(title))))
	}
	add(idShow, "打开随行", false)
	add(idUpdate, "检查更新", w.installing || w.checking)
	add(idExit, "退出随行", w.installing)
	var point guiPoint
	guiUser.NewProc("GetCursorPos").Call(uintptr(unsafe.Pointer(&point)))
	guiUser.NewProc("SetForegroundWindow").Call(w.hwnd)
	id, _, _ := guiUser.NewProc("TrackPopupMenu").Call(menu, 0x102, uintptr(point.x), uintptr(point.y), 0, w.hwnd, 0)
	guiPost.Call(w.hwnd, 0, 0, 0)
	w.command(id)
}

func (w *guiWindow) proc(hwnd, msg, wp, lp uintptr) uintptr {
	switch msg {
	case 0x0002: // WM_DESTROY
		w.cancel()
		if w.pipe != nil {
			w.pipe.Close()
		}
		if w.tray {
			w.notify(2)
		}
		guiUser.NewProc("PostQuitMessage").Call(0)
	case 0x000f: // WM_PAINT
		w.paint()
	case 0x0010: // WM_CLOSE
		if w.tray {
			guiShow.Call(hwnd, 0)
		} else {
			guiShow.Call(hwnd, 6)
		}
	case 0x0014:
		return 1 // WM_ERASEBKGND
	case 0x111: // WM_COMMAND, BN_CLICKED
		if wp>>16 == 0 {
			w.command(wp & 0xffff)
		}
	case 0x113: // WM_TIMER
		if wp == 2 {
			w.check(false)
		} else if w.state.stage == guiScan || w.state.stage == guiVerify {
			w.redraw()
		}
	case wmResult:
		select {
		case f := <-w.pending:
			f()
		default:
		}
	case wmTray:
		if !w.modal {
			switch lp {
			case 0x202:
				w.restore() // WM_LBUTTONUP
			case 0x205:
				w.menu() // WM_RBUTTONUP
			}
		}
	default:
		if w.taskbarCreated != 0 && msg == w.taskbarCreated {
			w.notify(0)
			return 0
		}
		result, _, _ := guiDefProc.Call(hwnd, msg, wp, lp)
		return result
	}
	return 0
}

func (w *guiWindow) setup() bool {
	w.instance, _, _ = syscall.NewLazyDLL("kernel32.dll").NewProc("GetModuleHandleW").Call(0)
	screen, _, _ := guiUser.NewProc("GetDC").Call(0)
	dpi, _, _ := guiGDI.NewProc("GetDeviceCaps").Call(screen, 88)
	guiUser.NewProc("ReleaseDC").Call(0, screen)
	var area guiRect
	if ok, _, _ := guiUser.NewProc("SystemParametersInfoW").Call(48, 0, uintptr(unsafe.Pointer(&area)), 0); ok == 0 {
		area = guiRect{0, 0, 1024, 768}
	}
	w.dpi = max(96, int(dpi))
	width, height := int(area.right-area.left), int(area.bottom-area.top)
	w.dpi = max(64, min(w.dpi, (height-60)*96/winHeight, (width-20)*96/winWidth))
	icon := func(size int) uintptr {
		n := uintptr(w.px(size))
		h, _, _ := guiUser.NewProc("LoadImageW").Call(w.instance, 1, 1, n, n, 0x8000)
		return h
	}
	w.brand = icon(44)
	w.smallIcon = icon(16)
	cursor, _, _ := guiUser.NewProc("LoadCursorW").Call(0, 32512)
	class := guiClass{proc: syscall.NewCallback(w.proc), instance: w.instance, icon: icon(32), cursor: cursor, name: guiWide(appWindow)}
	if atom, _, _ := guiUser.NewProc("RegisterClassW").Call(uintptr(unsafe.Pointer(&class))); atom == 0 {
		return false
	}
	const style = 0x02ca0000 // WS_CLIPCHILDREN | CAPTION | SYSMENU | MINIMIZEBOX
	bounds := guiRect{right: int32(w.px(winWidth)), bottom: int32(w.px(winHeight))}
	guiUser.NewProc("AdjustWindowRectEx").Call(uintptr(unsafe.Pointer(&bounds)), style, 0, 0)
	cx, cy := bounds.right-bounds.left, bounds.bottom-bounds.top
	x, y := area.left+(int32(width)-cx)/2, area.top+(int32(height)-cy)/2
	w.hwnd, _, _ = guiCreate.Call(0, uintptr(unsafe.Pointer(class.name)), uintptr(unsafe.Pointer(guiWide(appName))), style, uintptr(x), uintptr(y), uintptr(cx), uintptr(cy), 0, 0, w.instance, 0)
	if w.hwnd == 0 {
		return false
	}
	guiSend.Call(w.hwnd, 0x80, 0, w.smallIcon)
	w.taskbarCreated, _, _ = guiUser.NewProc("RegisterWindowMessageW").Call(uintptr(unsafe.Pointer(guiWide("TaskbarCreated"))))
	w.titleFont = w.font(22, 700)
	w.headerFont = w.font(17, 600)
	w.bodyFont = w.font(14, 400)
	w.codeFont = w.font(24, 600)
	control := func(class, label string, id, flags, font uintptr, x, y, width, height int) uintptr {
		h, _, _ := guiCreate.Call(0, uintptr(unsafe.Pointer(guiWide(class))), uintptr(unsafe.Pointer(guiWide(label))), 0x40010000|flags,
			uintptr(w.px(x)), uintptr(w.px(y)), uintptr(w.px(width)), uintptr(w.px(height)), w.hwnd, id, w.instance, 0)
		guiSend.Call(h, 0x30, font, 1)
		return h
	}
	w.entry = control("EDIT", "", idInput, 0x00802021, w.codeFont, 114, 239, 212, 40) // border, numeric, password, centered
	guiSend.Call(w.entry, 0xc5, 6, 0)                                                 // EM_SETLIMITTEXT
	w.action = control("BUTTON", "", idAction, 1, w.bodyFont, 112, 344, 216, 40)
	w.readonly = control("BUTTON", "保留只读", idReadOnly, 0, w.bodyFont, 112, 391, 216, 34)
	w.update = control("BUTTON", "检查更新", idUpdate, 0x10000000, w.bodyFont, 174, 486, 142, 36)
	w.exit = control("BUTTON", "退出随行", idExit, 0x10000000, w.bodyFont, 324, 486, 94, 36)
	return w.entry != 0 && w.action != 0 && w.readonly != 0 && w.update != 0 && w.exit != 0
}

func guiMain() int {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if h, _, _ := guiUser.NewProc("FindWindowW").Call(uintptr(unsafe.Pointer(guiWide(appWindow))), 0); h != 0 {
		guiShow.Call(h, 9)
		guiUser.NewProc("SetForegroundWindow").Call(h)
		return 0
	}
	w := &guiWindow{pending: make(chan func(), 128)}
	w.ctx, w.cancel = context.WithCancel(context.Background())
	defer w.cancel()
	if !w.setup() {
		w.dialog(appName, "无法打开随行窗口，请重新启动。", 0x10)
		return 1
	}
	w.notify(0)
	w.connect()
	w.check(false)
	timer := guiUser.NewProc("SetTimer")
	timer.Call(w.hwnd, 1, 1000, 0)
	timer.Call(w.hwnd, 2, 12*60*60*1000, 0)
	guiShow.Call(w.hwnd, 5)
	get := guiUser.NewProc("GetMessageW")
	dispatch := guiUser.NewProc("DispatchMessageW")
	translate := guiUser.NewProc("TranslateMessage")
	dialog := guiUser.NewProc("IsDialogMessageW")
	for {
		var m guiMessage
		n, _, _ := get.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(n) <= 0 {
			break
		}
		if m.message == 0x100 {
			switch m.wparam {
			case 13:
				if m.window == w.entry || m.window == w.action {
					w.command(idAction)
					continue
				}
				if m.window == w.update {
					w.command(idUpdate)
					continue
				}
				if m.window == w.exit {
					w.command(idExit)
					continue
				}
				if m.window == w.readonly {
					w.command(idReadOnly)
					continue
				}
			case 9:
				if handled, _, _ := dialog.Call(w.hwnd, uintptr(unsafe.Pointer(&m))); handled != 0 {
					continue
				}
			}
		}
		translate.Call(uintptr(unsafe.Pointer(&m)))
		dispatch.Call(uintptr(unsafe.Pointer(&m)))
	}
	w.cancel()
	select {
	case <-w.done:
	case <-time.After(2 * time.Second):
	}
	for _, f := range []uintptr{w.titleFont, w.headerFont, w.bodyFont, w.codeFont} {
		guiDelete.Call(f)
	}
	return 0
}
