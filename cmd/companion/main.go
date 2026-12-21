// Command companion connects one local Codex installation to a paired phone.
// Direct mode serves HTTPS on one selected LAN interface while this command runs.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"codexmobile/internal/codex"
	"codexmobile/internal/link"
	"codexmobile/internal/update"
)

type console struct {
	in  *bufio.Scanner
	out io.Writer
}

func (c console) ask(ctx context.Context, prompt string, secret bool) (string, error) {
	if secret {
		restore := hideInput()
		defer restore()
		defer fmt.Fprintln(c.out)
	}
	fmt.Fprint(c.out, prompt)
	answer := make(chan string, 1)
	go func() {
		defer close(answer)
		if c.in.Scan() {
			answer <- strings.TrimSpace(c.in.Text())
		}
	}()
	select {
	case s, ok := <-answer:
		if !ok {
			return "", errors.New("未收到输入，已取消")
		}
		return s, nil
	case <-ctx.Done():
		return "", errors.New("等待超时或配对已取消")
	}
}

type options struct {
	graphical                    bool
	server, name, path, direct   string
	reset, readOnly, follow, lan bool
	projects                     []string
}

// Set by the distributor at build time. A phone gets this origin exclusively
// from the QR code and never has to discover a PC's network address.
var defaultRelay = "https://suixing.codex666ai.com"

func chooseLAN(ctx context.Context, c console, addresses []string) (string, error) {
	switch len(addresses) {
	case 0:
		return "", errors.New("没有找到可用的局域网地址，请使用默认中继，或连接 Wi-Fi 后再试")
	case 1:
		return addresses[0], nil
	}
	fmt.Fprintln(c.out, "选择手机可访问的电脑网卡地址")
	for i, address := range addresses {
		fmt.Fprintf(c.out, "  %d. %s\n", i+1, address)
	}
	for {
		reply, err := c.ask(ctx, "输入序号，回车选择 1 > ", false)
		if err != nil {
			return "", err
		}
		if reply == "" {
			return addresses[0], nil
		}
		n, err := strconv.Atoi(reply)
		if err == nil && n >= 1 && n <= len(addresses) {
			return addresses[n-1], nil
		}
	}
}

func parse(args []string, out io.Writer) (options, error) {
	var opts options
	f := flag.NewFlagSet("随行 · Codex", flag.ContinueOnError)
	f.SetOutput(out)
	f.StringVar(&opts.direct, "direct", "", "局域网直连，填写 auto 或电脑的内网 IPv4:端口，例如 192.168.1.23:18859")
	f.StringVar(&opts.server, "server", "", "外网模式的中继 HTTPS 地址")
	f.StringVar(&opts.name, "name", "", "手机上显示的设备名")
	f.StringVar(&opts.path, "state", "", "本机私密配对文件的位置")
	f.BoolVar(&opts.readOnly, "read-only", false, "只允许浏览，以后启动也保持只读")
	f.BoolVar(&opts.follow, "follow-codex", false, "恢复自动跟随本机 Codex 信任的项目")
	f.BoolVar(&opts.lan, "lan", false, "首次配对时选择局域网网卡")
	f.BoolVar(&opts.reset, "reset", false, "重新配对，成功核对后替换原配对文件")
	f.Func("project", "仅允许指定的项目目录，可重复。单独传空值保持只读", func(v string) error {
		opts.projects = append(opts.projects, v)
		return nil
	})
	if err := f.Parse(args); err != nil {
		return opts, err
	}
	if f.NArg() != 0 {
		return opts, errors.New("不支持位置参数，用 -help 查看用法")
	}
	return opts, nil
}

