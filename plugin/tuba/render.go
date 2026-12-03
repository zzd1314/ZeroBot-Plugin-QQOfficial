package tuba

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/FloatTech/gg"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font/opentype"
)

const (
	cardW   = 920
	cardPad = 44
)

var (
	cBgTop    = color.RGBA{0x0D, 0x14, 0x1C, 255}
	cBgBottom = color.RGBA{0x05, 0x08, 0x0C, 255}
	cPanel    = color.RGBA{0x15, 0x1E, 0x28, 255}
	cPanel2   = color.RGBA{0x1B, 0x26, 0x32, 255}
	cLine     = color.RGBA{0x2A, 0x37, 0x45, 255}
	cText     = color.RGBA{0xEA, 0xF1, 0xF7, 255}
	cMuted    = color.RGBA{0x8A, 0x99, 0xA8, 255}
	cAccent   = color.RGBA{0x38, 0xD1, 0xA9, 255}
	cUp       = color.RGBA{0xFF, 0x5D, 0x5D, 255}
	cDown     = color.RGBA{0x2E, 0xD5, 0x76, 255}
	cGold     = color.RGBA{0xF5, 0xC4, 0x51, 255}
)

type cardFontSet struct {
	coll *opentype.Collection
}

var (
	fontOnce sync.Once
	fonts    *cardFontSet
	fontErr  error
)

func findFont() string {
	for _, p := range []string{
		filepath.Join("data", "Font", "GlowSansSC-Normal-ExtraBold.ttf"),
		filepath.Join("..", "..", "data", "Font", "GlowSansSC-Normal-ExtraBold.ttf"),
		filepath.Join("plugin", "cs2case", "data", "Font", "GlowSansSC-Normal-ExtraBold.ttf"),
	} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

func getFonts() (*cardFontSet, error) {
	fontOnce.Do(func() {
		path := findFont()
		if path == "" {
			fontErr = fmt.Errorf("未找到字体文件")
			return
		}
		b, err := os.ReadFile(path)
		if err != nil {
			fontErr = err
			return
		}
		coll, err := opentype.ParseCollection(b)
		if err != nil {
			fontErr = err
			return
		}
		fonts = &cardFontSet{coll: coll}
	})
	return fonts, fontErr
}

func setFont(c *gg.Context, fs *cardFontSet, size float64) bool {
	f, err := fs.coll.Font(0)
	if err != nil {
		return false
	}
	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: size, DPI: 96})
	if err != nil {
		return false
	}
	c.SetFontFace(face)
	return true
}

func fitText(c *gg.Context, s string, maxW float64) string {
	w, _ := c.MeasureString(s)
	if w <= maxW {
		return s
	}
	r := []rune(s)
	for len(r) > 1 {
		r = r[:len(r)-1]
		w, _ = c.MeasureString(string(r) + "…")
		if w <= maxW {
			return string(r) + "…"
		}
	}
	return string(r)
}

func drawText(c *gg.Context, fs *cardFontSet, s string, x, y, size float64, col color.RGBA) {
	if !setFont(c, fs, size) {
		return
	}
	c.SetColor(col)
	c.DrawString(s, x, y)
}

func drawFitText(c *gg.Context, fs *cardFontSet, s string, x, y, maxW, size float64, col color.RGBA) {
	if !setFont(c, fs, size) {
		return
	}
	c.SetColor(col)
	c.DrawString(fitText(c, s, maxW), x, y)
}

func drawPanel(c *gg.Context, x, y, w, h, r float64, col color.RGBA) {
	c.DrawRoundedRectangle(x, y, w, h, r)
	c.SetColor(col)
	c.Fill()
}

