import SwiftUI

struct WorkspaceView: View {
    @EnvironmentObject private var session: Session
    @State private var showDevices = false
    @State private var showPairing = false

    var body: some View {
        NavigationStack {
            VStack(spacing: 0) {
                if session.isDemo {
                    Text("本地演示 · 示例数据").font(.caption.bold())
                        .frame(maxWidth: .infinity).padding(7)
                        .background(Color.accentColor.opacity(0.12))
                }
                if let error = session.error {
                    Button { Task { await session.refresh() } } label: {
                        Callout(text: error + " 点此刷新", symbol: "arrow.clockwise")
                    }.padding(.horizontal)
                }
                if let host = session.active {
                    InboxView(machine: host, scope: session.generation, devices: { showDevices = true })
                } else if session.loadingMachines {
                    Spacer()
                    ProgressView("正在获取电脑…")
                    Spacer()
                } else {
                    Spacer()
                    VStack(spacing: 20) {
                        Image(systemName: "desktopcomputer").font(.system(size: 54))
                            .foregroundStyle(Color.accentColor)
                        Text("随时接着电脑上的工作").font(.title3.bold())
                        Text(session.isDemo ? "退出后重进演示即可恢复示例电脑。" :
                             "连接你的 Windows 或 Linux 电脑，就能在手机上浏览和继续对话。")
                            .foregroundStyle(.secondary).multilineTextAlignment(.center)
                        if !session.isDemo {
                            Button("连接第一台电脑") { showPairing = true }
                                .buttonStyle(.borderedProminent).controlSize(.large)
                        }
                    }.padding(28)
                    Spacer()
                }
            }
            .navigationTitle("会话")
            .toolbar {
                ToolbarItem(placement: .navigationBarTrailing) {
                    Button { showDevices = true } label: { Image(systemName: "desktopcomputer") }
                        .accessibilityLabel("管理电脑")
                }
            }
            .navigationDestination(for: Conversation.self) { thread in
                if let machine = session.active {
                    ChatView(initial: thread, machine: machine, scope: session.generation)
                        .id(machine.id + thread.id)
                }
            }
        }
        .id(session.selected)
        .sheet(isPresented: $showDevices) { DevicesView() }
        .sheet(isPresented: $showPairing) {
            NavigationStack {
                PairView()
                    .toolbar {
                        ToolbarItem(placement: .cancellationAction) {
                            Button("取消") { showPairing = false }.disabled(session.connecting)
                        }
                    }
            }.interactiveDismissDisabled(session.connecting)
        }
    }
}

struct InboxView: View {
    @EnvironmentObject private var session: Session
    @Environment(\.scenePhase) private var phase
    let machine: Machine
    let scope: UUID
    let devices: () -> Void
    @State private var archived = false
    @State private var query = ""
    @State private var threads: [Conversation] = []
    @State private var loading = false
    @State private var next: String?
    @State private var error: String?
    @State private var revision = UUID()
    @State private var collapsed = Set<String>()
    @State private var composing = false
    @State private var draft = ""
    @State private var folder = ""
    @State private var warning: String?
    @State private var created: Conversation?
    @State private var openCreated = false

    private var filter: String {
        [machine.id, machine.session ?? "", machine.status, String(archived), query, String(describing: phase)]
            .joined(separator: "|")
    }

