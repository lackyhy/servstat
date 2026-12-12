import SwiftUI
import WebKit

struct HubView: View {
    @EnvironmentObject var state: AppState
    let url: URL
    @State private var error: String?
    @State private var loading = true

    var body: some View {
        ZStack(alignment: .bottomTrailing) {
            WebView(state: state, url: url, error: $error, loading: $loading)
                .ignoresSafeArea(edges: .bottom)
            if let e = error {
                ErrorView(text: e, url: url)
            }
        }
    }
}

struct ErrorView: View {
    @EnvironmentObject var state: AppState
    let text: String
    let url: URL
    var body: some View {
        ZStack {
            Color(red: 0.047, green: 0.059, blue: 0.075).ignoresSafeArea()
            VStack(spacing: 14) {
                Image(systemName: "wifi.exclamationmark").font(.system(size: 38)).foregroundColor(.orange)
                Text("Хаб не открывается").font(.headline).foregroundColor(.white)
                Text(url.absoluteString).font(.footnote.monospaced()).foregroundColor(.gray)
                Text(text).font(.footnote).foregroundColor(.gray).multilineTextAlignment(.center).padding(.horizontal, 30)
                Text("Хаб должен быть доступен с телефона: запущен на сервере или в той же сети/VPN, и слушать не только 127.0.0.1.")
                    .font(.caption).foregroundColor(.gray.opacity(0.8)).multilineTextAlignment(.center).padding(.horizontal, 30)
                HStack(spacing: 12) {
                    Button("Повторить") { state.reloadToken += 1 }.buttonStyle(.borderedProminent)
                    Button("Настройки") { state.showSettings = true }.buttonStyle(.bordered)
                }
            }
        }
    }
}

struct WebView: UIViewRepresentable {
    let state: AppState // передаём явно: EnvironmentObject из координатора читать небезопасно
    let url: URL
    @Binding var error: String?
    @Binding var loading: Bool

    func makeCoordinator() -> Coordinator { Coordinator(self) }

    func makeUIView(context: Context) -> WKWebView {
        let cfg = WKWebViewConfiguration()
        // мост для страницы хаба: «Ещё → Настройки приложения»
        cfg.userContentController.add(WeakHandler(context.coordinator), name: "servstat")
        cfg.websiteDataStore = .default() // куки входа в хаб сохраняются
        cfg.allowsInlineMediaPlayback = true
        let wv = WKWebView(frame: .zero, configuration: cfg)
        wv.navigationDelegate = context.coordinator
        wv.uiDelegate = context.coordinator
        wv.allowsBackForwardNavigationGestures = true
        wv.isOpaque = false
        wv.backgroundColor = UIColor(red: 0.047, green: 0.059, blue: 0.075, alpha: 1)
        wv.scrollView.backgroundColor = wv.backgroundColor
        // отступы под чёлку и домашний индикатор делает сама страница (env(safe-area-inset-*)),
        // иначе WebView добавляет свой и нижняя панель хаба уезжает вверх
        wv.scrollView.contentInsetAdjustmentBehavior = .never
        wv.customUserAgent = nil
        let rc = UIRefreshControl()
        rc.addTarget(context.coordinator, action: #selector(Coordinator.refresh(_:)), for: .valueChanged)
        wv.scrollView.refreshControl = rc
        context.coordinator.loadedToken = state.reloadToken
        context.coordinator.loadedURL = url
        wv.load(URLRequest(url: url))
        return wv
    }

    func updateUIView(_ wv: WKWebView, context: Context) {
        context.coordinator.parent = self
        let c = context.coordinator
        if c.loadedURL != url || c.loadedToken != state.reloadToken {
            c.loadedURL = url
            c.loadedToken = state.reloadToken
            DispatchQueue.main.async { self.error = nil }
            wv.load(URLRequest(url: url))
        }
    }

    final class Coordinator: NSObject, WKNavigationDelegate, WKUIDelegate, WKScriptMessageHandler {
        var parent: WebView
        var loadedURL: URL?
        var loadedToken = 0
        var authFails = 0

        init(_ p: WebView) { parent = p }

        func userContentController(_ c: WKUserContentController, didReceive message: WKScriptMessage) {
            if (message.body as? String) == "settings" {
                DispatchQueue.main.async { self.parent.state.showSettings = true }
                return
            }
            // файл со страницы (картинка, CSV): WebView не умеет скачивать — отдаём в системное «Поделиться»
            guard let m = message.body as? [String: Any], m["type"] as? String == "share",
                  let b64 = m["data"] as? String, let data = Data(base64Encoded: b64) else { return }
            let name = ((m["name"] as? String) ?? "servstat").replacingOccurrences(of: "/", with: "_")
            let url = FileManager.default.temporaryDirectory.appendingPathComponent(name)
            do { try data.write(to: url, options: .atomic) } catch { return }
            DispatchQueue.main.async {
                guard let root = UIApplication.shared.connectedScenes.compactMap({ ($0 as? UIWindowScene)?.keyWindow }).first?.rootViewController else { return }
                var top = root
                while let p = top.presentedViewController { top = p }
                let vc = UIActivityViewController(activityItems: [url], applicationActivities: nil)
                if let pop = vc.popoverPresentationController { // iPad
                    pop.sourceView = top.view
                    pop.sourceRect = CGRect(x: top.view.bounds.midX, y: top.view.bounds.maxY - 80, width: 1, height: 1)
                }
                top.present(vc, animated: true)
            }
        }

        @objc func refresh(_ rc: UIRefreshControl) {
            (rc.superview?.superview as? WKWebView)?.reload()
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.8) { rc.endRefreshing() }
        }

        func webView(_ webView: WKWebView, didStartProvisionalNavigation navigation: WKNavigation!) {
            parent.loading = true
        }

        func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
            parent.loading = false
            parent.error = nil
            authFails = 0
        }

