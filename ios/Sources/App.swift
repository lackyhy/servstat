// Servstat для iPhone — тонкий клиент хаба: открывает интерфейс хаба в WKWebView.
// Хаб должен быть доступен с телефона (хаб на сервере 24/7 или через VPN/локальную сеть).

import SwiftUI
import LocalAuthentication

@main
struct ServstatApp: App {
    @StateObject private var state = AppState()
    @Environment(\.scenePhase) private var phase

    var body: some Scene {
        WindowGroup {
            RootView()
                .environmentObject(state)
                .preferredColorScheme(.dark)
                .onOpenURL { state.applyLink($0) }
        }
        .onChange(of: phase) { p in
            switch p {
            case .background: state.wentBackground()
            case .active: state.becameActive()
            default: break
            }
        }
    }
}

final class AppState: ObservableObject {
    @Published var hubURL: String { didSet { UserDefaults.standard.set(hubURL, forKey: "hubURL") } }
    @Published var user: String { didSet { UserDefaults.standard.set(user, forKey: "user") } }
    @Published var password: String { didSet { Keychain.set(password, for: "password") } }
    @Published var trustSelfSigned: Bool { didSet { UserDefaults.standard.set(trustSelfSigned, forKey: "trustSelfSigned") } }
    @Published var faceID: Bool { didSet { UserDefaults.standard.set(faceID, forKey: "faceID") } }
    @Published var certPin: String { didSet { UserDefaults.standard.set(certPin, forKey: "certPin") } } // SHA-256 сертификата хаба
    @Published var locked = false
    @Published var notice: String?
    @Published var showSettings = false
    @Published var reloadToken = 0

    private var backgroundAt: Date?
    private var authInProgress = false

    init() {
        let d = UserDefaults.standard
        hubURL = d.string(forKey: "hubURL") ?? ""
        user = d.string(forKey: "user") ?? ""
        password = Keychain.get("password") ?? ""
        trustSelfSigned = d.bool(forKey: "trustSelfSigned")
        faceID = d.bool(forKey: "faceID")
        certPin = d.string(forKey: "certPin") ?? ""
        // защита от зацикливания: если прошлый запуск упал во время Face ID (например, в LiveContainer
        // нет разрешения на Face ID), выключаем блокировку и сообщаем об этом
        if d.bool(forKey: "faceIDAttempt") {
            d.set(false, forKey: "faceIDAttempt")
            faceID = false
            notice = "Блокировка по Face ID выключена: при прошлом запуске проверка не удалась. В LiveContainer Face ID может быть недоступен."
        }
        locked = faceID
    }

    var url: URL? {
        var s = hubURL.trimmingCharacters(in: .whitespacesAndNewlines)
        if s.isEmpty { return nil }
        if !s.contains("://") { s = "http://" + s }
        return URL(string: s)
    }

    func wentBackground() {
        backgroundAt = Date()
    }

    func becameActive() {
        if faceID, let t = backgroundAt, Date().timeIntervalSince(t) > 30 {
            locked = true
        }
        backgroundAt = nil
        if locked { unlock() }
    }

    func unlock() {
        guard locked, !authInProgress else { return }
        let ctx = LAContext()
        var err: NSError?
        guard ctx.canEvaluatePolicy(.deviceOwnerAuthentication, error: &err) else {
            locked = false
            faceID = false
            notice = "Face ID и код-пароль недоступны — блокировка выключена."
            return
        }
        authInProgress = true
        UserDefaults.standard.set(true, forKey: "faceIDAttempt")
        ctx.evaluatePolicy(.deviceOwnerAuthentication, localizedReason: "Открыть servstat") { ok, _ in
            DispatchQueue.main.async {
                UserDefaults.standard.set(false, forKey: "faceIDAttempt")
                self.authInProgress = false
                if ok { self.locked = false }
            }
        }
    }
}

struct RootView: View {
    @EnvironmentObject var state: AppState

    var body: some View {
        ZStack {
            Color(red: 0.047, green: 0.059, blue: 0.075).ignoresSafeArea()
            if let url = state.url {
                HubView(url: url)
            } else {
                SetupView(first: true)
            }
            if state.locked {
                LockView()
            }
        }
        .sheet(isPresented: $state.showSettings) {
            SetupView(first: false)
        }
        .alert(item: Binding(get: { state.notice.map { Notice(text: $0) } }, set: { _ in state.notice = nil })) { n in
            Alert(title: Text("servstat"), message: Text(n.text), dismissButton: .default(Text("Понятно")))
        }
        .onAppear { if state.locked { state.unlock() } }
    }
}

struct Notice: Identifiable {
    let text: String
    var id: String { text }
}

struct LockView: View {
    @EnvironmentObject var state: AppState
    var body: some View {
        ZStack {
            Color(red: 0.047, green: 0.059, blue: 0.075).ignoresSafeArea()
            VStack(spacing: 18) {
                Image(systemName: "lock.fill").font(.system(size: 40)).foregroundColor(.gray)
                Text("servstat заблокирован").font(.headline).foregroundColor(.white)
                Button("Разблокировать") { state.unlock() }
                    .buttonStyle(.borderedProminent)
            }
        }
    }
}
