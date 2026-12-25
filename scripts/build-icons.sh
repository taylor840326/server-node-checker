#!/usr/bin/env bash
# Build the snc icon set from design/icon/snc-icon.svg:
#   - PNG renders at 16..1024 px (transparent corners)
#   - snc-icon.ico  (multi-size: 16/24/32/48/64/128/256)
#   - snc-icon.icns (macOS, when iconutil is available)
#
# Rendering uses headless Chrome/Chromium (override with CHROME=/path/to/chrome);
# a single 1024px master is rendered and then downscaled with sips (macOS) or
# ImageMagick. All temporary files stay under <repo>/.cache/icon-build.
set -euo pipefail

cd "$(dirname "$0")/.."
ROOT="$PWD"
SVG="$ROOT/design/icon/snc-icon.svg"
OUT="$ROOT/design/icon"
TMP="$ROOT/.cache/icon-build"
SIZES=(16 24 32 48 64 128 180 192 256 512 1024)
ICO_SIZES=(16 24 32 48 64 128 256)

if [ ! -f "$SVG" ]; then
  echo "missing $SVG" >&2
  exit 1
fi

find_chrome() {
  if [ -n "${CHROME:-}" ]; then echo "$CHROME"; return; fi
  for c in \
    "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" \
    "/Applications/Chromium.app/Contents/MacOS/Chromium" \
    "/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge"; do
    [ -x "$c" ] && { echo "$c"; return; }
  done
  for c in google-chrome google-chrome-stable chromium chromium-browser; do
    command -v "$c" >/dev/null 2>&1 && { command -v "$c"; return; }
  done
  return 1
}

CHROME_BIN="$(find_chrome)" || {
  echo "no Chrome/Chromium found; set CHROME=/path/to/chrome" >&2
  exit 1
}

verify_png() { # path expected_size
  python3 - "$1" "$2" <<'PY'
import struct, sys, zlib

path, want = sys.argv[1], int(sys.argv[2])
d = open(path, "rb").read()
assert d[:8] == b"\x89PNG\r\n\x1a\n", f"{path}: not a PNG"
pos, idat, w, h, ct = 8, b"", 0, 0, 0
while pos < len(d):
    ln = struct.unpack(">I", d[pos:pos + 4])[0]
    typ, data = d[pos + 4:pos + 8], d[pos + 8:pos + 8 + ln]
    pos += 12 + ln
    if typ == b"IHDR":
        w, h, _, ct = struct.unpack(">IIBB", data[:10])
    elif typ == b"IDAT":
        idat += data
assert (w, h) == (want, want), f"{path}: {w}x{h}, want {want}x{want}"
assert ct == 6, f"{path}: color type {ct}, want RGBA"
raw, ch, stride = zlib.decompress(idat), 4, w * 4
out, prev, p = bytearray(), bytearray(stride), 0
for _ in range(h):
    f, line = raw[p], bytearray(raw[p + 1:p + 1 + stride])
    p += 1 + stride
    if f == 1:
        for i in range(ch, stride):
            line[i] = (line[i] + line[i - ch]) & 255
    elif f == 2:
        for i in range(stride):
            line[i] = (line[i] + prev[i]) & 255
    elif f == 3:
        for i in range(stride):
            a = line[i - ch] if i >= ch else 0
            line[i] = (line[i] + ((a + prev[i]) >> 1)) & 255
    elif f == 4:
        for i in range(stride):
            a = line[i - ch] if i >= ch else 0
            b, c = prev[i], (prev[i - ch] if i >= ch else 0)
            pa, pb, pc = abs(b - c), abs(a - c), abs(a + b - 2 * c)
            line[i] = (line[i] + (a if pa <= pb and pa <= pc else b if pb <= pc else c)) & 255
    out += line
    prev = line
covered = sum(1 for a in out[3::4] if a > 0) / (w * h)
if not 0.80 <= covered <= 1.0:
    raise SystemExit(f"{path}: alpha coverage {covered:.1%} (blank or clipped render)")
PY
}

rm -rf "$TMP"
mkdir -p "$TMP"
# Wrap the SVG inline so the viewport is filled exactly and the page background is transparent.
{
  printf '%s\n' '<!doctype html><html><head><meta charset="utf-8"><style>' \
    'html,body{margin:0;padding:0;background:transparent;width:100%;height:100%;overflow:hidden}' \
    'svg{display:block;width:100vw;height:100vh}' \
    '</style></head><body>'
  cat "$SVG"
  printf '\n%s\n' '</body></html>'
} > "$TMP/icon.html"

