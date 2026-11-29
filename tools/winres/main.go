// Command winres 把矢量图标编译成 Windows 可用的资源文件。
//
// 三步流水线：
//
//	assets/icon.svg ──(Chrome/Edge 无头渲染)──▶ 中间 PNG
//	PNG ──(面积重采样)──▶ assets/icon.ico
//	assets/icon.ico ──(COFF 资源对象)──▶ rsrc_windows_amd64.syso
//
// 根目录下的 .syso 会被 go build 自动链接进 exe，资源管理器、任务栏、
// 窗口标题栏就从 exe 里取到图标。
//
// 每一步都按修改时间判断是否重做：只有 icon.svg 变了才调用浏览器，
// 所以日常构建不会反复拉起 Chrome。icon.ico 是入库文件，机器上没有
// 浏览器也能直接走到 .syso 这一步。
//
// 用法：
//
//	go run ./tools/winres           # 增量构建
//	go run ./tools/winres -force    # 强制全部重做
package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

func main() {
	var (
		svgPath  = flag.String("svg", filepath.Join("assets", "icon.svg"), "源 SVG 图标")
		pngPath  = flag.String("png", filepath.Join("build", "icon", "icon-1024.png"), "中间 PNG（不参与构建）")
		icoPath  = flag.String("ico", filepath.Join("assets", "icon.ico"), "输出 ICO（入库）")
		sysoPath = flag.String("syso", "rsrc_windows_amd64.syso", "输出 COFF 对象（不入库）")
		sizesArg = flag.String("sizes", "16,24,32,48,64,128,256", "ICO 内嵌尺寸，逗号分隔")
		pxArg    = flag.Int("size", 1024, "渲染分辨率")
		force    = flag.Bool("force", false, "忽略时间戳，全部重做")
		verify   = flag.String("verify", "", "只校验：读该 exe 的资源目录，确认图标已链接")
	)
	flag.Parse()

	sizes, err := parseSizes(*sizesArg)
	if err != nil {
		die(err)
	}

	if *verify != "" {
		if err := verifyIcon(*verify, sizes); err != nil {
			die(err)
		}
		return
	}

	// 第一段：SVG → PNG → ICO。
	// 判断依据是 ICO 与 SVG 的先后：ICO 比 SVG 新就说明图标没改过，
	// 连浏览器都不用找，没有 Chrome 的机器也能正常构建。
	if *force || stale(*icoPath, *svgPath) {
		if err := renderSVG(*svgPath, *pngPath, *pxArg); err != nil {
			if !exists(*icoPath) {
				die(fmt.Errorf("渲染图标失败（可用 WINRES_BROWSER 指定浏览器）: %w", err))
			}
			fmt.Fprintf(os.Stderr, "[warn] 图标重渲染失败，沿用已有的 %s: %v\n", *icoPath, err)
		} else if err := writeICO(*pngPath, *icoPath, sizes); err != nil {
			die(err)
		} else {
			fmt.Printf("图标已生成: %s\n", *icoPath)
		}
	} else {
		fmt.Printf("图标未变，跳过渲染: %s\n", *icoPath)
	}

	// 第二段：ICO → .syso。纯字节操作，不需要浏览器。
	if *force || stale(*sysoPath, *icoPath) {
		if err := writeSYSO(*icoPath, *sysoPath); err != nil {
			die(err)
		}
		fmt.Printf("资源对象已生成: %s\n", *sysoPath)
	} else {
		fmt.Printf("资源对象未变，跳过: %s\n", *sysoPath)
	}
}

func die(err error) {
	fmt.Fprintln(os.Stderr, "winres:", err)
	os.Exit(1)
}

// ── SVG 渲染 ─────────────────────────────────────────────

