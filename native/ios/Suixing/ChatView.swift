import SwiftUI
import UniformTypeIdentifiers

// The selection belongs only to this composer. Selecting a document does not send it.
@MainActor
final class AttachmentDraft: ObservableObject {
    @Published private(set) var file: FileAttachment?
    @Published private(set) var reading = false
    @Published private(set) var percent: Int?
    @Published private(set) var cancelling = false
    @Published private(set) var notice: String?

    func select(_ result: Result<URL, Error>) {
        guard !reading, percent == nil else { return }
        notice = nil
        guard case .success(let url) = result else {
            notice = "无法打开这个文件，请重新选择。"
            return
        }
        reading = true
        Task {
            defer { reading = false }
            do {
                file = try await Task.detached(priority: .userInitiated) {
                    try FileAttachment.read(url)
                }.value
            } catch let reason as AppError {
                notice = reason.localizedDescription
            } catch {
                notice = "无法读取这个文件，请重新选择。"
            }
        }
    }

    func remove() {
        guard percent == nil, !reading else { return }
        file = nil
        notice = nil
    }

    func cancelUpload() {
        if let percent, percent < 100 { cancelling = true }
    }

    // Only errors before submission are safe to retry without checking the thread.
    struct UploadFailed: Error {}

    func send(_ request: Request, via session: Session, on machine: Machine, scope: UUID) async throws -> Reply {
        guard let file else { return try await session.call(request, on: machine, scope: scope) }
        guard !session.isDemo, request.op == "send" || request.op == "create",
              !reading, percent == nil else { throw AppError.device }
        let upload = try Cipher.randomHex(bytes: 16)
        notice = nil
        percent = 0
        defer { percent = nil; cancelling = false }
        do {
            var offset = 0
            while offset < file.bytes.count {
                guard !cancelling else { throw CancellationError() }
                let part = file.chunk(upload: upload, offset: offset)
                let ack = try await session.call(part.request, on: machine, scope: scope)
                guard ack.received == part.end else { throw AppError.detail("附件传输未完成，请重新发送。") }
                offset = part.end
                percent = offset * 100 / file.bytes.count
            }
            try Task.checkCancellation()
            guard !cancelling else { throw CancellationError() }
        } catch {
            let cancel = Request(op: "cancelUpload", upload: upload)
            _ = try? await session.call(cancel, on: machine, scope: scope)
            let detail = error.localizedDescription
            if cancelling || error is CancellationError {
                notice = "已取消上传。"
            } else if detail.contains("不支持") || detail.contains("请求格式") || detail.contains("请求无效") {
                notice = "请将电脑连接器更新到 1.4.0 或更高版本后发送文件。"
            } else {
                notice = "附件未发送。" + detail
            }
            throw UploadFailed()
        }
        // A missing reply to the final request can still mean work has begun.
        var message = request
        message.attachment = upload
        let reply = try await session.call(message, on: machine, scope: scope)
        self.file = nil
        return reply
    }
}

struct AttachmentPicker: View {
    @ObservedObject var attachment: AttachmentDraft
    let enabled: Bool
    @State private var choosing = false

    var body: some View {
        VStack(alignment: .leading, spacing: 5) {
            HStack {
                if attachment.reading {
                    ProgressView()
                    Text("正在读取文件…")
                } else if let file = attachment.file {
                    Image(systemName: "doc")
                    VStack(alignment: .leading, spacing: 2) {
                        Text(verbatim: file.name).lineLimit(1).truncationMode(.middle)
                        if let percent = attachment.percent {
                            Text(percent == 100 ? "上传完成，正在发送…" : "上传中 \(percent)%")
                                .font(.caption).foregroundStyle(.secondary)
                        } else {
                            Text(ByteCountFormatter.string(fromByteCount: Int64(file.bytes.count), countStyle: .file))
                                .font(.caption).foregroundStyle(.secondary)
                        }
                    }
                    Spacer()
                    if let percent = attachment.percent {
                        if percent < 100 {
                            Button(attachment.cancelling ? "正在取消…" : "取消上传") { attachment.cancelUpload() }
                                .disabled(attachment.cancelling)
                        }
                    } else {
                        Button("移除") { attachment.remove() }
                    }
                } else {
                    Button { choosing = true } label: {
                        Label("添加文件", systemImage: "paperclip")
                    }.disabled(!enabled)
                    Spacer()
                    Text("每次 1 个，最大 10 MB").font(.caption).foregroundStyle(.secondary)
                }
            }
            if let notice = attachment.notice { Text(verbatim: notice).foregroundStyle(.secondary) }
        }
        .font(.footnote)
        .buttonStyle(.borderless)
        .fileImporter(isPresented: $choosing, allowedContentTypes: [.data]) { result in
            attachment.select(result)
        }
    }
}

