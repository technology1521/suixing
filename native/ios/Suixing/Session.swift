import SwiftUI

@MainActor
final class Session: ObservableObject {
    @Published private(set) var machines: [Machine] = []
    @Published private(set) var selected: String?
    @Published private(set) var loadingMachines = false
    @Published private(set) var connecting = false
    @Published private(set) var demo: Demo?
    @Published private(set) var generation = UUID()
    @Published private(set) var pending: PendingPair?
    @Published private(set) var service: ServiceAddress?
    @Published private(set) var library = Library()
    @Published var error: String?
    private var relay: Relay?
    private var installation: String?
    private var machinesRevision = UUID()
    private var foreground = false

    var active: Machine? { machines.first { $0.id == selected } }
    var isDemo: Bool { demo != nil }
    var hasWorkspace: Bool { isDemo || (service != nil && pending == nil) }
    var savedServices: [ServiceAddress] {
        library.profiles.keys.sorted().compactMap { try? ServiceAddress(saved: $0) }
    }
    var missingComputers: [String] {
        guard let identity = service?.identity, let profile = library.profiles[identity] else { return [] }
        let listed = Set(machines.map(\.id))
        return profile.devices.keys.filter { !listed.contains($0) }.sorted()
    }

    func setForeground(_ value: Bool) {
        foreground = value
        guard value else {
            invalidateRefresh()
            return
        }
        guard installation == nil else { return }
        do {
            let id = try Vault.installation()
            let loaded = try Vault.get(Library.self, at: id) ?? Library()
            if let identity = loaded.active, !isDemo {
                guard let profile = loaded.profiles[identity] else { throw AppError.secureStorage }
                let server = try Relay(address: ServiceAddress(saved: identity), profile: profile)
                install(server, selected: profile.selected)
            }
            library = loaded
            installation = id
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func save(_ updated: Library) throws {
        guard let installation else { throw AppError.secureStorage }
        try Vault.put(updated, at: installation)
        library = updated
    }

    private func install(_ server: Relay?, selected: String? = nil, pending: PendingPair? = nil) {
        generation = UUID()
        invalidateRefresh()
        relay = server
        service = server?.address
        self.pending = pending
        self.selected = selected
        machines = []
        error = nil
        demo = nil
        connecting = false
    }

    func tryDemo() {
        guard !connecting, service == nil else { return }
        install(nil)
        let sample = Demo()
        demo = sample
        machines = sample.machines
        selected = machines.first?.id
    }

    func closeWorkspace() {
        guard !connecting else { return }
        do {
            if !isDemo {
                var updated = library
                updated.active = nil
                try save(updated)
            }
            install(nil)
        } catch { self.error = error.localizedDescription }
    }

    func open(_ address: ServiceAddress) {
        guard !connecting, let profile = library.profiles[address.identity] else { return }
        do {
            let server = try Relay(address: address, profile: profile)
            var updated = library
            updated.active = address.identity
            try save(updated)
            install(server, selected: profile.selected)
        } catch { self.error = error.localizedDescription }
    }

    // This is local only. In particular, it must still work when the computer
    // has been retired, is offline or has replaced its TLS certificate.
    func erase(_ address: ServiceAddress) {
        guard !connecting else { return }
        do {
            var updated = library
            updated.forget(address)
            try save(updated)
            if address == service { install(nil) }
            error = nil
        } catch { self.error = error.localizedDescription }
    }

    func pair(address: ServiceAddress, code: String) async throws {
        guard !connecting, pending == nil, foreground else { throw AppError.device }
        guard code.isPairCode else { throw AppError.pairingCode }
        if installation == nil { setForeground(true) }
        guard installation != nil else { throw AppError.secureStorage }
        let scope = generation
        connecting = true
        error = nil
        defer { if generation == scope { connecting = false } }
        var profile = try library.profile(for: address)
        let server = try Relay(address: address, profile: profile)
        if library.profiles[address.identity] == nil {
            var updated = library
            updated.profiles[address.identity] = profile
            try save(updated)
        }
        let (pairing, keys) = try await server.claim(code)
        guard scope == generation, let current = library.profiles[address.identity],
              current.token == profile.token else { throw CancellationError() }
        profile = current
        try profile.stage(pairing, keys: keys)
        var updated = library
        updated.profiles[address.identity] = profile
        updated.active = address.identity
        try save(updated)
        install(server, selected: pairing.id, pending: pairing)
    }

    func refresh() async {
        guard foreground, !Task.isCancelled, !loadingMachines, let relay else { return }
        let key = relay.address.identity
        let scope = generation
        let revision = machinesRevision
        loadingMachines = true
        defer { if generation == scope, machinesRevision == revision { loadingMachines = false } }
        do {
            let requested = Date()
            var updated = try await relay.machines()
            guard scope == generation, revision == machinesRevision, !Task.isCancelled,
                  var profile = library.profiles[key] else { return }
            let changed = profile.reconcile(&updated, requested: requested)
            updated.sort {
                if $0.ready != $1.ready { return $0.ready }
                if $0.paired != $1.paired { return $0.paired }
                return $0.name.localizedStandardCompare($1.name) == .orderedAscending
            }
            let confirmed = pending.map { profile.devices[$0.id] != nil } ?? false
            if confirmed { profile.selected = pending?.id }
            if changed || confirmed {
                var saved = library
                saved.profiles[key] = profile
                try save(saved)
            }
            machines = updated
            if confirmed {
                selected = pending?.id
                pending = nil
            } else if !updated.contains(where: { $0.id == selected }) {
                selected = updated.first?.id
            }
            error = nil
        } catch {
            if revision == machinesRevision && generation == scope && !Task.isCancelled {
                self.error = error.localizedDescription
            }
        }
        if let pending, Date() >= pending.deadline, generation == scope, revision == machinesRevision {
            self.pending = nil
            error = error ?? AppError.expired.localizedDescription
        }
    }

    private func invalidateRefresh() {
        machinesRevision = UUID()
        loadingMachines = false
    }

    func select(_ id: String) {
        guard machines.contains(where: { $0.id == id && $0.paired }) else { return }
        do {
            if let key = service?.identity {
                var updated = library
                updated.profiles[key]?.selected = id
                try save(updated)
            }
            selected = id
        } catch { self.error = error.localizedDescription }
    }

    func forget(_ id: String, remote: Bool) async {
        guard !connecting else { return }
        let scope = generation
        do {
            if let relay {
                let key = relay.address.identity
                if remote { try await relay.forget(id) }
                guard scope == generation else { return }
                var updated = library
                updated.profiles[key]?.remove(id)
                let last = remote && machines.allSatisfy { $0.id == id }
                if last { updated.active = nil }
                try save(updated)
                if last {
                    install(nil)
                    return
                }
            } else {
                demo?.machines.removeAll { $0.id == id }
            }
            invalidateRefresh()
            if !remote && !isDemo {
                if let index = machines.firstIndex(where: { $0.id == id }) {
                    machines[index].paired = false
                }
            } else {
                machines.removeAll { $0.id == id }
            }
            if selected == id { selected = machines.first(where: { $0.paired })?.id }
            error = nil
        } catch {
            if generation == scope { self.error = error.localizedDescription }
        }
    }

    func call(_ request: Request, on machine: Machine, scope: UUID) async throws -> Reply {
        try Task.checkCancellation()
        guard generation == scope, machine.ready, machine == active else { throw AppError.device }
        if demo != nil {
            guard let reply = try demo?.call(request, machine: machine.id) else { throw AppError.device }
            return reply
        }
        guard let relay, let keys = library.profiles[relay.address.identity]?.devices[machine.id] else {
            throw AppError.device
        }
        let reply = try await relay.call(request, on: machine, keys: keys)
        guard generation == scope, machine == active else { throw AppError.device }
        if request.op == "create" {
            guard let thread = reply.thread, !thread.id.trimmed.isEmpty, !thread.archived else {
                throw AppError.invalidReply
            }
        } else if let thread = reply.thread, thread.id != request.thread {
            throw AppError.invalidReply
        }
        return reply
    }
}
