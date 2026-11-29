package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"sort"
)

// verifyIcon 确认 exe 里真的带上了图标资源，并把尺寸列出来。
//
// 只看文件存在和大小是不够的：资源链接失败时 go build 照样成功，
// 用户装出来的 exe 在任务栏里就是个白纸图标。这里直接把 PE 的资源
// 目录读一遍，缺 RT_GROUP_ICON 就报错。
func verifyIcon(exePath string, wantSizes []int) error {
	p, err := openPE(exePath)
	if err != nil {
		return err
	}
	icons, err := p.resources(3) // RT_ICON
	if err != nil {
		return err
	}
	groups, err := p.resources(14) // RT_GROUP_ICON
	if err != nil {
		return err
	}
	if len(groups) == 0 {
		return fmt.Errorf("%s 里没有 RT_GROUP_ICON，图标没有被链接进去", exePath)
	}
	if len(icons) == 0 {
		return fmt.Errorf("%s 里有 GROUP_ICON 却没有 RT_ICON，资源不完整", exePath)
	}
	payload, err := p.bytesAtRVA(groups[0].rva, groups[0].size)
	if err != nil {
		return err
	}
	sizes, err := groupIconSizes(payload)
	if err != nil {
		return err
	}
	if len(wantSizes) > 0 && !sameInts(sizes, wantSizes) {
		return fmt.Errorf("exe 内图标尺寸 %v 与期望 %v 不一致", sizes, wantSizes)
	}
	fmt.Printf("icon resource: RT_ICON=%d RT_GROUP_ICON=%d sizes=", len(icons), len(groups))
	for i, s := range sizes {
		if i > 0 {
			fmt.Print(",")
		}
		fmt.Print(s)
	}
	fmt.Println()
	return nil
}

// ── 最小 PE 解析 ─────────────────────────────────────────

type peSection struct {
	va, vsize, rawOff, rawSize uint32
}

type peImage struct {
	raw      []byte
	sections []peSection
	rsrcRVA  uint32
}

type resData struct {
	rva  uint32
	size uint32
}

func openPE(path string) (*peImage, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(raw) < 0x40 || raw[0] != 'M' || raw[1] != 'Z' {
		return nil, errors.New("不是 PE 文件（缺少 MZ 头）")
	}
	peOff := int(le32(raw, 0x3c))
	if peOff < 0 || peOff+24 > len(raw) || le32(raw, peOff) != 0x00004550 {
		return nil, errors.New("不是 PE 文件（缺少 PE 签名）")
	}
	coff := peOff + 4
	numSec := int(le16(raw, coff+2))
	optSize := int(le16(raw, coff+16))
	opt := coff + 20
	if opt+optSize > len(raw) {
		return nil, errors.New("PE 可选头被截断")
	}
	var ddOff int
	switch le16(raw, opt) {
	case 0x20b: // PE32+
		ddOff = opt + 112
	case 0x10b: // PE32
		ddOff = opt + 96
	default:
		return nil, fmt.Errorf("未知的可选头 magic 0x%x", le16(raw, opt))
	}
	p := &peImage{raw: raw}
	if ddOff+16 <= opt+optSize {
		p.rsrcRVA = le32(raw, ddOff+2*8) // 数据目录第 2 项 = 资源表
	}
	secOff := opt + optSize
	for i := 0; i < numSec; i++ {
		b := secOff + i*40
		if b+40 > len(raw) {
			return nil, errors.New("节表被截断")
		}
		p.sections = append(p.sections, peSection{
			vsize:   le32(raw, b+8),
			va:      le32(raw, b+12),
			rawSize: le32(raw, b+16),
			rawOff:  le32(raw, b+20),
		})
	}
	return p, nil
}

func (p *peImage) off(rva uint32) (int, bool) {
	for _, s := range p.sections {
		size := s.vsize
		if s.rawSize < size {
			size = s.rawSize
		}
		if rva >= s.va && rva-s.va < size {
			o := int(s.rawOff + (rva - s.va))
			if o < len(p.raw) {
				return o, true
			}
		}
	}
	return 0, false
}

