package lexicon

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	stddraw "image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

type canvasState struct {
	img  *image.RGBA
	font *sfnt.Font
}

func parseHexColor(s string) color.Color {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	switch len(s) {
	case 3:
		s = string([]byte{s[0], s[0], s[1], s[1], s[2], s[2]})
	case 6:
	case 8:
		// AARRGGBB
		a := s[0:2]
		s = s[2:]
		av, _ := strconv.ParseUint(a, 16, 8)
		rgba := parseHexColor(s)
		r, g, b, _ := rgba.RGBA()
		return color.RGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), uint8(av)}
	default:
		return color.Transparent
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return color.Transparent
	}
	return color.RGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 255}
}

func (e *Exec) canvas(name string) *canvasState {
	if c, ok := e.canvases[name]; ok {
		return c
	}
	c := &canvasState{}
	e.canvases[name] = c
	return c
}

func (e *Exec) canvasOp(argstr string) {
	args := strings.Fields(argstr)
	if len(args) < 2 {
		return
	}
	name := args[0]
	op := args[1]
	c := e.canvas(name)
	switch op {
	case "创建", "create":
		if len(args) < 5 {
			return
		}
		w, _ := strconv.Atoi(args[2])
		h, _ := strconv.Atoi(args[3])
		if w <= 0 || h <= 0 || w > 10000 || h > 10000 {
			return
		}
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		bg := parseHexColor(args[4])
		stddraw.Draw(img, img.Bounds(), &image.Uniform{bg}, image.Point{}, stddraw.Src)
		c.img = img
	case "字体", "font":
		if len(args) >= 3 {
			raw := strings.Join(args[2:], " ")
			c.font = nil
			if p, f := pickFont(raw); f != nil {
				c.font = f
				if !strings.EqualFold(filepath.Base(p), filepath.Base(raw)) {
					e.logf("", "字体 %s 不存在，已使用 %s", filepath.Base(raw), filepath.Base(p))
				}
			} else {
				e.logf("", "字体 %s 不可用，已使用默认字体", filepath.Base(raw))
			}
		}
	case "插图", "image", "图片":
		if len(args) < 7 || c.img == nil {
			return
		}
		path := args[2]
		w, _ := strconv.Atoi(args[3])
		h, _ := strconv.Atoi(args[4])
		x, _ := strconv.Atoi(args[5])
		y, _ := strconv.Atoi(args[6])
		src, err := loadImageFile(path)
		if err != nil {
			e.logf("red", "画布插图失败 %s（%s）", filepath.Base(path), shortErr(err))
			return
		}
		if w <= 0 || h <= 0 {
			b := src.Bounds()
			w, h = b.Dx(), b.Dy()
		}
		scaled := image.NewRGBA(image.Rect(0, 0, w, h))
		xdraw.CatmullRom.Scale(scaled, scaled.Bounds(), src, src.Bounds(), stddraw.Over, nil)
		stddraw.Draw(c.img, image.Rect(x, y, x+w, y+h), scaled, image.Point{}, stddraw.Over)
	case "文字", "text":
		if len(args) < 8 || c.img == nil {
			return
		}
		size, _ := strconv.Atoi(args[3])
		col := parseHexColor(args[4])
		x, _ := strconv.Atoi(args[5])
		y, _ := strconv.Atoi(args[6])
		text := strings.Join(args[7:], " ")
		drawCanvasText(c, size, col, x, y, text)
	case "保存", "save":
		if len(args) < 3 || c.img == nil {
			return
		}
		path := strings.Join(args[2:], " ")
		path = mapEnginePath(path)
		if !filepath.IsAbs(path) {
			path = filepath.Join(processDir, path)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			e.logf("red", "画布保存失败: %v", err)
			return
		}
		f, err := os.Create(path)
		if err != nil {
			e.logf("red", "画布保存失败: %v", err)
			return
		}
		defer f.Close()
		if err := png.Encode(f, c.img); err != nil {
			e.logf("red", "画布保存失败: %v", err)
		}
	}
}

func drawCanvasText(c *canvasState, size int, col color.Color, x, y int, text string) {
	if size <= 0 {
		size = 24
	}
	var face font.Face
	if c.font != nil {
		if fc, err := opentype.NewFace(c.font, &opentype.FaceOptions{
			Size:    float64(size),
			DPI:     72,
			Hinting: font.HintingFull,
		}); err == nil {
			face = fc
		}
	}
	if face == nil {
		face = basicfont.Face7x13
	}
	defer face.Close()
	d := &font.Drawer{
		Dst:  c.img,
		Src:  image.NewUniform(col),
		Face: face,
		Dot:  fixed.P(x, y+face.Metrics().Ascent.Ceil()),
	}
	d.DrawString(text)
}

// pickFont 依次尝试词库字体、机器人字体和系统字体，返回第一个可解析的字体
func pickFont(raw string) (string, *sfnt.Font) {
	candidates := []string{resolveLocalFile(raw)}
	candidates = append(candidates,
		filepath.Join(cfg.dataBase(), "..", "Font", "regular.ttf"),
		filepath.Join(processDir, "data", "Font", "regular.ttf"),
		filepath.Join(cfg.dataBase(), "szzt.ttf"),
		filepath.Join(processDir, "data", "Font", "regular-bold.ttf"),
		`C:\Windows\Fonts\simhei.ttf`,
		`C:\Windows\Fonts\Deng.ttf`,
		`C:\Windows\Fonts\msyh.ttc`,
	)
	for _, p := range candidates {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		f, err := opentype.Parse(data)
		if err != nil {
			continue
		}
		return p, f
	}
	return "", nil
}

func loadImageFile(path string) (image.Image, error) {
	path = mapEnginePath(path)
	var data []byte
	var err error
	if strings.HasPrefix(path, "http://") || strings.HasPrefix(path, "https://") {
		data, err = httpGetBytes(path)
	} else {
		data, err = os.ReadFile(resolveLocalFile(path))
	}
	if err != nil {
		return nil, err
	}
	if img, err2 := png.Decode(bytes.NewReader(data)); err2 == nil {
		return img, nil
	}
	if img, err2 := jpeg.Decode(bytes.NewReader(data)); err2 == nil {
		return img, nil
	}
	if img, err2 := gif.Decode(bytes.NewReader(data)); err2 == nil {
		return img, nil
	}
	return nil, errors.New("不支持的图片格式")
}