struct ChatView: View {
    @EnvironmentObject private var session: Session
    @Environment(\.scenePhase) private var phase
    private let original: Machine
    private let scope: UUID
    private var machine: Machine {
        if let current = session.active, current.id == original.id { return current }
        return original
    }
    @State private var thread: Conversation
    @State private var messages: [Message] = []
    @State private var approvals: [Approval] = []
    @State private var reviewed: Review?
    @State private var stopping: String?
    @State private var turn: String?
    @State private var next: String?
    @State private var draft = ""
    @StateObject private var attachment = AttachmentDraft()
    @State private var error: String?
    @State private var warning: String?
    @State private var canSend = false
    @State private var loaded = false
    @State private var paged = false
    @State private var fetching = false
    @State private var writing = false
    @State private var loadID = UUID()
    @State private var lastReadSession: String?
    @State private var newest = 0
    @State private var anchor: String?
    @State private var follow = true
    @State private var showDetails = false

    init(initial: Conversation, machine: Machine, scope: UUID) {
        self.original = machine
        self.scope = scope
        _thread = State(initialValue: initial)
    }

    private struct Review: Identifiable {
        let approval: Approval
        let turn: String
        var id: String { approval.id }
    }

    private var blocked: Bool {
        writing || !machine.ready || machine != session.active || lastReadSession != machine.session ||
            session.generation != scope || error != nil || warning != nil || phase != .active
    }
    private var editable: Bool {
        !blocked && canSend && !thread.archived && !thread.running && approvals.isEmpty
    }
    private var sendable: Bool {
        editable && !attachment.reading && (!draft.trimmed.isEmpty || attachment.file != nil)
    }
    private var busy: Bool { writing || thread.running }
    private var pollID: String {
        [machine.id, machine.session ?? "", thread.id, machine.status, String(describing: phase)].joined(separator: "|")
    }

    var body: some View {
        VStack(spacing: 0) {
            if session.isDemo {
                Text("本地演示 · 不连接真实电脑").font(.caption.bold())
                    .frame(maxWidth: .infinity).padding(6)
                    .background(Color.accentColor.opacity(0.1))
            }
            transcript
            Divider()
            VStack(alignment: .leading, spacing: 10) {
                status
                if let turn {
                    ForEach(approvals) { approval in
                        Button {
                            reviewed = Review(approval: approval, turn: turn)
                        } label: {
                            HStack {
                                Label(approval.kind == "file" ? "确认文件改动" : "确认执行命令", systemImage: "shield")
                                Spacer()
                                Image(systemName: "chevron.right")
                            }
                            .padding(12)
                            .background(Color.orange.opacity(0.15), in: RoundedRectangle(cornerRadius: 14))
                        }
                        .disabled(blocked)
                    }
                }
                if !session.isDemo && !thread.archived && (canSend || attachment.file != nil || attachment.reading) {
                    AttachmentPicker(attachment: attachment, enabled: editable)
                }
                composer
            }.padding(.horizontal).padding(.vertical, 10)
        }
        .navigationTitle(thread.title).navigationBarTitleDisplayMode(.inline)
        .onDisappear { attachment.cancelUpload() }
        .toolbar {
            ToolbarItem(placement: .navigationBarTrailing) {
                Button { showDetails = true } label: { Image(systemName: "info.circle") }
                    .accessibilityLabel("会话信息")
            }
        }
        .sheet(isPresented: $showDetails) { details }
        .sheet(item: $reviewed) { review in
            ApprovalSheet(machine: machine, thread: thread, approval: review.approval) { allow in
                reviewed = nil
                guard !blocked, turn == review.turn, approvals.contains(review.approval) else {
                    warning = "审批内容已变化，请先核对最新状态。"
                    return
                }
                perform(Request(op: "decide", thread: thread.id, turn: review.turn,
                                approval: review.id, allow: allow))
            }
        }
        .confirmationDialog("停止当前任务？", isPresented: Binding(
            get: { stopping != nil },
            set: { if !$0 { stopping = nil } }
        ), presenting: stopping) { id in
            Button("停止任务", role: .destructive) {
                guard !blocked, turn == id, thread.running else { return }
                perform(Request(op: "stop", thread: thread.id, turn: id))
            }
            Button("取消", role: .cancel) {}
        } message: { _ in
            Text("已完成的文件改动会保留。")
        }
        .task(id: pollID) {
            guard !Task.isCancelled else { return }
            // A reconnect or return to the foreground invalidates all earlier reads.
            // Close confirmations until the current turn has been fetched again.
            loadID = UUID()
            fetching = false
            lastReadSession = nil
            reviewed = nil
            stopping = nil
            approvals = []
            turn = nil
            canSend = false
            guard phase == .active, machine.ready else { return }
            while !Task.isCancelled {
                await read()
                let seconds: UInt64 = busy ? 2 : (error == nil ? 10 : 5)
                do { try await Task.sleep(nanoseconds: seconds * 1_000_000_000) }
                catch { return }
            }
        }
    }

