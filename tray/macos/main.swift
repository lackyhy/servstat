// Servstat — значок в строке меню macOS. Запускает встроенный хаб (srvhub) и показывает
// состояние всех серверов: нагрузку, трафик, тревоги; открывает дашборд и панели серверов.
import Cocoa

// MARK: - Модель /api/fleet

struct Sum: Decodable {
    let hostname: String; let os: String; let version: String; let uptime: Double; let numCpu: Int
    let load: [Double]; let cpu: Double; let mem: Double; let rx: Double; let tx: Double
    let diskMax: Double; let diskMount: String; let `public`: Int
}
struct SrvStatus: Decodable {
    let id: String; let name: String; let host: String; let port: Int; let tags: [String]?
    let state: String; let err: String?; let sum: Sum?; let alerts: [String]?; let outdated: Bool; let busy: String?
}
struct Fleet: Decodable { let servers: [SrvStatus]; let agentVersion: String; let hubVersion: String }

let hubPort = 9400
let hubURL = "http://127.0.0.1:\(hubPort)"
let webURL = "http://localhost:\(hubPort)"

// MARK: - Форматирование

func fBits(_ bps: Double) -> String {
    var n = bps * 8; let u = ["бит/с", "Кбит/с", "Мбит/с", "Гбит/с"]; var i = 0
    while n >= 1000 && i < u.count - 1 { n /= 1000; i += 1 }
    return i == 0 ? "\(Int(n)) \(u[i])" : String(format: n < 10 ? "%.1f %@" : "%.0f %@", n, u[i])
}
func fBitsShort(_ bps: Double) -> String {
    var n = bps * 8; let u = ["", "K", "M", "G"]; var i = 0
    while n >= 1000 && i < u.count - 1 { n /= 1000; i += 1 }
    return i == 0 ? "\(Int(n))" : String(format: n < 10 ? "%.1f%@" : "%.0f%@", n, u[i])
}
func fDur(_ s: Double) -> String {
    let s = Int(max(0, s)); let d = s / 86400, h = s % 86400 / 3600, m = s % 3600 / 60
    if d > 0 { return "\(d)д \(h)ч" }; if h > 0 { return "\(h)ч \(m)м" }; return "\(m)м"
}
func pct(_ v: Double) -> String { "\(Int(v.rounded()))%" }
let stateNames = ["online": "на связи", "connecting": "подключаюсь…", "noagent": "агент не отвечает", "error": "нет SSH", "disabled": "отключён", "busy": "занят"]

// MARK: - Хаб

final class Hub {
    var proc: Process?
    var lastStart = Date.distantPast
    let logPath = NSHomeDirectory() + "/Library/Logs/servstat-hub.log"

    func ensure() {
        guard proc == nil, Date().timeIntervalSince(lastStart) > 5,
              let bin = Bundle.main.path(forResource: "srvhub", ofType: nil) else { return }
        lastStart = Date()
        let p = Process()
        p.executableURL = URL(fileURLWithPath: bin)
        p.arguments = ["-listen", "127.0.0.1:\(hubPort)"]
        FileManager.default.createFile(atPath: logPath, contents: nil)
        if let h = FileHandle(forWritingAtPath: logPath) { h.seekToEndOfFile(); p.standardOutput = h; p.standardError = h }
        p.terminationHandler = { [weak self] _ in DispatchQueue.main.async { self?.proc = nil } }
        do { try p.run(); proc = p } catch { NSLog("servstat: не удалось запустить хаб: \(error)") }
    }

    func stop() {
        guard let p = proc else { return }
        p.terminate()
        let deadline = Date().addingTimeInterval(2)
        while p.isRunning && Date() < deadline { usleep(50_000) }
        proc = nil
    }
}

// MARK: - Приложение

@MainActor
final class App: NSObject, NSApplicationDelegate, NSMenuDelegate {
    let item = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
    let menu = NSMenu()
    let hub = Hub()
    var fleet: Fleet?
    var hubErr = ""
    var failedPolls = 0
    var sigSrc: DispatchSourceSignal?

    let font = NSFont.monospacedDigitSystemFont(ofSize: 13, weight: .regular)
    let small = NSFont.monospacedDigitSystemFont(ofSize: 11, weight: .regular)
    var mode: String { get { UserDefaults.standard.string(forKey: "mode") ?? "net" } set { UserDefaults.standard.set(newValue, forKey: "mode") } }

