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

// Draw the no-airplane emblem in a 100x100 normalized coordinate space (y-up in CoreGraphics).
func drawNoAirplaneMark(center: CGPoint, radius: CGFloat) {
  let scale = radius / 42.0

  // Outer amber ring.
  let circle = CGRect(x: center.x - radius, y: center.y - radius, width: radius * 2, height: radius * 2)
  cg.setStrokeColor(amber.cgColor)
  cg.setLineWidth(7.5 * scale)
  cg.strokeEllipse(in: circle)

  // Bold top-down airplane silhouette pointing straight up so both wings and
  // fuselage cross the diagonal slash cleanly.
  cg.saveGState()
  cg.translateBy(x: center.x, y: center.y)
  fg.setFill()

  let planePts: [CGPoint] = [
    CGPoint(x: 0, y: 27),
    CGPoint(x: 4.2, y: 19),
    CGPoint(x: 4.5, y: 7),
    CGPoint(x: 27, y: -3),
    CGPoint(x: 27, y: -9.5),
    CGPoint(x: 4.5, y: -4),
    CGPoint(x: 3.5, y: -16.5),
    CGPoint(x: 13, y: -22),
    CGPoint(x: 13, y: -26),
    CGPoint(x: 2.5, y: -23),
    CGPoint(x: 0, y: -25),
    CGPoint(x: -2.5, y: -23),
    CGPoint(x: -13, y: -26),
    CGPoint(x: -13, y: -22),
    CGPoint(x: -3.5, y: -16.5),
    CGPoint(x: -4.5, y: -4),
    CGPoint(x: -27, y: -9.5),
    CGPoint(x: -27, y: -3),
    CGPoint(x: -4.5, y: 7),
    CGPoint(x: -4.2, y: 19),
  ]

  let path = CGMutablePath()
  if let first = planePts.first {
    path.move(to: CGPoint(x: first.x * scale, y: first.y * scale))
    for p in planePts.dropFirst() {
      path.addLine(to: CGPoint(x: p.x * scale, y: p.y * scale))
    }
    path.closeSubpath()
  }
  cg.addPath(path)
  cg.fillPath()
  cg.restoreGState()

  // Prohibition slash (top-left to bottom-right), same color as ring and
  // ending on the ring centerline (42 / sqrt(2) ~= 29.7) so they connect seamlessly.
  let slashSpan = 29.7 * scale
  cg.setStrokeColor(amber.cgColor)
  cg.setLineWidth(7.5 * scale)
  cg.setLineCap(.butt)
  cg.move(to: CGPoint(x: center.x - slashSpan, y: center.y + slashSpan))
  cg.addLine(to: CGPoint(x: center.x + slashSpan, y: center.y - slashSpan))
  cg.strokePath()
}

let markRadius: CGFloat = 264
drawNoAirplaneMark(center: CGPoint(x: canvas / 2, y: canvas / 2), radius: markRadius)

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