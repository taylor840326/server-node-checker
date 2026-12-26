English | [简体中文](README.zh-CN.md)

# snc icon assets

Server Node Checker application icons recreated from the `design/demo/` screenshot (web console top-bar logo): dark rounded base plate + cyan→purple gradient stroke/crosshair + light centre dot. The geometry matches the logo SVG in `design/demo/index.html` (plus a dark rounded base plate for standalone icon use).

## Files

| File | Description |
| --- | --- |
| `snc-icon.svg` | Vector source (40×40 viewBox, including the dark rounded base plate) |
| `snc-icon-16.png` … `snc-icon-1024.png` | PNG renders: 16, 24, 32, 48, 64, 128, 180, 192, 256, 512, 1024 px, RGBA with transparent rounded corners |
| `snc-icon.ico` | Windows / favicon multi-size icon: 16, 24, 32, 48, 64, 128, 256 (embedded PNGs) |
| `snc-icon.icns` | macOS application icon: 16–1024 |

The web console and demo page `<link rel="icon">` use the same artwork as an SVG data URI.

## Regenerating

```bash
./scripts/build-icons.sh
```

The script renders the 1024px PNG master with headless Chrome/Chromium (override with `CHROME=/path/to/chrome`), then scales each size with `sips` (macOS) or ImageMagick, and generates `.ico` (Python 3 standard library) and `.icns` (only when macOS `iconutil` is available). The script verifies each PNG's dimensions and alpha coverage to avoid blank or cropped renders; temporary files live in `.cache/icon-build/` (git-ignored).

Colours: cyan `#2dd4ef` → purple `#8b5cf6` gradient; base plate radial gradient `#0e2b40` → `#0a1322` → `#070b14`; centre dot `#e8eefb`.
