import SwiftUI

struct DevicesView: View {
    @EnvironmentObject private var session: Session
    @Environment(\.dismiss) private var dismiss
    @State private var removing: Removal?
    @State private var busy = false

    private struct Removal: Identifiable {
        let id: String
        let name: String
        let remote: Bool
    }

    var body: some View {
        NavigationStack {
            List {
                if let service = session.service {
                    Section("当前连接") { ServiceLabel(address: service) }
                } else {
                    Text("本地演示使用示例数据，操作不会发送至真实电脑。")
                        .font(.subheadline).foregroundStyle(.secondary)
                }
                Section {
                    if !session.isDemo {
                        NavigationLink {
                            PairView(startScanning: true)
                        } label: {
                            Label("扫一扫连接电脑", systemImage: "qrcode.viewfinder")
                                .font(.headline).foregroundStyle(Color.accentColor)
                        }
                    }
                    ForEach(session.machines) { machine in
                        row(machine)
                    }
                    if !session.isDemo {
                        NavigationLink {
                            PairView()
                        } label: {
                            Label("手动连接电脑", systemImage: "plus.circle")
                        }
                    }
                } header: {
                    Text("我的电脑")
                } footer: {
                    if session.machines.contains(where: { !$0.paired }) {
                        Text("「本机待配对」表示 iPhone 已没有这台电脑的密钥。请在电脑上重新配对。")
                    }
                }
                if !session.missingComputers.isEmpty, let address = session.service {
                    Section("仅保存在本机") {
                        ForEach(session.missingComputers, id: \.self) { id in
                            let name = session.library.profiles[address.identity]?.names[id] ?? id
                            Button("删除「\(name)」的本机配对", role: .destructive) {
                                removing = Removal(id: id, name: name, remote: false)
                            }
                        }
                    }
                }
                if let error = session.error { Callout(text: error) }
                if !session.isDemo {
                    SavedServices()
                }
                Button(session.isDemo ? "退出演示" : "回到连接页") {
                    session.closeWorkspace()
                }
            }
            .disabled(busy)
            .refreshable { await session.refresh() }
            .navigationTitle("管理电脑").navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button("完成") { dismiss() }.disabled(busy) } }
            .alert(item: $removing) { item in
                Alert(title: Text(item.remote ? "解绑这台电脑？" : "只删除本机配对？"),
                      message: Text(item.remote ? "「\(item.name)」将断开连接，电脑里的会话和文件会保留。" :
                                    "将从这台 iPhone 删除「\(item.name)」的密钥。服务端仍会保留绑定，再次连接需要重新配对。"),
                      primaryButton: .destructive(Text(item.remote ? "解绑" : "删除")) {
                          busy = true
                          Task {
                              await session.forget(item.id, remote: item.remote)
                              busy = false
                          }
                      },
                      secondaryButton: .cancel(Text("取消")))
            }
        }
        .interactiveDismissDisabled(busy || session.connecting)
    }

    private func row(_ machine: Machine) -> some View {
        HStack(spacing: 12) {
            Button {
                session.select(machine.id)
                dismiss()
            } label: {
                HStack {
                    Image(systemName: "desktopcomputer").foregroundStyle(Color.accentColor)
                    VStack(alignment: .leading) {
                        Text(verbatim: machine.name).lineLimit(2)
                        Text("\(machine.system) · \(machine.status)")
                            .font(.caption).foregroundStyle(.secondary)
                    }
                    Spacer()
                    if session.selected == machine.id {
                        Image(systemName: "checkmark").foregroundStyle(Color.accentColor)
                    }
                }.contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .disabled(!machine.paired)
            Menu {
                Button("解绑电脑", role: .destructive) {
                    removing = Removal(id: machine.id, name: machine.name, remote: true)
                }
                if machine.paired && !session.isDemo {
                    Button("只删除本机配对", role: .destructive) {
                        removing = Removal(id: machine.id, name: machine.name, remote: false)
                    }
                }
            } label: {
                Image(systemName: "ellipsis.circle").frame(width: 44, height: 44)
            }
            .accessibilityLabel("管理「\(machine.name)」")
            .buttonStyle(.borderless)
        }
    }
}

private struct ServiceLabel: View {
    let address: ServiceAddress

    var body: some View {
        VStack(alignment: .leading, spacing: 5) {
            Label(address.origin, systemImage: address.pin == nil ? "lock" : "lock.shield")
                .lineLimit(2).font(.subheadline.bold())
            if let pin = address.pin {
                Text("证书指纹 \(pin.prefix(12))…\(pin.suffix(8))")
                    .font(.caption.monospaced()).foregroundStyle(.secondary)
            }
        }
    }
}

