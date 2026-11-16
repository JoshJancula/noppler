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
// Flat graphite tile (matches --n-ink-900), no fill gradient.
NSColor(srgbRed: 19/255, green: 19/255, blue: 17/255, alpha: 1).setFill()
body.fill()
cg.restoreGState()

let font = NSFont.systemFont(ofSize: 520, weight: .bold)
let attributed = NSAttributedString(
  string: "n",
  attributes: [.font: font, .foregroundColor: NSColor.white]
)
let line = CTLineCreateWithAttributedString(attributed)
let ink = CTLineGetBoundsWithOptions(line, .useGlyphPathBounds)
let letterOrigin = CGPoint(
  x: canvas / 2 - ink.midX,
  y: canvas / 2 - ink.midY + 18
)
cg.textPosition = letterOrigin
CTLineDraw(line, cg)

// Amber accent bar under the letter (matches UI brand underline).
let barWidth: CGFloat = 168
let barHeight: CGFloat = 28
let barRect = NSRect(
  x: canvas / 2 - barWidth / 2,
  y: letterOrigin.y + ink.minY - 52,
  width: barWidth,
  height: barHeight
)
NSColor(srgbRed: 216/255, green: 137/255, blue: 31/255, alpha: 1).setFill()
NSBezierPath(roundedRect: barRect, xRadius: 8, yRadius: 8).fill()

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