// renderSVG 用无头 Chrome/Edge 把 SVG 渲染成指定尺寸的透明 PNG。
//
// 之所以不用纯 Go 的 SVG 库：图标里用到了渐变、圆角、旋转变换和描边，
// 自己实现光栅化要重写半个渲染器；项目本身就跑在 WebView2 上，
// 开发机必然有 Chromium 内核浏览器，直接借它最省事。
func renderSVG(svgPath, pngPath string, size int) error {
	raw, err := os.ReadFile(svgPath)
	if err != nil {
		return fmt.Errorf("读取 %s: %w", svgPath, err)
	}
	svg := inlineSVG(raw)
	if !strings.HasPrefix(svg, "<svg") {
		return fmt.Errorf("%s 里找不到 <svg> 根元素", svgPath)
	}

	browser, err := findBrowser()
	if err != nil {
		return err
	}

	tmpDir, err := os.MkdirTemp("", "winres-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	htmlPath := filepath.Join(tmpDir, "icon.html")
	if err := os.WriteFile(htmlPath, []byte(previewHTML(svg, size)), 0o644); err != nil {
		return err
	}

	absPNG, err := filepath.Abs(pngPath)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(absPNG), 0o755); err != nil {
		return err
	}
	// Chrome 写失败时不会覆盖，但会留下上一次的旧文件，先删掉免得误判成功。
	_ = os.Remove(absPNG)

	cmd := exec.Command(browser,
		"--headless=new",
		"--disable-gpu",
		"--hide-scrollbars",
		"--disable-extensions",
		"--no-first-run",
		"--no-default-browser-check",
		"--force-device-scale-factor=1",
		fmt.Sprintf("--window-size=%d,%d", size, size),
		"--default-background-color=00000000", // 全透明背景
		"--user-data-dir="+filepath.Join(tmpDir, "profile"),
		"--screenshot="+absPNG,
		fileURL(htmlPath),
	)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.Stdout = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("浏览器退出异常: %w\n%s", err, strings.TrimSpace(stderr.String()))
	}
	if !exists(absPNG) {
		return fmt.Errorf("浏览器没有产出截图\n%s", strings.TrimSpace(stderr.String()))
	}

	// 尺寸/透明度兜底校验：截图参数写错时尽早报错，别把坏图打进 exe。
	got, err := loadPNG(absPNG)
	if err != nil {
		return err
	}
	if b := got.Bounds(); b.Dx() != size || b.Dy() != size {
		return fmt.Errorf("渲染尺寸不对：期望 %dx%d，实际 %dx%d", size, size, b.Dx(), b.Dy())
	}
	if _, _, _, a := got.At(0, 0).RGBA(); a != 0 {
		return errors.New("渲染结果没有透明背景，检查 --default-background-color 是否生效")
	}
	return nil
}

// inlineSVG 去掉 XML 声明与 DOCTYPE，只留 <svg> 起头的内容。
// 直接内联到 HTML 里，省掉 file:// 相对路径加载这一步。
func inlineSVG(raw []byte) string {
	s := strings.TrimSpace(string(raw))
	if i := strings.Index(s, "<svg"); i > 0 {
		s = s[i:]
	}
	return s
}

func previewHTML(svg string, size int) string {
	return fmt.Sprintf(`<!doctype html>
<html><head><meta charset="utf-8"><style>
html,body{margin:0;padding:0;width:%[1]dpx;height:%[1]dpx;background:transparent;overflow:hidden}
svg{display:block;width:%[1]dpx;height:%[1]dpx}
</style></head><body>%[2]s</body></html>`, size, svg)
}