    var body: some View {
        VStack(spacing: 12) {
            Button(action: devices) {
                HStack(spacing: 10) {
                    Image(systemName: "desktopcomputer")
                    Text(verbatim: machine.name).fontWeight(.medium).lineLimit(1)
                    Spacer()
                    Circle().fill(machine.ready ? Color.green : Color.secondary)
                        .frame(width: 8, height: 8)
                    Text(verbatim: machine.status).font(.subheadline)
                    Image(systemName: "chevron.down").font(.caption)
                }
                .padding(14)
                .background(Color.accentColor.opacity(0.09), in: RoundedRectangle(cornerRadius: 14))
            }.padding(.horizontal)
            Picker("会话范围", selection: $archived) {
                Text("最近").tag(false)
                Text("已归档").tag(true)
            }.pickerStyle(.segmented).padding(.horizontal)
            List {
                if !machine.ready {
                    Callout(text: machine.paired ? "请在电脑上打开连接器，恢复连接后下拉刷新。" : "这台 iPhone 尚未配对，请打开「管理电脑」连接。")
                    Button("管理电脑", action: devices)
                } else {
                    ForEach(ConversationFolder.group(threads)) { group in
                        folderRows(group)
                    }
                    if let error {
                        Callout(text: error)
                        Button("重试") { Task { await load() } }
                    } else if loading {
                        HStack { Spacer(); ProgressView(); Spacer() }
                    } else if next != nil {
                        Button("加载更多会话") { Task { await load(more: true) } }
                    } else if threads.isEmpty {
                        Text(query.isEmpty ? (archived ? "还没有归档会话。" : "点「新建会话」开始聊天。") : "没有找到匹配的会话。")
                            .foregroundStyle(.secondary)
                    }
                }
            }
            .listStyle(.plain)
            .scrollDismissesKeyboard(.interactively)
            .refreshable {
                await session.refresh()
                await load()
            }
        }
        .searchable(text: $query, prompt: "搜索会话标题")
        .toolbar {
            ToolbarItem(placement: .navigationBarTrailing) {
                Button("新建会话") { composing = true }
            }
        }
        .sheet(isPresented: $composing, onDismiss: {
            if created != nil { openCreated = true }
        }) {
            NewConversationView(machineID: machine.id, scope: scope, draft: $draft,
                                folder: $folder, warning: $warning) { thread in
                archived = false
                query = ""
                collapsed.remove(thread.project)
                created = thread
                composing = false
            }
        }
        .navigationDestination(isPresented: $openCreated) {
            if let created {
                ChatView(initial: created, machine: machine, scope: scope)
                    .id(machine.id + created.id)
            }
        }
        .onChange(of: openCreated) { open in
            if !open { created = nil }
        }
        .onChange(of: query) { _ in collapsed.removeAll() }
        .task(id: filter) {
            guard phase == .active else { return }
            revision = UUID()
            threads = []
            next = nil
            error = nil
            loading = true
            if !query.isEmpty {
                do { try await Task.sleep(nanoseconds: 320_000_000) }
                catch { return }
            }
            await load()
        }
    }

    @ViewBuilder
    private func folderRows(_ group: ConversationFolder) -> some View {
        let folded = collapsed.contains(group.id)
        Button {
            if folded { collapsed.remove(group.id) } else { collapsed.insert(group.id) }
        } label: {
            HStack(spacing: 10) {
                Image(systemName: group.id.isEmpty ? "bubble.left" : "folder")
                    .foregroundStyle(Color.accentColor)
                VStack(alignment: .leading, spacing: 3) {
                    Text(verbatim: Project.label(group.id)).font(.headline).lineLimit(1)
                    if !group.id.isEmpty && Project.label(group.id) != group.id {
                        Text(verbatim: group.id).font(.caption).foregroundStyle(.secondary)
                            .lineLimit(1).truncationMode(.middle)
                    }
                }
                Spacer(minLength: 4)
                Text(String(group.threads.count)).font(.subheadline.monospacedDigit())
                Image(systemName: folded ? "chevron.right" : "chevron.down").font(.caption)
            }
            .padding(.vertical, 8)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .listRowBackground(Color.accentColor.opacity(0.08))
        if !folded {
            ForEach(group.threads) { thread in
                NavigationLink(value: thread) { ThreadRow(thread: thread) }
            }
        }
    }

    @MainActor
    private func load(more: Bool = false) async {
        guard machine.ready, !Task.isCancelled else { return }
        let issue = UUID()
        revision = issue
        loading = true
        error = nil
        let previous = more ? next : nil
        defer { if revision == issue { loading = false } }
        do {
            let reply = try await session.call(Request(op: "list", cursor: previous, archived: archived, search: query.trimmed),
                                               on: machine, scope: scope)
            guard revision == issue, !Task.isCancelled else { return }
            if !more { threads = [] }
            var ids = Set(threads.map(\.id))
            threads += (reply.threads ?? []).filter { ids.insert($0.id).inserted }
            next = reply.next == previous ? nil : reply.next
        } catch {
            if revision == issue && !Task.isCancelled { self.error = error.localizedDescription }
        }
    }
}

private struct NewConversationView: View {
    @EnvironmentObject private var session: Session
    @Environment(\.dismiss) private var dismiss
    @Environment(\.scenePhase) private var phase
    let machineID: String
    let scope: UUID
    @Binding var draft: String
    @Binding var folder: String
    @Binding var warning: String?
    let onCreated: (Conversation) -> Void
    @State private var projects: [Project] = []
    @State private var loadedSession: String?
    @State private var loading = false
    @State private var sending = false
    @StateObject private var attachment = AttachmentDraft()
    @State private var error: String?
    @State private var confirmRetry = false
    @State private var revision = UUID()