func prepare(ctx context.Context, opts options, prev *state, c console) (*state, error) {
	if opts.follow && opts.readOnly || (opts.follow || opts.readOnly) && opts.projects != nil {
		return nil, errors.New("-read-only、-follow-codex 和 -project 只能选一种")
	}
	if opts.lan && (opts.direct != "" || opts.server != "") {
		return nil, errors.New("-lan、-direct 和 -server 只能选一种")
	}
	if opts.server != "" && opts.direct != "" {
		return nil, errors.New("-server 与 -direct 只能选一个")
	}
	if opts.reset {
		prev = nil
	}
	if opts.lan {
		if prev != nil {
			return nil, errors.New("选择局域网网卡请用 -reset -lan 重新配对")
		}
		addr, err := chooseLAN(ctx, c, directChoices())
		if err != nil {
			return nil, err
		}
		opts.direct = addr
	}
	// No directory prompt. An explicit restriction is retained until
	// the desktop user chooses to change it.
	keep := prev != nil && opts.projects == nil && !opts.readOnly && !opts.follow
	if keep {
		opts.projects = prev.Projects
		opts.readOnly = prev.ReadOnly
		opts.follow = prev.followsCodex()
	}
	if len(opts.projects) == 1 && opts.projects[0] == "" {
		opts.readOnly = true
	}
	dirs, err := projectPaths(opts.projects)
	if err != nil || keep && !slices.Equal(dirs, prev.Projects) {
		return nil, errProject
	}
	if prev != nil {
		if opts.server != "" || opts.direct != "" {
			site := prev.Server
			var err error
			if opts.server != "" {
				site, err = origin(opts.server)
			} else if opts.direct != "auto" {
				site, err = directSite(opts.direct)
			}
			if err != nil {
				return nil, err
			}
			if (opts.direct != "") != prev.Direct || site != prev.Server {
				return nil, errors.New("更换连接模式或地址请使用 -reset 重新配对")
			}
		}
		if opts.name != "" && opts.name != prev.Name {
			return nil, errors.New("修改设备名称请使用 -reset 重新配对")
		}
		s := *prev
		s.Projects, s.ReadOnly, s.FollowCodex = dirs, opts.readOnly, opts.follow
		return &s, nil
	}
	if opts.server == "" && opts.direct == "" {
		if !strings.HasPrefix(defaultRelay, "https://") {
			return nil, errServer
		}
		opts.server = defaultRelay
	}
	var site string
	if opts.direct != "" {
		site, err = directSite(opts.direct)
	} else {
		site, err = origin(opts.server)
	}
	if err != nil {
		return nil, err
	}
	if opts.name == "" {
		switch runtime.GOOS {
		case "windows":
			opts.name = "Windows 电脑"
		default:
			opts.name = "Linux 工作机"
		}
	}
	if !validName(opts.name) {
		return nil, errors.New("请使用 1 到 64 个可见字符作为设备名")
	}
	return &state{Version: stateVersion, Server: site, Direct: opts.direct != "", Name: opts.name, Projects: dirs, ReadOnly: opts.readOnly, FollowCodex: len(dirs) == 0 && !opts.readOnly, ID: link.Random(16), Secret: link.Random(32)}, nil
}

// A previous release let users leave the folder blank to pair for browsing.
// Do not change that grant until the owner explicitly opts in on this computer.
func chooseUpgrade(ctx context.Context, prev *state, opts *options, c console) error {
	if prev == nil || prev.Owner == 0 || prev.ReadOnly || prev.FollowCodex || len(prev.Projects) > 0 ||
		opts.reset || opts.readOnly || opts.follow || opts.projects != nil || opts.direct != "" || opts.server != "" || opts.lan || opts.name != "" {
		return nil
	}
	fmt.Fprintln(c.out, "这台电脑以前只允许已配对的手机浏览会话。")
	fmt.Fprintln(c.out, "开启后，这部手机可在 Codex 已信任的项目中续聊、发起任务和处理审批。")
	fmt.Fprintln(c.out, "请确认已配对的手机仍由你使用。选择会保存在这台电脑上。")
	answer, err := c.ask(ctx, "输入 1 并按回车开启，直接回车保留只读 > ", false)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// A background launch with no terminal must never opt in.
		return nil
	}
	switch answer {
	case "1":
		opts.follow = true
	case "":
		opts.readOnly = true
	default:
		return errors.New("输入无效，保留原只读权限。请重新打开连接器。")
	}
	return nil
}