// findBrowser 依次找环境变量、常见安装路径、PATH 里的 Chromium 内核浏览器。
func findBrowser() (string, error) {
	if p := os.Getenv("WINRES_BROWSER"); p != "" {
		if exists(p) {
			return p, nil
		}
		return "", fmt.Errorf("WINRES_BROWSER 指向的浏览器不存在: %s", p)
	}
	candidates := []string{
		"C:/Program Files/Google/Chrome/Application/chrome.exe",
		"C:/Program Files (x86)/Google/Chrome/Application/chrome.exe",
		"C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe",
		"C:/Program Files/Microsoft/Edge/Application/msedge.exe",
	}
	for _, p := range candidates {
		if exists(p) {
			return p, nil
		}
	}
	for _, name := range []string{"chrome", "msedge", "chromium", "chromium-browser"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	return "", errors.New("没找到 Chrome 或 Edge，装一个或用 WINRES_BROWSER 指定")
}

// fileURL 把本地路径转成 Chrome 能打开的 file:// URL。
func fileURL(path string) string {
	p := filepath.ToSlash(path)
	if strings.HasPrefix(p, "/") {
		return "file://" + p
	}
	return "file:///" + p
}

// ── 图像重采样 ───────────────────────────────────────────

// resizeArea 用面积平均法缩放，在预乘 alpha 空间里累加。
//
// 图标是 1024 → 16 这种大跨度缩小，最近邻和双线性都会把细节糊成噪点，
// 面积平均等于对源图做一次盒式低通，缩到 16px 还能看清轮廓。
func resizeArea(src *image.NRGBA, w, h int) *image.NRGBA {
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	sx := float64(sw) / float64(w)
	sy := float64(sh) / float64(h)

	for ty := 0; ty < h; ty++ {
		y0 := float64(ty) * sy
		y1 := y0 + sy
		py0, py1 := int(math.Floor(y0)), int(math.Ceil(y1))
		if py1 > sh {
			py1 = sh
		}
		for tx := 0; tx < w; tx++ {
			x0 := float64(tx) * sx
			x1 := x0 + sx
			px0, px1 := int(math.Floor(x0)), int(math.Ceil(x1))
			if px1 > sw {
				px1 = sw
			}
			var sumR, sumG, sumB, sumA, sumW float64
			for py := py0; py < py1; py++ {
				wy := math.Min(float64(py+1), y1) - math.Max(float64(py), y0)
				if wy <= 0 {
					continue
				}
				for px := px0; px < px1; px++ {
					wx := math.Min(float64(px+1), x1) - math.Max(float64(px), x0)
					if wx <= 0 {
						continue
					}
					c := src.NRGBAAt(px, py)
					if c.A == 0 {
						continue
					}
					wt := wx * wy * float64(c.A)
					sumR += float64(c.R) * wt
					sumG += float64(c.G) * wt
					sumB += float64(c.B) * wt
					sumA += wt
					sumW += wx * wy
				}
			}
			if sumA <= 0 || sumW <= 0 {
				continue
			}
			i := dst.PixOffset(tx, ty)
			dst.Pix[i+0] = clamp8(sumR / sumA)
			dst.Pix[i+1] = clamp8(sumG / sumA)
			dst.Pix[i+2] = clamp8(sumB / sumA)
			dst.Pix[i+3] = clamp8(sumA / sumW)
		}
	}
	return dst
}

func clamp8(v float64) uint8 {
	switch {
	case v <= 0:
		return 0
	case v >= 255:
		return 255
	default:
		return uint8(v + 0.5)
	}
}

// toNRGBA 统一转成非预乘 8 位 RGBA，后续编码都按这个格式走。
func toNRGBA(img image.Image) *image.NRGBA {
	if n, ok := img.(*image.NRGBA); ok {
		return n
	}
	b := img.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), img, b.Min, draw.Src)
	return dst
}

func loadPNG(path string) (*image.NRGBA, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("解码 %s: %w", path, err)
	}
	return toNRGBA(img), nil
}

// ── ICO 打包 ─────────────────────────────────────────────

// icoEntry 是 ICO 里的一张图像。data 直接就是文件里要写的字节，
// 小尺寸是 BMP（DIB）格式，大尺寸是 PNG 压缩格式。
type icoEntry struct {
	width    int
	height   int
	bitCount int
	data     []byte
}

// writeICO 把源 PNG 缩放成多尺寸 ICO。
//
// 小尺寸用 DIB：32 位 BMP 到处都能认，包括一些老式取图标的工具。
// 大尺寸用 PNG：体积小得多，而且 256x256 的 DIB 在部分老 API 里会出问题。
func writeICO(pngPath, icoPath string, sizes []int) error {
	src, err := loadPNG(pngPath)
	if err != nil {
		return err
	}
	entries := make([]icoEntry, 0, len(sizes))
	for _, s := range sizes {
		var img *image.NRGBA
		if b := src.Bounds(); b.Dx() == s && b.Dy() == s {
			img = src
		} else {
			img = resizeArea(src, s, s)
		}
		var data []byte
		if s > 64 {
			var buf bytes.Buffer
			enc := png.Encoder{CompressionLevel: png.BestCompression}
			if err := enc.Encode(&buf, img); err != nil {
				return err
			}
			data = buf.Bytes()
		} else {
			data = encodeDIB(img)
		}
		entries = append(entries, icoEntry{width: s, height: s, bitCount: 32, data: data})
	}
	return writeFileAtomic(icoPath, buildICO(entries), 0o644)
}

