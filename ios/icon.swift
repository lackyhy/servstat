// Рисует иконку приложения (запуск: swift icon.swift <папка>): тёмный фон, три столбика метрик и пульс.
import AppKit

let out = CommandLine.arguments.count > 1 ? CommandLine.arguments[1] : "."
let sizes: [(String, CGFloat)] = [("AppIcon60x60@2x.png", 120), ("AppIcon60x60@3x.png", 180), ("AppIcon76x76@2x~ipad.png", 152),
                                   ("AppIcon76x76~ipad.png", 76), ("AppIcon1024.png", 1024)]

func draw(_ s: CGFloat) -> Data {
    let rep = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: Int(s), pixelsHigh: Int(s), bitsPerSample: 8, samplesPerPixel: 4,
                               hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0)!
    NSGraphicsContext.saveGraphicsState()
    NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: rep)
    let g = NSGraphicsContext.current!.cgContext
    let k = s / 1024
    // фон без прозрачности (иконки iOS не должны быть прозрачными)
    let bg = CGGradient(colorsSpace: CGColorSpaceCreateDeviceRGB(),
                        colors: [CGColor(red: 0.07, green: 0.09, blue: 0.12, alpha: 1), CGColor(red: 0.03, green: 0.04, blue: 0.055, alpha: 1)] as CFArray,
                        locations: [0, 1])!
    g.drawLinearGradient(bg, start: CGPoint(x: 0, y: s), end: CGPoint(x: s, y: 0), options: [])
    // столбики
    let acc = CGColor(red: 0.353, green: 0.663, blue: 1, alpha: 1)
    let ok = CGColor(red: 0.27, green: 0.75, blue: 0.54, alpha: 1)
    let bars: [(CGFloat, CGFloat, CGColor)] = [(250, 330, acc), (450, 520, acc), (650, 420, ok)]
    for (x, h, c) in bars {
        let r = CGRect(x: x * k, y: 220 * k, width: 130 * k, height: h * k)
        g.addPath(CGPath(roundedRect: r, cornerWidth: 26 * k, cornerHeight: 26 * k, transform: nil))
        g.setFillColor(c.copy(alpha: 0.9)!)
        g.fillPath()
    }
    // пульс поверх
    g.setStrokeColor(CGColor(red: 0.95, green: 0.97, blue: 1, alpha: 1))
    g.setLineWidth(46 * k)
    g.setLineCap(.round)
    g.setLineJoin(.round)
    let pts: [(CGFloat, CGFloat)] = [(150, 600), (360, 600), (440, 790), (560, 380), (640, 640), (700, 600), (874, 600)]
    g.move(to: CGPoint(x: pts[0].0 * k, y: pts[0].1 * k))
    for p in pts.dropFirst() { g.addLine(to: CGPoint(x: p.0 * k, y: p.1 * k)) }
    g.strokePath()
    NSGraphicsContext.restoreGraphicsState()
    return rep.representation(using: .png, properties: [:])!
}

for (name, s) in sizes {
    try! draw(s).write(to: URL(fileURLWithPath: out).appendingPathComponent(name))
}
