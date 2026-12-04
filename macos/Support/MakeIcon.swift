import AppKit

let iconset = URL(fileURLWithPath: CommandLine.arguments[1], isDirectory: true)
try FileManager.default.createDirectory(at: iconset, withIntermediateDirectories: true)

for pointSize in [16, 32, 128, 256, 512] {
    for scale in [1, 2] {
        let pixels = pointSize * scale
        let bitmap = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: pixels, pixelsHigh: pixels,
                                      bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB,
                                      bytesPerRow: 0, bitsPerPixel: 0)!
        NSGraphicsContext.saveGraphicsState()
        let context = NSGraphicsContext(bitmapImageRep: bitmap)!
        NSGraphicsContext.current = context
        context.cgContext.scaleBy(x: CGFloat(pixels) / 1024, y: CGFloat(pixels) / 1024)

        NSColor(srgbRed: 0.125, green: 0.13, blue: 0.14, alpha: 1).setFill()
        NSBezierPath(roundedRect: NSRect(x: 88, y: 88, width: 848, height: 848), xRadius: 200, yRadius: 200).fill()

        let stroke = NSColor(srgbRed: 0.95, green: 0.96, blue: 0.97, alpha: 1)
        stroke.setStroke()
        stroke.setFill()
        let cat = NSBezierPath()
        cat.lineWidth = 38
        cat.lineJoinStyle = .round
        cat.lineCapStyle = .round
        cat.move(to: NSPoint(x: 304, y: 554))
        cat.line(to: NSPoint(x: 346, y: 730))
        cat.line(to: NSPoint(x: 482, y: 646))
        cat.line(to: NSPoint(x: 542, y: 646))
        cat.line(to: NSPoint(x: 678, y: 730))
        cat.line(to: NSPoint(x: 720, y: 554))
        cat.line(to: NSPoint(x: 720, y: 486))
        cat.curve(to: NSPoint(x: 512, y: 304), controlPoint1: NSPoint(x: 720, y: 379), controlPoint2: NSPoint(x: 629, y: 304))
        cat.curve(to: NSPoint(x: 304, y: 486), controlPoint1: NSPoint(x: 395, y: 304), controlPoint2: NSPoint(x: 304, y: 379))
        cat.close()
        cat.stroke()
        for x in [420, 604] {
            NSBezierPath(ovalIn: NSRect(x: x - 18, y: 506, width: 36, height: 36)).fill()
        }
        let mouth = NSBezierPath()
        mouth.lineWidth = 32
        mouth.lineCapStyle = .round
        mouth.move(to: NSPoint(x: 474, y: 430))
        mouth.line(to: NSPoint(x: 550, y: 430))
        mouth.stroke()
        NSGraphicsContext.restoreGraphicsState()

        let suffix = scale == 1 ? "" : "@2x"
        try bitmap.representation(using: .png, properties: [:])!.write(
            to: iconset.appendingPathComponent("icon_\(pointSize)x\(pointSize)\(suffix).png"))
    }
}
