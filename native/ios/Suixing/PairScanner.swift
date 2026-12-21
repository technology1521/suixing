import AVFoundation
import SwiftUI
import UIKit

/// Only the explicit scan action presents this view and requests video access.
struct PairScanner: View {
    enum Result {
        case cancel, manual, scanned(PairInvitation)
    }

    private enum CameraState {
        case waiting, authorized, denied, restricted, unavailable
    }

    @Environment(\.scenePhase) private var phase
    @Environment(\.openURL) private var openURL
    @State private var camera: CameraState = .waiting
    @State private var invalidQR = false
    @State private var finished = false
    let complete: (Result) -> Void

    var body: some View {
        VStack(spacing: 16) {
            HStack {
                Text("扫一扫连接电脑").font(.title3.bold())
                Spacer()
                Button("取消") { finish(.cancel) }
                    .frame(minWidth: 48, minHeight: 44)
            }
            if phase != .active || finished {
                Spacer()
                Image(systemName: "qrcode.viewfinder").font(.largeTitle)
                Spacer()
            } else {
                switch camera {
                case .waiting:
                    Spacer()
                    ProgressView("正在准备相机…")
                    Spacer()
                case .authorized:
                    CameraPreview(onInvitation: { finish(.scanned($0)) },
                                  onInvalid: { invalidQR = true },
                                  onUnavailable: { camera = .unavailable })
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                        .clipShape(RoundedRectangle(cornerRadius: 24))
                        .accessibilityLabel("相机取景框")
                    Text(invalidQR ? "未识别到有效配对码，请对准电脑上完整的随行二维码。" :
                            "将电脑上的随行二维码完整放入取景框。识别后，请核对地址。")
                        .font(.subheadline)
                        .accessibilityLabel(invalidQR ? "请重新对准随行二维码" : "请扫描随行配对码")
                case .denied, .restricted, .unavailable:
                    fallback
                }
            }
            Button { finish(.manual) } label: {
                Label("手动粘贴连接串", systemImage: "doc.on.clipboard")
                    .frame(maxWidth: .infinity)
            }
            .buttonStyle(.bordered).controlSize(.large)
        }
        .multilineTextAlignment(.center)
        .padding(20)
        .task(id: phase) {
            guard phase == .active, !finished else { return }
            switch AVCaptureDevice.authorizationStatus(for: .video) {
            case .authorized: camera = .authorized
            case .notDetermined:
                let granted = await AVCaptureDevice.requestAccess(for: .video)
                guard !Task.isCancelled, !finished else { return }
                camera = granted ? .authorized : .denied
            case .denied: camera = .denied
            case .restricted: camera = .restricted
            @unknown default: camera = .unavailable
            }
        }
    }