    func applicationDidFinishLaunching(_ n: Notification) {
        menu.delegate = self
        menu.autoenablesItems = false
        item.menu = menu
        item.button?.imagePosition = .imageLeading
        // корректно гасим хаб (и его туннели) при SIGTERM
        signal(SIGTERM, SIG_IGN)
        let src = DispatchSource.makeSignalSource(signal: SIGTERM, queue: .main)
        src.setEventHandler { MainActor.assumeIsolated { self.hub.stop(); exit(0) } }
        src.resume(); sigSrc = src
        renderBar(); rebuildMenu()
        tick()
        let t = Timer(timeInterval: 3, repeats: true) { [weak self] _ in MainActor.assumeIsolated { self?.tick() } }
        RunLoop.main.add(t, forMode: .common)
    }

    func applicationWillTerminate(_ n: Notification) { hub.stop() }

    // MARK: опрос

    func tick() {
        var req = URLRequest(url: URL(string: hubURL + "/api/fleet")!, cachePolicy: .reloadIgnoringLocalCacheData, timeoutInterval: 2.5)
        req.setValue("1", forHTTPHeaderField: "X-Agent")
        URLSession.shared.dataTask(with: req) { data, resp, err in
            var f: Fleet?; var e = ""
            if let data, (resp as? HTTPURLResponse)?.statusCode == 200 {
                do { f = try JSONDecoder().decode(Fleet.self, from: data) } catch { e = "ответ хаба не разобран: \(error)" }
            } else { e = err?.localizedDescription ?? "хаб не отвечает" }
            DispatchQueue.main.async { MainActor.assumeIsolated { self.got(f, e) } }
        }.resume()
    }

    func got(_ f: Fleet?, _ e: String) {
        if let f { fleet = f; hubErr = ""; failedPolls = 0 } else {
            hubErr = e; failedPolls += 1
            if failedPolls > 3 { fleet = nil }
            hub.ensure()
        }
        renderBar()
    }

    func post(_ path: String) {
        var req = URLRequest(url: URL(string: hubURL + path)!)
        req.httpMethod = "POST"; req.setValue("1", forHTTPHeaderField: "X-Agent")
        URLSession.shared.dataTask(with: req).resume()
    }

    // MARK: строка меню

    func renderBar() {
        guard let btn = item.button else { return }
        let sv = fleet?.servers ?? []
        let on = sv.filter { $0.state == "online" }
        let alerts = sv.reduce(0) { $0 + ($1.alerts?.isEmpty == false ? 1 : 0) }
        let bad = alerts > 0
        let img = NSImage(systemSymbolName: fleet == nil ? "bolt.horizontal.circle" : (bad ? "exclamationmark.triangle.fill" : "server.rack"), accessibilityDescription: "servstat")
        img?.isTemplate = !bad
        btn.image = img
        btn.contentTintColor = bad ? .systemOrange : nil
        var title = ""
        if fleet != nil {
            let rx = on.reduce(0) { $0 + ($1.sum?.rx ?? 0) }, tx = on.reduce(0) { $0 + ($1.sum?.tx ?? 0) }
            switch mode {
            case "net": title = "↓\(fBitsShort(rx)) ↑\(fBitsShort(tx))"
            case "count": title = "\(on.count)/\(sv.count)"
            case "both": title = "\(on.count)/\(sv.count)  ↓\(fBitsShort(rx)) ↑\(fBitsShort(tx))"
            default: title = ""
            }
            if bad && mode != "icon" { title += "  ⚠\(alerts)" }
        } else if mode != "icon" { title = "—" }
        btn.attributedTitle = NSAttributedString(string: title.isEmpty ? "" : " " + title,
            attributes: [.font: small, .foregroundColor: fleet == nil ? NSColor.secondaryLabelColor : NSColor.labelColor, .baselineOffset: 0.5])
        btn.toolTip = fleet == nil ? "servstat: хаб не отвечает" : "servstat: \(on.count) из \(sv.count) серверов на связи"
    }

    // MARK: меню (пересобирается при каждом открытии)

    func menuWillOpen(_ menu: NSMenu) { rebuildMenu(); tick() }