    private var transcript: some View {
        ScrollViewReader { proxy in
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 16) {
                    if next != nil {
                        Button("查看更早的消息") { Task { await read(earlier: true) } }
                            .frame(maxWidth: .infinity)
                            .disabled(fetching || writing)
                    }
                    if !loaded && fetching {
                        ProgressView().frame(maxWidth: .infinity)
                    } else if loaded && messages.isEmpty {
                        Text("暂无可显示的消息").foregroundStyle(.secondary)
                    }
                    ForEach(messages) { message in
                        MessageView(message: message).id(message.id)
                    }
                    if thread.running && approvals.isEmpty {
                        HStack {
                            ProgressView()
                            Text("Codex 正在工作…").foregroundStyle(.secondary)
                        }
                    }
                    Color.clear.frame(height: 1).id("bottom")
                        .onAppear { follow = true }
                        .onDisappear { follow = false }
                }
                .padding(16)
            }
            .scrollDismissesKeyboard(.interactively)
            .refreshable { await read() }
            .onChange(of: newest) { _ in proxy.scrollTo("bottom", anchor: .bottom) }
            .onChange(of: anchor) { value in
                if let value { proxy.scrollTo(value, anchor: .top) }
                anchor = nil
            }
            .overlay(alignment: .bottomTrailing) {
                if !follow && !messages.isEmpty {
                    Button { proxy.scrollTo("bottom", anchor: .bottom) } label: {
                        Image(systemName: "arrow.down.circle.fill").font(.title)
                            .background(Color(uiColor: .systemBackground), in: Circle())
                    }.padding().accessibilityLabel("回到最新消息")
                }
            }
        }
    }

    @ViewBuilder private var status: some View {
        if !machine.ready {
            Label("电脑已离线，请启动连接器。", systemImage: "wifi.slash").font(.footnote)
        } else if let warning {
            HStack {
                Text(verbatim: warning).font(.footnote)
                Spacer()
                Button("已核对") { self.warning = nil }
            }
        } else if let error {
            HStack {
                Text(verbatim: error).font(.footnote)
                Spacer()
                Button("重试") { Task { await read() } }
            }
        } else if thread.archived {
            Text("已归档，在电脑上恢复后可以续聊。").font(.footnote)
        } else if thread.running && turn == nil {
            Text("其他客户端正在处理此会话。").font(.footnote)
        } else if loaded && !canSend && !thread.running {
            Text("只读会话。请在电脑上确认任务状态和项目权限。").font(.footnote)
        }
    }

    private var composer: some View {
        HStack(alignment: .bottom, spacing: 10) {
            TextField("继续这段对话…", text: $draft, axis: .vertical)
                .lineLimit(1...6)
                .padding(.vertical, 10).padding(.horizontal, 14)
                .background(Color(uiColor: .secondarySystemBackground), in: RoundedRectangle(cornerRadius: 18))
                .disabled(writing || thread.archived || (!thread.running && !canSend))
                .onChange(of: draft) { value in
                    if value.unicodeScalars.count > 4000 {
                        draft = String(decoding: value.unicodeScalars.prefix(4000).map(\.value), as: UTF32.self)
                    }
                }
            if writing {
                ProgressView().frame(width: 44, height: 44)
            } else if let turn, thread.running {
                Button { stopping = turn } label: {
                    Image(systemName: "stop.circle.fill").font(.system(size: 38))
                        .frame(width: 44, height: 44)
                }
                .tint(.red).disabled(blocked).accessibilityLabel("停止任务")
            } else {
                Button {
                    guard sendable else { return }
                    perform(Request(op: "send", thread: thread.id, text: draft.trimmed))
                } label: {
                    Image(systemName: "arrow.up.circle.fill").font(.system(size: 38))
                        .frame(width: 44, height: 44)
                }
                .disabled(!sendable).accessibilityLabel("发送")
            }
        }
    }

    private var details: some View {
        NavigationStack {
            List {
                Section("电脑") { Text(verbatim: machine.name) }
                Section("项目") { Text(verbatim: thread.project).textSelection(.enabled) }
                Section("会话") { Text(verbatim: thread.title) }
                Section("状态") {
                    Text(thread.running ? "进行中" : (thread.archived ? "已归档" : (canSend ? "可继续" : "只读")))
                }
                Button("刷新对话") {
                    showDetails = false
                    Task { await read() }
                }
            }
            .navigationTitle("会话信息").navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .confirmationAction) { Button("完成") { showDetails = false } } }
        }
    }

    @MainActor
    private func read(earlier: Bool = false) async {
        guard !fetching, !writing, machine.ready, phase == .active, !Task.isCancelled else { return }
        let target = machine
        let cursor = earlier ? next : nil
        if earlier && cursor == nil { return }
        let revision = UUID()
        loadID = revision
        fetching = true
        defer { if revision == loadID { fetching = false } }
        do {
            let request = Request(op: "read", thread: thread.id, cursor: cursor)
            let result = try await session.call(request, on: target, scope: scope)
            guard revision == loadID, target == machine, !Task.isCancelled else { return }
            guard let info = result.thread, info.id == thread.id else { throw AppError.invalidReply }
            let values = result.messages ?? []
            var ids = Set(messages.map(\.id))
            if earlier {
                let older = values.filter { ids.insert($0.id).inserted }
                anchor = messages.first?.id
                messages.insert(contentsOf: older, at: 0)
                paged = true
                next = result.next == cursor ? nil : result.next
                return
            }
            if result.next != nil && !values.isEmpty && !messages.isEmpty &&
                !values.contains(where: { ids.contains($0.id) }) {
                // Reconnect after a long absence. Keep a continuous history window.
                messages = []
                paged = false
                ids.removeAll()
            }
            let scroll = !loaded || follow
            let last = messages.last
            for value in values {
                if ids.insert(value.id).inserted {
                    messages.append(value)
                } else if let index = messages.lastIndex(where: { $0.id == value.id }), messages[index] != value {
                    messages[index] = value
                }
            }
            if !paged { next = result.next }
            if scroll && (!loaded || last != messages.last) { newest += 1 }
            thread = info
            lastReadSession = target.session
            turn = result.turn
            canSend = result.canSend
            approvals = (result.approvals ?? []).filter { ["command", "file"].contains($0.kind) }
            if let reviewed, reviewed.turn != result.turn || !approvals.contains(reviewed.approval) {
                self.reviewed = nil
            }
            loaded = true
            error = nil
        } catch {
            if revision == loadID && !Task.isCancelled { self.error = error.localizedDescription }
        }
    }

    // Reserve synchronously, before the task begins. Never resend identical
    // writes after a timeout. A missing reply can still mean work has begun.
    @MainActor
    private func perform(_ request: Request) {
        guard !blocked else { return }
        let target = machine
        writing = true
        loadID = UUID()
        fetching = false
        Task {
            do {
                if request.op == "send" {
                    let result = try await attachment.send(request, via: session, on: target, scope: scope)
                    draft = ""
                    canSend = false
                    turn = result.turn
                    thread.running = true
                    follow = true
                } else {
                    _ = try await session.call(request, on: target, scope: scope)
                    if request.op == "decide" {
                        approvals.removeAll { $0.id == request.approval }
                    }
                }
            } catch is AttachmentDraft.UploadFailed {
                // The picker shows the reason. No turn was submitted.
            } catch {
                warning = error.localizedDescription + " 请先核对结果，避免重复操作。"
            }
            writing = false
            await read()
        }
    }
}

