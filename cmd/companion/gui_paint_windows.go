package main

import (
	"fmt"
	"time"
	"unsafe"

	"codexmobile/internal/update"
)

var (
	guiDelete   = guiGDI.NewProc("DeleteObject")
	guiSelect   = guiGDI.NewProc("SelectObject")
	guiBrush    = guiGDI.NewProc("CreateSolidBrush")
	guiSetColor = guiGDI.NewProc("SetTextColor")
	guiFill     = guiUser.NewProc("FillRect")
	guiText     = guiUser.NewProc("DrawTextW")
)

const (
	// COLORREF uses 0x00BBGGRR.
	paper   = 0xf5f9f8
	ink     = 0x262f14
	muted   = 0x616e5a
	accent  = 0x506f00
	mint    = 0xe7f6df
	warning = 0x135894
)

type guiPaint struct {
	dc                 uintptr
	erase              int32
	bounds             guiRect
	restore, incUpdate int32
	reserved           [32]byte
}

func (w *guiWindow) font(height, weight int) uintptr {
	h, _, _ := guiGDI.NewProc("CreateFontW").Call(uintptr(-w.px(height)), 0, 0, 0, uintptr(weight), 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(guiWide("Microsoft YaHei UI"))))
	return h
}

type guiCanvas struct {
	*guiWindow
	dc uintptr
}

func (c guiCanvas) rect(x, y, width, height int) guiRect {
	return guiRect{int32(c.px(x)), int32(c.px(y)), int32(c.px(x + width)), int32(c.px(y + height))}
}

func (c guiCanvas) fill(x, y, width, height int, color uintptr) {
	r := c.rect(x, y, width, height)
	brush, _, _ := guiBrush.Call(color)
	guiFill.Call(c.dc, uintptr(unsafe.Pointer(&r)), brush)
	guiDelete.Call(brush)
}

func (c guiCanvas) text(x, y, width, height int, font, color, format uintptr, s string) {
	r := c.rect(x, y, width, height)
	guiSelect.Call(c.dc, font)
	guiSetColor.Call(c.dc, color)
	guiText.Call(c.dc, uintptr(unsafe.Pointer(guiWide(s))), ^uintptr(0), uintptr(unsafe.Pointer(&r)), format|0x8800) // DT_NOPREFIX | DT_END_ELLIPSIS
}

func (c guiCanvas) center(y int, font, color uintptr, s string) {
	c.text(35, y, 370, 32, font, color, 0x25, s)
}

func (c guiCanvas) qrCode() {
	matrix := c.state.qr
	if len(matrix) == 0 {
		c.center(242, c.bodyFont, warning, "二维码生成失败，请重试。")
		return
	}
	// Integer pixel modules and the QR library's own white border preserve
	// contrast at fractional Windows scaling factors such as 125%.
	module := max(1, c.px(236)/len(matrix))
	left := (c.px(winWidth) - module*len(matrix)) / 2
	top := c.px(282) - module*len(matrix)/2
	black, _, _ := guiBrush.Call(0)
	defer guiDelete.Call(black)
	for row, cells := range matrix {
		for x := 0; x < len(cells); {
			if !cells[x] {
				x++
				continue
			}
			start := x
			for x < len(cells) && cells[x] {
				x++
			}
			r := guiRect{int32(left + module*start), int32(top + module*row), int32(left + module*x), int32(top + module*(row+1))}
			guiFill.Call(c.dc, uintptr(unsafe.Pointer(&r)), black)
		}
	}
}