    private var fallback: some View {
        VStack(spacing: 12) {
            Image(systemName: "camera.fill").font(.largeTitle).foregroundStyle(.secondary)
            if camera == .denied {
                Text("随行没有相机权限").font(.headline)
                Text("可以在系统设置里允许随行使用相机，也可以直接粘贴电脑上的连接串。")
                Button("打开设置") {
                    if let settings = URL(string: UIApplication.openSettingsURLString) {
                        openURL(settings)
                    }
                }.buttonStyle(.borderedProminent)
            } else if camera == .restricted {
                Text("这台 iPhone 限制了相机访问，请改用连接串。")
            } else {
                Text("相机暂时不可用，请重试或粘贴连接串。")
                Button("重新打开相机") {
                    invalidQR = false
                    camera = .authorized
                }.buttonStyle(.borderedProminent)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    private func finish(_ result: Result) {
        guard !finished, phase == .active else { return }
        finished = true
        complete(result)
    }
}

private final class PreviewView: UIView {
    override class var layerClass: AnyClass { AVCaptureVideoPreviewLayer.self }
    var preview: AVCaptureVideoPreviewLayer { layer as! AVCaptureVideoPreviewLayer }

    override func layoutSubviews() {
        super.layoutSubviews()
        guard let connection = preview.connection, connection.isVideoOrientationSupported,
              let orientation = window?.windowScene?.interfaceOrientation else { return }
        switch orientation {
        case .portrait: connection.videoOrientation = .portrait
        case .landscapeLeft: connection.videoOrientation = .landscapeLeft
        case .landscapeRight: connection.videoOrientation = .landscapeRight
        case .portraitUpsideDown: connection.videoOrientation = .portraitUpsideDown
        default: break
        }
    }
}

private struct CameraPreview: UIViewRepresentable {
    let onInvitation: (PairInvitation) -> Void
    let onInvalid: () -> Void
    let onUnavailable: () -> Void

    func makeCoordinator() -> CameraReader {
        CameraReader(onInvitation: onInvitation, onInvalid: onInvalid, onUnavailable: onUnavailable)
    }

    func makeUIView(context: Context) -> PreviewView {
        let view = PreviewView()
        view.backgroundColor = .black
        view.preview.videoGravity = .resizeAspectFill
        view.preview.session = context.coordinator.session
        context.coordinator.start { [weak view] in view?.setNeedsLayout() }
        return view
    }

    func updateUIView(_ view: PreviewView, context: Context) {}

    static func dismantleUIView(_ view: PreviewView, coordinator: CameraReader) {
        coordinator.stop()
    }
}

// Serialize configuration and start/stop across foreground switches. Metadata,
// lifecycle and notifications arrive on the main queue. No frame data is kept.
private final class CameraReader: NSObject, AVCaptureMetadataOutputObjectsDelegate {
    private static let queue = DispatchQueue(label: "app.suixing.pair.camera", qos: .userInitiated)
    let session = AVCaptureSession()
    private var active = false
    private var observers: [NSObjectProtocol] = []
    private let onInvitation: (PairInvitation) -> Void
    private let onInvalid: () -> Void
    private let onUnavailable: () -> Void

    init(onInvitation: @escaping (PairInvitation) -> Void,
         onInvalid: @escaping () -> Void, onUnavailable: @escaping () -> Void) {
        self.onInvitation = onInvitation
        self.onInvalid = onInvalid
        self.onUnavailable = onUnavailable
        super.init()
    }

    func start(didStart: @escaping () -> Void) {
        active = true
        for name in [AVCaptureSession.runtimeErrorNotification, AVCaptureSession.wasInterruptedNotification] {
            let observer = NotificationCenter.default.addObserver(forName: name, object: session, queue: .main) {
                [weak self] _ in self?.fail()
            }
            observers.append(observer)
        }
        Self.queue.async { [self] in
            guard configure() else {
                DispatchQueue.main.async { self.fail() }
                return
            }
            session.startRunning()
            let running = session.isRunning
            DispatchQueue.main.async {
                guard self.active else { return }
                if running { didStart() } else { self.fail() }
            }
        }
    }

    private func configure() -> Bool {
        guard AVCaptureDevice.authorizationStatus(for: .video) == .authorized,
              let device = AVCaptureDevice.default(.builtInWideAngleCamera, for: .video, position: .back)
                ?? AVCaptureDevice.default(for: .video),
              let input = try? AVCaptureDeviceInput(device: device) else { return false }
        let output = AVCaptureMetadataOutput()
        session.beginConfiguration()
        defer { session.commitConfiguration() }
        guard session.canAddInput(input) else { return false }
        session.addInput(input)
        guard session.canAddOutput(output) else { return false }
        session.addOutput(output)
        guard output.availableMetadataObjectTypes.contains(.qr) else { return false }
        output.metadataObjectTypes = [.qr]
        output.setMetadataObjectsDelegate(self, queue: .main)
        return true
    }

    func stop() {
        guard active else { return }
        active = false
        for observer in observers { NotificationCenter.default.removeObserver(observer) }
        observers.removeAll()
        Self.queue.async { [session] in
            if session.isRunning { session.stopRunning() }
        }
    }

    private func fail() {
        guard active else { return }
        stop()
        onUnavailable()
    }

    func metadataOutput(_ output: AVCaptureMetadataOutput, didOutput metadataObjects: [AVMetadataObject],
                        from connection: AVCaptureConnection) {
        guard active, !metadataObjects.isEmpty else { return }
        // Do not choose a target for the user when several codes are visible.
        guard metadataObjects.count == 1,
              let qr = metadataObjects.first as? AVMetadataMachineReadableCodeObject, qr.type == .qr,
              let text = qr.stringValue, let invitation = try? PairInvitation(scanned: text) else {
            onInvalid()
            return
        }
        stop()
        onInvitation(invitation)
    }
}
