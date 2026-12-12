// Подключение к хабу на компьютере в той же Wi-Fi: ссылка servstat://hub?url=…&user=…&pass=…&fp=…
// из QR-кода в настройках хаба (камера iPhone, сканер в приложении или вставка из буфера).
// fp — SHA-256 сертификата хаба: приложение доверяет только ему.

import SwiftUI
import AVFoundation
import CryptoKit

extension AppState {
    @discardableResult
    func applyLink(_ u: URL) -> Bool {
        guard u.scheme?.lowercased() == "servstat", u.host == "hub",
              let c = URLComponents(url: u, resolvingAgainstBaseURL: false) else { return false }
        var q: [String: String] = [:]
        for i in c.queryItems ?? [] where q[i.name] == nil { q[i.name] = i.value ?? "" }
        guard let hub = q["url"], let hu = URL(string: hub), hu.host != nil else { return false }
        hubURL = hub
        user = q["user"] ?? ""
        password = q["pass"] ?? ""
        certPin = (q["fp"] ?? "").lowercased()
        if !certPin.isEmpty { trustSelfSigned = true }
        HTTPCookieStorage.shared.removeCookies(since: .distantPast)
        WebsiteData.clear { self.reloadToken += 1 }
        showSettings = false
        notice = "Подключено к хабу \(hu.host ?? hub)."
        return true
    }

    @discardableResult
    func applyLink(_ s: String) -> Bool {
        guard let u = URL(string: s.trimmingCharacters(in: .whitespacesAndNewlines)) else { return false }
        return applyLink(u)
    }
}

func certSHA256(_ t: SecTrust) -> String? {
    guard let chain = SecTrustCopyCertificateChain(t) as? [SecCertificate], let leaf = chain.first else { return nil }
    let d = SecCertificateCopyData(leaf) as Data
    return SHA256.hash(data: d).map { String(format: "%02x", $0) }.joined()
}

struct ScanSheet: View {
    @Environment(\.dismiss) private var dismiss
    var onCode: (String) -> Void

    var body: some View {
        ZStack(alignment: .bottom) {
            QRScanner { code in onCode(code); dismiss() }.ignoresSafeArea()
            VStack(spacing: 12) {
                Text("Наведите на QR-код в настройках хаба на компьютере: «Доступ с телефона по Wi-Fi».")
                    .font(.footnote).multilineTextAlignment(.center).foregroundColor(.white)
                Button("Закрыть") { dismiss() }.buttonStyle(.borderedProminent)
            }
            .padding(20)
            .background(.ultraThinMaterial, in: RoundedRectangle(cornerRadius: 16))
            .padding()
        }
        .background(Color.black)
    }
}

struct QRScanner: UIViewControllerRepresentable {
    var onCode: (String) -> Void
    func makeUIViewController(context: Context) -> ScannerVC { let v = ScannerVC(); v.onCode = onCode; return v }
    func updateUIViewController(_ vc: ScannerVC, context: Context) {}
}

final class ScannerVC: UIViewController, AVCaptureMetadataOutputObjectsDelegate {
    var onCode: ((String) -> Void)?
    private let session = AVCaptureSession()
    private var preview: AVCaptureVideoPreviewLayer?
    private var done = false

    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = .black
        AVCaptureDevice.requestAccess(for: .video) { ok in
            DispatchQueue.main.async {
                ok ? self.setup() : self.fail("Нет доступа к камере. Разрешите его в настройках iOS или вставьте ссылку из буфера.")
            }
        }
    }

    private func setup() {
        guard let dev = AVCaptureDevice.default(for: .video), let input = try? AVCaptureDeviceInput(device: dev),
              session.canAddInput(input) else { fail("Камера недоступна. Вставьте ссылку из буфера."); return }
        session.addInput(input)
        let out = AVCaptureMetadataOutput()
        guard session.canAddOutput(out) else { fail("Камера недоступна."); return }
        session.addOutput(out)
        out.setMetadataObjectsDelegate(self, queue: .main)
        out.metadataObjectTypes = [.qr]
        let layer = AVCaptureVideoPreviewLayer(session: session)
        layer.videoGravity = .resizeAspectFill
        layer.frame = view.bounds
        view.layer.insertSublayer(layer, at: 0)
        preview = layer
        let s = session
        DispatchQueue.global(qos: .userInitiated).async { s.startRunning() }
    }

    override func viewDidLayoutSubviews() {
        super.viewDidLayoutSubviews()
        preview?.frame = view.bounds
    }

    func metadataOutput(_ o: AVCaptureMetadataOutput, didOutput objs: [AVMetadataObject], from c: AVCaptureConnection) {
        guard !done, let s = (objs.first as? AVMetadataMachineReadableCodeObject)?.stringValue,
              s.lowercased().hasPrefix("servstat://") else { return }
        done = true
        session.stopRunning()
        UINotificationFeedbackGenerator().notificationOccurred(.success)
        onCode?(s)
    }

    override func viewWillDisappear(_ animated: Bool) {
        super.viewWillDisappear(animated)
        if session.isRunning { session.stopRunning() }
    }

    private func fail(_ text: String) {
        let l = UILabel()
        l.text = text
        l.textColor = .white
        l.numberOfLines = 0
        l.textAlignment = .center
        l.translatesAutoresizingMaskIntoConstraints = false
        view.addSubview(l)
        NSLayoutConstraint.activate([
            l.centerYAnchor.constraint(equalTo: view.centerYAnchor, constant: -60),
            l.leadingAnchor.constraint(equalTo: view.leadingAnchor, constant: 32),
            l.trailingAnchor.constraint(equalTo: view.trailingAnchor, constant: -32),
        ])
    }
}
