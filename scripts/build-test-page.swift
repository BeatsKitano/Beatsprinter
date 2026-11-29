// 在 macOS 的项目根目录运行 swift scripts/build-test-page.swift，即可重建内置 PDF。
// Core Text 的字号单位为点（1/72 英寸）。预先生成文档，让 Windows 和 macOS 打印同一份字形。
import CoreGraphics
import CoreText
import Foundation

let pointsPerMM = 72.0 / 25.4
let pageHeightMM = 40.0
var bounds = CGRect(x: 0, y: 0, width: 60 * pointsPerMM, height: pageHeightMM * pointsPerMM)
let output = URL(fileURLWithPath: "internal/bridge/testpage.pdf") as CFURL
let metadata = [kCGPDFContextTitle: "Beatsprinter multilingual type test", kCGPDFContextCreator: "Beatsprinter"] as CFDictionary
guard let pdf = CGContext(output, mediaBox: &bounds, metadata) else {
    fatalError("无法创建内置测试页，请从项目根目录运行。")
}
pdf.beginPDFPage(nil)

// 布局统一使用从左上角计算的毫米坐标，文字的 y 值表示基线。
func point(_ x: Double, _ y: Double) -> CGPoint {
    CGPoint(x: x * pointsPerMM, y: (pageHeightMM - y) * pointsPerMM)
}

func text(_ value: String, at x: Double, baseline y: Double, font: String, size: Double) {
    let face = CTFontCreateWithName(font as CFString, size, nil)
    let attributes = [NSAttributedString.Key(kCTFontAttributeName as String): face]
    let line = CTLineCreateWithAttributedString(NSAttributedString(string: value, attributes: attributes))
    pdf.textPosition = point(x, y)
    CTLineDraw(line, pdf)
}

text("Beatsprinter", at: 3, baseline: 6, font: "Helvetica-Bold", size: 12)
text("打印测试页", at: 40, baseline: 6, font: "PingFangSC-Medium", size: 9)

// 每个样本重复三次，仅字号变化。日文包含假名，法文覆盖重音与分音符。
let columns = [(x: 14.0, size: 5.0, label: "5 pt"),
               (x: 26.0, size: 7.5, label: "7.5 pt"),
               (x: 39.0, size: 10.5, label: "10.5 pt")]
let samples = [(language: "中文", value: "清晰测试", font: "PingFangSC-Regular"),
               (language: "English", value: "Print test", font: "Helvetica"),
               (language: "日本語", value: "かな印刷", font: "HiraginoSans-W3"),
               (language: "Français", value: "Été à Noël", font: "Helvetica")]
for column in columns {
    text(column.label, at: column.x, baseline: 11, font: "Helvetica-Bold", size: 6.5)
}
for (index, sample) in samples.enumerated() {
    let baseline = 15.5 + Double(index) * 4.5
    text(sample.language, at: 3, baseline: baseline, font: sample.font, size: 6.5)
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
let rulerX = 3.0, rulerY = 36.0
segment(point(rulerX, rulerY), point(rulerX + 20, rulerY))
for mm in 0...20 {
    let x = rulerX + Double(mm)
    segment(point(x, rulerY), point(x, rulerY - (mm.isMultiple(of: 5) ? 2 : 1)))
}
pdf.strokePath()
text("20 mm", at: 26, baseline: rulerY, font: "Helvetica", size: 7)
pdf.endPDFPage()
pdf.closePDF()