func buildICO(entries []icoEntry) []byte {
	const (
		headerSize = 6
		entrySize  = 16
	)
	le := binary.LittleEndian
	buf := make([]byte, headerSize+entrySize*len(entries))
	le.PutUint16(buf[0:], 0) // reserved
	le.PutUint16(buf[2:], 1) // type = icon
	le.PutUint16(buf[4:], uint16(len(entries)))

	offset := headerSize + entrySize*len(entries)
	for i, e := range entries {
		o := headerSize + entrySize*i
		buf[o+0] = byte(e.width % 256)  // 0 表示 256
		buf[o+1] = byte(e.height % 256) // 0 表示 256
		buf[o+2] = 0                    // 颜色数，32 位不用调色板
		buf[o+3] = 0
		le.PutUint16(buf[o+4:], 1) // planes
		le.PutUint16(buf[o+6:], uint16(e.bitCount))
		le.PutUint32(buf[o+8:], uint32(len(e.data)))
		le.PutUint32(buf[o+12:], uint32(offset))
		offset += len(e.data)
	}
	out := make([]byte, 0, offset)
	out = append(out, buf...)
	for _, e := range entries {
		out = append(out, e.data...)
	}
	return out
}

// encodeDIB 把图像编码成 ICO 内嵌的 32 位 BMP。
//
// 结构：BITMAPINFOHEADER + 自下而上的 BGRA 像素 + 1bpp AND 掩码。
// biHeight 要写成像素高度的两倍——ICO 约定里 XOR 与 AND 两张位图叠在
// 同一个高度字段里。AND 掩码全 0：透明度由 alpha 通道负责。
func encodeDIB(img *image.NRGBA) []byte {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	maskRow := ((w + 31) / 32) * 4
	pixSize := w * h * 4
	maskSize := maskRow * h

	out := make([]byte, 40+pixSize+maskSize)
	le := binary.LittleEndian
	le.PutUint32(out[0:], 40) // biSize
	le.PutUint32(out[4:], uint32(w))
	le.PutUint32(out[8:], uint32(h*2)) // biHeight = XOR + AND
	le.PutUint16(out[12:], 1)          // biPlanes
	le.PutUint16(out[14:], 32)         // biBitCount
	le.PutUint32(out[16:], 0)          // biCompression = BI_RGB
	le.PutUint32(out[20:], uint32(pixSize+maskSize))

	pos := 40
	for y := h - 1; y >= 0; y-- { // BMP 自下而上
		for x := 0; x < w; x++ {
			c := img.NRGBAAt(x, y)
			out[pos+0] = c.B
			out[pos+1] = c.G
			out[pos+2] = c.R
			out[pos+3] = c.A
			pos += 4
		}
	}
	// AND 掩码区保持全 0
	return out
}

// parseICO 读回 ICO，供 .syso 阶段复用同一份图标数据。
func parseICO(raw []byte) ([]icoEntry, error) {
	if len(raw) < 6 {
		return nil, errors.New("ICO 文件过短")
	}
	le := binary.LittleEndian
	if le.Uint16(raw[0:]) != 0 || le.Uint16(raw[2:]) != 1 {
		return nil, errors.New("不是 ICO 文件")
	}
	count := int(le.Uint16(raw[4:]))
	if count == 0 {
		return nil, errors.New("ICO 里没有图像")
	}
	if len(raw) < 6+16*count {
		return nil, errors.New("ICO 目录被截断")
	}
	entries := make([]icoEntry, 0, count)
	for i := 0; i < count; i++ {
		o := 6 + 16*i
		w := int(raw[o+0])
		if w == 0 {
			w = 256
		}
		h := int(raw[o+1])
		if h == 0 {
			h = 256
		}
		n := int(le.Uint32(raw[o+8:]))
		off := int(le.Uint32(raw[o+12:]))
		if n <= 0 || off < 0 || off+n > len(raw) {
			return nil, fmt.Errorf("ICO 第 %d 张图像越界", i)
		}
		entries = append(entries, icoEntry{
			width:    w,
			height:   h,
			bitCount: int(le.Uint16(raw[o+6:])),
			data:     raw[off : off+n],
		})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].width < entries[j].width })
	return entries, nil
}

