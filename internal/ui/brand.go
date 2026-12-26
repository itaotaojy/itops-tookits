package ui

import (
	_ "embed"

	"github.com/egoist/mygo/ui"
)

// 定稿品牌犬（侧身坐姿，中华田园犬）透明位图。无底板背景，直接落在主题背景上：
// 亮色背景用品牌蓝犬，暗色背景用白犬。
// 母版由 internal/ui/brand_assets_test.go（genicon tag）从 assets/brand_source.png 去白底生成。
//
//go:embed assets/brand_white.png
var brandWhitePNG []byte

//go:embed assets/brand_blue.png
var brandBluePNG []byte

var (
	brandWhiteBmp = mustBrandBitmap(brandWhitePNG)
	brandBlueBmp  = mustBrandBitmap(brandBluePNG)
)

func mustBrandBitmap(data []byte) *ui.Bitmap {
	b, err := ui.DecodeBitmap(data)
	if err != nil {
		panic("brand bitmap decode: " + err.Error())
	}
	return b
}

// brandImage 返回品牌位图：白底场景用蓝犬，深底场景用白犬。
func brandImage(c *ui.Context, onDark bool) ui.Element {
	bmp := brandBlueBmp
	if onDark {
		bmp = brandWhiteBmp
	}
	return ui.Image(c, bmp)
}
