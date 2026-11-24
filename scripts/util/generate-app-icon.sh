#!/usr/bin/env bash
# Regenerates desktop/resources/{icon-1024.png,icon.png,AppIcon.icns}.
set -euo pipefail
cd "$(dirname "$0")/../.."
OUT=desktop/resources
mkdir -p "$OUT"

swift - <<'SWIFT'
import AppKit
import CoreText

let pixels = 1024
guard let rep = NSBitmapImageRep(
  bitmapDataPlanes: nil,
  pixelsWide: pixels,
  pixelsHigh: pixels,
  bitsPerSample: 8,
  samplesPerPixel: 4,
  hasAlpha: true,
  isPlanar: false,
  colorSpaceName: .deviceRGB,
  bytesPerRow: 0,
  bitsPerPixel: 0
) else {
  fputs("bitmap alloc failed\n", stderr)
  exit(1)
}
rep.size = NSSize(width: pixels, height: pixels)
NSGraphicsContext.saveGraphicsState()
let gc = NSGraphicsContext(bitmapImageRep: rep)!
NSGraphicsContext.current = gc
let cg = gc.cgContext
let canvas = CGFloat(pixels)

// macOS icon grid: 824pt body on 1024pt canvas.
let bodySize: CGFloat = 824
let inset = (canvas - bodySize) / 2
let body = NSBezierPath(
  roundedRect: NSRect(x: inset, y: inset, width: bodySize, height: bodySize),
  xRadius: 186,
  yRadius: 186
)
cg.saveGState()
let shadow = NSShadow()
shadow.shadowOffset = NSSize(width: 0, height: -12)
shadow.shadowBlurRadius = 24
shadow.shadowColor = NSColor(white: 0, alpha: 0.35)
shadow.set()
// Dark canvas (--n-ink-950)
NSColor(srgbRed: 12/255, green: 12/255, blue: 11/255, alpha: 1).setFill()
body.fill()
cg.restoreGState()

let fg = NSColor(srgbRed: 241/255, green: 240/255, blue: 234/255, alpha: 1)
let amber = NSColor(srgbRed: 232/255, green: 169/255, blue: 75/255, alpha: 1)
let danger = NSColor(srgbRed: 224/255, green: 112/255, blue: 112/255, alpha: 1)

func appFont(size: CGFloat) -> NSFont {
  if let sora = NSFont(name: "Sora-SemiBold", size: size) {
    return sora
  }
  if let sora = NSFont(name: "Sora", size: size) {
    return sora
  }
  return NSFont.systemFont(ofSize: size, weight: .semibold)
}

func lineWidth(_ string: String, font: NSFont) -> CGFloat {
  let attributed = NSAttributedString(string: string, attributes: [.font: font, .foregroundColor: fg])
  let line = CTLineCreateWithAttributedString(attributed)
  return CGFloat(CTLineGetTypographicBounds(line, nil, nil, nil))
}

func drawText(_ string: String, at origin: CGPoint, font: NSFont) {
  let attributed = NSAttributedString(string: string, attributes: [.font: font, .foregroundColor: fg])
  let line = CTLineCreateWithAttributedString(attributed)
  cg.textPosition = origin
  CTLineDraw(line, cg)
}

