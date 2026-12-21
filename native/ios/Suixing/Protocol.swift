import CryptoKit
import Foundation

struct Machine: Decodable, Identifiable, Equatable {
    let id: String
    let name: String
    let os: String
    let online: Bool
    let session: String?
    var paired: Bool = false

    enum CodingKeys: String, CodingKey {
        case id, name, os, online, session
    }

    var ready: Bool { online && paired && session != nil }
    var status: String { !paired ? "本机待配对" : (online ? "在线" : "离线") }
    var system: String { os.lowercased() == "windows" ? "Windows" : "Linux" }
}

struct Conversation: Decodable, Identifiable, Hashable {
    let id: String
    let title: String
    let project: String
    let updated: Int64
    var running: Bool
    let archived: Bool

    var date: Date { Date(timeIntervalSince1970: TimeInterval(updated)) }
}

struct Project: Decodable, Identifiable, Hashable {
    let id: String
    let path: String

    static func label(_ path: String) -> String {
        guard !path.isEmpty else { return "直接聊天" }
        return path.split(whereSeparator: { $0 == "/" || $0 == "\\" }).last.map(String.init) ?? path
    }
}

struct ConversationFolder: Identifiable {
    let id: String
    var threads: [Conversation]

    static func group(_ threads: [Conversation]) -> [Self] {
        var result: [Self] = []
        var indices: [String: Int] = [:]
        for thread in threads {
            if let index = indices[thread.project] {
                result[index].threads.append(thread)
            } else {
                indices[thread.project] = result.count
                result.append(Self(id: thread.project, threads: [thread]))
            }
        }
        return result
    }
}

struct Message: Decodable, Identifiable, Equatable {
    let id: String
    let role: String
    let text: String
}

struct Approval: Decodable, Identifiable, Equatable {
    let id: String
    let kind: String
    let detail: String
}

struct Request: Encodable {
    let op: String
    var thread: String? = nil
    var project: String? = nil
    var cursor: String? = nil
    var archived: Bool? = nil
    var search: String? = nil
    var text: String? = nil
    var turn: String? = nil
    var approval: String? = nil
    var allow: Bool? = nil
    var attachment: String? = nil
    var upload: String? = nil
    var name: String? = nil
    var size: Int? = nil
    var sha256: String? = nil
    var offset: Int? = nil
    var data: String? = nil
}

struct Reply: Decodable {
    var error: String?
    var projects: [Project]?
    var threads: [Conversation]?
    var next: String?
    var thread: Conversation?
    var messages: [Message]?
    var turn: String?
    var approvals: [Approval]?
    var canSend: Bool = false
    var received: Int?
}

struct FileAttachment {
    static let limit = 10 * 1024 * 1024
    static let chunkSize = 30 * 1024
    let name: String
    let bytes: Data
    let digest: String

    init(name: String, bytes: Data) throws {
        let invalid = CharacterSet.controlCharacters.union(.newlines).union(CharacterSet(charactersIn: "/\\:"))
        guard !name.trimmed.isEmpty, name != ".", name != "..", name.utf8.count <= 180,
              name.rangeOfCharacter(from: invalid) == nil else {
            throw AppError.detail("文件名过长或含特殊字符，请重命名后再选。")
        }
        guard (1...Self.limit).contains(bytes.count) else {
            throw AppError.detail("请选择非空文件，最大 10 MB。")
        }
        self.name = name
        self.bytes = bytes
        digest = Data(SHA256.hash(data: bytes)).hex
    }

    // Copy the selected file while the picker grant is valid. Never persist the URL.
    static func read(_ url: URL) throws -> Self {
        guard url.isFileURL else { throw AppError.detail("请选择本机或云盘中的文件。") }
        let scoped = url.startAccessingSecurityScopedResource()
        defer { if scoped { url.stopAccessingSecurityScopedResource() } }
        let info = try url.resourceValues(forKeys: [.fileSizeKey, .isRegularFileKey])
        guard info.isRegularFile != false, (info.fileSize ?? 0) <= limit else {
            throw AppError.detail("请选择不超过 10 MB 的文件。")
        }
        let input = try FileHandle(forReadingFrom: url)
        defer { try? input.close() }
        var bytes = Data()
        while let part = try input.read(upToCount: 64 * 1024), !part.isEmpty {
            try Task.checkCancellation()
            guard bytes.count + part.count <= limit else { throw AppError.detail("文件超过 10 MB。") }
            bytes.append(part)
        }
        return try Self(name: url.lastPathComponent, bytes: bytes)
    }