private struct SavedServices: View {
    @EnvironmentObject private var session: Session
    @State private var removing: ServiceAddress?

    var body: some View {
        Section("已保存的连接") {
            ForEach(session.savedServices, id: \.identity) { address in
                HStack {
                    Button {
                        session.open(address)
                    } label: {
                        ServiceLabel(address: address)
                    }
                    .buttonStyle(.plain)
                    .disabled(address == session.service)
                    Spacer()
                    Menu {
                        Button("删除此连接和本机配对", role: .destructive) {
                            removing = address
                        }
                    } label: {
                        Image(systemName: "ellipsis.circle").frame(width: 44, height: 44)
                    }.buttonStyle(.borderless).accessibilityLabel("管理已保存的连接")
                }
            }
        }
        .confirmationDialog("删除这个连接的全部本机配对？", isPresented: Binding(
            get: { removing != nil }, set: { if !$0 { removing = nil } }
        ), titleVisibility: .visible, presenting: removing) { address in
            Button("从 iPhone 删除", role: .destructive) { session.erase(address) }
            Button("取消", role: .cancel) {}
        } message: { address in
            Text("将移除 \(address.origin) 的本机凭证和所有电脑密钥。服务端会保留绑定，重新连接需要再次配对。")
        }
    }
}

struct PairView: View {
    @EnvironmentObject private var session: Session
    @Environment(\.scenePhase) private var phase
    @State private var input = ""
    @State private var code = ""
    @State private var error: String?
    @State private var submitted = false
    @State private var launchScanner: Bool
    @State private var scanning = false
    @State private var scanned = false
    @State private var scannerResult: PairScanner.Result?
    @FocusState private var typing: Field?
    private enum Field: Hashable { case address, code }

    private let preview: Bool
    private let paired: () -> Void

    init(invitation: PairInvitation? = nil, startScanning: Bool = false, paired: @escaping () -> Void = {}) {
        preview = invitation != nil
        _launchScanner = State(initialValue: startScanning)
        self.paired = paired
        _input = State(initialValue: invitation?.address.identity ?? "")
        _code = State(initialValue: invitation?.code ?? "")
    }

    private var inputBinding: Binding<String> {
        Binding(get: { input }, set: { value in
            error = nil
            scanned = false
            if let parsed = try? ConnectionInfo(value), let incoming = parsed.code {
                input = parsed.address.identity
                code = incoming
            } else {
                if input != value { code = "" }
                input = value
            }
        })
    }

