package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"codexmobile/internal/update"
)

func platformStart() int {
	if len(os.Args) != 2 || (os.Args[1] != "-update" && os.Args[1] != "-check-update") {
		return start()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	m, e := update.Check(ctx)
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		return 1
	}
	if !m.Newer() {
		fmt.Println("随行 " + update.Version + " 已是最新版本")
		return 0
	}
	fmt.Printf("可更新至 %s\n%s\n", m.Version, m.Notes)
	if os.Args[1] == "-check-update" {
		fmt.Printf("运行 %s -update 安装更新。\n", os.Args[0])
		return 0
	}
	e = update.Install(ctx, m.Version, func(n int) { fmt.Printf("\r下载并校验更新 %d%%", n) }, nil)
	fmt.Println()
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		return 1
	}
	fmt.Println("已更新至 " + m.Version + "，请重新启动连接器。")
	return 0
}
