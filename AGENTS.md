# AGENTS.md

给 AI 代理和贡献者的操作约定。**优先级高于任何「先跑起来再说」的临时决定。**

## 项目

SVG Master —— Go + WebView2 的桌面 SVG 生成器，绿色版单文件发布。
入口 `main.go`，业务在 `internal/`，前端静态资源在 `internal/api/webdist/`
（通过 `//go:embed` 打进 exe）。

## 硬性规则：改完功能必须编译

**任何改动功能的提交，都必须实际编译出 exe，不能只改源码就收工。**

这个项目交付的是单文件 exe。`go vet` 和单元测试覆盖不到 WebView2 窗口装配、
`//go:embed` 资源嵌入、`-ldflags -H windowsgui`、图标资源链接这些发布期问题 ——
只有真的跑一次 `go build`，才知道用户拿到的东西能不能起来。

每次改完功能，至少跑：

```
go build -trimpath -ldflags "-s -w -H windowsgui" -o build\check\svg-master.exe .
```

发布前跑完整打包：

```
build.bat
```

产物在 `dist\svg-master\`，双击 `svg-master.exe` 确认窗口能起、图标正常。

改动 `internal/api/webdist/` 下的 HTML/JS/CSS 同样算「改功能」：
这些文件编译时才嵌入，不重新编译 exe 就不会生效。

## 图标

- 源文件：`assets/icon.svg` —— 唯一手工维护的图标
- 产物：`assets/icon.ico`（入库）、`rsrc_windows_amd64.syso`（不入库）
- 生成：`go run ./tools/winres`，打包时由 `build.bat` 自动调用

流程：SVG 用无头 Chrome/Edge 渲染成 1024 透明 PNG → 面积重采样出
16/24/32/48/64/128/256 七种尺寸 → 打包成 ICO → 封成 COFF 资源对象。
`.syso` 放在仓库根目录，`go build` 会自动把它交给链接器，图标就长在 exe 上。

改图标只改 `assets/icon.svg`，然后重跑一次 `go run ./tools/winres`。
不要手改 `icon.ico`，更不要手改 `.syso`。

图标资源链接失败时 `go build` 照样成功，产物却是个白纸图标。所以
`build.bat` 第 6 步会把 exe 的 PE 资源表读回来：

```
go run ./tools/winres -verify dist\svg-master\svg-master.exe
icon resource: RT_ICON=7 RT_GROUP_ICON=1 sizes=16,24,32,48,64,128,256
```

这行对不上就是图标没进 exe，按失败处理。手工构建时也建议跑一次。

`winres` 按时间戳跳过没必要的步骤：`icon.ico` 比 `icon.svg` 新就不调浏览器。
所以没有 Chrome/Edge 的机器也能正常构建（用入库的 ico），只是改了 SVG 才会报错。

## 入库 / 不入库

入库：源码、`assets/icon.svg`、`assets/icon.ico`、`docs/`、README、`build.bat`、`tools/`。

不入库（已写进 `.gitignore`）：

| 路径 | 原因 |
| --- | --- |
| `dist/`、`*.exe` | 打包产物，按机器重新生成 |
| `build/` | winres 的中间 PNG 与临时预览 |
| `*.syso` | 由 icon.ico 派生，换机器字节可能不同 |
| `data/` | 运行时配置与会话数据 |

**不要为了让构建「看起来通过」而把这些东西加进版本库。**

## 提交前检查

1. `go vet ./...` 通过
2. `go test ./...` 通过（失败先确认是不是改动引入的）
3. 编译出 exe 且能启动
4. `git status` 里没有 `dist/`、`build/`、`*.syso`、`data/`
