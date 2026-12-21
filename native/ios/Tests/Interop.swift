// Run on a Mac via ./build.sh check. The test uses fixed, public test
// scalars 1 and 2. Expected bytes were derived independently with Python's
// cryptography library using the desktop relay's ECDH / HKDF / GCM format.
import CryptoKit
import Foundation

@main
struct Interop {
    static func main() throws {
        let secret = try P256.KeyAgreement.PrivateKey(rawRepresentation: Data(repeating: 0, count: 31) + Data([1]))
        let id = String(repeating: "abcd", count: 8)
        let peer = "BHzyexiNA09+ilI4AwS1GsPAiWnid/IbNaYLSPxHZpl4B3dVENuO0EApPZrGn3Qw27p9reY86YIpngS3nSJ4c9E="
        let (keys, digits) = try Cipher.derive(secret, publicKey: peer, owner: 17, id: id)
        precondition(keys.up.hex == "bb116f25920b934c9dbd7bf47b34ed84a91ed871cb9a138ea6d2a76ebb7dfb6a")
        precondition(keys.down.hex == "8c40841bff9ded768fe2e97228042ddf34e50551271bb96e5b6e71b4ecc2d374")
        precondition(digits == "052979")
        let session = String(repeating: "1", count: 32)
        // Worst-case base64 must still fit the wire limit. Reconstruct a partial final chunk.
        let bytes = Data(repeating: 255, count: 30 * 1024) + Data([0, 1, 2, 3])
        let document = try FileAttachment(name: "上传测试.bin", bytes: bytes)
        let first = document.chunk(upload: id, offset: 0)
        let tail = document.chunk(upload: id, offset: first.end)
        let machine = Machine(id: id, name: "demo", os: "windows", online: true, session: session, paired: true)
        _ = try Cipher.seal(first.request, on: machine, keys: keys)
        precondition(first.request.size == bytes.count && first.end == 30720 && tail.end == bytes.count)
        precondition(tail.request.offset == first.end && tail.request.upload == id)
        precondition(tail.request.sha256 == Data(SHA256.hash(data: bytes)).hex)
        precondition(Data(base64Encoded: first.request.data!)! + Data(base64Encoded: tail.request.data!)! == bytes)
        let ack = try JSONDecoder().decode(Reply.self, from: Data(#"{"received":30720,"canSend":false}"#.utf8))
        precondition(ack.received == first.end)
        for invalid in ["", ".", "..", "../x", "C:\\file.txt", "a\nb", String(repeating: "长", count: 61)] {
            precondition((try? FileAttachment(name: invalid, bytes: bytes)) == nil)
        }
        precondition((try? FileAttachment(name: "empty", bytes: Data())) == nil)
        let tooLarge = Data(repeating: 0, count: 10 * 1024 * 1024 + 1)
        precondition((try? FileAttachment(name: "large", bytes: tooLarge)) == nil)
        let rid = String(repeating: "2", count: 32)
        let request = Envelope(type: "request", id: id, session: session, rid: rid, at: 1700000000, box: "")
        let response = Envelope(type: "response", id: id, session: session, rid: rid, at: 1700000000,
                                box: "AAECAwQFBgcICQoLnqwTIv5uucXAtuV378bNuL2GrrKnjy6ipVpT4qKhh8B7QFydVqdzBou46YnuQM24UPWpgNeqfPGppZyAKHHiaF8tsXAAA+wMFixYdtKibqGzvx5QWjW5eigJw6CsqQ==")
        let reply = try Cipher.open(response, for: request, keys: keys)
        precondition(reply.canSend && reply.messages?.first?.text == "fixture")
        let altered = Envelope(type: "response", id: id, session: session, rid: rid, at: 1700000001,
                               box: response.box)
        precondition((try? Cipher.open(altered, for: request, keys: keys)) == nil)
        let (other, _) = try Cipher.derive(secret, publicKey: peer, owner: 18, id: id)
        precondition((try? Cipher.open(response, for: request, keys: other)) == nil)
        let origin = "https://example.test:7443"
        let der = Data(base64Encoded: "MIIBGzCBwaADAgECAgEBMAoGCCqGSM49BAMCMBcxFTATBgNVBAMMDGV4YW1wbGUudGVzdDAeFw0yNjAxMDEwMDAwMDBaFw0yNzAxMDEwMDAwMDBaMBcxFTATBgNVBAMMDGV4YW1wbGUudGVzdDBZMBMGByqGSM49AgEGCCqGSM49AwEHA0IABGsX0fLhLEJH+Lzm5WOkQPJ3A32BLeszoPShOUXYmMKWT+NC4v4af5uO5+tKfA+eFivOM1drMV7Oy7ZAaDe/UfUwCgYIKoZIzj0EAwIDSQAwRgIhAMdBCGQbCrXEP4S5HRFMWKh9h8uq1M7SgZhtoHwHW63FAiEApbnZyKNrkgPRlMm8pWdkjqgPEG01LnUoxgk4y/tuL6s=")!
        let pin = "cac50291a5708aca4a430004daa64c235cb9c75be8997b2ddc301a18709b0635"
        let identity = origin + "#sha256=" + pin
        let pasted = try ConnectionInfo(identity + "&code=000111222333")
        let plain = try ConnectionInfo(origin + "#code=000111222333")
        let ip = try ConnectionInfo("https://192.168.1.5:7443#sha256=" + pin)
        let ipv6 = try ConnectionInfo("https://[fd00::ab]:7443#sha256=" + pin)
        let normalized = try ConnectionInfo(" HTTPS://EXAMPLE.test:443/ ")
        let directQR = "suixing://pair/aHR0cHM6Ly8xOTIuMTY4LjEuNTo3NDQzI3NoYTI1Nj1jYWM1MDI5MWE1NzA4YWNhNGE0MzAwMDRkYWE2NGMyMzVjYjljNzViZTg5OTdiMmRkYzMwMWExODcwOWIwNjM1JmNvZGU9MDAwMTExMjIyMzMz"
        let serviceQR = "suixing://pair/aHR0cHM6Ly9leGFtcGxlLnRlc3Q6NzQ0MyNjb2RlPTAwMDExMTIyMjMzMw"
        let camera = try PairInvitation(link: directQR)
        let paste = try ConnectionInfo(directQR)
        let service = try PairInvitation(link: serviceQR)
        let scanned = try PairInvitation(scanned: directQR)
        let scannedHTTPS = try PairInvitation(scanned: ip.address.identity + "&code=000111222333")
        let scannedRelay = try PairInvitation(scanned: origin + "#code=000111222333")
        let scannedLink = try PairInvitation(scanned: serviceQR)
        precondition(scanned.address == camera.address && scanned.code == camera.code)
        precondition(scannedHTTPS.address == camera.address && scannedHTTPS.code == camera.code)
        precondition(scannedRelay.address == service.address && scannedRelay.code == service.code)
        precondition(scannedLink.address == service.address && scannedLink.code == service.code)
        precondition(scanned.address.isLocalComputer && scanned.address.networkHint.contains("局域网"))
        precondition(!scannedRelay.address.isLocalComputer && scannedRelay.address.networkHint.contains("中继"))
        precondition((try? PairInvitation(link: origin + "#code=000111222333")) == nil)
        for invalid in [origin, identity, " " + directQR, origin + "#code=000111222333\n",
                        origin + "/#code=000111222333", origin + "#code=000111222333&other=1",
                        origin + "#code=000111222333&code=000111222333", "mailto:test@example.test",
                        "http://example.test#code=000111222333", "https://other@example.test#code=000111222333",
                        "https://example.test/?query#code=000111222333"] {
            precondition((try? PairInvitation(scanned: invalid)) == nil)
        }
        precondition(camera.address == ip.address && camera.code == "000111222333")
        precondition(paste.address == camera.address && paste.code == camera.code)
        precondition(service.address == plain.address && service.code == plain.code)
        for malformed in [
            "suixing://pair/", "suixing://pair/a", "suixing://pair/____",
            "suixing://pair/" + String(repeating: "A", count: 705),
            "suixing://pair/aHR0cHM6Ly9leGFtcGxlLnRlc3Q6NzQ0Mw", // no code
            "suixing://pair/aHR0cDovL2V4YW1wbGUudGVzdDo3NDQzI2NvZGU9MDAwMTExMjIyMzMz", // HTTP
            "suixing://pair/aHR0cHM6Ly9leGFtcGxlLnRlc3QvP3EjY29kZT0wMDAxMTEyMjIzMzM", // query
            "suixing://pair/aHR0cHM6Ly9leGFtcGxlLnRlc3Q6NzQ0MyNjb2RlPTExMQ", // short code
            serviceQR.replacingOccurrences(of: "pair/", with: "else/"),
            serviceQR.replacingOccurrences(of: "pair/", with: "me@pair/"),
            serviceQR.replacingOccurrences(of: "pair/", with: "pair:443/"),
            serviceQR.replacingOccurrences(of: "aHR", with: "%61HR"),
            serviceQR + "=", serviceQR + "/", serviceQR + "#extra", serviceQR + "?track=1",
            String(serviceQR.dropLast()) + "x" // base64 alias with nonzero trailing bits
        ] {
            precondition((try? PairInvitation(link: malformed)) == nil)
            precondition((try? PairInvitation(scanned: malformed)) == nil)
            precondition((try? ConnectionInfo(malformed)) == nil)
        }
        let explicitPort = try ConnectionInfo("https://192.168.1.5:443#sha256=" + pin)
        precondition(explicitPort.address.origin == "https://192.168.1.5:443")
        precondition(normalized.address.identity == "https://example.test")
        precondition(ip.address.host == "192.168.1.5" && ipv6.address.host == "fd00::ab")
        precondition(plain.address.identity == origin && plain.code == "000111222333")
        precondition(pasted.address.identity == identity && pasted.address.origin == origin)
        precondition(pasted.code == "000111222333")
        precondition(pasted.address.matchesLeaf(der, host: "example.test", port: 7443))
        precondition(!pasted.address.matchesLeaf(der + Data([0]), host: "example.test", port: 7443))
        precondition(!pasted.address.matchesLeaf(der, host: "elsewhere.test", port: 7443))
        precondition(!pasted.address.matchesLeaf(der, host: "example.test", port: 443))
        precondition(!plain.address.matchesLeaf(der, host: "example.test", port: 7443))
        for invalid in ["http://example.test", "https://me@example.test", "https://example.test/a",
                        "https://example.test:", "https://example.test:65536", "https://example.test:0",
                        "https://example.test?code=000111222333", origin + "#sha256=" + pin.uppercased(),
                        origin + "#sha256=", origin + "#other=1", origin + "#code=000111",
                        origin + "#code=999999999999&code=111111111111", origin + "#",
                        origin + "#code=999999999999&sha256=" + pin, identity + "&sha256=" + pin,
                        identity + "&code=000111222333&other=x", origin + "#sha256=%20" + pin] {
            precondition((try? ConnectionInfo(invalid)) == nil)
        }
        let token = "sx2_" + String(repeating: "ab", count: 32)
        for malformed in [String(token.dropLast()), token.uppercased(), token + "\n", "other"] {
            precondition((try? Cipher.owner(for: malformed)) == nil)
        }
        var profile = ServiceProfile(identity: identity, token: token)
        let relay = try Relay(address: pasted.address, profile: profile)
        precondition(relay.owner == 1766357868928027)
        let changed = try ConnectionInfo(origin + "#sha256=" + String(repeating: "a", count: 64))
        precondition((try? Relay(address: changed.address, profile: profile)) == nil)
        precondition((try? Relay(address: plain.address, profile: profile)) == nil)
        for api: Relay.Operation in [.devices, .claim, .call, .forget] {
            let outgoing = try relay.request(api, [String: String]())
            precondition(outgoing.url?.absoluteString == origin + "/mobile/api/" + api.rawValue)
            precondition(outgoing.httpMethod == "POST")
            precondition(outgoing.value(forHTTPHeaderField: "Origin") == origin)
            precondition(outgoing.value(forHTTPHeaderField: "Authorization") == "Bearer " + token)
            precondition(outgoing.value(forHTTPHeaderField: "Content-Type") == "application/json")
        }
        let mismatch = try JSONSerialization.data(withJSONObject: ["public": peer, "id": id, "owner": relay.owner + 1])
        precondition((try? relay.readClaim(mismatch, secret: secret)) == nil)
        let claim = try JSONSerialization.data(withJSONObject: ["public": peer, "id": id, "owner": relay.owner])
        let (pair, localKeys) = try relay.readClaim(claim, secret: secret)
        precondition(pair.code == "356515")
        precondition(localKeys.up.hex == "b352668eb8214f01a6e7f67343ccd439988df094f62b95b58de7e1911f7cfb2c")
        try profile.stage(pair, keys: localKeys)
        var library = Library()
        library.profiles[identity] = profile
        library.active = identity
        let stored = try JSONEncoder().encode(library)
        let json = String(decoding: stored, as: UTF8.self)
        precondition(!json.contains("code=") && !json.contains("000111222333"))
        let restored = try JSONDecoder().decode(Library.self, from: stored)
        var restoredProfile = try restored.profile(for: pasted.address)
        let unpinned = try restored.profile(for: plain.address)
        let repinned = try restored.profile(for: changed.address)
        precondition(unpinned.token != token && repinned.token != token && repinned.token != unpinned.token)
        precondition(restoredProfile.token == token && restoredProfile.devices.isEmpty)
        var noComputers: [Machine] = []
        precondition(!restoredProfile.reconcile(&noComputers, requested: pair.deadline))
        var computers = [Machine(id: id, name: "demo", os: "linux", online: true, session: session)]
        precondition(restoredProfile.reconcile(&computers, requested: pair.deadline.addingTimeInterval(20)))
        precondition(computers[0].paired && restoredProfile.devices[id]?.down == localKeys.down)
        restoredProfile.remove(id)
        precondition(restoredProfile.devices.isEmpty && restoredProfile.names.isEmpty)
        precondition(profile.reconcile(&noComputers, requested: pair.deadline.addingTimeInterval(20)))
        precondition(profile.waiting.isEmpty)
        library.forget(pasted.address)
        precondition(library.active == nil && library.profiles.isEmpty)
        var demo = Demo()
        let inbox = try demo.call(Request(op: "list"), machine: "home")
        let thread = inbox.threads![0]
        let folders = ConversationFolder.group(inbox.threads!)
        precondition(folders.count == 2 && folders.first?.threads.count == 2)
        precondition(Project.label(thread.project) == "storefront")
        let sameName = Conversation(id: "other", title: "test", project: "E:\\other\\storefront",
                                    updated: 0, running: false, archived: false)
        precondition(ConversationFolder.group([thread, sameName]).count == 2)
        let projects = try demo.call(Request(op: "projects"), machine: "home").projects!
        precondition(projects.count == 2)
        let create = Request(op: "create", project: projects[0].id, text: "first")
        let created = try demo.call(create, machine: "home").thread!
        precondition(created.project == projects[0].path)
        let history = try demo.call(Request(op: "read", thread: created.id), machine: "home")
        precondition(history.messages?.filter { $0.role == "user" }.count == 1)
        precondition((try? demo.call(create, machine: "lab")) == nil)
        let direct = try demo.call(Request(op: "create", project: "", text: "direct"), machine: "home")
        precondition(direct.thread?.project == "" && direct.thread?.id != created.id)
        let busy = try demo.call(Request(op: "send", thread: thread.id, text: "test"), machine: "home")
        precondition(busy.thread?.running == true && busy.approvals?.count == 1)
        let stopped = try demo.call(Request(op: "stop", thread: thread.id, turn: busy.turn), machine: "home")
        precondition(stopped.thread?.running == false && stopped.canSend)
        print("iOS interoperability checks passed")
    }
}