func (p *peImage) bytesAtRVA(rva, size uint32) ([]byte, error) {
	o, ok := p.off(rva)
	if !ok || o+int(size) > len(p.raw) {
		return nil, fmt.Errorf("RVA 0x%x 越界", rva)
	}
	return p.raw[o : o+int(size)], nil
}

// resources 列出某个资源类型（3=RT_ICON，14=RT_GROUP_ICON）下的全部数据项。
// 资源目录是三层：类型 → 名称/ID → 语言，最后一层才是 IMAGE_RESOURCE_DATA_ENTRY。
func (p *peImage) resources(typeID uint32) ([]resData, error) {
	if p.rsrcRVA == 0 {
		return nil, errors.New("PE 没有资源目录")
	}
	base, ok := p.off(p.rsrcRVA)
	if !ok {
		return nil, errors.New("资源目录 RVA 越界")
	}
	var out []resData
	for _, e := range p.dirEntries(base) {
		if e.name != typeID || !e.isDir {
			continue
		}
		for _, n := range p.dirEntries(base + e.offset) {
			if !n.isDir {
				continue
			}
			for _, l := range p.dirEntries(base + n.offset) {
				o := base + l.offset
				if o+16 > len(p.raw) {
					return nil, errors.New("资源数据项越界")
				}
				out = append(out, resData{
					rva:  le32(p.raw, o),
					size: le32(p.raw, o+4),
				})
			}
		}
	}
	return out, nil
}

type dirEntry struct {
	name   uint32
	offset int
	isDir  bool
}

// dirEntries 读一层资源目录，跳过命名项。
// isDir 为真表示该条指向下一层目录，为假表示指向 IMAGE_RESOURCE_DATA_ENTRY
// —— 语言层就属于后者，不能一律要求高位为 1。
func (p *peImage) dirEntries(dirOff int) []dirEntry {
	if dirOff+16 > len(p.raw) {
		return nil
	}
	n := int(le16(p.raw, dirOff+12)) + int(le16(p.raw, dirOff+14))
	var out []dirEntry
	for i := 0; i < n; i++ {
		b := dirOff + 16 + i*8
		if b+8 > len(p.raw) {
			return out
		}
		name := le32(p.raw, b)
		off := le32(p.raw, b+4)
		if name&0x80000000 != 0 {
			continue
		}
		out = append(out, dirEntry{
			name:   name,
			offset: int(off & 0x7fffffff),
			isDir:  off&0x80000000 != 0,
		})
	}
	return out
}

// groupIconSizes 从 RT_GROUP_ICON 的负载里读出一组尺寸。
// 结构是 GRPICONDIR 后跟 count 个 14 字节的目录项，宽高为 0 表示 256。
func groupIconSizes(payload []byte) ([]int, error) {
	if len(payload) < 6 {
		return nil, errors.New("GROUP_ICON 负载太短")
	}
	count := int(le16(payload, 4))
	if count == 0 {
		return nil, errors.New("GROUP_ICON 里没有任何图标")
	}
	if 6+count*14 > len(payload) {
		return nil, errors.New("GROUP_ICON 目录被截断")
	}
	sizes := make([]int, 0, count)
	for i := 0; i < count; i++ {
		w := int(payload[6+i*14])
		if w == 0 {
			w = 256
		}
		sizes = append(sizes, w)
	}
	sort.Ints(sizes)
	return sizes, nil
}

func sameInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	x := append([]int(nil), a...)
	y := append([]int(nil), b...)
	sort.Ints(x)
	sort.Ints(y)
	for i := range x {
		if x[i] != y[i] {
			return false
		}
	}
	return true
}

func le16(b []byte, off int) uint16 { return binary.LittleEndian.Uint16(b[off:]) }
func le32(b []byte, off int) uint32 { return binary.LittleEndian.Uint32(b[off:]) }
