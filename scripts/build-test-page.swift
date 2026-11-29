// 在 macOS 的项目根目录运行 swift scripts/build-test-page.swift，即可重建内置 PDF。
// Core Text 的字号单位为点（1/72 英寸）。预先生成文档，让 Windows 和 macOS 打印同一份字形。
import CoreGraphics
import CoreText
import Foundation

let pointsPerMM = 72.0 / 25.4
func writeSample(width: Int, height: Int, file: String) {
    let pageHeightMM = Double(height)
    let pageWidthMM = Double(width)
    let compact = width == 40
    var bounds = CGRect(x: 0, y: 0, width: pageWidthMM * pointsPerMM, height: pageHeightMM * pointsPerMM)
    let output = URL(fileURLWithPath: file) as CFURL
    let metadata = [kCGPDFContextTitle: "Beatsprinter multilingual type test", kCGPDFContextCreator: "Beatsprinter"] as CFDictionary
    guard let pdf = CGContext(output, mediaBox: &bounds, metadata) else {
        fatalError("无法创建内置测试页，请从项目根目录运行。")
    }
    pdf.beginPDFPage(nil)

    // 布局统一使用从左上角计算的毫米坐标，文字的 y 值表示基线。
    func point(_ x: Double, _ y: Double) -> CGPoint {
        CGPoint(x: x * pointsPerMM, y: (pageHeightMM - y) * pointsPerMM)
    }

    func text(_ value: String, at x: Double, baseline y: Double, font: String, size: Double, alignRight: Bool = false) {
        let face = CTFontCreateWithName(font as CFString, size, nil)
        let attributes = [NSAttributedString.Key(kCTFontAttributeName as String): face]
        let line = CTLineCreateWithAttributedString(NSAttributedString(string: value, attributes: attributes))
        let advance = alignRight ? CTLineGetTypographicBounds(line, nil, nil, nil) / pointsPerMM : 0
        pdf.textPosition = point(x - advance, y)
        CTLineDraw(line, pdf)
    }

    // 横向分栏保持字号，以更短的四语词组适配最小标签。大标签把多余空间分给行距和列距。
    let margin = compact ? 2.0 : 3.0
    let heading = compact ? 4.0 : 6.0
    text("Beatsprinter", at: margin, baseline: heading, font: "Helvetica-Bold", size: compact ? 9 : 12)
    text("\(width) × \(height) mm", at: pageWidthMM - margin, baseline: heading, font: "Helvetica", size: compact ? 7 : 9, alignRight: true)

    let columns = [(x: pageWidthMM * 0.24, size: 5.0, label: "5 pt"),
                   (x: pageWidthMM * 0.43, size: 7.5, label: "7.5 pt"),
                   (x: pageWidthMM * 0.66, size: 10.5, label: "10.5 pt")]
    let samples = [(language: "中文", value: compact ? "清晰" : "清晰测试", font: "PingFangSC-Regular"),
                   (language: compact ? "EN" : "English", value: compact ? "Print" : "Print test", font: "Helvetica"),
                   (language: "日本語", value: compact ? "かな" : "かな印刷", font: "HiraginoSans-W3"),
                   (language: compact ? "FR" : "Français", value: compact ? "Été" : "Été à Noël", font: "Helvetica")]
    for column in columns {
        text(column.label, at: column.x, baseline: pageHeightMM * 0.27, font: "Helvetica-Bold", size: 6.5)
    }
    for (index, sample) in samples.enumerated() {
        let baseline = pageHeightMM * (0.395 + Double(index) * 0.118)
        text(sample.language, at: margin, baseline: baseline, font: sample.font, size: 6.5)
        for column in columns {
            text(sample.value, at: column.x, baseline: baseline, font: sample.font, size: column.size)
        }
    }

    // 标尺两端中心相距 20 mm，短刻度为 1 mm，长刻度为 5 mm。
    func segment(_ start: CGPoint, _ end: CGPoint) {
        pdf.move(to: start)
        pdf.addLine(to: end)
    }
    pdf.setLineWidth(0.2 * pointsPerMM)
    let rulerX = margin, rulerY = pageHeightMM - 2.5
    segment(point(rulerX, rulerY), point(rulerX + 20, rulerY))
    for mm in 0...20 {
        let x = rulerX + Double(mm)
        segment(point(x, rulerY), point(x, rulerY - (mm.isMultiple(of: 5) ? 2 : 1)))
    }
    pdf.strokePath()
    text("20 mm", at: 26, baseline: rulerY, font: "Helvetica", size: 7)
    pdf.endPDFPage()
    pdf.closePDF()
}

writeSample(width: 100, height: 80, file: "internal/bridge/samples/100x80.pdf")
writeSample(width: 60, height: 40, file: "internal/bridge/testpage.pdf")
writeSample(width: 40, height: 30, file: "internal/bridge/samples/40x30.pdf")