    func row(_ dot: String, _ dotColor: NSColor, _ name: String, _ value: String, valueColor: NSColor = .secondaryLabelColor) -> NSAttributedString {
        let ps = NSMutableParagraphStyle(); ps.tabStops = [NSTextTab(textAlignment: .left, location: 160)]
        let s = NSMutableAttributedString(string: dot + " ", attributes: [.font: font, .foregroundColor: dotColor, .paragraphStyle: ps])
        s.append(NSAttributedString(string: name + "\t", attributes: [.font: NSFont.systemFont(ofSize: 13, weight: .medium), .foregroundColor: NSColor.labelColor, .paragraphStyle: ps]))
        s.append(NSAttributedString(string: value, attributes: [.font: small, .foregroundColor: valueColor, .paragraphStyle: ps]))
        return s
    }

    func mi(_ title: String, _ action: Selector?, _ obj: Any? = nil, key: String = "") -> NSMenuItem {
        let m = NSMenuItem(title: title, action: action, keyEquivalent: key)
        m.target = self; m.representedObject = obj; m.isEnabled = action != nil
        return m
    }

    func rebuildMenu() {
        menu.removeAllItems()
        guard let f = fleet else {
            menu.addItem(mi("servstat: хаб не отвечает", nil))
            if !hubErr.isEmpty { menu.addItem(mi(hubErr, nil)) }
            menu.addItem(mi("Перезапустить хаб", #selector(restartHub)))
            menu.addItem(mi("Логи хаба", #selector(openLog)))
            menu.addItem(.separator())
            menu.addItem(mi("Выход", #selector(quit), key: "q"))
            return
        }
        let on = f.servers.filter { $0.state == "online" }
        let head = mi("", nil)
        head.attributedTitle = NSAttributedString(string: "servstat · серверов \(f.servers.count) · на связи \(on.count)", attributes: [.font: small, .foregroundColor: NSColor.secondaryLabelColor])
        menu.addItem(head)
        menu.addItem(mi("Открыть дашборд", #selector(openURL(_:)), "#/", key: "o"))
        menu.addItem(.separator())

        if f.servers.isEmpty {
            menu.addItem(mi("Серверов пока нет", nil))
        }
        for s in f.servers {
            let it = mi("", #selector(openURL(_:)), "#/s/\(s.id)")
            let (dot, dc): (String, NSColor) = {
                switch s.state {
                case "online": return (s.alerts?.isEmpty == false ? "▲" : "●", s.alerts?.isEmpty == false ? .systemOrange : .systemGreen)
                case "connecting", "busy": return ("◌", .systemBlue)
                case "noagent": return ("●", .systemYellow)
                case "disabled": return ("○", .tertiaryLabelColor)
                default: return ("●", .systemRed)
                }
            }()
            var value: String
            if let x = s.sum, s.state == "online" {
                value = "CPU \(pct(x.cpu))  RAM \(pct(x.mem))  ↓\(fBitsShort(x.rx)) ↑\(fBitsShort(x.tx))"
            } else {
                value = stateNames[s.state] ?? s.state
                if let b = s.busy, !b.isEmpty { value = b + "…" }
            }
            it.attributedTitle = row(dot, dc, s.name, value)
            let sub = NSMenu(); sub.autoenablesItems = false
            let info = mi("", nil)
            var line = "\(s.host)\(s.port > 0 ? ":\(s.port)" : "")"
            if let x = s.sum { line += " · \(x.os) · up \(fDur(x.uptime)) · агент \(x.version)" }
            info.attributedTitle = NSAttributedString(string: line, attributes: [.font: small, .foregroundColor: NSColor.secondaryLabelColor])
            sub.addItem(info)
            if let e = s.err, !e.isEmpty, s.state != "online" {
                let ei = mi("", nil); ei.attributedTitle = NSAttributedString(string: e, attributes: [.font: small, .foregroundColor: NSColor.systemRed]); sub.addItem(ei)
            }
            for a in s.alerts ?? [] { let ai = mi("⚠ " + a, nil); sub.addItem(ai) }
            sub.addItem(.separator())
            sub.addItem(mi("Открыть панель", #selector(openURL(_:)), "#/s/\(s.id)"))
            for (t, n) in [("traffic", "Трафик"), ("procs", "Процессы"), ("ports", "Порты"), ("services", "Сервисы"), ("logs", "Логи"), ("security", "Безопасность")] {
                sub.addItem(mi("   " + n, #selector(openURL(_:)), "#/s/\(s.id)/\(t)"))
            }
            sub.addItem(.separator())
            sub.addItem(mi("Переподключить туннель", #selector(reconnect(_:)), s.id))
            sub.addItem(mi("Скопировать конфиг, чтобы поделиться", #selector(copyShare(_:)), s.id))
            if s.outdated { sub.addItem(mi("Обновить агента до \(f.agentVersion)…", #selector(openURL(_:)), "#/s/\(s.id)")) }
            it.submenu = sub
            menu.addItem(it)
        }
        menu.addItem(.separator())
        menu.addItem(mi("Добавить сервер…", #selector(openURL(_:)), "#/add", key: "n"))
        menu.addItem(mi("Добавить сервер из буфера обмена", #selector(importClipboard)))

        let mm = NSMenu()
        for (k, n) in [("net", "Суммарный трафик ↓↑"), ("count", "Серверы на связи"), ("both", "Серверы + трафик"), ("icon", "Только значок")] {
            let i = mi(n, #selector(setMode(_:)), k); i.state = k == mode ? .on : .off; mm.addItem(i)
        }
        let mItem = mi("В строке меню", nil); mItem.isEnabled = true; mItem.submenu = mm
        menu.addItem(mItem)
        let login = mi("Запускать при входе", #selector(toggleLogin))
        login.state = FileManager.default.fileExists(atPath: launchAgentPath) ? .on : .off
        menu.addItem(login)
        menu.addItem(mi("Логи хаба", #selector(openLog)))
        menu.addItem(.separator())
        menu.addItem(mi("Выход", #selector(quit), key: "q"))
    }

    // MARK: действия

    @objc func openURL(_ s: NSMenuItem) {
        if let p = s.representedObject as? String, let u = URL(string: webURL + "/" + p) { NSWorkspace.shared.open(u) }
    }
    @objc func reconnect(_ s: NSMenuItem) { if let id = s.representedObject as? String { post("/api/servers/\(id)/reconnect") } }
    // код servstat:… — без ключей и паролей; получатель вставляет его в «+ Сервер»
    @objc func copyShare(_ s: NSMenuItem) {
        guard let id = s.representedObject as? String, let url = URL(string: hubURL + "/api/servers/\(id)/share") else { return }
        URLSession.shared.dataTask(with: url) { data, _, _ in
            guard let data, let obj = try? JSONSerialization.jsonObject(with: data) as? [String: String], let code = obj["code"] else { return }
            DispatchQueue.main.async {
                NSPasteboard.general.clearContents()
                NSPasteboard.general.setString(code, forType: .string)
            }
        }.resume()
    }
    // один код servstat:… в буфере — сразу заполненная форма; несколько или ни одного — окно импорта
    @objc func importClipboard() {
        let text = NSPasteboard.general.string(forType: .string) ?? ""
        let re = try? NSRegularExpression(pattern: "(?:servstat:|#/import/)([A-Za-z0-9_-]+)")
        let found = re?.matches(in: text, range: NSRange(text.startIndex..., in: text)).compactMap { Range($0.range(at: 1), in: text).map { String(text[$0]) } } ?? []
        let path = found.count == 1 ? "#/import/\(found[0])" : "#/import"
        if let u = URL(string: webURL + "/" + path) { NSWorkspace.shared.open(u) }
    }
    @objc func setMode(_ s: NSMenuItem) { mode = s.representedObject as? String ?? "net"; renderBar() }
    @objc func restartHub() { hub.stop(); hub.lastStart = .distantPast; hub.ensure() }
    @objc func openLog() { NSWorkspace.shared.open(URL(fileURLWithPath: hub.logPath)) }
    @objc func quit() { hub.stop(); NSApp.terminate(nil) }

    var launchAgentPath: String { NSHomeDirectory() + "/Library/LaunchAgents/com.servstat.app.plist" }
    @objc func toggleLogin() {
        let fm = FileManager.default
        if fm.fileExists(atPath: launchAgentPath) { try? fm.removeItem(atPath: launchAgentPath); return }
        let exe = Bundle.main.executablePath ?? CommandLine.arguments[0]
        let plist: [String: Any] = ["Label": "com.servstat.app", "ProgramArguments": [exe], "RunAtLoad": true, "ProcessType": "Interactive"]
        try? fm.createDirectory(atPath: NSHomeDirectory() + "/Library/LaunchAgents", withIntermediateDirectories: true)
        if let d = try? PropertyListSerialization.data(fromPropertyList: plist, format: .xml, options: 0) { fm.createFile(atPath: launchAgentPath, contents: d) }
    }
}

let app = NSApplication.shared
let delegate = MainActor.assumeIsolated { App() }
app.delegate = delegate
app.setActivationPolicy(.accessory)
app.run()
