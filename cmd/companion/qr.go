package main

import (
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"strings"

	qrcode "github.com/skip2/go-qrcode"
)

// A custom scheme keeps the short-lived pairing payload out of browser
// navigation. Only an explicit user action in the App can start a claim.
func pairingLink(connection string) string {
	return "suixing://pair/" + base64.RawURLEncoding.EncodeToString([]byte(connection))
}

func printQR(w io.Writer, connection string) {
	terminal, ok := w.(*os.File)
	if !ok {
		return
	}
	if info, err := terminal.Stat(); err != nil || info.Mode()&os.ModeCharDevice == 0 {
		return
	}
	q, err := qrcode.New(pairingLink(connection), qrcode.Medium)
	if err != nil || len(q.Bitmap()) > 78 {
		return
	}
	// On a dark terminal the glyphs supply the light modules.
	bg := os.Getenv("COLORFGBG")
	light := strings.HasSuffix(bg, ";15") || strings.HasSuffix(bg, ";7")
	fmt.Fprintln(w, "打开随行 App，点「扫一扫连接电脑」，对准下方二维码。")
	fmt.Fprint(w, q.ToSmallString(light))
}