    private var host: Machine? {
        guard scope == session.generation, let machine = session.active, machine.id == machineID else { return nil }
        return machine
    }

    private var ready: Bool {
        guard let host, host.ready, phase == .active else { return false }
        return !loading && !sending && loadedSession == host.session
    }

    private var chosen: Project? { projects.first { $0.path == folder } }
    private var allowed: Bool {
        ready && (folder.isEmpty || chosen != nil) && !attachment.reading &&
            (!draft.trimmed.isEmpty || attachment.file != nil) && draft.unicodeScalars.count <= 4000
    }

    var body: some View {
        NavigationStack {
            Form {
                Section("当前电脑") {
                    Label(host?.name ?? "电脑已断开", systemImage: "desktopcomputer")
                }
                Section("项目文件夹") {
                    NavigationLink {
                        FolderChooser(projects: projects, folder: $folder)
                    } label: {
                        VStack(alignment: .leading, spacing: 6) {
                            Text(verbatim: Project.label(folder)).font(.headline)
                            if !folder.isEmpty {
                                Text(verbatim: folder).font(.caption).foregroundStyle(.secondary)
                            }
                        }
                    }.disabled(!ready)
                    if host?.ready != true {
                        Callout(text: "电脑已离线，连接后可以发送。")
                        Button("重新连接") { Task { await session.refresh() } }
                    } else if loading {
                        ProgressView("正在读取电脑上的项目…")
                    } else if let error {
                        Callout(text: error)
                        Button("刷新项目") { Task { await load() } }
                    } else if !folder.isEmpty && chosen == nil {
                        Callout(text: "原项目不可用，请重新选择文件夹。")
                    } else if folder.isEmpty {
                        Text(projects.isEmpty ? "可以直接聊天。电脑上暂时没有可选的项目。" :
                                "直接聊天无需指定目录。要处理项目文件，点上方选择文件夹。")
                            .font(.footnote).foregroundStyle(.secondary)
                    }
                }
                Section("第一条消息") {
                    if !session.isDemo {
                        AttachmentPicker(attachment: attachment, enabled: ready)
                    }
                    TextField("给 Codex 发消息…", text: $draft, axis: .vertical)
                        .lineLimit(4...10).disabled(sending)
                    if draft.unicodeScalars.count > 4000 {
                        Callout(text: "每次最多发送 4000 个字符。")
                    }
                    if let warning { Callout(text: warning) }
                }
            }
            .scrollDismissesKeyboard(.interactively)
            .navigationTitle("新建会话")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }.disabled(sending)
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button(sending ? "发送中…" : "发送") {
                        if warning != nil { confirmRetry = true }
                        else { Task { await send() } }
                    }.disabled(!allowed)
                }
            }
            .alert("确认再次发送？", isPresented: $confirmRetry) {
                Button("再次发送") { Task { await send() } }
                Button("取消", role: .cancel) {}
            } message: {
                Text("上次提交可能已经成功。请先在「最近」核对，避免重复新建会话。")
            }
            .task(id: host?.session) { await load() }
        }
        .interactiveDismissDisabled(sending)
        .onDisappear { attachment.cancelUpload() }
    }

    private func explain(_ error: Error) -> String {
        let text = error.localizedDescription
        if text.contains("不支持") || text.contains("请求格式") || text.contains("请求无效") {
            return "请把这台电脑的随行连接器更新到 1.3.0 或更高版本，再新建会话。"
        }
        return text
    }

    @MainActor
    private func load() async {
        let issue = UUID()
        revision = issue
        loadedSession = nil
        projects = []
        error = nil
        loading = false
        guard let host, host.ready else { return }
        loading = true
        defer { if revision == issue { loading = false } }
        do {
            let reply = try await session.call(Request(op: "projects"), on: host, scope: scope)
            guard !Task.isCancelled, revision == issue, host == self.host else { return }
            var seen = Set<String>()
            projects = (reply.projects ?? []).filter { !$0.id.isEmpty && !$0.path.isEmpty && seen.insert($0.id).inserted }
            loadedSession = host.session
        } catch {
            if revision == issue && !Task.isCancelled { self.error = explain(error) }
        }
    }

    @MainActor
    private func send() async {
        guard allowed, let host else { return }
        sending = true
        defer { sending = false }
        let request = Request(op: "create", project: chosen?.id ?? "", text: draft.trimmed)
        do {
            let reply = try await attachment.send(request, via: session, on: host, scope: scope)
            guard host == self.host, let thread = reply.thread else { throw AppError.invalidReply }
            draft = ""
            folder = ""
            warning = nil
            onCreated(thread)
        } catch is AttachmentDraft.UploadFailed {
            // Before submission the file and message can still be edited.
        } catch {
            warning = explain(error) + " 草稿已保留，请先在「最近」核对结果。"
        }
    }
}

