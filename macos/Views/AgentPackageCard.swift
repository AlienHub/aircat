import SwiftUI

struct AgentPackageCard: View {
    let package: HubPackage
    let working: Bool
    let open: () -> Void
    let export: (AgentArchive) -> Void

    @State private var hovering = false

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: 14)
        VStack(alignment: .leading, spacing: 0) {
            Button(action: open) {
                cardContents
                    .padding(17)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .help("查看 \(package.id) 的版本和定义")
            Divider()
            HStack {
                Text("\(package.versions.count) 个版本")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                Spacer(minLength: 8)
                AgentArchiveMenu(version: package.latest, working: working, export: export)
                    .menuStyle(.borderlessButton)
                    .menuIndicator(.visible)
                    .foregroundStyle(Color.airCatBlue)
                    .fixedSize()
            }
            .padding(.horizontal, 16)
            .frame(height: 42)
        }
        .background(Color(nsColor: .textBackgroundColor), in: shape)
        .overlay {
            shape.strokeBorder(hovering ? Color.secondary.opacity(0.35) : Color.secondary.opacity(0.18))
                .allowsHitTesting(false)
        }
        .onHover { hovering = $0 }
        .accessibilityElement(children: .contain)
    }

    private var cardContents: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                Image(systemName: "shippingbox")
                    .font(.system(size: 20, weight: .medium))
                    .foregroundStyle(.secondary)
                    .frame(width: 42, height: 42)
                    .background(.quaternary.opacity(0.55), in: RoundedRectangle(cornerRadius: 10))
                    .accessibilityHidden(true)
                Spacer(minLength: 6)
                Text("v\(package.latest.version)")
                    .font(.system(.caption, design: .monospaced))
                    .foregroundStyle(.secondary)
            }
            VStack(alignment: .leading, spacing: 5) {
                Text(package.id)
                    .font(.headline)
                    .lineLimit(1)
                Text(package.latest.description)
                    .font(.callout)
                    .foregroundStyle(.secondary)
                    .lineLimit(2, reservesSpace: true)
            }
        }
    }
}