// ── COFF 资源对象 ────────────────────────────────────────

// Windows 资源类型编号
const (
	rtIcon      = 3
	rtGroupIcon = 14
)

type resItem struct {
	id   uint16
	data []byte
}

type resType struct {
	id    uint16
	items []resItem
}

// rsrcSection 是资源节的字节内容加上需要重定位的字段位置。
//
// 资源目录里每个 DATA_ENTRY.OffsetToData 在文件里写的是「节内偏移」，
// 真正的 RVA 要等链接器把它放到镜像里才知道。所以这些字段必须带一条
// ADDR32NB 重定位，链接器会算出 节 RVA + 偏移 再回填。
type rsrcSection struct {
	data   []byte
	relocs []uint32
}

func writeSYSO(icoPath, outPath string) error {
	raw, err := os.ReadFile(icoPath)
	if err != nil {
		return err
	}
	entries, err := parseICO(raw)
	if err != nil {
		return err
	}
	obj := buildCOFF(buildResourceSection(entries))
	return writeFileAtomic(outPath, obj, 0o644)
}

func buildResourceSection(entries []icoEntry) rsrcSection {
	icons := make([]resItem, len(entries))
	for i, e := range entries {
		icons[i] = resItem{id: uint16(i + 1), data: e.data}
	}
	// 资源类型按 ID 升序排，Windows 在目录里做二分查找。
	types := []resType{
		{id: rtIcon, items: icons},
		{id: rtGroupIcon, items: []resItem{{id: 1, data: groupIconPayload(entries)}}},
	}
	return serializeResources(types)
}

// groupIconPayload 生成 RT_GROUP_ICON 的内容：一张「图标清单」，
// 告诉系统这个应用有哪几种尺寸、各自的资源 ID 是多少。
func groupIconPayload(entries []icoEntry) []byte {
	le := binary.LittleEndian
	buf := make([]byte, 6+14*len(entries))
	le.PutUint16(buf[0:], 0) // reserved
	le.PutUint16(buf[2:], 1) // type = icon
	le.PutUint16(buf[4:], uint16(len(entries)))
	for i, e := range entries {
		o := 6 + 14*i
		buf[o+0] = byte(e.width % 256)
		buf[o+1] = byte(e.height % 256)
		buf[o+2] = 0
		buf[o+3] = 0
		le.PutUint16(buf[o+4:], 1) // planes
		le.PutUint16(buf[o+6:], uint16(e.bitCount))
		le.PutUint32(buf[o+8:], uint32(len(e.data)))
		le.PutUint16(buf[o+12:], uint16(i+1)) // 对应 RT_ICON 的 ID
	}
	return buf
}