func drawNoAirplaneMark(center: CGPoint, radius: CGFloat) {
  let circle = CGRect(x: center.x - radius, y: center.y - radius, width: radius * 2, height: radius * 2)
  cg.setStrokeColor(amber.cgColor)
  cg.setLineWidth(max(2.5, radius * 0.158))
  cg.strokeEllipse(in: circle)

  cg.saveGState()
  cg.translateBy(x: center.x, y: center.y)
  cg.rotate(by: CGFloat(-32) * CGFloat.pi / 180)
  let s = radius / 19.0 * 0.86
  fg.setFill()

  func poly(_ pts: [CGPoint]) {
    guard let first = pts.first else { return }
    let path = CGMutablePath()
    path.move(to: CGPoint(x: first.x * s, y: first.y * s))
    for p in pts.dropFirst() {
      path.addLine(to: CGPoint(x: p.x * s, y: p.y * s))
    }
    path.closeSubpath()
    cg.addPath(path)
    cg.fillPath()
  }

  poly([
    CGPoint(x: -15, y: 0.5), CGPoint(x: -8, y: -1), CGPoint(x: 8, y: -1),
    CGPoint(x: 14, y: 2), CGPoint(x: 12, y: 4), CGPoint(x: 8, y: 3),
    CGPoint(x: -8, y: 3), CGPoint(x: -14, y: 2),
  ])
  poly([CGPoint(x: -2, y: -1), CGPoint(x: -3, y: -9), CGPoint(x: -1, y: -9), CGPoint(x: 0, y: -1)])
  poly([CGPoint(x: -3, y: 3.2), CGPoint(x: 6.5, y: 7.5), CGPoint(x: 6.5, y: 9.5), CGPoint(x: -3, y: 5.2)])
  poly([CGPoint(x: -3, y: 3.2), CGPoint(x: -12.5, y: 7.5), CGPoint(x: -12.5, y: 9.5), CGPoint(x: -3, y: 5.2)])
  poly([CGPoint(x: 14, y: 1.2), CGPoint(x: 19, y: 2.6), CGPoint(x: 14, y: 4)])

  let engine = CGRect(x: (9 - 1.5) * s, y: (2.5 - 1.5) * s, width: 3 * s, height: 3 * s)
  NSColor(srgbRed: 12/255, green: 12/255, blue: 11/255, alpha: 1).setFill()
  cg.fillEllipse(in: engine)
  cg.setStrokeColor(fg.cgColor)
  cg.setLineWidth(max(0.5, 0.65 * s))
  cg.strokeEllipse(in: engine)
  cg.restoreGState()

  let slash = radius * 0.842
  cg.setStrokeColor(danger.cgColor)
  cg.setLineWidth(max(3, radius * 0.197))
  cg.setLineCap(.round)
  cg.move(to: CGPoint(x: center.x - slash, y: center.y + slash))
  cg.addLine(to: CGPoint(x: center.x + slash, y: center.y - slash))
  cg.strokePath()
}

let fontSize: CGFloat = 112
let font = appFont(size: fontSize)
let markRadius = fontSize * 0.355
let markGap: CGFloat = fontSize * 0.08

let wN = lineWidth("N", font: font)
let wPpler = lineWidth("ppler", font: font)
let markSpan = markRadius * 2 + markGap
let total = wN + markSpan + wPpler
var x = (canvas - total) / 2
let baseline = canvas / 2 - fontSize * 0.34

drawText("N", at: CGPoint(x: x, y: baseline), font: font)
x += wN + markGap * 0.35
let markCenter = CGPoint(x: x + markRadius, y: baseline + fontSize * 0.28)
drawNoAirplaneMark(center: markCenter, radius: markRadius)
x += markSpan
drawText("ppler", at: CGPoint(x: x, y: baseline), font: font)

NSGraphicsContext.restoreGraphicsState()
guard let png = rep.representation(using: .png, properties: [:]) else {
  fputs("png encode failed\n", stderr)
  exit(1)
}
let out = URL(fileURLWithPath: "desktop/resources/icon-1024.png")
try png.write(to: out)
print("wrote \(out.path)")
SWIFT

python3 - <<'PY'
import os, shutil, subprocess, tempfile
from pathlib import Path

out = Path("desktop/resources")
src = out / "icon-1024.png"
iconset = out / "AppIcon.iconset"
if iconset.exists():
    shutil.rmtree(iconset)
iconset.mkdir()
(icns := out / "AppIcon.icns").unlink(missing_ok=True)

entries = []
for base, dim, dim2 in [
    (16, 16, 32),
    (32, 32, 64),
    (128, 128, 256),
    (256, 256, 512),
    (512, 512, 1024),
]:
    entries.append((dim, f"icon_{base}x{base}.png"))
    entries.append((dim2, f"icon_{base}x{base}@2x.png"))

for dim, name in entries:
    tmp = tempfile.NamedTemporaryFile(suffix=".png", delete=False)
    tmp.close()
    subprocess.check_call(
        ["sips", "-s", "format", "png", "-z", str(dim), str(dim), str(src), "--out", tmp.name],
        stdout=subprocess.DEVNULL,
    )
    os.replace(tmp.name, iconset / name)

subprocess.check_call(["iconutil", "-c", "icns", str(iconset), "-o", str(icns)])
shutil.rmtree(iconset)
# Dock / runtime PNG: use a mid size for embed weight.
subprocess.check_call(
    ["sips", "-s", "format", "png", "-z", "256", "256", str(src), "--out", str(out / "icon.png")],
    stdout=subprocess.DEVNULL,
)
print(f"wrote {icns} ({icns.stat().st_size} bytes)")
print(f"wrote {out / 'icon.png'}")
PY