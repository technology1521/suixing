import SwiftUI

@main
@MainActor
struct SuixingApp: App {
    @StateObject private var session = Session()
    @Environment(\.scenePhase) private var phase
    @State private var invitation: PairInvitation?
    @State private var linkError: String?

    var body: some Scene {
        WindowGroup {
            Group {
                if !session.hasWorkspace {
                    NavigationStack { PairView() }
                        .id(session.generation)
                } else {
                    WorkspaceView()
                        .id(session.generation)
                }
            }
            .tint(Color.accentColor)
            .environmentObject(session)
            .task(id: "\(session.generation)-\(phase)-\(session.pending?.id ?? "")-\(invitation?.id.uuidString ?? "")") {
                guard !Task.isCancelled else { return }
                session.setForeground(phase == .active)
                guard phase == .active, session.service != nil, invitation == nil else { return }
                while !Task.isCancelled {
                    await session.refresh()
                    do { try await Task.sleep(nanoseconds: session.pending == nil ? 12_000_000_000 : 1_600_000_000) }
                    catch { return }
                }
            }
            .onOpenURL { url in
                guard invitation == nil, !session.connecting else { return }
                guard session.pending == nil else {
                    linkError = "请先完成当前电脑的配对。"
                    return
                }
                do {
                    invitation = try PairInvitation(link: url.absoluteString)
                } catch {
                    linkError = "二维码格式不正确，请重新扫描电脑上的随行配对码。"
                }
            }
            .sheet(item: $invitation) { incoming in
                NavigationStack {
                    PairView(invitation: incoming) { invitation = nil }
                        .toolbar {
                            ToolbarItem(placement: .cancellationAction) {
                                Button("取消") { invitation = nil }.disabled(session.connecting)
                            }
                        }
                }
                .environmentObject(session)
                .interactiveDismissDisabled(session.connecting)
            }
            .alert("无法打开配对码", isPresented: Binding(
                get: { linkError != nil }, set: { if !$0 { linkError = nil } }
            )) {
                Button("知道了") { linkError = nil }
            } message: {
                Text(verbatim: linkError ?? "")
            }
            .overlay {
                if phase != .active {
                    Color(uiColor: .systemBackground).ignoresSafeArea()
                        .overlay { Brand() }
                }
            }
        }
    }
}

struct Brand: View {
    var body: some View {
        HStack(spacing: 12) {
            Image(systemName: "terminal.fill")
                .font(.title)
                .foregroundStyle(Color.accentColor)
            Text("随行").font(.title.bold())
            Text("· Codex").foregroundStyle(.secondary)
        }
    }
}

struct Callout: View {
    let text: String
    var symbol = "info.circle"
    var body: some View {
        Label {
            Text(verbatim: text).frame(maxWidth: .infinity, alignment: .leading)
        } icon: {
            Image(systemName: symbol)
        }
        .font(.subheadline)
        .padding(13)
        .background(Color.accentColor.opacity(0.1), in: RoundedRectangle(cornerRadius: 14))
    }
}

struct NumberCard: View {
    let digits: String
    let instruction: String
    var body: some View {
        VStack(spacing: 12) {
            Text(verbatim: digits)
                .font(.system(size: 40, weight: .bold, design: .rounded))
                .monospacedDigit().tracking(5)
                .foregroundStyle(Color.accentColor)
                .accessibilityLabel(digits.map { String($0) }.joined(separator: " "))
            Text(verbatim: instruction)
                .font(.subheadline).foregroundStyle(.secondary)
        }
        .multilineTextAlignment(.center)
        .padding(20)
        .frame(maxWidth: .infinity)
        .background(Color.accentColor.opacity(0.09), in: RoundedRectangle(cornerRadius: 20))
    }
}