    private var address: ServiceAddress? { (try? ConnectionInfo(input))?.address }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 20) {
                if session.service == nil { Brand().padding(.top, 12) }
                if let pending = session.pending {
                    NumberCard(digits: pending.code, instruction: "请在自己的电脑上核对项目，输入这 6 位数字并回车确认。")
                    if let service = session.service { ServiceLabel(address: service) }
                    HStack {
                        ProgressView()
                        Text("等待电脑确认，请在 2 分钟内完成。").font(.subheadline)
                    }
                    Button("回到连接页") { session.closeWorkspace() }
                } else {
                    fields
                    if session.service == nil && !preview {
                        Button("体验本地演示") { session.tryDemo() }
                            .frame(maxWidth: .infinity)
                            .disabled(session.connecting || submitted)
                        if !session.savedServices.isEmpty {
                            Divider()
                            SavedServices().disabled(session.connecting || submitted)
                        }
                    }
                }
                if let message = error ?? ((preview || scanned) ? nil : session.error) {
                    Callout(text: message, symbol: "exclamationmark.circle")
                }
            }
            .padding(22).frame(maxWidth: 550)
        }
        .scrollDismissesKeyboard(.interactively)
        .navigationTitle(session.service == nil ? "" : "连接电脑")
        .navigationBarTitleDisplayMode(.inline)
        .navigationBarBackButtonHidden(session.connecting || submitted)
        .onAppear {
            if input.isEmpty && !preview { input = session.service?.identity ?? "" }
            if launchScanner {
                launchScanner = false
                openScanner()
            }
        }
        .fullScreenCover(isPresented: $scanning, onDismiss: finishScanning) {
            PairScanner { result in
                scannerResult = result
                scanning = false
            }
        }
        .overlay {
            if phase != .active {
                Color(uiColor: .systemBackground).ignoresSafeArea().overlay { Brand() }
            }
        }
    }

    private func openScanner() {
        guard !submitted, !session.connecting, session.pending == nil else { return }
        typing = nil
        scannerResult = nil
        scanning = true
    }

    private func finishScanning() {
        defer { scannerResult = nil }
        guard let scannerResult, !submitted, !session.connecting, session.pending == nil else { return }
        switch scannerResult {
        case .cancel:
            break
        case .manual:
            typing = .address
        case .scanned(let invitation):
            input = invitation.address.identity
            code = invitation.code
            error = nil
            scanned = true
        }
    }

    private var fields: some View {
        VStack(alignment: .leading, spacing: 16) {
            Text(session.service == nil ? "连接你的电脑" : "添加电脑")
                .font(.largeTitle.bold())
            if preview || scanned {
                Callout(text: "请核对电脑显示的地址和配对码。点「配对电脑」后才会连接。", symbol: "qrcode")
                Button(action: openScanner) {
                    Label("重新扫码", systemImage: "qrcode.viewfinder")
                }
            } else {
                Button(action: openScanner) {
                    Label("扫一扫连接电脑", systemImage: "qrcode.viewfinder")
                        .font(.headline).frame(maxWidth: .infinity)
                }
                .buttonStyle(.borderedProminent).controlSize(.large)
                Text("先打开电脑上的随行连接器。也可以在下方粘贴完整连接串，或手动填写地址和配对码。")
                    .font(.subheadline).foregroundStyle(.secondary)
            }
            VStack(alignment: .leading, spacing: 8) {
                HStack {
                    Label("随行服务地址", systemImage: "link").font(.headline)
                    Spacer()
                    PasteButton(payloadType: String.self) { values in
                        guard let text = values.first, !submitted, !session.connecting else { return }
                        guard text.utf8.count <= 1024, (try? ConnectionInfo(text)) != nil else {
                            error = "请粘贴电脑上的完整连接串或服务地址。"
                            return
                        }
                        inputBinding.wrappedValue = text
                        typing = nil
                    }
                }
                TextField("https:// 或完整连接串", text: inputBinding, axis: .vertical)
                    .lineLimit(1...5)
                    .keyboardType(.URL)
                    .textInputAutocapitalization(.never).autocorrectionDisabled()
                    .textFieldStyle(.roundedBorder)
                    .focused($typing, equals: .address)
                if let address {
                    Text(verbatim: (address.isLocalComputer ? "局域网直连  " : "中继连接  ") + address.origin)
                        .font(.subheadline.bold()).fixedSize(horizontal: false, vertical: true)
                    if address.isLocalComputer {
                        Text("请让 iPhone 和电脑接入能互访的局域网。使用手机流量时，请扫电脑上的中继二维码。")
                            .font(.footnote).foregroundStyle(.secondary)
                    }
                    if let pin = address.pin {
                        Text("请与电脑上的证书指纹核对").font(.caption).foregroundStyle(.secondary)
                        Text(verbatim: pin).font(.caption.monospaced()).textSelection(.enabled)
                    }
                }
            }
            VStack(alignment: .leading, spacing: 8) {
                Label("电脑配对码", systemImage: "number").font(.headline)
                TextField("12 位数字", text: $code)
                    .keyboardType(.numberPad).textContentType(.oneTimeCode)
                    .font(.title2.monospacedDigit()).textFieldStyle(.roundedBorder)
                    .focused($typing, equals: .code)
                    .onChange(of: code) { value in
                        if !submitted { error = nil }
                        code = value.filter { !$0.isWhitespace && $0 != "-" }
                    }
                if !code.isEmpty && !code.isPairCode {
                    Text("配对码需要 12 位数字。").font(.footnote).foregroundStyle(.secondary)
                }
            }
            Button(action: connect) {
                Label(submitted ? "正在配对…" : "配对电脑", systemImage: "desktopcomputer")
                    .frame(maxWidth: .infinity)
            }
            .buttonStyle(.borderedProminent).controlSize(.large)
            .disabled(!code.isPairCode || input.trimmed.isEmpty)
            Text("配对后可以浏览普通会话和归档。只有电脑上选定的项目允许续聊。")
                .font(.footnote).foregroundStyle(.secondary)
        }
        .disabled(submitted || session.connecting)
    }

    private func connect() {
        guard !submitted else { return }
        do {
            let parsed = try ConnectionInfo(input)
            let digits = parsed.code ?? code
            guard digits.isPairCode else { throw AppError.pairingCode }
            typing = nil
            submitted = true
            error = nil
            input = parsed.address.identity
            code = ""
            Task {
                do {
                    try await session.pair(address: parsed.address, code: digits)
                    paired()
                }
                catch { self.error = error.localizedDescription }
                submitted = false
            }
        } catch { self.error = error.localizedDescription }
    }
}
