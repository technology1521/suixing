import Foundation

// This in-memory workspace never constructs a URL or touches the Keychain.
struct Demo {
    var machines = [
        Machine(id: "home", name: "办公电脑", os: "windows", online: true, session: "demo", paired: true),
        Machine(id: "lab", name: "开发工作机", os: "linux", online: true, session: "demo", paired: true)
    ]
    private var items: [String: Reply] = [:]

    init() {
        let examples: [(String, String, String, String, String, Bool)] = [
            ("home", "修复购物车数量同步", "D:\\Projects\\storefront", "改数量后，结算页显示的还是旧数据。",
             "已修复结算页的缓存刷新逻辑。可以继续让我跑一次测试。", false),
            ("home", "整理本周用户反馈", "D:\\Projects\\feedback", "请整理上周的反馈。",
             "已经按搜索、支付和通知分类，搜索超时有 8 条。", false),
            ("home", "新用户引导页适配", "D:\\Projects\\storefront", "看看小屏布局。",
             "按钮已移到键盘上方，可以继续检查横屏。", false),
            ("home", "归档上月报告", "D:\\Projects\\reports", "整理上个月的数据。", "报告已归档。", true),
            ("lab", "检查构建日志", "/work/build", "最近的构建恢复了吗？", "最近三次构建均已成功。", false),
            ("lab", "订单页性能调优", "/work/orders", "看看响应时间。", "主要耗时集中在汇总查询。", false)
        ]
        for (index, sample) in examples.enumerated() {
            let (host, title, path, question, answer, archived) = sample
            let id = host + "-" + String(index)
            let thread = Conversation(id: id, title: title, project: path,
                                      updated: Int64(Date().timeIntervalSince1970) - Int64(index * 3200 + 180),
                                      running: false, archived: archived)
            items[id] = Reply(thread: thread, messages: [
                Message(id: "m1", role: "user", text: question),
                Message(id: "m2", role: "assistant", text: answer)
            ], canSend: !archived)
        }
    }

    mutating func call(_ request: Request, machine: String) throws -> Reply {
        if request.op == "projects" || request.op == "create" {
            let paths = Set(items.values.compactMap(\.thread).filter {
                $0.id.hasPrefix(machine + "-") && !$0.archived && !$0.project.isEmpty
            }.map(\.project))
            let projects = paths.sorted().enumerated().map {
                Project(id: machine + "-project-" + String($0.offset), path: $0.element)
            }
            if request.op == "projects" { return Reply(projects: projects) }
            guard let text = request.text?.trimmed, !text.isEmpty else { throw AppError.invalidReply }
            let path: String
            if let id = request.project, !id.isEmpty {
                guard let chosen = projects.first(where: { $0.id == id }) else { throw AppError.device }
                path = chosen.path
            } else { path = "" }
            let id = machine + "-" + UUID().uuidString
            let thread = Conversation(id: id, title: String(text.prefix(80)), project: path,
                                      updated: Int64(Date().timeIntervalSince1970), running: false, archived: false)
            items[id] = Reply(thread: thread, messages: [
                Message(id: "m1", role: "user", text: text),
                Message(id: "m2", role: "assistant", text: "已收到你的第一条消息。这是本地演示，你可以继续聊。")
            ], canSend: true)
            return Reply(thread: thread)
        }
        if request.op == "list" {
            let search = request.search ?? ""
            let list = items.values.compactMap(\.thread).filter {
                $0.id.hasPrefix(machine + "-") && $0.archived == (request.archived ?? false)
                  && (search.isEmpty || $0.title.localizedCaseInsensitiveContains(search))
            }.sorted { $0.updated > $1.updated }
            return Reply(threads: list)
        }
        guard let id = request.thread, id.hasPrefix(machine + "-"),
              var reply = items[id] else { throw AppError.device }
        switch request.op {
        case "read": break
        case "send":
            guard reply.canSend, let text = request.text else { throw AppError.device }
            reply.messages?.append(Message(id: UUID().uuidString, role: "user", text: text))
            reply.messages?.append(Message(id: UUID().uuidString, role: "progress",
                                           text: "已收到消息。试着批准或拒绝一次模拟测试。"))
            reply.thread?.running = true
            reply.canSend = false
            reply.turn = UUID().uuidString
            reply.approvals = [Approval(id: UUID().uuidString, kind: "command", detail: "仅模拟项目测试\n\nnpm test")]
        case "stop", "decide":
            guard let turn = reply.turn, turn == request.turn else { throw AppError.device }
            let answer = request.op == "stop" ? "模拟任务已停止。" :
                (request.allow == true ? "模拟测试完成，12 项通过。没有操作真实电脑。" : "已取消这次模拟测试。")
            reply.messages?.append(Message(id: UUID().uuidString, role: "assistant", text: answer))
            reply.thread?.running = false
            reply.canSend = true
            reply.turn = nil
            reply.approvals = []
        default: throw AppError.invalidReply
        }
        items[id] = reply
        return reply
    }
}