        func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
            fail(error)
        }

        func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: Error) {
            fail(error)
        }

        private func fail(_ error: Error) {
            let e = error as NSError
            if e.code == NSURLErrorCancelled { return }
            parent.loading = false
            parent.error = e.localizedDescription
        }

        // вход: Basic Auth хаба и самоподписанный сертификат (если разрешён в настройках)
        func webView(_ webView: WKWebView, didReceive challenge: URLAuthenticationChallenge,
                     completionHandler: @escaping (URLSession.AuthChallengeDisposition, URLCredential?) -> Void) {
            let space = challenge.protectionSpace
            switch space.authenticationMethod {
            case NSURLAuthenticationMethodServerTrust:
                let pin = parent.state.certPin
                if space.host == parent.url.host, let t = space.serverTrust, !pin.isEmpty {
                    if certSHA256(t) == pin {
                        completionHandler(.useCredential, URLCredential(trust: t))
                    } else {
                        completionHandler(.cancelAuthenticationChallenge, nil)
                        DispatchQueue.main.async {
                            self.parent.error = "Сертификат хаба не совпадает с запомненным. Если хаб переустановили — отсканируйте новый QR-код в настройках приложения; иначе кто-то в сети подменяет хаб."
                        }
                    }
                } else if parent.state.trustSelfSigned, space.host == parent.url.host, let t = space.serverTrust {
                    completionHandler(.useCredential, URLCredential(trust: t))
                } else {
                    completionHandler(.performDefaultHandling, nil)
                }
            case NSURLAuthenticationMethodHTTPBasic, NSURLAuthenticationMethodHTTPDigest:
                let st = parent.state
                if !st.user.isEmpty, authFails < 2 {
                    authFails += 1
                    completionHandler(.useCredential, URLCredential(user: st.user, password: st.password, persistence: .forSession))
                } else {
                    completionHandler(.cancelAuthenticationChallenge, nil)
                    DispatchQueue.main.async {
                        self.parent.error = st.user.isEmpty ? "Хаб просит логин и пароль — укажите их в настройках." : "Хаб не принял логин и пароль."
                    }
                }
            default:
                completionHandler(.performDefaultHandling, nil)
            }
        }

        // ссылки «в отдельной вкладке» открываем здесь же
        func webView(_ webView: WKWebView, createWebViewWith configuration: WKWebViewConfiguration,
                     for navigationAction: WKNavigationAction, windowFeatures: WKWindowFeatures) -> WKWebView? {
            if navigationAction.targetFrame == nil { webView.load(navigationAction.request) }
            return nil
        }

        // alert/confirm/prompt страницы — системными окнами iOS
        func webView(_ webView: WKWebView, runJavaScriptAlertPanelWithMessage message: String,
                     initiatedByFrame frame: WKFrameInfo, completionHandler: @escaping () -> Void) {
            present(UIAlertController(title: nil, message: message, preferredStyle: .alert), actions: [("OK", .default, { completionHandler() })], fallback: completionHandler)
        }

        func webView(_ webView: WKWebView, runJavaScriptConfirmPanelWithMessage message: String,
                     initiatedByFrame frame: WKFrameInfo, completionHandler: @escaping (Bool) -> Void) {
            present(UIAlertController(title: nil, message: message, preferredStyle: .alert),
                    actions: [("Отмена", .cancel, { completionHandler(false) }), ("Да", .default, { completionHandler(true) })],
                    fallback: { completionHandler(false) })
        }

        func webView(_ webView: WKWebView, runJavaScriptTextInputPanelWithPrompt prompt: String, defaultText: String?,
                     initiatedByFrame frame: WKFrameInfo, completionHandler: @escaping (String?) -> Void) {
            let a = UIAlertController(title: nil, message: prompt, preferredStyle: .alert)
            a.addTextField { $0.text = defaultText }
            present(a, actions: [("Отмена", .cancel, { completionHandler(nil) }), ("OK", .default, { completionHandler(a.textFields?.first?.text) })],
                    fallback: { completionHandler(nil) })
        }

        private func present(_ a: UIAlertController, actions: [(String, UIAlertAction.Style, () -> Void)], fallback: @escaping () -> Void) {
            for (t, s, f) in actions { a.addAction(UIAlertAction(title: t, style: s) { _ in f() }) }
            guard let root = UIApplication.shared.connectedScenes.compactMap({ ($0 as? UIWindowScene)?.keyWindow }).first?.rootViewController else {
                fallback(); return
            }
            var top = root
            while let p = top.presentedViewController { top = p }
            top.present(a, animated: true)
        }
    }
}


// WKUserContentController держит обработчик сильной ссылкой — прослойка, чтобы не было утечки
final class WeakHandler: NSObject, WKScriptMessageHandler {
    weak var target: WKScriptMessageHandler?
    init(_ t: WKScriptMessageHandler) { target = t }
    func userContentController(_ c: WKUserContentController, didReceive m: WKScriptMessage) {
        target?.userContentController(c, didReceive: m)
    }
}