func (c guiCanvas) draw() {
	c.fill(0, 0, winWidth, winHeight, paper)
	guiGDI.NewProc("SetBkMode").Call(c.dc, 1)
	size := uintptr(c.px(44))
	guiUser.NewProc("DrawIconEx").Call(c.dc, uintptr(c.px(24)), uintptr(c.px(20)), c.brand, size, size, 0, 0, 3)
	c.text(80, 16, 186, 30, c.titleFont, ink, 0x24, "随行")
	c.text(81, 46, 186, 21, c.bodyFont, muted, 0x24, "Codex 电脑连接器")
	c.text(270, 24, 145, 34, c.bodyFont, muted, 0x26, "v"+update.Version)
	c.fill(22, 85, 396, 359, 0xffffff)
	s := c.state
	seconds := max(0, int(time.Until(s.until).Seconds()+0.99))
	remaining := fmt.Sprintf("%02d:%02d", seconds/60, seconds%60)
	switch s.stage {
	case guiScan:
		c.center(101, c.titleFont, ink, "扫码连接手机")
		c.center(134, c.bodyFont, muted, "打开手机随行，点「扫一扫连接电脑」")
		if seconds > 0 {
			c.qrCode()
			c.center(399, c.bodyFont, accent, "二维码剩余 "+remaining)
		} else {
			c.center(259, c.headerFont, muted, "二维码已过期")
		}
	case guiVerify:
		c.center(130, c.titleFont, ink, "确认是你的手机")
		c.center(170, c.bodyFont, ink, "输入手机随行显示的 6 位核对码")
		c.center(197, c.bodyFont, muted, "配对后手机可查看本机的 Codex 会话和归档")
		c.center(285, c.bodyFont, accent, s.access+"   ·   "+remaining)
	case guiUpgrade:
		c.center(115, c.titleFont, ink, "手机的项目权限")
		c.center(168, c.headerFont, ink, "这台电脑此前只允许查看会话")
		c.center(211, c.bodyFont, muted, "跟随 Codex 后，手机可在已信任的项目中")
		c.center(236, c.bodyFont, muted, "继续会话、发起任务和处理审批。")
		c.center(282, c.bodyFont, accent, "请确认配对手机仍由你使用，选择将保存在本机。")
	case guiOnline, guiOffline:
		if s.stage == guiOnline {
			c.fill(166, 117, 108, 32, mint)
			c.center(117, c.headerFont, accent, "已连接")
		} else {
			c.center(117, c.headerFont, warning, "连接中断，正在自动重连")
		}
		c.center(161, c.titleFont, ink, s.device)
		c.center(197, c.bodyFont, muted, s.site)
		c.fill(57, 247, 326, 1, paper)
		c.center(265, c.headerFont, ink, s.access)
		if s.desktop {
			c.center(314, c.bodyFont, accent, "Windows 桌面任务已开启，退出随行后停用")
			c.center(359, c.bodyFont, muted, "在手机「直接聊天」中选择「Windows 桌面」")
		} else if s.desktopAvailable {
			c.center(299, c.bodyFont, muted, "Windows 桌面任务未开启")
		}
	case guiRetry:
		c.center(134, c.titleFont, warning, "连接未完成")
		c.text(53, 196, 334, 126, c.bodyFont, ink, 0x11, s.issue)
	default:
		c.center(216, c.titleFont, ink, "正在连接…")
		c.center(263, c.bodyFont, muted, s.device)
	}
	note := "关闭窗口后仍在托盘运行"
	if !c.tray {
		note = "关闭窗口后将最小化"
	}
	c.text(23, 449, 394, 30, c.bodyFont, muted, 0x24, note)
	status := "应用更新"
	color := uintptr(muted)
	if c.version != "" {
		status = "发现新版本"
		color = accent
	}
	if c.installing {
		status = "正在安装更新"
		c.fill(24, 527, 392, 3, mint)
		c.fill(24, 527, 392*c.progress/100, 3, accent)
	}
	c.text(24, 486, 146, 36, c.headerFont, color, 0x24, status)
}

func (w *guiWindow) paint() {
	var p guiPaint
	dc, _, _ := guiUser.NewProc("BeginPaint").Call(w.hwnd, uintptr(unsafe.Pointer(&p)))
	defer guiUser.NewProc("EndPaint").Call(w.hwnd, uintptr(unsafe.Pointer(&p)))
	width, height := uintptr(w.px(winWidth)), uintptr(w.px(winHeight))
	memory, _, _ := guiGDI.NewProc("CreateCompatibleDC").Call(dc)
	defer guiGDI.NewProc("DeleteDC").Call(memory)
	bitmap, _, _ := guiGDI.NewProc("CreateCompatibleBitmap").Call(dc, width, height)
	defer guiDelete.Call(bitmap)
	previous, _, _ := guiSelect.Call(memory, bitmap)
	defer guiSelect.Call(memory, previous)
	guiCanvas{w, memory}.draw()
	guiGDI.NewProc("BitBlt").Call(dc, 0, 0, width, height, memory, 0, 0, 0x00cc0020)
}
