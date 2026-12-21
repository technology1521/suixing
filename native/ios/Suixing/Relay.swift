import Foundation
import CryptoKit
import Security
import Darwin

// The input may carry a one-time code. ServiceAddress and its saved identity
// never do. A fingerprint is part of the identity even if the origin matches.
struct ConnectionInfo {
    let address: ServiceAddress
    let code: String?

    init(_ text: String) throws {
        let value = text.trimmed
        let raw: String
        if value.hasPrefix("suixing:") {
            raw = try PairInvitation.decode(value)
        } else {
            raw = value
        }
        let parts = raw.split(separator: "#", omittingEmptySubsequences: false)
        guard (1...2).contains(parts.count), raw.utf8.count <= 512 else { throw AppError.address }
        var pin: String?
        var pairing: String?
        if parts.count == 2 {
            for item in parts[1].split(separator: "&", omittingEmptySubsequences: false) {
                if item.hasPrefix("sha256="), pin == nil, pairing == nil {
                    let value = String(item.dropFirst(7))
                    guard value.isHex(length: 64) else { throw AppError.fingerprint }
                    pin = value
                } else if item.hasPrefix("code="), pairing == nil {
                    let value = String(item.dropFirst(5))
                    guard value.isPairCode else { throw AppError.pairingCode }
                    pairing = value
                } else {
                    throw AppError.address
                }
            }
        }
        address = try ServiceAddress(origin: String(parts[0]), pin: pin)
        code = pairing
    }
}

// External links accept the registered scheme only. The in-app camera also
// accepts a complete inline HTTPS invitation. Neither path opens a URL.
struct PairInvitation: Identifiable {
    let id = UUID()
    let address: ServiceAddress
    let code: String

    init(link: String) throws {
        guard link.hasPrefix("suixing://pair/") else { throw AppError.address }
        try self.init(scanned: link)
    }

    init(scanned text: String) throws {
        let raw = text.hasPrefix("suixing:") ? try Self.decode(text) : text
        guard raw.utf8.count <= 512, raw.hasPrefix("https://"), raw == raw.trimmed,
              raw.utf8.allSatisfy({ (33...126).contains($0) }),
              !raw.dropFirst(8).contains("/") else { throw AppError.address }
        let parsed = try ConnectionInfo(raw)
        guard let code = parsed.code else { throw AppError.pairingCode }
        self.address = parsed.address
        self.code = code
    }

    static func decode(_ link: String) throws -> String {
        let prefix = "suixing://pair/"
        guard link.hasPrefix(prefix), link.utf8.count <= 700 else { throw AppError.address }
        let encoded = String(link.dropFirst(prefix.count))
        let remainder = encoded.utf8.count % 4
        guard !encoded.isEmpty, remainder != 1, encoded.utf8.allSatisfy({
            (97...122).contains($0) || (65...90).contains($0) || (48...57).contains($0) || $0 == 45 || $0 == 95
        }) else { throw AppError.address }
        let base64 = encoded.replacingOccurrences(of: "-", with: "+").replacingOccurrences(of: "_", with: "/")
            + String(repeating: "=", count: (4 - remainder) % 4)
        guard let bytes = Data(base64Encoded: base64), bytes.base64EncodedString() == base64,
              bytes.count <= 512, let raw = String(data: bytes, encoding: .utf8),
              raw.hasPrefix("https://"), raw == raw.trimmed,
              raw.utf8.allSatisfy({ (33...126).contains($0) }),
              !raw.dropFirst(8).contains("/"), raw.contains("code=") else { throw AppError.address }
        return raw
    }
}

struct ServiceAddress: Equatable {
    let origin: String
    let host: String
    let port: Int
    let pin: String?
    var identity: String { origin + (pin.map { "#sha256=" + $0 } ?? "") }

    var isLocalComputer: Bool {
        guard pin != nil else { return false }
        if host == "localhost" || host.hasSuffix(".local") { return true }
        if host.contains(":") {
            return host == "::1" || host.hasPrefix("fc") || host.hasPrefix("fd") || host.hasPrefix("fe80:")
        }
        let parts = host.split(separator: ".")
        let octets = parts.compactMap { UInt8($0) }
        guard parts.count == 4, octets.count == 4 else { return false }
        return octets[0] == 10 || octets[0] == 127 ||
            (octets[0] == 172 && (16...31).contains(octets[1])) ||
            (octets[0] == 192 && octets[1] == 168)
    }

    var networkHint: String {
        if isLocalComputer {
            return "连不上局域网电脑。请确认连接器仍在运行、两端能互访，且随行已获「本地网络」权限。跨网络时，请在电脑上改用中继并重新扫码。"
        }
        return "连不上随行中继。请检查手机网络和电脑显示的中继地址，确认两端都能访问该服务。"
    }