// serializeResources 按 PE 资源目录的三层结构铺开：类型 → ID → 语言 → 数据。
// 所有目录和数据都放在同一个节里，偏移都是相对节起点。
func serializeResources(types []resType) rsrcSection {
	n := len(types)
	nameOff := make([]int, n)    // 每个类型的「ID 级」目录
	langOff := make([][]int, n)  // 每个条目的「语言级」目录
	entryOff := make([][]int, n) // 每个条目的 DATA_ENTRY
	dataOff := make([][]int, n)  // 实际数据

	pos := 16 + 8*n // 类型级目录（根）
	for i := range types {
		nameOff[i] = pos
		pos += 16 + 8*len(types[i].items)
	}
	for i := range types {
		langOff[i] = make([]int, len(types[i].items))
		entryOff[i] = make([]int, len(types[i].items))
		dataOff[i] = make([]int, len(types[i].items))
		for j := range types[i].items {
			langOff[i][j] = pos
			pos += 16 + 8 // 每个条目只有一种语言
		}
	}
	for i := range types {
		for j := range types[i].items {
			entryOff[i][j] = pos
			pos += 16
		}
	}
	var relocs []uint32
	for i := range types {
		for j := range types[i].items {
			dataOff[i][j] = pos
			relocs = append(relocs, uint32(entryOff[i][j])) // OffsetToData 字段
			pos = align4(pos + len(types[i].items[j].data))
		}
	}

	buf := make([]byte, pos)
	le := binary.LittleEndian

	writeDir := func(off int, ids []uint16, targets []int, isDir bool) {
		le.PutUint32(buf[off:], 0)                   // Characteristics
		le.PutUint32(buf[off+4:], 0)                 // TimeDateStamp
		le.PutUint16(buf[off+8:], 0)                 // MajorVersion
		le.PutUint16(buf[off+10:], 0)                // MinorVersion
		le.PutUint16(buf[off+12:], 0)                // NumberOfNamedEntries
		le.PutUint16(buf[off+14:], uint16(len(ids))) // NumberOfIdEntries
		for k, id := range ids {
			e := off + 16 + 8*k
			le.PutUint32(buf[e:], uint32(id))
			v := uint32(targets[k])
			if isDir {
				v |= 0x80000000 // 高位 1：指向子目录
			}
			le.PutUint32(buf[e+4:], v)
		}
	}

	rootIDs := make([]uint16, n)
	rootTgt := make([]int, n)
	for i := range types {
		rootIDs[i] = types[i].id
		rootTgt[i] = nameOff[i]
	}
	writeDir(0, rootIDs, rootTgt, true)

	for i := range types {
		ids := make([]uint16, len(types[i].items))
		for j := range types[i].items {
			ids[j] = types[i].items[j].id
		}
		writeDir(nameOff[i], ids, langOff[i], true)
	}

	for i := range types {
		for j := range types[i].items {
			o := langOff[i][j]
			le.PutUint32(buf[o:], 0)
			le.PutUint32(buf[o+4:], 0)
			le.PutUint16(buf[o+8:], 0)
			le.PutUint16(buf[o+10:], 0)
			le.PutUint16(buf[o+12:], 0)
			le.PutUint16(buf[o+14:], 1)
			le.PutUint32(buf[o+16:], 0)                      // 语言 ID：0 = 中性
			le.PutUint32(buf[o+20:], uint32(entryOff[i][j])) // 高位 0：指向数据项
		}
	}

	for i := range types {
		for j := range types[i].items {
			o := entryOff[i][j]
			item := types[i].items[j]
			le.PutUint32(buf[o:], uint32(dataOff[i][j])) // 节内偏移，链接器回填 RVA
			le.PutUint32(buf[o+4:], uint32(len(item.data)))
			le.PutUint32(buf[o+8:], 0)  // CodePage
			le.PutUint32(buf[o+12:], 0) // Reserved
			copy(buf[dataOff[i][j]:], item.data)
		}
	}

	return rsrcSection{data: buf, relocs: relocs}
}

