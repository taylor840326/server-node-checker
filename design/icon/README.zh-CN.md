[English](README.md) | 简体中文

# snc 图标资产

按 `design/demo/` 截图（Web 控制台顶栏 logo）复刻的 Server Node Checker 应用图标：深色圆角底板 + 青→紫渐变描边/准星 + 中心浅色圆点，几何与 `design/demo/index.html` 内的 logo SVG 一致（外加暗色圆角底板，便于作为独立图标使用）。

## 文件

| 文件 | 说明 |
| --- | --- |
| `snc-icon.svg` | 矢量源文件（40×40 viewBox，含暗色圆角底板） |
| `snc-icon-16.png` … `snc-icon-1024.png` | PNG 渲染：16、24、32、48、64、128、180、192、256、512、1024 px，RGBA 透明圆角 |
| `snc-icon.ico` | Windows / favicon 多尺寸图标：16、24、32、48、64、128、256（内嵌 PNG） |
| `snc-icon.icns` | macOS 应用图标：16–1024 |

Web 控制台与 Demo 页面的 `<link rel="icon">` 使用同一图案的 SVG data URI。

## 重新生成

```bash
./scripts/build-icons.sh
```

脚本用无头 Chrome/Chromium 渲染 1024px PNG 母版（可用 `CHROME=/path/to/chrome` 指定），再用 `sips`（macOS）或 ImageMagick 缩放各尺寸，并生成 `.ico`（Python 3 标准库）与 `.icns`（仅 macOS `iconutil` 可用时）。脚本会校验每个 PNG 的尺寸与 alpha 覆盖率，避免出现空白/裁切渲染；临时文件位于 `.cache/icon-build/`（已忽略）。

配色：青 `#2dd4ef` → 紫 `#8b5cf6` 渐变；底板径向渐变 `#0e2b40` → `#0a1322` → `#070b14`；中心圆点 `#e8eefb`。