private struct FolderChooser: View {
    let projects: [Project]
    @Binding var folder: String
    @Environment(\.dismiss) private var dismiss
    @State private var query = ""

    var body: some View {
        List {
            choice("")
            ForEach(projects.filter { query.isEmpty || $0.path.localizedCaseInsensitiveContains(query) }) { project in
                choice(project.path)
            }
        }
        .navigationTitle("选择项目")
        .searchable(text: $query, prompt: "搜索文件夹")
    }

    private func choice(_ path: String) -> some View {
        Button {
            folder = path
            dismiss()
        } label: {
            HStack {
                VStack(alignment: .leading, spacing: 4) {
                    Text(verbatim: Project.label(path)).font(.headline)
                    Text(verbatim: path.isEmpty ? "不指定项目文件夹" : path)
                        .font(.caption).foregroundStyle(.secondary)
                }
                Spacer()
                if folder == path { Image(systemName: "checkmark") }
            }
        }
    }
}

struct ThreadRow: View {
    let thread: Conversation

    var body: some View {
        HStack(spacing: 12) {
            Image(systemName: thread.archived ? "archivebox" : "bubble.left")
                .foregroundStyle(Color.accentColor)
                .frame(width: 38, height: 38)
                .background(Color.accentColor.opacity(0.1), in: RoundedRectangle(cornerRadius: 12))
            VStack(alignment: .leading, spacing: 4) {
                Text(verbatim: thread.title).font(.body).lineLimit(2)
            }
            Spacer(minLength: 2)
            VStack(alignment: .trailing, spacing: 5) {
                Text(thread.date, style: Calendar.current.isDateInToday(thread.date) ? .time : .date)
                    .font(.caption2).foregroundStyle(.secondary)
                if thread.running {
                    Text("进行中").font(.caption.bold()).foregroundStyle(Color.accentColor)
                }
            }
        }.padding(.vertical, 7)
    }
}
