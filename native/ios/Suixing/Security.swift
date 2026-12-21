import Foundation
import CryptoKit
import Security

// A Keychain item can survive deleting the app. A non-secret, non-migrating
// installation identifier prevents a new install from reusing the old tokens.
enum Vault {
    static func installation() throws -> String {
        do {
            let files = FileManager.default
            let dir = try files.url(for: .applicationSupportDirectory, in: .userDomainMask, appropriateFor: nil, create: true)
            var url = dir.appendingPathComponent("installation-v2")
            if files.fileExists(atPath: url.path) {
                let text = try String(contentsOf: url, encoding: .utf8)
                guard UUID(uuidString: text) != nil else { throw AppError.secureStorage }
                return text
            }
            let installation = UUID().uuidString
            #if os(iOS)
            try Data(installation.utf8).write(to: url, options: [.atomic, .completeFileProtection])
            #else
            try Data(installation.utf8).write(to: url, options: [.atomic])
            #endif
            var flags = URLResourceValues()
            flags.isExcludedFromBackup = true
            try url.setResourceValues(flags)
            return installation
        } catch { throw AppError.secureStorage }
    }

    private static func query(_ item: String) -> [String: Any] {
        [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: Bundle.main.bundleIdentifier ?? "app.suixing.mobile",
            kSecAttrAccount as String: item,
            kSecAttrSynchronizable as String: false
        ]
    }

    static func put<T: Encodable>(_ value: T, at item: String) throws {
        let data = try JSONEncoder().encode(value)
        let fields: [String: Any] = [
            kSecValueData as String: data,
            kSecAttrAccessible as String: kSecAttrAccessibleWhenUnlockedThisDeviceOnly
        ]
        var attributes = query(item)
        attributes.merge(fields) { _, new in new }
        var status = SecItemAdd(attributes as CFDictionary, nil)
        if status == errSecDuplicateItem {
            status = SecItemUpdate(query(item) as CFDictionary, fields as CFDictionary)
        }
        guard status == errSecSuccess else { throw AppError.secureStorage }
    }

    static func get<T: Decodable>(_ type: T.Type, at item: String) throws -> T? {
        var attributes = query(item)
        attributes[kSecReturnData as String] = true
        attributes[kSecMatchLimit as String] = kSecMatchLimitOne
        var result: CFTypeRef?
        let status = SecItemCopyMatching(attributes as CFDictionary, &result)
        if status == errSecItemNotFound { return nil }
        guard status == errSecSuccess, let data = result as? Data,
              let value = try? JSONDecoder().decode(type, from: data) else {
            throw AppError.secureStorage
        }
        return value
    }

}

struct Envelope: Codable {
    let type: String
    let id: String
    let session: String
    let rid: String
    let at: Int64
    var box: String

    var aad: Data {
        Data("v1|\(type)|\(id)|\(session)|\(rid)|\(at)".utf8)
    }
}

enum Cipher {
    static func owner(for token: String) throws -> Int64 {
        guard token.hasPrefix("sx2_"), String(token.dropFirst(4)).isHex(length: 64) else {
            throw AppError.secureStorage
        }
        let digest = Data(SHA256.hash(data: Data(token.utf8))).hex
        guard let prefix = Int64(digest.prefix(13), radix: 16) else { throw AppError.invalidReply }
        return 1 + prefix
    }

    static func randomHex(bytes: Int) throws -> String {
        var buffer = [UInt8](repeating: 0, count: bytes)
        guard SecRandomCopyBytes(kSecRandomDefault, bytes, &buffer) == errSecSuccess else {
            throw AppError.secureStorage
        }
        return Data(buffer).hex
    }

    static func derive(
        _ key: P256.KeyAgreement.PrivateKey, publicKey: String, owner: Int64, id: String
    ) throws -> (DeviceKeys, String) {
        guard id.isIdentifier, let bytes = Data(base64Encoded: publicKey), bytes.count == 65,
              let peer = try? P256.KeyAgreement.PublicKey(x963Representation: bytes),
              let shared = try? key.sharedSecretFromKeyAgreement(with: peer) else {
            throw AppError.invalidReply
        }
        let salt = Data("mobile-v1|\(owner)|\(id)".utf8)
        func expand(_ name: String) -> Data {
            let secret = shared.hkdfDerivedSymmetricKey(
                using: SHA256.self, salt: salt, sharedInfo: Data(name.utf8), outputByteCount: 32
            )
            return secret.withUnsafeBytes { Data($0) }
        }
        let number = expand("check").prefix(4).reduce(UInt32(0)) { ($0 << 8) | UInt32($1) }
        let code = String(format: "%06u", number % 1_000_000)
        return (DeviceKeys(up: expand("up"), down: expand("down")), code)
    }

    static func seal(_ request: Request, on machine: Machine, keys: DeviceKeys) throws -> Envelope {
        guard let session = machine.session, session.isIdentifier, machine.id.isIdentifier,
              keys.up.count == 32 else { throw AppError.device }
        // A full chunk of 0xff bytes would otherwise encode each "/" as "\/".
        let encoder = JSONEncoder()
        encoder.outputFormatting = .withoutEscapingSlashes
        let data = try encoder.encode(request)
        guard data.count <= 47_000 else { throw AppError.detail("内容过长，请分段发送。") }
        var frame = Envelope(
            type: "request", id: machine.id, session: session, rid: try randomHex(bytes: 16),
            at: Int64(Date().timeIntervalSince1970), box: ""
        )
        // CryptoKit combined representation = 12-byte nonce, ciphertext and 16-byte tag.
        let box = try AES.GCM.seal(data, using: SymmetricKey(data: keys.up), authenticating: frame.aad)
        guard let combined = box.combined else { throw AppError.invalidReply }
        frame.box = combined.base64EncodedString()
        return frame
    }

    static func open(_ response: Envelope, for request: Envelope, keys: DeviceKeys) throws -> Reply {
        guard response.type == "response", response.id == request.id,
              response.session == request.session, response.rid == request.rid, response.at == request.at,
              keys.down.count == 32, let bytes = Data(base64Encoded: response.box),
              let box = try? AES.GCM.SealedBox(combined: bytes),
              let data = try? AES.GCM.open(box, using: SymmetricKey(data: keys.down), authenticating: response.aad),
              let reply = try? JSONDecoder().decode(Reply.self, from: data) else {
            throw AppError.invalidReply
        }
        if let reason = reply.error, !reason.isEmpty { throw AppError.detail(reason) }
        return reply
    }
}
