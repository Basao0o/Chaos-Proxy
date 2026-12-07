#!/usr/bin/env bash
set -euo pipefail

APP_NAME="Chaos Proxy"
APP_DIR="dist/${APP_NAME}.app"
CONTENTS_DIR="${APP_DIR}/Contents"
MACOS_DIR="${CONTENTS_DIR}/MacOS"
RES_DIR="${CONTENTS_DIR}/Resources"
VERSION="${VERSION:-0.1.0}"

rm -rf "${APP_DIR}"
mkdir -p "${MACOS_DIR}" "${RES_DIR}"

cp bin/chaos-proxy "${MACOS_DIR}/ChaosProxy"
chmod +x "${MACOS_DIR}/ChaosProxy"
cp configs/chaos.example.yaml "${RES_DIR}/chaos.yaml"

# Generate a crisp Retina macOS AppIcon.icns using built-in Swift CoreGraphics + iconutil
if command -v swiftc >/dev/null 2>&1 && command -v iconutil >/dev/null 2>&1; then
  TMP_ICON_DIR="$(mktemp -d)"
  ICONSET_DIR="${TMP_ICON_DIR}/AppIcon.iconset"
  mkdir -p "${ICONSET_DIR}"

  cat > "${TMP_ICON_DIR}/gen_icon.swift" << 'SWIFT'
import AppKit

let outPath = CommandLine.arguments[1]
let size = CGFloat(1024)
let img = NSImage(size: NSSize(width: size, height: size))
img.lockFocus()

let ctx = NSGraphicsContext.current!.cgContext
let rect = CGRect(x: 80, y: 80, width: 864, height: 864)
let path = CGPath(roundedRect: rect, cornerWidth: 196, cornerHeight: 196, transform: nil)
ctx.addPath(path)
ctx.clip()

let colors = [
    NSColor(srgbRed: 0.09, green: 0.07, blue: 0.18, alpha: 1.0).cgColor,
    NSColor(srgbRed: 0.24, green: 0.09, blue: 0.42, alpha: 1.0).cgColor
] as CFArray
let grad = CGGradient(colorsSpace: CGColorSpaceCreateDeviceRGB(), colors: colors, locations: [0.0, 1.0])!
ctx.drawLinearGradient(grad, start: CGPoint(x: 80, y: 944), end: CGPoint(x: 944, y: 80), options: [])

// Border glow
ctx.setStrokeColor(NSColor(srgbRed: 0.72, green: 0.45, blue: 0.98, alpha: 0.55).cgColor)
ctx.setLineWidth(18)
ctx.addPath(path)
ctx.strokePath()

// Lightning glyph
let bolt = CGMutablePath()
bolt.move(to: CGPoint(x: 565, y: 790))
bolt.addLine(to: CGPoint(x: 320, y: 495))
bolt.addLine(to: CGPoint(x: 495, y: 495))
bolt.addLine(to: CGPoint(x: 445, y: 235))
bolt.addLine(to: CGPoint(x: 705, y: 535))
bolt.addLine(to: CGPoint(x: 525, y: 535))
bolt.closeSubpath()

ctx.setShadow(offset: CGSize(width: 0, height: -8), blur: 36, color: NSColor(srgbRed: 0.13, green: 0.83, blue: 0.93, alpha: 0.65).cgColor)
let boltColors = [
    NSColor(srgbRed: 0.13, green: 0.83, blue: 0.93, alpha: 1.0).cgColor,
    NSColor(srgbRed: 0.78, green: 0.52, blue: 0.99, alpha: 1.0).cgColor
] as CFArray
let boltGrad = CGGradient(colorsSpace: CGColorSpaceCreateDeviceRGB(), colors: boltColors, locations: [0.0, 1.0])!
ctx.saveGState()
ctx.addPath(bolt)
ctx.clip()
ctx.drawLinearGradient(boltGrad, start: CGPoint(x: 320, y: 790), end: CGPoint(x: 705, y: 235), options: [])
ctx.restoreGState()

img.unlockFocus()

if let tiff = img.tiffRepresentation,
   let rep = NSBitmapImageRep(data: tiff),
   let png = rep.representation(using: .png, properties: [:]) {
    try png.write(to: URL(fileURLWithPath: outPath))
}
SWIFT

  MASTER_PNG="${TMP_ICON_DIR}/master.png"
  if swift "${TMP_ICON_DIR}/gen_icon.swift" "${MASTER_PNG}" >/dev/null 2>&1; then
    for sz in 16 32 128 256 512; do
      sips -z "${sz}" "${sz}" "${MASTER_PNG}" --out "${ICONSET_DIR}/icon_${sz}x${sz}.png" >/dev/null 2>&1
      sz2=$((sz * 2))
      sips -z "${sz2}" "${sz2}" "${MASTER_PNG}" --out "${ICONSET_DIR}/icon_${sz}x${sz}@2x.png" >/dev/null 2>&1
    done
    iconutil -c icns "${ICONSET_DIR}" -o "${RES_DIR}/AppIcon.icns" >/dev/null 2>&1 || true
  fi
  rm -rf "${TMP_ICON_DIR}"
fi

cat > "${CONTENTS_DIR}/Info.plist" << PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleName</key>
  <string>Chaos Proxy</string>
  <key>CFBundleDisplayName</key>
  <string>Chaos Proxy</string>
  <key>CFBundleIdentifier</key>
  <string>com.chaosproxy.desktop</string>
  <key>CFBundleVersion</key>
  <string>${VERSION}</string>
  <key>CFBundleShortVersionString</key>
  <string>${VERSION}</string>
  <key>CFBundlePackageType</key>
  <string>APPL</string>
  <key>CFBundleExecutable</key>
  <string>ChaosProxy</string>
  <key>CFBundleIconFile</key>
  <string>AppIcon</string>
  <key>LSMinimumSystemVersion</key>
  <string>12.0</string>
  <key>NSHighResolutionCapable</key>
  <true/>
  <key>NSAppTransportSecurity</key>
  <dict>
    <key>NSAllowsArbitraryLoads</key>
    <true/>
  </dict>
</dict>
</plist>
PLIST

if command -v codesign >/dev/null 2>&1; then
  codesign --force --deep --sign - "${APP_DIR}" >/dev/null 2>&1 || true
fi

echo "Packaged macOS Desktop App -> ${APP_DIR}"
