import SwiftUI
import Security

struct SetupView: View {
    @EnvironmentObject var state: AppState
    @Environment(\.dismiss) private var dismiss
    let first: Bool

    @State private var url = ""
    @State private var user = ""
    @State private var password = ""
    @State private var trust = false
    @State private var faceID = false

    var body: some View {
        NavigationView {
            Form {
                if first {
                    Section {
                        VStack(alignment: .leading, spacing: 6) {
                            Text("servstat").font(.title2.bold())
                            Text("Тонкий клиент хаба: открывает его интерфейс. Укажите адрес хаба, доступный с телефона.")
                                .font(.footnote).foregroundColor(.secondary)
                        }
                        .padding(.vertical, 4)
                    }
                }
                Section {
                    TextField("https://hub.example.com", text: $url)
                        .keyboardType(.URL)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .font(.body.monospaced())
                } header: {
                    Text("Адрес хаба")
                } footer: {
                    Text("Хаб на сервере (24/7) или на компьютере в той же сети или VPN, например http://192.168.1.10:9400. Хаб по умолчанию слушает только 127.0.0.1 — с телефона его так не видно.")
                }
                Section {
                    TextField("логин", text: $user)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    SecureField("пароль", text: $password)
                } header: {
                    Text("Вход (если хаб его просит)")
                } footer: {
                    Text("Для HTTP Basic Auth (например, хаб за nginx). Пароль хранится в связке ключей iOS.")
                }
                Section {
                    Toggle("Доверять самоподписанному сертификату", isOn: $trust)
                    Toggle("Блокировка по Face ID", isOn: $faceID)
                } footer: {
                    Text("Самоподписанному сертификату доверяем только для адреса хаба. Face ID в LiveContainer может быть недоступен — тогда блокировка выключится сама.")
                }
                if !first {
                    Section {
                        Button("Обновить страницу") {
                            save()
                            state.reloadToken += 1
                            dismiss()
                        }
                        Button("Сбросить вход (куки) и перезагрузить", role: .destructive) {
                            HTTPCookieStorage.shared.removeCookies(since: .distantPast)
                            WebsiteData.clear { state.reloadToken += 1 }
                            dismiss()
                        }
                    }
                    Section {
                        Text("servstat для iPhone \(Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "")")
                            .font(.footnote).foregroundColor(.secondary)
                    }
                }
            }
            .navigationTitle(first ? "Подключение" : "Настройки")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button(first ? "Подключить" : "Готово") {
                        save()
                        if !first { dismiss() }
                    }
                    .disabled(url.trimmingCharacters(in: .whitespaces).isEmpty)
                }
                if !first {
                    ToolbarItem(placement: .cancellationAction) {
                        Button("Отмена") { dismiss() }
                    }
                }
            }
        }
        .navigationViewStyle(.stack)
        .onAppear {
            url = state.hubURL
            user = state.user
            password = state.password
            trust = state.trustSelfSigned
            faceID = state.faceID
        }
    }

    private func save() {
        let changed = url != state.hubURL || user != state.user || password != state.password || trust != state.trustSelfSigned
        state.hubURL = url.trimmingCharacters(in: .whitespacesAndNewlines)
        state.user = user
        state.password = password
        state.trustSelfSigned = trust
        state.faceID = faceID
        if changed { state.reloadToken += 1 }
    }
}

import WebKit

enum WebsiteData {
    static func clear(_ done: @escaping () -> Void) {
        let store = WKWebsiteDataStore.default()
        store.removeData(ofTypes: WKWebsiteDataStore.allWebsiteDataTypes(), modifiedSince: .distantPast, completionHandler: done)
    }
}

enum Keychain {
    private static let service = "servstat.client"

    static func set(_ value: String, for key: String) {
        let q: [String: Any] = [kSecClass as String: kSecClassGenericPassword, kSecAttrService as String: service, kSecAttrAccount as String: key]
        SecItemDelete(q as CFDictionary)
        if value.isEmpty { return }
        var add = q
        add[kSecValueData as String] = Data(value.utf8)
        add[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
        if SecItemAdd(add as CFDictionary, nil) != errSecSuccess {
            UserDefaults.standard.set(value, forKey: "kc." + key) // в LiveContainer связка ключей может быть недоступна
        } else {
            UserDefaults.standard.removeObject(forKey: "kc." + key)
        }
    }

    static func get(_ key: String) -> String? {
        let q: [String: Any] = [kSecClass as String: kSecClassGenericPassword, kSecAttrService as String: service, kSecAttrAccount as String: key,
                                kSecReturnData as String: true, kSecMatchLimit as String: kSecMatchLimitOne]
        var out: AnyObject?
        if SecItemCopyMatching(q as CFDictionary, &out) == errSecSuccess, let d = out as? Data {
            return String(data: d, encoding: .utf8)
        }
        return UserDefaults.standard.string(forKey: "kc." + key)
    }
}
