import AppKit
import SwiftUI

extension Color {
    static let workbenchListBackground = Color(nsColor: NSColor(name: nil) { appearance in
        let dark = appearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua
        return NSColor(white: dark ? 0.135 : 0.972, alpha: 1)
    })

    static let airCatBlue = Color(nsColor: NSColor(name: nil) { appearance in
        if appearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua {
            return NSColor(srgbRed: 0.48, green: 0.66, blue: 0.99, alpha: 1)
        }
        return NSColor(srgbRed: 0.15, green: 0.34, blue: 0.68, alpha: 1)
    })
}

@MainActor
func copyToClipboard(_ value: String) {
    NSPasteboard.general.clearContents()
    NSPasteboard.general.setString(value, forType: .string)
}

struct DetailPage<Content: View>: View {
    @ViewBuilder let content: Content

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 24) { content }
                .frame(maxWidth: 760, alignment: .leading)
                .padding(28)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
        .background(Color(nsColor: .textBackgroundColor))
    }
}

struct DetailHeading: View {
    let title: String
    var subtitle = ""
    let icon: String

    var body: some View {
        HStack(alignment: .top, spacing: 13) {
            Image(systemName: icon)
                .font(.system(size: 21, weight: .medium))
                .foregroundStyle(.secondary)
                .frame(width: 42, height: 42)
                .background(.quaternary.opacity(0.45), in: RoundedRectangle(cornerRadius: 10))
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 5) {
                Text(title).font(.title2.weight(.semibold)).textSelection(.enabled)
                    .accessibilityAddTraits(.isHeader)
                if !subtitle.isEmpty {
                    Text(subtitle).foregroundStyle(.secondary).textSelection(.enabled)
                }
            }
        }
    }
}

struct DetailSection<Content: View>: View {
    let title: String
    @ViewBuilder let content: Content

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(title).font(.headline).accessibilityAddTraits(.isHeader)
            content
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

struct DetailRow: View {
    let title: String
    var subtitle = ""
    var value = ""
    var icon = ""

    var body: some View {
        HStack(alignment: .top, spacing: 9) {
            if !icon.isEmpty {
                Image(systemName: icon).foregroundStyle(.secondary).frame(width: 16)
                    .accessibilityHidden(true)
            }
            VStack(alignment: .leading, spacing: 4) {
                Text(title).textSelection(.enabled)
                if !subtitle.isEmpty {
                    Text(subtitle).font(.caption).foregroundStyle(.secondary).textSelection(.enabled)
                }
            }
            Spacer(minLength: 12)
            if !value.isEmpty { Text(value).font(.caption).foregroundStyle(.secondary) }
        }
        .padding(.vertical, 7)
    }
}

struct ListCaption: View {
    let title: String
    let count: Int

    var body: some View {
        HStack {
            Text(title).font(.subheadline.weight(.semibold)).accessibilityAddTraits(.isHeader)
            Spacer(minLength: 8)
            Text(count, format: .number).font(.caption.monospacedDigit())
                .foregroundStyle(.secondary).accessibilityLabel("共 \(count) 项")
        }
        .padding(.horizontal, 15)
        .padding(.vertical, 12)
    }
}

struct OnboardingState: View {
    let title: String
    let icon: String
    let message: String
    var action = "重试"
    var retry: (() -> Void)?

    var body: some View {
        ContentUnavailableView {
            Label(title, systemImage: icon)
        } description: {
            Text(message).textSelection(.enabled)
        } actions: {
            if let retry { Button(action, action: retry).buttonStyle(.bordered) }
        }
    }
}

struct RequestState: View {
    let error: Error
    var compose = false
    let retry: () -> Void
    @Environment(\.openAirCatCredentials) private var openCredentials

    var body: some View {
        if (error as? AirCatError)?.status == 401 {
            OnboardingState(title: "需要管理令牌", icon: "lock", message: "输入 AirCat 管理令牌以继续。",
                            action: "输入令牌", retry: openCredentials)
        } else if compose && (error as? AirCatError)?.status == 503 {
            OnboardingState(title: "等待连接 Agent Compose", icon: "square.stack.3d.up",
                            message: "在 AirCat 服务环境设置 AGENTHUB_COMPOSE_URL 和对应凭据，然后重新连接。",
                            action: "重新连接", retry: retry)
        } else {
            OnboardingState(title: "暂时无法加载", icon: "exclamationmark.circle",
                            message: error.localizedDescription, retry: retry)
        }
    }
}

private struct CredentialsAction: EnvironmentKey {
    static let defaultValue: @MainActor () -> Void = {}
}

extension EnvironmentValues {
    var openAirCatCredentials: @MainActor () -> Void {
        get { self[CredentialsAction.self] }
        set { self[CredentialsAction.self] = newValue }
    }
}

struct InlineFeedback: View {
    var message: String
    var symbol = "info.circle"

    var body: some View {
        Label(message, systemImage: symbol)
            .font(.callout).foregroundStyle(.secondary).textSelection(.enabled)
            .frame(maxWidth: .infinity, alignment: .leading)
    }
}
