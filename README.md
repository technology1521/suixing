# 随行 Suixing

<img align="right" src="web/connection.svg" width="240" alt="手机与电脑上的随行连接器配对">

用手机接着聊电脑上的 Codex 会话。扫码配对后，可以查看进度、发附件、在已授权的项目里发起任务，或在手机上核对并批准操作。

随行是独立开源项目。电脑需要另行安装并配置 Codex CLI，模型和费用沿用电脑当前账号的设置。手机无需注册随行账号。同一局域网可直连，跨网络可用默认中继或自建中继。

[下载安装包](https://suixing.codex666ai.com/) · [首次配对](QUICKSTART.txt) · [从源码构建](#从源码构建) · [自建中继](#运营方部署独立中继) · [MIT 许可](LICENSE)

## 选择平台

| 组件 | 支持范围 | 源码和说明 |
| --- | --- | --- |
| 电脑连接器 1.5.1 | Windows 和 Linux，均支持 x64、ARM64 | [连接器](cmd/companion) · [Codex 集成](internal/codex) |
| Android 1.5.1 | Android 8.0 及以上 | [构建与签名](native/android/README.md) |
| iPhone 1.4.0 | iOS 16 及以上，需在 Mac 上自行编译签名 | [Xcode 工程说明](native/ios/README.md) |
| 可选中继 | 构建脚本默认生成 Linux x64 服务端 | [中继](cmd/relay) · [部署示例](deploy) |

## 在 Linux 上从源码试用

以下命令适用于首次配对的 Linux x64 电脑。需要 Git、Go 1.23 或更高版本和已配置好的 Codex CLI。首次下载 Go 依赖需要联网。

```sh
git clone https://github.com/technology1521/suixing.git
cd suixing
go mod download
sh build.sh dist
./dist/downloads/companion-linux-amd64 -lan -read-only
```

手机和电脑接入同一局域网，在随行 App 里扫码，再在电脑上输入手机显示的 6 位核对码。**只读模式仍能浏览当前系统账号的会话和归档**，请只配对自己的设备。只读选择会保留。需要发送消息时，退出连接器后改用 `./dist/downloads/companion-linux-amd64 -follow-codex`，并核对信任范围。

不便连接手机时，可以在项目根目录运行 `(cd dist && ./relay -site http://127.0.0.1:18858)`，在另一个终端执行 `curl -fsS http://127.0.0.1:18858/mobile/health`。返回 `{"ok":true}` 表示本机中继已启动。按 Ctrl+C 停止。

## 更新随行

从 1.4.x 或更早版本升级需要手动下载一次。安卓保留原应用并覆盖安装。电脑等当前任务结束，退出旧版，使用原系统账号打开新版。配对和授权目录保存在程序外，升级后沿用。Windows 桌面任务权限只在本次运行有效。

- Windows 启动和每隔 12 小时检查更新，也可点窗口或托盘菜单的「检查更新」。确认后下载并校验，替换当前程序并重启。安装时手机会短暂断开。
- 安卓打开随行自动检查，发现新版后在会话列表显示提示。也可以打开「我的电脑」点「检查更新」。点「下载并安装」，按系统提示允许随行安装应用，再确认安装。
- Linux 使用 `./companion-linux-amd64 -check-update` 检查版本，使用 `./companion-linux-amd64 -update` 安装并手动重启连接器。ARM64 换用相应文件名。
- iPhone 版本需单独编译签名，更新由 TestFlight 或 App Store 分发。

## 手机扫码连接电脑

1. 安卓安装 `Suixing.apk`，iPhone 使用签名后的随行 App。[独立下载页](https://suixing.codex666ai.com/) 提供安卓安装包和四种连接器。默认使用随行中继，手机可以用移动网络，用户无需公网 IP、路由器端口映射或入站防火墙规则。在电脑上，用平时运行 Codex 的账号确认 `codex --version` 能运行。SSH 工作机和 WSL 分别用各自系统内的 Linux 连接器。
2. Windows 双击对应的 `companion-windows-amd64.exe` 或 `companion-windows-arm64.exe`。在可写目录中运行，窗口会直接显示配对二维码。默认沿用本机 Codex 已信任的项目。旧版只读配对第一次升级时，请在电脑上选择「保留只读」或「跟随 Codex」。命令行模式输入 1 并回车开启，直接回车保留只读。以后打开连接器会自动重连，手机重新进入会话即可。Linux 可以按下方示例运行。使用 ARM64 时文件名中的 amd64 改成 arm64。
3. 打开随行，点「扫一扫连接电脑」，允许相机权限后扫描电脑上的最新二维码。核对中继地址，点「配对电脑」。安卓可从图片识别。使用命令行方式时，也可以在手动连接页粘贴电脑输出的完整 HTTPS 连接串。二维码和连接串包含一次性配对码，3 分钟有效。未收到配对请求时，连接器最多自动更新两次，请扫最下方的新码。二维码显示不全时可将终端放大到 80 列、40 行。相机不识别随行链接时可复制连接串，内容从 https 开始，直到最后一位数字。
4. 电脑上确认项目和权限，在两分钟内输入自己手机显示的 6 位核对码。Windows 点「确认配对」，Linux 按回车。手机会自动显示这台电脑的会话。Windows 点关闭会收进系统托盘，点托盘图标恢复窗口，点「退出随行」可断开。命令行方式按 Ctrl+C 断开。以后直接再次启动即可使用原来配对。
5. 点「新建会话」，直接输入第一条消息并发送。默认「直接聊天」不需要选择文件夹。要操作文件，点「直接聊天」选择电脑已授权的项目。首页按完整路径分组，可折叠文件夹、搜索和继续历史会话。处理审批时请核对电脑、项目、完整命令和变更。手机可以停止由这台连接器发起的任务。

Linux 连接器启动时会优先连接同一用户、同一 Codex 配置目录下正在运行的本地 Codex 后台服务。桌面使用这个服务时，可以保持窗口打开，等当前任务结束再从手机继续原会话。共享会话沿用桌面的审批方式，手机发起任务时会把可写工作区收窄到当前项目，后续桌面任务也可能沿用该范围。桌面发起的任务由桌面处理审批和停止。不要在两端同时点击发送。

电脑没有可用的本地后台服务时，连接器会启动独立的 Codex 进程。若另一个进程仍占用会话，请等任务结束再退出相应窗口。若后台服务在连接器之后才启动或发生重启，请重启连接器。手机若保留上次发送失败的提示，先核对消息记录，再点提示解除暂停并重发。

```sh
chmod +x ./companion-linux-amd64
./companion-linux-amd64
```

只想允许一个指定目录时，可用 Windows PowerShell 显式限制范围。

```powershell
.\companion-windows-amd64.exe -project 'D:\work\shop'
```

## 在手机上发起 Windows 桌面任务

用已登录 Windows 桌面的普通账号打开连接器。显示「已连接」后，点「开启 Windows 桌面任务」并确认。命令行方式输入 2 并按回车。手机回到「最近」，点「新建会话」→「直接聊天」→「Windows 桌面」。旧配对无需重扫。此入口仅在连接器跟随 Codex 且本次运行已开启时可用，只读配对和手动指定项目范围的连接器不会显示入口。

可以先试「请打开计算器，告诉我是否看见窗口」。桌面任务沿用 Codex 的按需审批。需要审批时，手机会显示命令和原因。只确认你看得懂且符合本次需求的命令。获准的命令可能在沙箱外操作当前账号的桌面和文件。退出随行会停用此入口，不会撤回已经执行的操作。普通「直接聊天」仍不执行命令。

Windows 沙箱可能把应用窗口隔离。是否能看到窗口取决于 Codex 版本、系统策略、应用权限和当前桌面登录状态。若电脑处于锁屏或登录页，请先在电脑上完成解锁和应用登录。连接器无法替你登录应用。

## 从手机发送附件

新建会话或打开可续聊的会话，选择文件后点「发送」。每次可发一个非空文件，最大 10 MB。手机与连接器都需 1.4.0 或更高版本，旧配对可继续用。文件分块加密传输，电脑核对整份文件的 SHA-256 后才交给 Codex。取消或中断的上传不会发起任务。
直接聊天支持 PNG、JPEG、UTF-8 文本、源代码和 DOCX 正文。文件正文预览最多 48 KiB，超出时会提示截断。图片需要模型支持视觉输入。可操作文件的项目会话还能接收 PDF、表格、压缩包等原文件，能否解析取决于电脑上的工具。原件存放在电脑用户缓存的随行专用临时目录，连接器正常退出时清理，未发送的分块暂存在内存中约 10 分钟。发给模型的内容和图片会进入 Codex 会话历史。

## 可选的局域网直连

首次启动时使用 `-lan` 可选择局域网直连。已配对的直连电脑会自动恢复连接，切换到中继使用 `-reset` 重新配对。若有多个可用网卡，请选择手机能访问的地址。使用命令行参数 `-direct auto` 时自动选择首选网卡。

直连仅在选中的内网 IPv4 上提供带证书指纹的 HTTPS，默认 TCP 端口 18859。自动选择不正确时可用 `-direct 192.168.1.20:18859` 指定实际的电脑内网地址。如果连接失败，请检查两端是否能互访、路由器是否启用访客隔离、手机是否允许访问局域网，以及系统防火墙是否允许该应用的专用网络通信。电脑地址改变、换手机、清理 App 数据或更换模式后，请用 `-reset` 重新配对。直连证书有效期 5 年，到期后重新配对。

## 多台电脑和权限

- 在每台电脑上分别启动连接器。同一个独立中继可按手机切换最多 16 台电脑。不同直连地址分别列在「已保存的服务」中。每个连接器配置一次绑定一台手机。
- 默认可看本机当前系统用户的普通 Codex 会话及归档。自动模式下，连接器从 Codex 读取项目信任设置，用会话原目录或其所在的 Git 仓库根目录核对。未信任、无法核实或已归档的会话只读。在电脑的 Codex 里信任项目后，手机重新进入会话即可。撤销信任后不能再发起任务或批准待处理操作，已经开始的任务可手动停止。
- 只在个人系统账号下运行。用 `-read-only` 或 `-project=` 保持只读。用 `-project` 指定目录及其子目录，可重复传入。旧版手动指定过的目录会保留。用 `-follow-codex` 恢复自动模式。以上设置在本机保留，均不会隐藏其他项目的会话。
- 会话来自 Codex app-server。已在 Linux CLI 0.177.4 测试。支持搜索、翻页、文本与动作摘要、任务进度、单次审批和停止。归档只读，先在电脑上恢复再续聊。临时会话、内部代理和私有推理不显示。超长消息会注明截断，图片音频显示为占位。新建会话需手机和连接器都更新到 1.3.0 或更高版本，保留现有配对。
- 「直接聊天」使用随行本机配置目录下的 chat 子目录，使用只读沙箱并关闭执行环境。无需信任任何项目。该类会话同样由本机 Codex 保存，沿用电脑当前账号及模型配置。电脑设为只读配对时，只允许浏览。
- 续聊旧会话时，连接器只使用当前会话已核验的项目目录。Codex 可能将本次项目范围保存为此会话后续的工作区。若电脑端只提供只读沙箱，手机可继续聊天，本轮禁止本机执行与审批。要恢复文件操作，请先在电脑上为 Codex 设置好沙箱并重启连接器。
- 电脑按 workspace-write 沙箱和 on-request 审批策略继续会话。本地授权限制发起任务的目录。文件读取能力由电脑上 Codex 沙箱与工具决定，命令提权可能超出沙箱。网络中断时先刷新原会话核对执行结果，再决定是否重发。停止任务不会撤回已写入的文件。
- 安卓使用系统 Keystore 保护配对密钥，iPhone 使用钥匙串，Windows 通过 DPAPI 保护连接器记录，Linux 文件权限为 0600。默认保存在系统用户配置目录下的 suixing 文件夹。独立版采用新的存储位置。电脑文件、证书私钥、连接串和截图中的配对码都不宜分享。
- 手机解绑后电脑连接断开。只删除本机记录会清除手机密钥，服务端的绑定记录仍保留。手机丢失时，在电脑停止连接器并使用 `-reset` 重新配对。电脑关闭连接器后，手机不能再发起新请求。更换配置前可先解绑，以清理中继设备列表。

## 运营方部署独立中继

已使用随行默认中继的用户无需部署。运营方可在构建时设置 `SUIXING_ORIGIN=https://relay.example.com`，使所有电脑端使用自己的地址。请同时更新服务器配置的源地址。独立中继可以运行在一台自有 Linux x64 服务器上，使用自己的 HTTPS 域名，不依赖原业务系统。请使用受信任的服务地址。中继转发加密消息，能看到设备名、系统类型、在线状态和通信时间，不保存聊天正文。设备标识只用于配对，访问隔离依据完整手机凭据摘要。会话和任务消息通过 P-256 ECDH、HKDF-SHA256 和 AES-256-GCM 保护。模型请求由电脑上已有渠道处理。

1. 在一台独立服务器上将打包的 relay、web、downloads、LICENSE 和 licenses 放到 /opt/suixing，确保服务可读，relay 可执行。将 deploy/suixing.service 放入 /etc/systemd/system，将 deploy/suixing.conf.example 另存为 /etc/suixing.conf，并把示例地址换成真实 HTTPS 源，域名小写，不含路径或尾斜杠。
2. 在这个专用域名配置 HTTPS 和 WebSocket 代理。可使用 deploy/suixing.nginx.conf 或 deploy/Caddyfile，指向本机 127.0.0.1:18858。按环境替换域名与证书路径，检查配置通过后平滑加载。服务启用 -proxy-ip 时，必须由本机反代覆盖 X-Real-IP，用于限制配对尝试。保密 Authorization、连接串和请求体，避免记录敏感信息。
3. 重新加载 systemd 后启动 suixing.service，确认 `/mobile/health` 返回成功。中继使用单进程，设备表在 /var/lib/suixing/devices.json，不要多实例共享同一设备表。网络时间需同步。门户根路径提供 App 和连接器下载，独立中继按手机配对，无业务账号门槛。
4. 默认使用构建时指定的中继。手动指定自有中继的 Linux 示例为 `./companion-linux-amd64 -server https://relay.example.com -project /home/me/shop`。已配对直连的电脑请先解绑并加 `-reset`。手机扫描或粘贴后，仍需在电脑核对 6 位数字。电脑主动连接中继，无需对公网开放端口。

## 从源码构建

需要 Go 1.23+。在根目录执行 `sh build.sh` 得到 Linux x64 中继、Windows/Linux x64 和 ARM64 连接器以及下载页。安卓构建见 [Android 说明](native/android/README.md)，iPhone 需要带有 Xcode 16+ 和签名环境的 Mac，见 [iOS 说明](native/ios/README.md)。Windows 文件用于测试，公开分发前可使用自己的代码签名证书。

仅检查 Go 代码可执行 `go test -race ./...` 和 `go vet ./...`。构建带有 Android 安装包的完整目录时，请先设置 `JAVA_HOME`、`ANDROID_SDK_ROOT` 和仓库外的 `SUIXING_SIGNING_DIR`，然后在项目根目录执行以下命令。

```sh
sh native/android/build.sh
SUIXING_APK=native/android/build/Suixing.apk sh build.sh dist
sh native/android/test/run-scan.sh
sh native/android/test/run-updates.sh
python3 test/android/run.py dist
```

如有专用 Android 模拟器，可把以下命令中的 `emulator-5554` 换为对应序列号。

```sh
python3 test/android/emulator.py dist emulator-5554
python3 test/android/app.py dist emulator-5554
```

测试需要 Python 3、OpenSSL、Codex CLI、JDK 17 与 Android SDK（含命令行工具）。`app.py` 在模拟器上安装构建出的 APK，用系统配对链接和真实连接器确认原会话续聊与写入临时文件。测试使用本机模拟模型，所有测试会话和项目位于临时目录。

### 发布自己的更新

**`SUIXING_ORIGIN` 只改变默认中继。** 自行发行客户端时，请同时修改 [电脑端](internal/update/update.go) 和 [Android 端](native/android/src/com/codex666ai/suixing/SignedUpdate.java) 的更新地址，在 `internal/update/` 与 `native/android/assets/` 放置同一份自有 `update-public.der`。签名私钥和 Android 签名目录始终保存在仓库外。

发行前同步递增 AndroidManifest.xml、internal/update/update.go 和 Windows 图标资源脚本中的版本及构建号，重新生成资源并构建各安装包。用 apksigner 核对 Android 证书连续性，确认包名和构建号正确。Windows 如需 Authenticode 签名，请在生成 SHA256SUMS 和更新清单前完成。下例使用单独保管在仓库和发行目录之外的 RSA 发布私钥。

```sh
python3 deploy/sign_updates.py dist --key "$SUIXING_OTA_KEY" --notes '本次更新说明'
```

将 `dist/downloads` 中的文件和下载页发布到自己的站点，最后原子替换 `dist/web/updates.json` 对应的线上清单。清单包含版本、构建号、五个文件的大小和 SHA-256，客户端先用内置公钥核验签名。更换公钥前需用原签名发布过渡版本。

## 许可

随行的原创代码和文档采用 [MIT 许可证](LICENSE)。第三方组件保留各自的许可和版权声明。

- [coder/websocket](licenses/websocket.txt)（ISC）和 [go-qrcode](licenses/go-qrcode.txt)（MIT）。
- Android 扫码使用 ZXing Core 3.5.3，见 [来源与归属](native/android/assets/ZXING-NOTICE.txt) 和 [Apache-2.0 许可证](native/android/assets/Apache-2.0.txt)。
