package main

import (
	"bufio"
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	qrcode "github.com/skip2/go-qrcode"
)

func TestWindowPairingFlow(t *testing.T) {
	now := time.Now()
	s := guiStatus{}
	out := &guiStream{emit: func(line string) { s.accept(line, now) }}
	// Model a split UTF-8 write and a partially buffered, newline-free prompt.
	const connection = "https://relay.example#code=000011112222"
	const prompt = "请输入自己手机显示的 6 位核对码，按回车确认授权 > "
	for _, b := range []byte("设备 测试电脑 · https://relay.example\r\n" + connection + "\n") {
		if _, err := out.Write([]byte{b}); err != nil {
			t.Fatal(err)
		}
	}
	want, err := qrcode.New(pairingLink(connection), qrcode.Medium)
	if err != nil {
		t.Fatal(err)
	}
	if s.stage != guiScan || s.device != "测试电脑" || !reflect.DeepEqual(s.qr, want.Bitmap()) || s.until.Sub(now) != 3*time.Minute {
		t.Fatal("scan step not ready")
	}
	fmt.Fprintln(out, "收到手机配对请求。")
	(&state{FollowCodex: true}).permissions(out)
	for _, b := range []byte(prompt) {
		out.Write([]byte{b})
	}
	if s.stage != guiVerify || s.qr != nil || s.access == "" || s.until.Sub(now) != 2*time.Minute {
		t.Fatal("verification did not replace QR")
	}
	fmt.Fprintln(out, "\n已连接。请保留此窗口")
	c := console{in: bufio.NewScanner(strings.NewReader("2\n")), out: out}
	chooseDesktop(context.Background(), c, func() bool {
		if !s.desktopAvailable || s.desktop {
			t.Fatal("desktop should need consent")
		}
		return true
	})
	if s.stage != guiOnline || !s.desktop {
		t.Fatal("desktop state not reflected")
	}
	fmt.Fprintln(out, "连接中断，1 秒后自动重连。")
	if s.stage != guiOffline || !s.desktop {
		t.Fatal("connection state should not reset desktop")
	}
	s.stop(errNetwork)
	if s.stage != guiRetry || s.desktop || s.desktopAvailable || s.qr != nil {
		t.Fatal("retry should clear opt-in")
	}
}

func TestWindowVerificationFormat(t *testing.T) {
	for input, want := range map[string]bool{"012345": true, "12345": false, "1234567": false, "1 2345": false, "abcdef": false, "１２３４５６": false} {
		if guiValidCode(input) != want {
			t.Errorf("unexpected verification format for %q", input)
		}
	}
}