    init(saved: String) throws {
        let parsed = try ConnectionInfo(saved)
        guard parsed.code == nil, parsed.address.identity == saved else { throw AppError.address }
        self = parsed.address
    }

    fileprivate init(origin raw: String, pin: String?) throws {
        guard raw.utf8.allSatisfy({ (33...126).contains($0) }),
              raw.lowercased().hasPrefix("https://"),
              let parts = URLComponents(string: raw), let value = parts.host?.lowercased(),
              parts.path == "" || parts.path == "/",
              parts.query == nil, parts.fragment == nil, parts.user == nil, parts.password == nil,
              !raw.contains("%"), !raw.contains("\\") else { throw AppError.address }
        let authority = String(raw.dropFirst(8).dropLast(raw.hasSuffix("/") ? 1 : 0)).lowercased()
        let host = value.trimmingCharacters(in: CharacterSet(charactersIn: "[]"))
        let wireHost: String
        if host.contains(":") {
            var bytes = in6_addr()
            guard inet_pton(AF_INET6, host, &bytes) == 1 else { throw AppError.address }
            wireHost = "[" + host + "]"
        } else {
            guard (1...253).contains(host.utf8.count),
                  host.split(separator: ".", omittingEmptySubsequences: false).allSatisfy({ label in
                      (1...63).contains(label.utf8.count) && label.first != "-" && label.last != "-" &&
                      label.utf8.allSatisfy { (97...122).contains($0) || (48...57).contains($0) || $0 == 45 }
                  }) else { throw AppError.address }
            if host.utf8.allSatisfy({ (48...57).contains($0) || $0 == 46 }) {
                var bytes = in_addr()
                guard inet_pton(AF_INET, host, &bytes) == 1 else { throw AppError.address }
            }
            wireHost = host
        }
        let port = parts.port ?? 443
        guard (1...65535).contains(port),
              authority == wireHost + (parts.port.map { ":\($0)" } ?? "") else { throw AppError.address }
        let explicitDirectPort = pin != nil && parts.port != nil
        self.origin = "https://" + wireHost + (port == 443 && !explicitDirectPort ? "" : ":\(port)")
        self.host = host
        self.port = port
        self.pin = pin
    }

    func matchesLeaf(_ der: Data, host: String, port: Int) -> Bool {
        guard let pin, self.port == port,
              self.host == host.trimmingCharacters(in: CharacterSet(charactersIn: "[]")).lowercased() else {
            return false
        }
        return Data(SHA256.hash(data: der)).hex == pin
    }
}

private final class TransportDelegate: NSObject, URLSessionTaskDelegate {
    private let address: ServiceAddress
    init(_ address: ServiceAddress) { self.address = address }

    func urlSession(
        _ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse,
        newRequest request: URLRequest, completionHandler: @escaping (URLRequest?) -> Void
    ) {
        completionHandler(nil)
    }

    func urlSession(
        _ session: URLSession, didReceive challenge: URLAuthenticationChallenge,
        completionHandler: @escaping (URLSession.AuthChallengeDisposition, URLCredential?) -> Void
    ) {
        let space = challenge.protectionSpace
        guard space.authenticationMethod == NSURLAuthenticationMethodServerTrust, address.pin != nil else {
            completionHandler(.performDefaultHandling, nil)
            return
        }
        guard !space.isProxy(), let trust = space.serverTrust,
              let chain = SecTrustCopyCertificateChain(trust) as? [SecCertificate],
              let leaf = chain.first,
              address.matchesLeaf(SecCertificateCopyData(leaf) as Data, host: space.host, port: space.port) else {
            completionHandler(.cancelAuthenticationChallenge, nil)
            return
        }
        completionHandler(.useCredential, URLCredential(trust: trust))
    }
}

final class Relay {
    enum Operation: String { case devices, claim, call, forget }
    let address: ServiceAddress
    let owner: Int64
    private let token: String
    private let transport: URLSession

    init(address: ServiceAddress, profile: ServiceProfile) throws {
        guard profile.identity == address.identity else { throw AppError.address }
        self.owner = try Cipher.owner(for: profile.token)
        self.address = address
        self.token = profile.token
        let config = URLSessionConfiguration.ephemeral
        config.httpCookieStorage = nil
        config.httpShouldSetCookies = false
        config.urlCache = nil
        config.urlCredentialStorage = nil
        config.timeoutIntervalForResource = 50
        config.tlsMinimumSupportedProtocolVersion = .TLSv12
        self.transport = URLSession(configuration: config, delegate: TransportDelegate(address), delegateQueue: nil)
    }