    func chunk(upload: String, offset: Int) -> (request: Request, end: Int) {
        let end = min(offset + Self.chunkSize, bytes.count)
        let encoded = bytes[offset..<end].base64EncodedString()
        return (Request(op: "upload", upload: upload, name: name, size: bytes.count,
                        sha256: digest, offset: offset, data: encoded), end)
    }
}

enum AppError: LocalizedError {
    case address, fingerprint, pairingCode, device, secureStorage, invalidReply, expired, detail(String)

    var errorDescription: String? {
        switch self {
        case .address: return "请输入电脑显示的完整 HTTPS 地址或连接串。"
        case .fingerprint: return "无法核对电脑证书。请从电脑重新复制包含完整指纹的连接串。"
        case .pairingCode: return "请输入电脑上显示的 12 位配对码。"
        case .device: return "电脑已离线或连接已变化，请刷新后重试。"
        case .secureStorage: return "无法访问本机配对记录，请解锁 iPhone 后重试。"
        case .invalidReply: return "无法验证回复，请核对服务地址并重新连接。"
        case .expired: return "等待确认超时，请重新发起。"
        case .detail(let message): return message
        }
    }
}

struct DeviceKeys: Codable {
    let up: Data
    let down: Data
}

struct PendingPair: Identifiable {
    let id: String
    let code: String
    let deadline: Date
}

struct ServiceProfile: Codable {
    struct Waiting: Codable {
        let deadline: Date
        let keys: DeviceKeys
    }

    let identity: String
    let token: String
    var selected: String?
    var devices: [String: DeviceKeys] = [:]
    var waiting: [String: Waiting] = [:]
    var names: [String: String] = [:]

    mutating func stage(_ pair: PendingPair, keys: DeviceKeys) throws {
        guard pair.id.isIdentifier, devices[pair.id] == nil, waiting[pair.id] == nil else {
            throw AppError.invalidReply
        }
        waiting[pair.id] = Waiting(deadline: pair.deadline, keys: keys)
    }

    // Keep confirmed keys while the computer is unreachable. Discard abandoned
    // claims only after a successful listing requested after the timeout.
    mutating func reconcile(_ machines: inout [Machine], requested: Date) -> Bool {
        var changed = false
        for i in machines.indices {
            let id = machines[i].id
            if let item = waiting.removeValue(forKey: id) {
                devices[id] = item.keys
                changed = true
            }
            machines[i].paired = devices[id] != nil
            if machines[i].paired, names[id] != machines[i].name {
                names[id] = machines[i].name
                changed = true
            }
        }
        let total = waiting.count
        waiting = waiting.filter { $0.value.deadline.addingTimeInterval(15) > requested }
        return changed || waiting.count < total
    }

    mutating func remove(_ id: String) {
        devices.removeValue(forKey: id)
        waiting.removeValue(forKey: id)
        names.removeValue(forKey: id)
        if selected == id { selected = nil }
    }
}

struct Library: Codable {
    var active: String?
    var profiles: [String: ServiceProfile] = [:]

    func profile(for address: ServiceAddress) throws -> ServiceProfile {
        if let existing = profiles[address.identity] {
            guard existing.identity == address.identity else { throw AppError.secureStorage }
            return existing
        }
        return ServiceProfile(identity: address.identity, token: "sx2_" + (try Cipher.randomHex(bytes: 32)))
    }

    mutating func forget(_ address: ServiceAddress) {
        profiles.removeValue(forKey: address.identity)
        if active == address.identity { active = nil }
    }
}

extension String {
    func isHex(length: Int) -> Bool {
        utf8.count == length && utf8.allSatisfy { (48...57).contains($0) || (97...102).contains($0) }
    }
    var isIdentifier: Bool { isHex(length: 32) }
    var isPairCode: Bool { utf8.count == 12 && utf8.allSatisfy { (48...57).contains($0) } }
    var trimmed: String { trimmingCharacters(in: .whitespacesAndNewlines) }
}

extension Data {
    var hex: String { map { String(format: "%02x", $0) }.joined() }
}