// buildCOFF 把资源节包成一个 COFF 目标文件。
//
// go build 会把包目录下的 *.syso 交给链接器；链接器只认其中的 .rsrc 节，
// 把它原样搬进 PE 并回填那几条重定位，图标就长在 exe 上了。
func buildCOFF(sec rsrcSection) []byte {
	const (
		machineAMD64 = 0x8664
		relAMD64NB   = 0x0003 // IMAGE_REL_AMD64_ADDR32NB
		fileHdrSize  = 20
		sectHdrSize  = 40
		symSize      = 18
		relocSize    = 10
	)
	le := binary.LittleEndian

	dataOff := fileHdrSize + sectHdrSize
	relocOff := align4(dataOff + len(sec.data))
	symOff := relocOff + len(sec.relocs)*relocSize
	// 两个符号记录：.rsrc 节符号 + 它的节定义辅助记录。
	symCount := 2
	strOff := symOff + symCount*symSize

	buf := make([]byte, strOff+4)

	// FILE_HEADER
	le.PutUint16(buf[0:], machineAMD64)
	le.PutUint16(buf[2:], 1)              // NumberOfSections
	le.PutUint32(buf[4:], 0)              // TimeDateStamp
	le.PutUint32(buf[8:], uint32(symOff)) // PointerToSymbolTable
	le.PutUint32(buf[12:], uint32(symCount))
	le.PutUint16(buf[16:], 0) // SizeOfOptionalHeader
	le.PutUint16(buf[18:], 0) // Characteristics

	// SECTION_HEADER：必须正好是 CNT_INITIALIZED_DATA | MEM_READ，
	// Go 链接器对 .rsrc 的节标志只认这一种组合。
	copy(buf[20:28], ".rsrc")
	le.PutUint32(buf[28:], uint32(len(sec.data))) // VirtualSize
	le.PutUint32(buf[32:], 0)                     // VirtualAddress
	le.PutUint32(buf[36:], uint32(len(sec.data))) // SizeOfRawData
	le.PutUint32(buf[40:], uint32(dataOff))       // PointerToRawData
	le.PutUint32(buf[44:], uint32(relocOff))      // PointerToRelocations
	le.PutUint32(buf[48:], 0)                     // PointerToLinenumbers
	le.PutUint16(buf[52:], uint16(len(sec.relocs)))
	le.PutUint16(buf[54:], 0)
	le.PutUint32(buf[56:], 0x40000040) // CNT_INITIALIZED_DATA | MEM_READ

	copy(buf[dataOff:], sec.data)

	for k, off := range sec.relocs {
		o := relocOff + k*relocSize
		le.PutUint32(buf[o:], off)
		le.PutUint32(buf[o+4:], 0) // 符号索引 0：.rsrc 节符号
		le.PutUint16(buf[o+8:], relAMD64NB)
	}

	// 符号 0：.rsrc 节符号（STATIC，带 1 条辅助记录）
	o := symOff
	copy(buf[o:o+5], ".rsrc")
	le.PutUint32(buf[o+8:], 0)  // Value
	le.PutUint16(buf[o+12:], 1) // SectionNumber
	le.PutUint16(buf[o+14:], 0) // Type
	buf[o+16] = 3               // IMAGE_SYM_CLASS_STATIC
	buf[o+17] = 1               // NumberOfAuxSymbols

	// 辅助记录：节定义（长度 / 重定位数）
	a := o + symSize
	le.PutUint32(buf[a:], uint32(len(sec.data)))     // Length
	le.PutUint16(buf[a+4:], uint16(len(sec.relocs))) // NumberOfRelocations
	le.PutUint16(buf[a+6:], 0)                       // NumberOfLinenumbers
	le.PutUint32(buf[a+8:], 0)                       // CheckSum
	le.PutUint16(buf[a+12:], 0)                      // Number（非 COMDAT）
	buf[a+14] = 0                                    // Selection

	// 字符串表：只有长度字段，短名不进表
	le.PutUint32(buf[strOff:], 4)

	return buf
}

// ── 杂项 ─────────────────────────────────────────────────

func align4(n int) int { return (n + 3) &^ 3 }

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// stale 判断 out 是否需要重建：不存在，或比输入文件旧。
func stale(out, in string) bool {
	oi, err := os.Stat(out)
	if err != nil {
		return true
	}
	ii, err := os.Stat(in)
	if err != nil {
		return true
	}
	return oi.ModTime().Before(ii.ModTime())
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func parseSizes(s string) ([]int, error) {
	var out []int
	seen := map[int]bool{}
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		v, err := strconv.Atoi(part)
		if err != nil {
			return nil, fmt.Errorf("图标尺寸 %q 不是整数", part)
		}
		if v <= 0 || v > 256 {
			return nil, fmt.Errorf("图标尺寸 %d 超出 1..256", v)
		}
		if seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	if len(out) == 0 {
		return nil, errors.New("没有有效的图标尺寸")
	}
	sort.Ints(out)
	return out, nil
}