    deinit { transport.invalidateAndCancel() }

    func request<Body: Encodable>(_ api: Operation, _ body: Body) throws -> URLRequest {
        guard let url = URL(string: address.origin + "/mobile/api/" + api.rawValue) else {
            throw AppError.address
        }
        var request = URLRequest(url: url, cachePolicy: .reloadIgnoringLocalCacheData)
        request.httpMethod = "POST"
        request.timeoutInterval = api == .call ? 46 : 12
        request.setValue(address.origin, forHTTPHeaderField: "Origin")
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        request.setValue("Bearer " + token, forHTTPHeaderField: "Authorization")
        request.httpBody = try JSONEncoder().encode(body)
        return request
    }

    private func post<Body: Encodable>(_ api: Operation, _ body: Body) async throws -> Data {
        try Task.checkCancellation()
        let outgoing = try request(api, body)
        let data: Data
        let response: URLResponse
        do {
            (data, response) = try await transport.data(for: outgoing)
        } catch {
            try Task.checkCancellation()
            if let problem = error as? URLError, address.pin != nil,
               [.cancelled, .userCancelledAuthentication, .secureConnectionFailed, .serverCertificateUntrusted,
                .serverCertificateHasUnknownRoot, .serverCertificateHasBadDate].contains(problem.code) {
                throw AppError.fingerprint
            }
            throw AppError.detail(address.networkHint)
        }
        try Task.checkCancellation()
        guard let result = response as? HTTPURLResponse, result.url == outgoing.url,
              data.count <= 4 * 1024 * 1024 else { throw AppError.invalidReply }
        switch result.statusCode {
        case 200: return data
        case 300...399: throw AppError.detail("服务要求跳转。请核对电脑上显示的 HTTPS 地址。")
        case 401, 403: throw AppError.detail("服务拒绝了这台 iPhone 的连接。请核对地址和电脑端版本。")
        case 404 where api == .claim: throw AppError.detail("配对码无效或过期，请在电脑上重新生成。")
        case 409 where api == .claim: throw AppError.detail("设备数量已达上限，请先解绑不用的电脑。")
        case 410: throw AppError.expired
        case 404, 409: throw AppError.device
        case 429: throw AppError.detail("请求过于频繁，请稍后再试。")
        case 504: throw AppError.detail("电脑响应超时，请先核对对话。")
        default: throw AppError.detail("服务暂时不可用，请稍后重试。")
        }
    }

    private func decode<T: Decodable>(_ type: T.Type, _ data: Data) throws -> T {
        guard let result = try? JSONDecoder().decode(type, from: data) else { throw AppError.invalidReply }
        return result
    }

    func machines() async throws -> [Machine] {
        let data = try await post(.devices, [String: String]())
        let list = try decode([Machine].self, data)
        guard Set(list.map(\.id)).count == list.count else { throw AppError.invalidReply }
        for machine in list {
            guard machine.id.isIdentifier, !machine.online || machine.session?.isIdentifier == true else {
                throw AppError.invalidReply
            }
        }
        return list
    }

    private struct Peer: Decodable {
        let id: String
        let owner: Int64
        let publicKey: String
        enum CodingKeys: String, CodingKey {
            case id, owner
            case publicKey = "public"
        }
    }

    func claim(_ code: String) async throws -> (PendingPair, DeviceKeys) {
        guard code.isPairCode else { throw AppError.pairingCode }
        let secret = P256.KeyAgreement.PrivateKey()
        let key = secret.publicKey.x963Representation.base64EncodedString()
        let data = try await post(.claim, ["code": code, "public": key])
        return try readClaim(data, secret: secret)
    }

    func readClaim(_ data: Data, secret: P256.KeyAgreement.PrivateKey) throws -> (PendingPair, DeviceKeys) {
        let peer = try decode(Peer.self, data)
        guard peer.owner == owner, peer.id.isIdentifier else { throw AppError.invalidReply }
        let (keys, digits) = try Cipher.derive(secret, publicKey: peer.publicKey, owner: owner, id: peer.id)
        return (PendingPair(id: peer.id, code: digits, deadline: Date().addingTimeInterval(120)), keys)
    }

    func forget(_ id: String) async throws {
        _ = try await post(.forget, ["id": id])
    }

    func call(_ request: Request, on machine: Machine, keys: DeviceKeys) async throws -> Reply {
        guard machine.ready else { throw AppError.device }
        let frame = try Cipher.seal(request, on: machine, keys: keys)
        let data = try await post(.call, frame)
        let response = try decode(Envelope.self, data)
        return try Cipher.open(response, for: frame, keys: keys)
    }
}