func run(ctx context.Context, opts options, c console) error {
	path, err := statePath(opts.path)
	if err != nil {
		return err
	}
	lock, err := lockState(path)
	if err != nil {
		return errors.New("无法锁定配对文件，请检查是否已打开连接器及文件权限")
	}
	defer lock.Close()
	prev, err := loadState(path)
	if err != nil {
		return err
	}
	if err := chooseUpgrade(ctx, prev, &opts, c); err != nil {
		return err
	}
	s, err := prepare(ctx, opts, prev, c)
	if err != nil {
		return err
	}
	fmt.Fprintf(c.out, "设备 %s · %s\n", s.Name, s.Server)
	if opts.reset && prev != nil {
		fmt.Fprintln(c.out, "新配对将替换本机记录。请在原手机上移除旧设备。")
	}
	if s.Owner != 0 {
		if s.Direct {
			fmt.Fprintln(c.out, "已保留局域网直连。需要切换到中继时请用 -reset 重新配对。")
		}
		fmt.Fprintln(c.out, "正在连接已配对的手机。")
		s.permissions(c.out)
		if !slices.Equal(s.Projects, prev.Projects) || s.ReadOnly != prev.ReadOnly || s.FollowCodex != prev.FollowCodex {
			if err = saveState(path, s); err != nil {
				return err
			}
		}
	}
	client, err := codex.New(ctx, s.Projects, s.followsCodex())
	if err != nil {
		return errors.New("无法启动本机 Codex，请先安装 Codex CLI，确认 codex --version 可运行并检查项目路径")
	}
	defer client.Close()
	a := agent{state: s, path: path, console: c, handle: client.Handle, slots: make(chan struct{}, 8)}
	if runtime.GOOS == "windows" && s.followsCodex() && (opts.graphical || interactiveConsole()) {
		a.onReady = func() { go chooseDesktop(ctx, c, client.EnableWindowsDesktop) }
	}
	if s.Direct {
		local, err := startDirect(path, s)
		if err != nil {
			return err
		}
		defer local.close()
		a.local = local.socket
		fmt.Fprintf(c.out, "局域网直连地址 %s，请让手机与电脑在同一网络中。\n", s.Server)
		return local.run(ctx, &a)
	}
	fmt.Fprintln(c.out, "正在通过加密连接接入随行中继…")
	return a.run(ctx)
}

// This input is optional. Pairing has already finished, so this cannot
// consume any part of the phone verification code.
func chooseDesktop(ctx context.Context, c console, enable func() bool) {
	fmt.Fprintln(c.out, "可选 · Windows 桌面。允许配对手机发起桌面任务，获准的命令可访问当前登录用户的程序和文件。")
	fmt.Fprintln(c.out, "请只在手机仍由自己使用时开启。仅本次运行有效，关闭连接器即停用。")
	for ctx.Err() == nil {
		answer, err := c.ask(ctx, "需要桌面任务时输入 2 并按回车，其他情况可直接使用随行 > ", false)
		if err != nil {
			return
		}
		if answer == "2" && ctx.Err() == nil && enable() {
			fmt.Fprintln(c.out, "桌面任务已开启。手机重新进入新建会话，点「直接聊天」选择「Windows 桌面」，按提示核对命令。")
			return
		}
	}
}

func start() int {
	fmt.Println("随行 · Codex 电脑连接器 " + update.Version)
	args := os.Args[1:]
	opts, err := parse(args, os.Stdout)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	c := console{in: bufio.NewScanner(os.Stdin), out: os.Stdout}
	if err = run(ctx, opts, c); err != nil && ctx.Err() == nil {
		fmt.Fprintln(c.out, err)
		if runtime.GOOS == "windows" && len(args) == 0 {
			fmt.Fprintln(c.out, "按回车键关闭窗口")
			bufio.NewReader(os.Stdin).ReadString('\n')
		}
		return 1
	}
	fmt.Fprintln(c.out, "已断开连接")
	return 0
}

func main() { os.Exit(platformStart()) }