private struct MessageView: View {
    let message: Message

    var body: some View {
        switch message.role {
        case "user":
            HStack {
                Spacer(minLength: 28)
                Text(verbatim: message.text).textSelection(.enabled)
                    .padding(13).background(Color.accentColor.opacity(0.14), in: RoundedRectangle(cornerRadius: 17))
            }
        case "assistant":
            VStack(alignment: .leading, spacing: 9) {
                Label("Codex", systemImage: "terminal.fill")
                    .font(.subheadline.bold()).foregroundStyle(Color.accentColor)
                Text(verbatim: message.text).textSelection(.enabled).lineSpacing(4)
            }
        case "progress", "action", "error":
            Label {
                Text(verbatim: message.text).textSelection(.enabled)
            } icon: {
                Image(systemName: message.role == "action" ? "terminal" : "info.circle")
            }
            .font(.subheadline)
            .foregroundStyle(message.role == "error" ? Color.red : Color.secondary)
        default: EmptyView()
        }
    }
}

private struct ApprovalSheet: View {
    @Environment(\.dismiss) private var dismiss
    let machine: Machine
    let thread: Conversation
    let approval: Approval
    let decide: (Bool) -> Void

    var body: some View {
        NavigationStack {
            List {
                Section("电脑与项目") {
                    Text(verbatim: machine.name)
                    Text(verbatim: thread.project).font(.footnote).textSelection(.enabled)
                }
                Section("操作详情") {
                    Text(verbatim: approval.detail).font(.system(.footnote, design: .monospaced))
                        .textSelection(.enabled)
                }
                Section {
                    Button("仅允许这一次") { decide(true) }.disabled(approval.detail.trimmed.isEmpty)
                    Button("拒绝", role: .destructive) { decide(false) }
                }
            }
            .navigationTitle(approval.kind == "file" ? "确认文件改动" : "确认执行命令")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .cancellationAction) { Button("返回") { dismiss() } } }
        }
    }
}
