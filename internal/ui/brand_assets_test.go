//go:build genicon

package ui

// 品牌 Logo 资源生成器（不进常规测试）。
// 手动重新生成 assets/icon.png、assets/icon.ico 与内嵌用透明 PNG：
//
//	go test -tags genicon -run TestGenerateBrandAssets ./internal/ui/
//
// 母版取自 assets/brand_source.png（定稿侧身坐姿犬，蓝线白底），去白底后：
//   - brand_white.png：透明底白犬（暗色背景上使用）
//   - brand_blue.png ：透明底品牌蓝犬（亮色背景上使用）
//   - icon.png / icon.ico：白底蓝线犬，多尺寸内嵌 ICO。
//
// 应用内品牌位不渲染底板背景，犬标直接落在主题背景上并按明暗取色。

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"testing"

	"github.com/akavel/rsrc/rsrc"
	"golang.org/x/image/draw"
)

var brandBlue = color.RGBA{R: 76, G: 141, B: 255, A: 255}
var brandWhite = color.RGBA{R: 255, G: 255, B: 255, A: 255}

// loadBrandSource 解码定稿母版 PNG。
func loadBrandSource(t *testing.T) image.Image {
	t.Helper()
	data, err := os.ReadFile("../../assets/brand_source.png")
	if err != nil {
		t.Fatal(err)
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// cutout 去白底得到透明底、目标色填充的 RGBA，并裁到内容包围盒。
// 母版为蓝线白底：像素与白色越远（线条/描边），alpha 越高。
func cutout(t *testing.T, src image.Image, target color.RGBA) *image.RGBA {
	t.Helper()
	b := src.Bounds()
	out := image.NewRGBA(b)
	minX, minY, maxX, maxY := b.Max.X, b.Max.Y, b.Min.X, b.Min.Y
	const lineDist = 212 // 纯品牌蓝 #4c8dff 到白色的欧氏距离
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := src.At(x, y).RGBA()
			rf, gf, bf := float64(r>>8), float64(g>>8), float64(bl>>8)
			d := math.Sqrt((255-rf)*(255-rf) + (255-gf)*(255-gf) + (255-bf)*(255-bf))
			a := math.Min(1, d/lineDist)
			if a > 0.05 {
				if x < minX {
					minX = x
				}
				if x > maxX {
					maxX = x
				}
				if y < minY {
					minY = y
				}
				if y > maxY {
					maxY = y
				}
			}
			out.SetRGBA(x, y, color.RGBA{R: target.R, G: target.G, B: target.B, A: uint8(a * 255)})
		}
	}
	if maxX < minX {
		t.Fatal("母版未识别到线条内容")
	}
	// 四周留 6% 边距
	pad := int(math.Round(0.06 * float64(maxX-minX)))
	minX, minY = max(b.Min.X, minX-pad), max(b.Min.Y, minY-pad)
	maxX, maxY = min(b.Max.X, maxX+pad), min(b.Max.Y, maxY+pad)
	return out.SubImage(image.Rect(minX, minY, maxX+1, maxY+1)).(*image.RGBA)
}

// fitSquare 把 src 等比缩放到 size×size 的透明正方形并居中。
func fitSquare(src image.Image, size int) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, size, size))
	sb := src.Bounds()
	scale := float64(size) / math.Max(float64(sb.Dx()), float64(sb.Dy()))
	sw, sh := int(math.Round(float64(sb.Dx())*scale)), int(math.Round(float64(sb.Dy())*scale))
	dr := image.Rect((size-sw)/2, (size-sh)/2, (size-sw)/2+sw, (size-sh)/2+sh)
	draw.CatmullRom.Scale(dst, dr, src, sb, draw.Over, &draw.Options{})
	return dst
}

func TestGenerateBrandAssets(t *testing.T) {
	src := loadBrandSource(t)

	// 内嵌用透明 PNG（128），随二进制 embed 进 internal/ui/assets
	white := cutout(t, src, brandWhite)
	blue := cutout(t, src, brandBlue)
	writePNG(t, "assets/brand_white.png", fitSquare(white, 128))
	writePNG(t, "assets/brand_blue.png", fitSquare(blue, 128))

	// icon.png：256 白底 + 蓝线犬居中
	master := image.NewRGBA(image.Rect(0, 0, 256, 256))
	for y := 0; y < 256; y++ {
		for x := 0; x < 256; x++ {
			master.SetRGBA(x, y, brandWhite)
		}
	}
	b256 := fitSquare(blue, 256)
	draw.Draw(master, master.Bounds(), b256, b256.Bounds().Min, draw.Over)
	writePNG(t, "../../assets/icon.png", master)

	// 多尺寸 ICO（PNG 内嵌，对齐现有 ico 结构）
	sizes := []int{16, 24, 32, 48, 64, 256}
	pngs := make([][]byte, len(sizes))
	for i, s := range sizes {
		frame := image.NewRGBA(image.Rect(0, 0, s, s))
		for y := 0; y < s; y++ {
			for x := 0; x < s; x++ {
				frame.SetRGBA(x, y, brandWhite)
			}
		}
		fs := fitSquare(blue, s)
		draw.Draw(frame, frame.Bounds(), fs, fs.Bounds().Min, draw.Over)
		pngs[i] = mustPNG(t, frame)
	}

	var buf bytes.Buffer
	writeU16(&buf, 0)
	writeU16(&buf, 1)
	writeU16(&buf, uint16(len(sizes)))
	offset := uint32(6 + 16*len(sizes))
	for i, s := range sizes {
		w := byte(s)
		if s == 256 {
			w = 0
		}
		buf.WriteByte(w)
		buf.WriteByte(w)
		buf.WriteByte(0)
		buf.WriteByte(0)
		writeU16(&buf, 1)
		writeU16(&buf, 32)
		writeU32(&buf, uint32(len(pngs[i])))
		writeU32(&buf, offset)
		offset += uint32(len(pngs[i]))
	}
	for _, p := range pngs {
		buf.Write(p)
	}
	if err := os.WriteFile("../../assets/icon.ico", buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	// 生成 Windows 可执行资源对象：图标作为 RT_GROUP_ICON 嵌入 exe，
	// 供 go build 链接到 cmd/toolbox，标题栏 / 任务栏 / 资源管理器均显示犬标。
	if err := rsrc.Embed("../../cmd/toolbox/rsrc_windows_amd64.syso", "amd64", "", "../../assets/icon.ico"); err != nil {
		t.Fatal(err)
	}
}

func writePNG(t *testing.T, path string, img image.Image) {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mustPNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func writeU16(b *bytes.Buffer, v uint16) {
	b.WriteByte(byte(v))
	b.WriteByte(byte(v >> 8))
}

func writeU32(b *bytes.Buffer, v uint32) {
	b.WriteByte(byte(v))
	b.WriteByte(byte(v >> 8))
	b.WriteByte(byte(v >> 16))
	b.WriteByte(byte(v >> 24))
}