func loadRemoteImage(url string) image.Image {
	if url == "" {
		return nil
	}
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", zolUA)
	client := &http.Client{Timeout: 12 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	var buf bytes.Buffer
	if _, err = buf.ReadFrom(resp.Body); err != nil || buf.Len() > 8<<20 {
		return nil
	}
	img, _, err := image.Decode(&buf)
	if err != nil {
		return nil
	}
	return img
}

func fitImage(src image.Image, maxW, maxH float64) image.Image {
	b := src.Bounds()
	sw, sh := float64(b.Dx()), float64(b.Dy())
	if sw == 0 || sh == 0 {
		return src
	}
	scale := math.Min(maxW/sw, maxH/sh)
	dw, dh := int(sw*scale), int(sh*scale)
	if dw < 1 || dh < 1 {
		return src
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, b, xdraw.Over, nil)
	return dst
}

type changeBox struct {
	Label string
	Value string
	Sub   string
	Col   color.RGBA
}

func changeInfo(id string, current int) [3]changeBox {
	pts := historyPoints(id)
	now := time.Now()
	labels := []string{"1日", "7日", "30日"}
	days := []int{1, 7, 30}
	res := [3]changeBox{}
	for i := range labels {
		res[i] = changeBox{Label: labels[i], Value: "—", Sub: "数据积累中", Col: cMuted}
		if pct, base, ok := pctChange(pts, days[i], now); ok {
			col := cAccent
			if pct > 0 {
				col = cUp
			} else if pct < 0 {
				col = cDown
			}
			res[i].Value = fmt.Sprintf("%+.2f%%", pct)
			res[i].Sub = fmt.Sprintf("基准 ¥%d", base)
			res[i].Col = col
		} else if current > 0 {
			res[i].Sub = fmt.Sprintf("已记录 %d 个价格点", len(pts))
		}
	}
	return res
}

// renderDetailCard 渲染配件详情卡片
func renderDetailCard(d *Detail, it Item) ([]byte, error) {
	fs, err := getFonts()
	if err != nil {
		return nil, err
	}
	const h = 940
	c := gg.NewContext(cardW, h)
	for y := 0; y < h; y++ {
		c.SetColor(mixRGBA(cBgTop, cBgBottom, float64(y)/float64(h)))
		c.DrawRectangle(0, float64(y), cardW, 1)
		c.Fill()
	}

	// 顶部
	drawText(c, fs, "图吧助手 · 配件详情", cardPad, 46, 17, cMuted)
	if setFont(c, fs, 15) {
		c.SetColor(cMuted)
		c.DrawStringAnchored("ZOL 中关村在线", cardW-cardPad, 46, 1, 0)
	}
	c.SetColor(cLine)
	c.DrawRectangle(cardPad, 72, cardW-cardPad*2, 1)
	c.Fill()

	name := d.Name
	if name == "" {
		name = it.Name
	}
	drawFitText(c, fs, name, cardPad, 122, cardW-cardPad*2, 34, cText)

	// 主信息面板
	py := 156.0
	ph := 286.0
	drawPanel(c, cardPad, py, cardW-cardPad*2, ph, 16, cPanel)

	cur := d.RefPrice
	if cur <= 0 {
		if p, _, ok := latestSnapshot(d.ID); ok {
			cur = p
		}
	}
	if cur <= 0 {
		cur = it.Price
	}

	imgX := float64(cardPad + 20)
	if img := loadRemoteImage(firstNonEmpty(d.Image, it.Image)); img != nil {
		fitted := fitImage(img, 236, 246)
		c.DrawImageAnchored(fitted, int(imgX+118), int(py+143), 0.5, 0.5)
	} else if setFont(c, fs, 18) {
		c.SetColor(cMuted)
		c.DrawStringAnchored("暂无图片", imgX+118, py+143, 0.5, 0.5)
	}

	textX := imgX + 260
	drawText(c, fs, catLabel(d.Cat), textX, py+42, 16, cAccent)
	if d.Vendor != "" {
		drawText(c, fs, d.Vendor, textX+66, py+42, 16, cMuted)
	}
	drawText(c, fs, "参考价", textX, py+86, 16, cMuted)
	if setFont(c, fs, 50) {
		c.SetColor(cGold)
		if cur > 0 {
			c.DrawString(fmt.Sprintf("¥%d", cur), textX, py+146)
		} else {
			c.DrawString("暂无报价", textX, py+138)
		}
	}
	drawText(c, fs, "价格随行情波动，仅供参考", textX, py+178, 14, cMuted)

	// 平台报价
	rows := 0
	maxTextW := float64(cardW - cardPad - textX - 24)
	for _, p := range d.Platforms {
		if rows >= 2 {
			break
		}
		y := py + 214 + float64(rows)*32
		drawText(c, fs, p.Name, textX, y, 16, cMuted)
		if setFont(c, fs, 18) {
			c.SetColor(cText)
			c.DrawStringAnchored(fmt.Sprintf("¥%d", p.Price), textX+maxTextW, y, 1, 0)
		}
		rows++
	}
	if d.DealerLow > 0 {
		y := py + 214 + float64(rows)*32
		drawText(c, fs, "经销商", textX, y, 16, cMuted)
		if setFont(c, fs, 18) {
			c.SetColor(cText)
			txt := fmt.Sprintf("¥%d-%d", d.DealerLow, d.DealerHigh)
			if d.DealerCount > 0 {
				txt += fmt.Sprintf("（%d家）", d.DealerCount)
			}
			c.DrawStringAnchored(txt, textX+maxTextW, y, 1, 0)
		}
		rows++
	}
	if rows == 0 {
		drawText(c, fs, "暂无电商平台报价", textX, py+214, 16, cMuted)
	}

	// 涨跌
	cy := 472.0
	drawText(c, fs, "涨跌幅", cardPad, cy, 20, cText)
	boxes := changeInfo(d.ID, cur)
	bw := (float64(cardW-cardPad*2) - 24) / 3
	for i, b := range boxes {
		x := float64(cardPad) + float64(i)*(bw+12)
		drawPanel(c, x, cy+16, bw, 84, 12, cPanel2)
		drawText(c, fs, b.Label, x+18, cy+44, 15, cMuted)
		if setFont(c, fs, 26) {
			c.SetColor(b.Col)
			c.DrawString(b.Value, x+18, cy+78)
		}
		drawFitText(c, fs, b.Sub, x+18, cy+94, bw-36, 13, cMuted)
	}

	// 参数
	sy := 616.0
	drawText(c, fs, "主要参数", cardPad, sy, 20, cText)
	params := d.Params
	if len(params) > 14 {
		params = params[:14]
	}
	colW := (float64(cardW-cardPad*2) - 40) / 2
	for i, p := range params {
		col := i / 7
		row := i % 7
		x := float64(cardPad) + float64(col)*(colW+40)
		y := sy + 34 + float64(row)*36
		drawFitText(c, fs, p.Key, x, y, colW*0.42, 15, cMuted)
		drawFitText(c, fs, p.Value, x+colW*0.44, y, colW*0.56, 15, cText)
	}
	if len(params) == 0 {
		drawText(c, fs, "暂无参数数据", cardPad, sy+34, 16, cMuted)
	}

	// 底部
	c.SetColor(cLine)
	c.DrawRectangle(cardPad, h-62, cardW-cardPad*2, 1)
	c.Fill()
	drawText(c, fs, "数据来源：中关村在线（参考价 / 京东 / 天猫 / 经销商报价）", cardPad, h-30, 13, cMuted)
	if setFont(c, fs, 13) {
		c.SetColor(cMuted)
		c.DrawStringAnchored(time.Now().Format("2006-01-02 15:04"), cardW-cardPad, h-30, 1, 0)
	}

	var buf bytes.Buffer
	if err = c.EncodePNG(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func mixRGBA(a, b color.RGBA, t float64) color.RGBA {
	return color.RGBA{
		R: uint8(float64(a.R) + (float64(b.R)-float64(a.R))*t),
		G: uint8(float64(a.G) + (float64(b.G)-float64(a.G))*t),
		B: uint8(float64(a.B) + (float64(b.B)-float64(a.B))*t),
		A: 255,
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