MASTER="$OUT/snc-icon-1024.png"
echo "rendering 1024px master with: $CHROME_BIN"
for attempt in 1 2 3; do
  rm -rf "$TMP/profile"
  "$CHROME_BIN" --headless=new --no-sandbox --disable-gpu --hide-scrollbars --no-first-run \
    --user-data-dir="$TMP/profile" --force-device-scale-factor=1 \
    --window-size=1024,1024 --default-background-color=00000000 \
    --screenshot="$MASTER" "file://$TMP/icon.html" >/dev/null 2>&1 || true
  if verify_png "$MASTER" 1024 2>/dev/null; then break; fi
  echo "  attempt $attempt produced an empty render; retrying" >&2
  if [ "$attempt" = 3 ]; then echo "failed to render $MASTER" >&2; exit 1; fi
done

resize_png() { # src dst size
  local src="$1" dst="$2" s="$3"
  if command -v sips >/dev/null 2>&1; then
    sips -z "$s" "$s" "$src" --out "$dst" >/dev/null
  elif command -v magick >/dev/null 2>&1; then
    magick "$src" -filter Lanczos -resize "${s}x${s}" "$dst"
  elif command -v convert >/dev/null 2>&1; then
    convert "$src" -filter Lanczos -resize "${s}x${s}" "$dst"
  else
    echo "need sips (macOS) or ImageMagick to downscale icons" >&2
    exit 1
  fi
}

for s in "${SIZES[@]}"; do
  dst="$OUT/snc-icon-$s.png"
  if [ "$s" = 1024 ]; then
    verify_png "$dst" "$s"
  else
    resize_png "$MASTER" "$dst" "$s"
    verify_png "$dst" "$s"
  fi
  echo "  snc-icon-$s.png"
done

python3 - "$OUT" "${ICO_SIZES[@]}" <<'PY'
import os, struct, sys

out_dir, sizes = sys.argv[1], [int(s) for s in sys.argv[2:]]
blobs = [open(os.path.join(out_dir, f"snc-icon-{s}.png"), "rb").read() for s in sizes]
entries, offset = [], 6 + 16 * len(sizes)
for s, blob in zip(sizes, blobs):
    dim = 0 if s >= 256 else s
    entries.append(struct.pack("<BBBBHHII", dim, dim, 0, 0, 1, 32, len(blob), offset))
    offset += len(blob)
path = os.path.join(out_dir, "snc-icon.ico")
with open(path, "wb") as f:
    f.write(struct.pack("<HHH", 0, 1, len(sizes)))
    f.write(b"".join(entries))
    f.write(b"".join(blobs))
print(f"  snc-icon.ico ({len(sizes)} sizes)")
PY

if command -v iconutil >/dev/null 2>&1; then
  ICONSET="$TMP/snc-icon.iconset"
  mkdir -p "$ICONSET"
  cp "$OUT/snc-icon-16.png"   "$ICONSET/icon_16x16.png"
  cp "$OUT/snc-icon-32.png"   "$ICONSET/icon_16x16@2x.png"
  cp "$OUT/snc-icon-32.png"   "$ICONSET/icon_32x32.png"
  cp "$OUT/snc-icon-64.png"   "$ICONSET/icon_32x32@2x.png"
  cp "$OUT/snc-icon-128.png"  "$ICONSET/icon_128x128.png"
  cp "$OUT/snc-icon-256.png"  "$ICONSET/icon_128x128@2x.png"
  cp "$OUT/snc-icon-256.png"  "$ICONSET/icon_256x256.png"
  cp "$OUT/snc-icon-512.png"  "$ICONSET/icon_256x256@2x.png"
  cp "$OUT/snc-icon-512.png"  "$ICONSET/icon_512x512.png"
  cp "$OUT/snc-icon-1024.png" "$ICONSET/icon_512x512@2x.png"
  iconutil -c icns "$ICONSET" -o "$OUT/snc-icon.icns"
  echo "  snc-icon.icns"
else
  echo "iconutil not found; skipped snc-icon.icns" >&2
fi

rm -rf "$TMP"
echo "done -> $OUT"
