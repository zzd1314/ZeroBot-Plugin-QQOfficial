// Package servicemenu 服务菜单：自检图同款毛玻璃 UI + 主题切换 + 用法卡横竖屏切换
package servicemenu

import (
	"bytes"
	"crypto/md5"
	"fmt"
	"image"
	"image/color"
	"image/draw"

	// 注册jpg/gif解码器，背景图解码不依赖其他插件是否加载
	_ "image/gif"
	"image/jpeg"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/FloatTech/gg"
	zbpctrl "github.com/FloatTech/zbpctrl"
	"github.com/FloatTech/zbputils/control"
	"github.com/disintegration/imaging"

	"github.com/sirupsen/logrus"
	zero "github.com/wdvxdr1123/ZeroBot"
	"github.com/wdvxdr1123/ZeroBot/message"

	"github.com/FloatTech/ZeroBot-Plugin/gpuaccel"
	"github.com/FloatTech/ZeroBot-Plugin/kanban/banner"
)

// theme 主题配色（iOS Liquid Glass：凸透镜放大 + 重磨砂 + 边缘折射 + 色散 + 奶白洗白）
type theme struct {
	Name           string
	DisplayName    string
	BackgroundFrom [3]uint8
	BackgroundTo   [3]uint8
	OverlayColor   color.RGBA // 整图覆盖色（暗主题黑压暗、亮主题白提亮）
	OverlayAlpha   uint8      // 整图覆盖层 alpha (0-255)
	Blur           float64    // 背景模糊半径（磨砂强度，目标风格 26-34）
	Magnify        float64    // 凸透镜放大倍率（1.2-1.4，核心特征）
	Refraction     float64    // 边缘折射强度（像素）
	Dispersion     float64    // 色散强度（0-1），RGB 通道分离
	RimAlpha       uint8      // 顶部轮廓光 alpha
	BottomDark     uint8      // 底部内阴影 alpha
	Tint           color.RGBA // 玻璃色调（奶白）
	TintAlpha      uint8      // 奶白洗白强度（55-76）
	Saturate       float64    // 饱和度提升（1.15-1.3）
	TopLight       uint8      // 顶部高光带 alpha
	StrokeAlpha    uint8      // 边缘细描边 alpha
	Brightness     float64    // 玻璃亮度
	TextMain       color.RGBA
	TextSec        color.RGBA
}

var themes = []theme{
	// 1. 暗夜玻璃 - 冷紫调（苹果风格：中心通透 + 边缘折射）
	{
		Name: "glass-dark", DisplayName: "暗夜玻璃",
		BackgroundFrom: [3]uint8{55, 48, 72},
		BackgroundTo:   [3]uint8{72, 60, 95},
		OverlayColor:   color.RGBA{R: 0, G: 0, B: 0, A: 255},
		OverlayAlpha:   55,
		Blur:           10, Magnify: 1.22, Refraction: 18, Dispersion: 0.12,
		RimAlpha: 140, BottomDark: 65,
		Tint: color.RGBA{R: 250, G: 248, B: 255, A: 255}, TintAlpha: 38,
		Saturate: 1.3, TopLight: 55, StrokeAlpha: 60, Brightness: 1.1,
		TextMain: color.RGBA{R: 255, G: 255, B: 255, A: 255},
		TextSec:  color.RGBA{R: 255, G: 255, B: 255, A: 215},
	},
	// 2. 柔光玻璃 - 纯白奶感（目标风格）
	{
		Name: "glass-light", DisplayName: "柔光玻璃",
		BackgroundFrom: [3]uint8{232, 228, 242},
		BackgroundTo:   [3]uint8{218, 222, 238},
		OverlayColor:   color.RGBA{R: 255, G: 255, B: 255, A: 255},
		OverlayAlpha:   25,
		Blur:           10, Magnify: 1.22, Refraction: 18, Dispersion: 0.12,
		RimAlpha: 140, BottomDark: 65,
		Tint: color.RGBA{R: 255, G: 255, B: 255, A: 255}, TintAlpha: 46,
		Saturate: 1.25, TopLight: 60, StrokeAlpha: 60, Brightness: 1.06,
		TextMain: color.RGBA{R: 255, G: 255, B: 255, A: 255},
		TextSec:  color.RGBA{R: 255, G: 255, B: 255, A: 215},
	},
	// 3. 霓虹赛博 - 青调奶白
	{
		Name: "neon", DisplayName: "霓虹赛博",
		BackgroundFrom: [3]uint8{20, 8, 35},
		BackgroundTo:   [3]uint8{42, 14, 58},
		OverlayColor:   color.RGBA{R: 0, G: 0, B: 0, A: 255},
		OverlayAlpha:   75,
		Blur:           12, Magnify: 1.26, Refraction: 22, Dispersion: 0.15,
		RimAlpha: 145, BottomDark: 70,
		Tint: color.RGBA{R: 244, G: 255, B: 252, A: 255}, TintAlpha: 44,
		Saturate: 1.38, TopLight: 65, StrokeAlpha: 70, Brightness: 1.12,
		TextMain: color.RGBA{R: 255, G: 255, B: 255, A: 255},
		TextSec:  color.RGBA{R: 240, G: 255, B: 250, A: 215},
	},
	// 4. 极简暖灰 - 暖米奶白
	{
		Name: "minimal", DisplayName: "极简暖灰",
		BackgroundFrom: [3]uint8{238, 236, 232},
		BackgroundTo:   [3]uint8{228, 226, 220},
		OverlayColor:   color.RGBA{R: 255, G: 255, B: 255, A: 255},
		OverlayAlpha:   35,
		Blur:           9, Magnify: 1.2, Refraction: 16, Dispersion: 0.1,
		RimAlpha: 135, BottomDark: 60,
		Tint: color.RGBA{R: 255, G: 252, B: 246, A: 255}, TintAlpha: 42,
		Saturate: 1.2, TopLight: 55, StrokeAlpha: 55, Brightness: 1.05,
		TextMain: color.RGBA{R: 255, G: 255, B: 255, A: 255},
		TextSec:  color.RGBA{R: 255, G: 253, B: 248, A: 215},
	},
}

var currentTheme = themes[0]

// ===== 随机背景图（复用自检图 data/aifalse/ 目录）=====
const bgDataDir = "data/aifalse"

var (
	bgListOnce sync.Once
	bgFiles    []string
)

func listBgFiles() []string {
	bgListOnce.Do(func() {
		entries, err := os.ReadDir(bgDataDir)
		if err != nil {
			return
		}
		exts := map[string]bool{
			".jpg": true, ".jpeg": true, ".png": true,
			".gif": true, ".webp": true, ".bmp": true,
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			if exts[strings.ToLower(filepath.Ext(e.Name()))] {
				bgFiles = append(bgFiles, filepath.Join(bgDataDir, e.Name()))
			}
		}
	})
	return bgFiles
}

// loadRandomBgPath 解码指定背景图文件（listBgFiles 返回的路径）。
func loadRandomBgPath(path string) image.Image {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		logrus.Warn("[servicemenu] 解码背景图失败:", path, err)
		return nil
	}
	return img
}

// bgThumbDir 背景缩略图持久缓存目录（运行时自动生成，不随仓库分发）。
const bgThumbDir = "data/servicemenu/bgthumb"

// bgThumbMaxSide 缩略图长边上限。列表/用法卡的背景都会叠加大半径高斯模糊与
// 半透明色层，细节在模糊阶段已丢失，1400px 长边足够；而原图常见 4000-8000px，
// 单张整图解码就要 0.3-1.2s（列表页耗时波动的主因）。
const bgThumbMaxSide = 1400

// bgThumb 返回背景图的缩略基准图（长边 ≤ bgThumbMaxSide）。首次使用某文件时
// 解码原图生成缩略图并持久化到 bgThumbDir，之后直接读缓存文件，把每次渲染的
// 背景解码量降一个数量级（大图只需在首次使用时付一次代价）。
func bgThumb(path string) image.Image {
	name := fmt.Sprintf("%x_%d", md5.Sum([]byte(path)), bgThumbMaxSide)
	for _, ext := range []string{".jpg", ".png"} { // 命中任一格式缓存即返回
		fp := filepath.Join(bgThumbDir, name+ext)
		f, err := os.Open(fp)
		if err != nil {
			continue
		}
		img, _, err := image.Decode(f)
		f.Close()
		if err == nil {
			return img
		}
		_ = os.Remove(fp) // 缓存损坏：删除后重新生成
	}

	src := loadRandomBgPath(path)
	if src == nil {
		return nil
	}
	thumb := imaging.Fit(src, bgThumbMaxSide, bgThumbMaxSide, imaging.Box)
	if err := os.MkdirAll(bgThumbDir, 0o755); err == nil {
		ext := ".jpg"
		if imgHasAlpha(thumb) {
			ext = ".png" // 含透明区域的图不能存 JPEG（透明像素会变黑）
		}
		fp := filepath.Join(bgThumbDir, name+ext)
		if err := imaging.Save(thumb, fp, imaging.JPEGQuality(85)); err != nil {
			logrus.Warn("[servicemenu] 写入背景缩略图失败:", fp, err)
		}
	}
	return thumb
}

// imgHasAlpha 检查图中是否存在非不透明像素（决定缩略图能否用 JPEG 保存）。
func imgHasAlpha(img image.Image) bool {
	if n, ok := img.(*image.NRGBA); ok { // 快路径：直接扫 alpha 字节
		for i := 3; i < len(n.Pix); i += 4 {
			if n.Pix[i] != 0xff {
				return true
			}
		}
		return false
	}
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if _, _, _, a := img.At(x, y).RGBA(); a != 0xffff {
				return true
			}
		}
	}
	return false
}

// bgCoverCache 背景 cover 结果缓存：按 (文件, 目标尺寸) 缓存"已缩放裁剪"的图。
// 命中时省去缩略图解码与缩放（同一尺寸连续出图时有效，如翻页/重发）。
var (
	bgCoverMu    sync.Mutex
	bgCoverCache = map[bgCoverKey]image.Image{}
)

type bgCoverKey struct {
	path string
	w, h int
}

// bgCoverCacheMax 缓存条数上限（超出后整体清空，避免长期占用内存）。
const bgCoverCacheMax = 12

// bgCover 返回 path 以 cover 方式适配到 w×h 的图（含缓存）。
func bgCover(path string, w, h int) image.Image {
	key := bgCoverKey{path: path, w: w, h: h}
	bgCoverMu.Lock()
	cached, ok := bgCoverCache[key]
	bgCoverMu.Unlock()
	if ok {
		return cached
	}

	src := bgThumb(path)
	if src == nil {
		return nil
	}
	// imaging.Fill = 先在源图空间按目标比例裁剪、再缩放到目标尺寸（cropAndResize）：
	// 比"整体放大到 cover 尺寸再居中裁剪"少做约 1/3 的像素运算（中间图不再被裁掉）。
	final := imaging.Fill(src, w, h, imaging.Center, imaging.Box)

	bgCoverMu.Lock()
	if len(bgCoverCache) >= bgCoverCacheMax {
		bgCoverCache = map[bgCoverKey]image.Image{}
	}
	bgCoverCache[key] = final
	bgCoverMu.Unlock()
	return final
}

// SetTheme 按名称切换当前主题（大小写不敏感），未找到返回 false。
func SetTheme(name string) bool {
	for _, t := range themes {
		if strings.EqualFold(t.Name, name) {
			currentTheme = t
			return true
		}
	}
	return false
}

func getPlugins() []*zbpctrl.Control[*zero.Ctx] {
	var plugins []*zbpctrl.Control[*zero.Ctx]
	control.ForEachByPrio(func(_ int, m *zbpctrl.Control[*zero.Ctx]) bool {
		plugins = append(plugins, m)
		return true
	})
	return plugins
}

// sendServiceListByArg 统一处理服务列表命令参数：页码或「搜索 关键词」。
func sendServiceListByArg(ctx *zero.Ctx, arg string) {
	gid := ctx.Event.GroupID
	if gid == 0 {
		gid = -ctx.Event.UserID
	}
	arg = strings.TrimSpace(arg)
	page := 1
	keyword := ""
	if strings.HasPrefix(arg, "搜索") {
		keyword = strings.TrimSpace(strings.TrimPrefix(arg, "搜索"))
	} else if arg != "" {
		page = atoi(arg)
	}
	img, err := renderServiceListQuery(gid, page, keyword)
	if err != nil {
		ctx.SendChain(message.Text("渲染失败: ", err))
		return
	}
	sendImageWithRetry(ctx, img)
}

// sendDisabledListByArg 处理「插件禁用列表」参数：页码或「启动 xxx」。
func sendDisabledListByArg(ctx *zero.Ctx, arg string) {
	gid := ctx.Event.GroupID
	if gid == 0 {
		gid = -ctx.Event.UserID
	}
	arg = strings.TrimSpace(arg)
	if strings.HasPrefix(arg, "启动") {
		if !zero.UserOrGrpAdmin(ctx) {
			ctx.SendChain(message.Text("只有管理员才能启动插件"))
			return
		}
		startPluginByArg(ctx, strings.TrimSpace(strings.TrimPrefix(arg, "启动")))
		return
	}
	if len(disabledPluginsIn(gid)) == 0 {
		ctx.SendChain(message.Text("当前没有已禁用的插件，全部功能都已启用。"))
		return
	}
	page := 1
	if arg != "" {
		page = atoi(arg)
	}
	img, err := renderDisabledListQuery(gid, page)
	if err != nil {
		ctx.SendChain(message.Text("渲染失败: ", err))
		return
	}
	sendImageWithRetry(ctx, img)
}

// startPluginByArg 按「插件禁用列表」中的编号或英文名，在当前群启用插件。
func startPluginByArg(ctx *zero.Ctx, arg string) {
	gid := ctx.Event.GroupID
	if gid == 0 {
		gid = -ctx.Event.UserID
	}
	arg = strings.TrimSpace(arg)
	if arg == "" {
		ctx.SendChain(message.Text("用法：启动插件 <编号或英文名>，编号见「插件禁用列表」"))
		return
	}
	list := disabledPluginsIn(gid)
	var target *zbpctrl.Control[*zero.Ctx]
	if n, err := strconv.Atoi(arg); err == nil && n > 0 && n <= len(list) {
		target = list[n-1]
	}
	if target == nil {
		for _, m := range list {
			if strings.EqualFold(m.Service, arg) {
				target = m
				break
			}
		}
	}
	if target == nil {
		for _, m := range getPlugins() {
			if m != nil && strings.EqualFold(m.Service, arg) && m.IsEnabledIn(gid) {
				ctx.SendChain(message.Text("插件 ", m.Service, " 已经启用，无需再次启动"))
				return
			}
		}
		ctx.SendChain(message.Text("没有找到已禁用的插件: ", arg, "\n发送「插件禁用列表」查看编号"))
		return
	}
	target.Enable(gid)
	if !target.IsEnabledIn(gid) {
		ctx.SendChain(message.Text("插件 ", target.Service, " 仍处于禁用状态（可能被全局禁用），请联系超管发送「/全局启用 ", target.Service, "」"))
		return
	}
	if target.Options.OnEnable != nil {
		target.Options.OnEnable(ctx)
		return
	}
	ctx.SendChain(message.Text("已启用插件: ", target.Service, "（已从禁用列表移除）"))
}

func init() {
	// ===== 命令注册 =====

	zero.OnCommandGroup([]string{"服务列表", "service_list"}, zero.OnlyToMe).SetBlock(true).FirstPriority().
		Handle(func(ctx *zero.Ctx) {
			arg := ""
			if raw := ctx.State["args"]; raw != nil {
				if s, ok := raw.(string); ok {
					arg = strings.TrimSpace(s)
				}
			}
			sendServiceListByArg(ctx, arg)
		})

	zero.OnRegex(`^服务列表\s*(\d*)\s*$`).SetBlock(true).FirstPriority().
		Handle(func(ctx *zero.Ctx) {
			arg := ""
			if m := ctx.State["regex_matched"].([]string); len(m) > 1 {
				arg = m[1]
			}
			sendServiceListByArg(ctx, arg)
		})

	// 全局搜索：服务列表 搜索 <关键词>（仅匹配已启用插件）
	zero.OnRegex(`^[/／]?\s*服务列表\s*搜索\s*(.+?)\s*$`).SetBlock(true).FirstPriority().
		Handle(func(ctx *zero.Ctx) {
			kw := ""
			if m := ctx.State["regex_matched"].([]string); len(m) > 1 {
				kw = m[1]
			}
			sendServiceListByArg(ctx, "搜索 "+kw)
		})

	// 已禁用插件列表：查看本群已禁用插件，支持页码与「插件禁用列表 启动 xxx」
	zero.OnCommandGroup([]string{"插件禁用列表", "禁用列表", "disabled_list"}, zero.OnlyToMe).SetBlock(true).FirstPriority().
		Handle(func(ctx *zero.Ctx) {
			arg := ""
			if raw := ctx.State["args"]; raw != nil {
				if s, ok := raw.(string); ok {
					arg = strings.TrimSpace(s)
				}
			}
			sendDisabledListByArg(ctx, arg)
		})

	zero.OnRegex(`^[/／]?\s*插件禁用列表\s*(\d*)\s*$`).SetBlock(true).FirstPriority().
		Handle(func(ctx *zero.Ctx) {
			arg := ""
			if m := ctx.State["regex_matched"].([]string); len(m) > 1 {
				arg = m[1]
			}
			sendDisabledListByArg(ctx, arg)
		})

	zero.OnRegex(`^[/／]?\s*插件禁用列表\s+启动\s*(.+?)\s*$`, zero.UserOrGrpAdmin).SetBlock(true).FirstPriority().
		Handle(func(ctx *zero.Ctx) {
			startPluginByArg(ctx, ctx.State["regex_matched"].([]string)[1])
		})

	// 启动插件：按「插件禁用列表」编号或英文名，在当前群启用
	zero.OnRegex(`^[/／]?\s*启动插件\s+(.+?)\s*$`, zero.UserOrGrpAdmin).SetBlock(true).FirstPriority().
		Handle(func(ctx *zero.Ctx) {
			startPluginByArg(ctx, ctx.State["regex_matched"].([]string)[1])
		})

	// 「/用法 <英文名>」命令在 usage.go 中注册（兼容 /用法、用法、
	// 全角空格、无空格与旧命令名 菜单用法/menuusage）

	zero.OnRegex(`^主题\s+(\S+)$`).SetBlock(true).FirstPriority().
		Handle(func(ctx *zero.Ctx) {
			name := strings.ToLower(ctx.State["regex_matched"].([]string)[1])
			if SetTheme(name) {
				ctx.SendChain(message.Text("主题已切换为: ", currentTheme.DisplayName))
			} else {
				var names []string
				for _, t := range themes {
					names = append(names, t.Name+"("+t.DisplayName+")")
				}
				ctx.SendChain(message.Text("没有这个主题。可用: ", strings.Join(names, ", ")))
			}
		})

	zero.OnFullMatchGroup([]string{"主题列表", "listtheme"}).SetBlock(true).FirstPriority().
		Handle(func(ctx *zero.Ctx) {
			var sb strings.Builder
			sb.WriteString("可用主题:\n")
			for i, t := range themes {
				marker := " "
				if t.Name == currentTheme.Name {
					marker = "★"
				}
				sb.WriteString(marker + " " + itoa(i+1) + ". " + t.Name + " - " + t.DisplayName + "\n")
			}
			sb.WriteString("\n用法: menu <编号> 切换  |  主题 <name> 切换")
			ctx.SendChain(message.Text(sb.String()))
		})

	zero.OnRegex(`^menu\s+(\d+)$`).SetBlock(true).FirstPriority().
		Handle(func(ctx *zero.Ctx) {
			n := atoi(ctx.State["regex_matched"].([]string)[1])
			if n < 1 || n > len(themes) {
				var sb strings.Builder
				sb.WriteString("主题编号无效。可用:\n")
				for i, t := range themes {
					sb.WriteString(itoa(i+1) + ". " + t.DisplayName)
					if t.Name == currentTheme.Name {
						sb.WriteString(" ★")
					}
					sb.WriteString("\n")
				}
				ctx.SendChain(message.Text(sb.String()))
				return
			}
			currentTheme = themes[n-1]
			ctx.SendChain(message.Text("🎨 UI 已切换为 [", itoa(n), "] ", currentTheme.DisplayName))
		})

	// ===== 用法卡样式切换：横屏 / 竖屏 =====
	zero.OnFullMatchGroup([]string{"切换用法横屏", "用法横屏"}).SetBlock(true).FirstPriority().
		Handle(func(ctx *zero.Ctx) {
			usageLandscape = true
			saveUsageLandscape()
			ctx.SendChain(message.Text("用法卡已切换为横屏样式，重启后保持"))
		})

	zero.OnFullMatchGroup([]string{"切换用法竖屏", "用法竖屏"}).SetBlock(true).FirstPriority().
		Handle(func(ctx *zero.Ctx) {
			usageLandscape = false
			saveUsageLandscape()
			ctx.SendChain(message.Text("用法卡已切换为竖屏样式，重启后保持"))
		})
}

// usageLandscape 用法卡样式：true 横屏（1600 宽双栏），false 竖屏（1080 宽单栏）。
// 指令「切换用法横屏 / 切换用法竖屏」切换并持久化，重启后自动恢复上次方向。
var usageLandscape = loadUsageLandscape()

// usageLandscapeFile 用法卡方向持久化文件（1 横屏 / 0 竖屏）。
const usageLandscapeFile = "data/servicemenu/usage_landscape"

// loadUsageLandscape 读取持久化的用法卡方向，文件缺失或异常时默认横屏。
func loadUsageLandscape() bool {
	b, err := os.ReadFile(usageLandscapeFile)
	if err != nil {
		return true
	}
	return strings.TrimSpace(string(b)) == "1"
}

// saveUsageLandscape 保存当前用法卡方向，供下次启动恢复。
func saveUsageLandscape() {
	if err := os.MkdirAll(filepath.Dir(usageLandscapeFile), 0755); err != nil {
		logrus.Warnf("[servicemenu] 保存用法卡方向失败: %v", err)
		return
	}
	v := "0"
	if usageLandscape {
		v = "1"
	}
	if err := os.WriteFile(usageLandscapeFile, []byte(v), 0644); err != nil {
		logrus.Warnf("[servicemenu] 保存用法卡方向失败: %v", err)
	}
}

// sendImageWithRetry 发送图片。NapCat/NTQQ 偶发 send_group_msg 超时
// （retcode 1200，NTEvent NodeIKernelMsgService/sendMsg Timeout）——图片
// 上传 QQ 媒体服务器卡住或实际已发出但回执丢失。等 2s 重试一次，仍失败
// 则提示用户（多为风控/网络问题）。
func sendImageWithRetry(ctx *zero.Ctx, img []byte) {
	if id := ctx.SendChain(message.ImageBytes(img)); id.ID() != 0 {
		return
	}
	time.Sleep(2 * time.Second)
	if id := ctx.SendChain(message.ImageBytes(img)); id.ID() == 0 {
		ctx.SendChain(message.Text("发送失败：QQ 端响应超时，可能被风控，请稍后再试"))
	}
}

func atoi(s string) int {
	n := 0
	for _, c := range s {
		if c >= '0' && c <= '9' {
			n = n*10 + int(c-'0')
		}
	}
	return n
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := false
	if n < 0 {
		neg = true
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// ================ 图片渲染（和自检图同款模式）================

const (
	cardPadding  = 70
	cardMarginY  = 20
	colGap       = 32
	itemH        = 120
	headerH      = 200
	footerH      = 60
	cardRadius   = 18
	itemsPerRow  = 2  // 双列
	perPageRows  = 12 // 每页最多 12 行（双列最多 24 个功能），组标题也占一行
	groupHeaderH = 52 // 分区标题行高
)

// toRGBA 把任意 image.Image 转成 *image.RGBA（imaging.Blur 返回 NRGBA，SubImage 需要 RGBA）
func toRGBA(src image.Image) *image.RGBA {
	if rgba, ok := src.(*image.RGBA); ok {
		return rgba
	}
	b := src.Bounds()
	dst := image.NewRGBA(b)
	draw.Draw(dst, b, src, b.Min, draw.Src)
	return dst
}

// blitOver 把 src 以 Over 方式原样贴到 c 的 (x, y)（尺寸相同，1:1 像素拷贝）。
// gg 的 DrawImage 不论是否需要缩放都会走 x/image/draw 的高质量重采样
// （Kernel.Transform），做 1:1 贴图时纯属浪费——实测占服务列表页近 30% CPU
// （玻璃卡与阴影每张卡两次，累计像素量与整图相当）。
func blitOver(c *gg.Context, src image.Image, x, y int) {
	dst, ok := c.Image().(*image.RGBA)
	if !ok {
		c.DrawImage(src, x, y)
		return
	}
	b := src.Bounds()
	draw.Draw(dst, image.Rect(x, y, x+b.Dx(), y+b.Dy()), src, b.Min, draw.Over)
}

// blitSrc 同 blitOver，但用 Src：目标区域会被完全覆盖（整图背景拷贝用，省去
// 逐像素混合）。
func blitSrc(c *gg.Context, src image.Image, x, y int) {
	dst, ok := c.Image().(*image.RGBA)
	if !ok {
		c.DrawImage(src, x, y)
		return
	}
	b := src.Bounds()
	draw.Draw(dst, image.Rect(x, y, x+b.Dx(), y+b.Dy()), src, b.Min, draw.Src)
}

// rowData 服务列表的一行：group 非空表示分区标题行，否则是双列插件行。
type rowData struct {
	group string
	items []*zbpctrl.Control[*zero.Ctx]
}

// pluginGroup 插件分类分组。
type pluginGroup struct {
	name  string
	items []*zbpctrl.Control[*zero.Ctx]
}

// serviceGroupRules 按插件名关键词归类，让服务列表按分区展示、便于扫读。
var serviceGroupRules = []struct {
	name string
	keys []string
}{
	{"AI 与绘图", []string{"draw", "aipaint", "aichat", "atri", "chatgpt", "vision", "image"}},
	{"群管理与审核", []string{"review", "recall", "admin", "manage", "menu", "join"}},
	{"音乐与娱乐", []string{"music", "splayer", "song", "radio", "game", "play"}},
	{"查询与工具", []string{"weather", "translate", "search", "tool", "query", "web", "bilibili"}},
	{"系统与状态", []string{"status", "stat", "system", "server", "info", "self"}},
}

// groupPlugins 把插件按 serviceGroupRules 分组，未命中的归入「其他功能」。
func groupPlugins(all []*zbpctrl.Control[*zero.Ctx]) []pluginGroup {
	groups := make([]pluginGroup, 0, len(serviceGroupRules)+1)
	for _, r := range serviceGroupRules {
		groups = append(groups, pluginGroup{name: r.name})
	}
	other := pluginGroup{name: "其他功能"}
	for _, m := range all {
		if m == nil {
			continue
		}
		n := strings.ToLower(m.Service)
		idx := -1
		for i, r := range serviceGroupRules {
			for _, k := range r.keys {
				if strings.Contains(n, k) {
					idx = i
					break
				}
			}
			if idx >= 0 {
				break
			}
		}
		if idx < 0 {
			other.items = append(other.items, m)
			continue
		}
		groups[idx].items = append(groups[idx].items, m)
	}
	out := make([]pluginGroup, 0, len(groups)+1)
	for _, g := range groups {
		if len(g.items) > 0 {
			out = append(out, g)
		}
	}
	if len(other.items) > 0 {
		out = append(out, other)
	}
	return out
}

// paginateServiceRows 按分组切行并分页：每组尽量整组落在同一页，单组过大才拆页。
func paginateServiceRows(all []*zbpctrl.Control[*zero.Ctx], perPage int) [][]rowData {
	var pagesData [][]rowData
	var cur []rowData
	flush := func() {
		if len(cur) > 0 {
			pagesData = append(pagesData, cur)
			cur = nil
		}
	}
	for _, g := range groupPlugins(all) {
		grp := []rowData{{group: g.name}}
		for i := 0; i < len(g.items); i += itemsPerRow {
			end := i + itemsPerRow
			if end > len(g.items) {
				end = len(g.items)
			}
			grp = append(grp, rowData{items: g.items[i:end]})
		}
		if len(cur) > 0 && len(cur)+len(grp) > perPage {
			flush()
		}
		cur = append(cur, grp...)
		for len(cur) > perPage {
			pagesData = append(pagesData, cur[:perPage])
			cur = cur[perPage:]
		}
	}
	flush()
	if len(pagesData) == 0 {
		pagesData = append(pagesData, nil)
	}
	return pagesData
}

// filterPlugins 按关键词过滤插件（匹配英文名与简介，不区分大小写）。
func filterPlugins(all []*zbpctrl.Control[*zero.Ctx], keyword string) []*zbpctrl.Control[*zero.Ctx] {
	kw := strings.ToLower(strings.TrimSpace(keyword))
	if kw == "" {
		return all
	}
	out := make([]*zbpctrl.Control[*zero.Ctx], 0, len(all))
	for _, m := range all {
		if m == nil {
			continue
		}
		if strings.Contains(strings.ToLower(m.Service), kw) || strings.Contains(strings.ToLower(m.Options.Brief), kw) {
			out = append(out, m)
		}
	}
	return out
}

// renderServiceListQuery 渲染服务列表；keyword 非空时只在已启用插件中搜索。
func renderServiceListQuery(gid int64, page int, keyword string) ([]byte, error) {
	return renderServiceList(gid, page, keyword, false)
}

// renderDisabledListQuery 渲染本群的已禁用插件列表（带启动编号）。
func renderDisabledListQuery(gid int64, page int) ([]byte, error) {
	return renderServiceList(gid, page, "", true)
}

// splitPluginsByEnabled 按当前群启用状态拆分插件，并保持优先级顺序。
func splitPluginsByEnabled(gid int64) (enabled, disabled []*zbpctrl.Control[*zero.Ctx]) {
	for _, m := range getPlugins() {
		if m == nil {
			continue
		}
		if m.IsEnabledIn(gid) {
			enabled = append(enabled, m)
		} else {
			disabled = append(disabled, m)
		}
	}
	return
}

// disabledPluginsIn 返回当前群已禁用的插件（保持优先级顺序，供编号启动复用）。
func disabledPluginsIn(gid int64) []*zbpctrl.Control[*zero.Ctx] {
	_, disabled := splitPluginsByEnabled(gid)
	return disabled
}

// paginateFlatRows 不分区的列表分页（已禁用列表用），每行最多 itemsPerRow 个。
func paginateFlatRows(all []*zbpctrl.Control[*zero.Ctx], perPage int) [][]rowData {
	var pagesData [][]rowData
	var cur []rowData
	for i := 0; i < len(all); i += itemsPerRow {
		end := i + itemsPerRow
		if end > len(all) {
			end = len(all)
		}
		cur = append(cur, rowData{items: all[i:end]})
		if len(cur) == perPage {
			pagesData = append(pagesData, cur)
			cur = nil
		}
	}
	if len(cur) > 0 {
		pagesData = append(pagesData, cur)
	}
	if len(pagesData) == 0 {
		pagesData = append(pagesData, nil)
	}
	return pagesData
}

// renderServiceList 服务列表与已禁用列表的公共渲染入口。
// disabledOnly 为 true 时展示本群已禁用插件（带编号，便于「启动插件 N」）。
func renderServiceList(gid int64, page int, keyword string, disabledOnly bool) ([]byte, error) {
	t := currentTheme
	enabledPlugins, disabledPlugins := splitPluginsByEnabled(gid)
	allPlugins := enabledPlugins
	if disabledOnly {
		allPlugins = disabledPlugins
		keyword = "" // 已禁用列表不支持搜索
	} else if strings.TrimSpace(keyword) != "" {
		allPlugins = filterPlugins(enabledPlugins, keyword) // 禁用插件不参与搜索
	}
	total := len(allPlugins)
	disabledCount := len(disabledPlugins)

	var pagesData [][]rowData
	if disabledOnly {
		pagesData = paginateFlatRows(allPlugins, perPageRows)
	} else {
		pagesData = paginateServiceRows(allPlugins, perPageRows)
	}
	pages := len(pagesData)
	if page < 1 {
		page = 1
	}
	if page > pages {
		page = pages
	}
	pageRows := pagesData[page-1]

	// 已禁用列表的编号跨页连续：先累计前面页的条目数
	itemNo := 1
	if disabledOnly {
		for _, rows := range pagesData[:page-1] {
			for _, r := range rows {
				itemNo += len(r.items)
			}
		}
	}

	canvasW := 1200
	bodyH := 0
	for _, r := range pageRows {
		if r.group != "" {
			bodyH += groupHeaderH
		} else {
			bodyH += itemH + cardMarginY
		}
	}
	if len(pageRows) == 0 && (strings.TrimSpace(keyword) != "" || disabledOnly) {
		bodyH = 140 // 搜索无结果 / 空禁用列表时留出提示空间
	}
	canvasH := cardPadding + headerH + cardMarginY + bodyH + footerH + cardPadding

	c := gg.NewContext(canvasW, canvasH)
	bg := buildBackground(canvasW, canvasH, t)
	blitSrc(c, bg, 0, 0)

	// 整图统一覆盖层（暗主题压暗、亮主题提亮）
	if t.OverlayAlpha > 0 {
		oc := t.OverlayColor
		c.SetRGBA255(int(oc.R), int(oc.G), int(oc.B), int(t.OverlayAlpha))
		c.DrawRectangle(0, 0, float64(canvasW), float64(canvasH))
		c.Fill()
	}
	// 背景统一再压暗 35%：白色卡片与背景拉开对比，文字更醒目
	c.SetRGBA255(0, 0, 0, 90)
	c.DrawRectangle(0, 0, float64(canvasW), float64(canvasH))
	c.Fill()

	// blurback 必须对"已画完 Overlay 的完整 canvas"做 blur
	// 这样卡片内外色调 100% 一致，毛玻璃才真实（和自检图 aifalse 同做法）
	blurback := toRGBA(gpuaccel.Blur(c.Image(), t.Blur))

	// 标题卡
	headerX, headerY := cardPadding, cardPadding
	headerW := canvasW - cardPadding*2
	drawNewCard(c, headerX, headerY, headerW, headerH, blurback, t)

	c.SetColor(t.TextMain)
	loadFont(c, "data/Font/GlowSansSC-Normal-ExtraBold.ttf", 48)
	c.DrawString("ZeroBot-Plugin-QQOfficial", float64(headerX+32), float64(headerY+60))

	const secFont = "data/Font/regular-bold.ttf"
	drawTextOutlined(c, "OneBot + ZeroBot + Golang", secFont, 20, float64(headerX+32), float64(headerY+92), t.TextSec)
	drawTextOutlined(c, banner.Version+" · FloatTech", secFont, 18, float64(headerX+32), float64(headerY+120), t.TextSec)

	kw := strings.TrimSpace(keyword)
	rightTitle := "服务列表"
	subRight := "Server List"
	if disabledOnly {
		rightTitle = "已禁用插件"
		subRight = "Disabled Plugins"
	} else if kw != "" {
		rightTitle = "搜索结果"
		subRight = "Search"
	}
	loadFont(c, "data/Font/GlowSansSC-Normal-ExtraBold.ttf", 40)
	fw, _ := c.MeasureString(rightTitle)
	drawTextOutlined(c, rightTitle, "data/Font/GlowSansSC-Normal-ExtraBold.ttf", 40, float64(canvasW-cardPadding-32)-fw, float64(headerY+60), t.TextMain)
	loadFont(c, secFont, 24)
	fw2, _ := c.MeasureString(subRight)
	drawTextOutlined(c, subRight, secFont, 24, float64(canvasW-cardPadding-32)-fw2, float64(headerY+96), t.TextSec)

	// 分隔线用矩形填充（gg 的 Stroke 会写入垃圾像素，已弃用）
	c.SetRGBA255(128, 128, 128, 60)
	c.DrawRectangle(float64(headerX+32), float64(headerY+headerH-41), float64(canvasW-cardPadding-32-(headerX+32)), 2)
	c.Fill()

	infoText := "共 " + itoa(total) + " 个可用功能 · 已禁用 " + itoa(disabledCount) + " 个 · 第 " + itoa(page) + "/" + itoa(pages) + " 页 · 主题 " + t.DisplayName
	if disabledOnly {
		infoText = "共 " + itoa(total) + " 个已禁用功能 · 第 " + itoa(page) + "/" + itoa(pages) + " 页 · 发送「启动插件 <编号或英文名>」启用"
	} else if kw != "" {
		infoText = "搜索「" + kw + "」：找到 " + itoa(total) + " 个可用功能 · 第 " + itoa(page) + "/" + itoa(pages) + " 页"
	}
	drawTextOutlined(c, infoText, secFont, 18, float64(headerX+32), float64(headerY+headerH-18), t.TextSec)

	// 插件卡片（当前页）：分区标题行 + 双列插件行
	cardW := (canvasW - cardPadding*2 - colGap*(itemsPerRow-1)) / itemsPerRow
	// 新插件红点：进程内只检测一次，新出现的插件自动打标
	badgeDetectOnce.Do(func() {
		names := make([]string, 0, len(allPlugins))
		for _, m := range allPlugins {
			if m != nil {
				names = append(names, m.Service)
			}
		}
		refreshBadges(names)
	})
	badges := badgedSet()

	y := float64(headerY + headerH + cardMarginY)
	for _, r := range pageRows {
		if r.group != "" {
			// 分区标题：左侧强调竖条 + 标题 + 右侧细分隔线
			c.SetRGBA255(128, 128, 128, 110)
			c.DrawRoundedRectangle(float64(cardPadding), y+14, 6, 24, 3)
			c.Fill()
			loadFont(c, secFont, 24)
			drawTextOutlined(c, r.group, secFont, 24, float64(cardPadding)+18, y+34, t.TextMain)
			tw, _ := c.MeasureString(r.group)
			c.SetRGBA255(128, 128, 128, 60)
			c.DrawRectangle(float64(cardPadding)+18+tw+14, y+24, float64(canvasW-cardPadding*2-18-28)-tw, 1)
			c.Fill()
			y += float64(groupHeaderH)
			continue
		}
		for i, m := range r.items {
			if m == nil {
				continue
			}
			x := float64(cardPadding) + float64(i)*float64(cardW+colGap)
			enabled := m.IsEnabledIn(gid)
			drawNewCard(c, int(x), int(y), cardW, itemH, blurback, t)
			no := 0
			if disabledOnly {
				no = itemNo
				itemNo++
			}
			drawPluginCardContent(c, int(x), int(y), cardW, itemH, m.Service, m.Options.Brief, enabled, badges[m.Service] && !disabledOnly, no, t)
		}
		y += float64(itemH + cardMarginY)
	}

	if total == 0 && (kw != "" || disabledOnly) {
		tip := "没有找到相关功能，换个关键词试试"
		if disabledOnly {
			tip = "当前没有已禁用的插件"
		} else if disabledCount > 0 {
			tip = "没有找到相关功能（已禁用插件不参与搜索）"
		}
		loadFont(c, secFont, 26)
		tw, _ := c.MeasureString(tip)
		drawTextOutlined(c, tip, secFont, 26, (float64(canvasW)-tw)/2, float64(headerY+headerH+cardMarginY)+90, t.TextMain)
	}

	// Footer：翻页 / 搜索提示
	footerY := float64(canvasH-cardPadding) + 10
	var hint string
	switch {
	case disabledOnly:
		hint = "已禁用插件 [" + itoa(page) + "/" + itoa(pages) + "]  |  启动插件 <编号或英文名>  |  服务列表 查看可用功能"
		if page < pages {
			hint = "已禁用插件 [" + itoa(page) + "/" + itoa(pages) + "]  |  下一页：插件禁用列表 " + itoa(page+1) + "  |  启动插件 <编号或英文名>"
		}
	case kw != "":
		hint = "搜索「" + kw + "」  |  服务列表 返回全部分类  |  已禁用插件不参与搜索"
	case page < pages:
		hint = "服务列表 [" + itoa(page) + "/" + itoa(pages) + "]  |  下一页：服务列表 " + itoa(page+1) + "  |  搜索：服务列表 搜索 <关键词>"
		if disabledCount > 0 {
			hint += "  |  已禁用 " + itoa(disabledCount) + " 个：插件禁用列表"
		}
	default:
		hint = "服务列表 [" + itoa(page) + "/" + itoa(pages) + "]  |  回首页：服务列表 1  |  搜索：服务列表 搜索 <关键词>"
		if disabledCount > 0 {
			hint += "  |  已禁用 " + itoa(disabledCount) + " 个：插件禁用列表"
		}
	}
	drawTextOutlined(c, hint, secFont, 18, float64(cardPadding), footerY, t.TextSec)

	return encodeJPEG(c.Image())
}

// ============ liquid-glass 核心算法移植（from huangj17/liquid-glass-react & shuding/liquid-glass）========

// smoothStep 平滑插值，对应 TS 版 smoothStep(a, b, t)
// 注意：必须用 clamp 实现（原 TS 版支持 a > b 的反向区间，
// 例如 smoothStep(1.5, -0.5, d) 表示 d<-0.5 时为 1、d>1.5 时为 0。
// 若用 "t<a return 0" 的分支写法，反向调用时蒙版会完全反转——
// 卡片内部全透明、只有四角漏出一点错位内容，产生颗粒磨损感）
func smoothStep(a, b, t float64) float64 {
	x := (t - a) / (b - a)
	if x < 0 {
		x = 0
	}
	if x > 1 {
		x = 1
	}
	return x * x * (3 - 2*x)
}

// clampF 浮点 clamp
func clampF(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// sampleBilinear 双线性插值采样（消除位移采样的颗粒感）
func sampleBilinear(bg *image.RGBA, rect image.Rectangle, sx, sy float64) color.RGBA {
	gx := sx + float64(rect.Min.X)
	gy := sy + float64(rect.Min.Y)
	x0 := int(math.Floor(gx))
	y0 := int(math.Floor(gy))
	tx := gx - float64(x0)
	ty := gy - float64(y0)

	x1, y1 := x0+1, y0+1
	W := bg.Bounds().Dx()
	H := bg.Bounds().Dy()
	clamp := func(v, hi int) int {
		if v < 0 {
			return 0
		}
		if v > hi {
			return hi
		}
		return v
	}
	x0 = clamp(x0, W-1)
	x1 = clamp(x1, W-1)
	y0 = clamp(y0, H-1)
	y1 = clamp(y1, H-1)

	c00 := bg.At(x0, y0).(color.RGBA)
	c10 := bg.At(x1, y0).(color.RGBA)
	c01 := bg.At(x0, y1).(color.RGBA)
	c11 := bg.At(x1, y1).(color.RGBA)

	lerp := func(a, b, tt float64) float64 { return a + (b-a)*tt }
	rr := lerp(lerp(float64(c00.R), float64(c10.R), tx), lerp(float64(c01.R), float64(c11.R), tx), ty)
	g := lerp(lerp(float64(c00.G), float64(c10.G), tx), lerp(float64(c01.G), float64(c11.G), tx), ty)
	bb := lerp(lerp(float64(c00.B), float64(c10.B), tx), lerp(float64(c01.B), float64(c11.B), tx), ty)
	return color.RGBA{R: uint8(rr + 0.5), G: uint8(g + 0.5), B: uint8(bb + 0.5), A: 255}
}

// renderLiquidGlass 按 iOS Liquid Glass 原理渲染卡片区域（from forum.cocos.org/t/topic/171941）：
//
//	凸透镜放大(核心) → 边缘折射 → RGB 色散 → 轮廓光 → 亮度/饱和 → 奶白洗白
func renderLiquidGlass(blurback *image.RGBA, x, y, w, h int, t theme) *image.RGBA {
	rect := image.Rect(x, y, x+w, y+h)
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	bw := float64(w)
	bh := float64(h)
	cx := bw / 2
	cy := bh / 2
	rad := float64(cardRadius)
	// 边缘折射带宽度：随卡片高度缩放（苹果液态玻璃的折射集中在外环 15%-30%）
	edgeW := clampF(bh*0.30, 14, 36)

	// 圆角矩形 SDF（内部为负、边缘为 0、外部为正）
	sdf := func(fx, fy float64) float64 {
		qx := math.Abs(fx-cx) - (bw/2 - rad)
		qy := math.Abs(fy-cy) - (bh/2 - rad)
		return math.Min(math.Max(qx, qy), 0) + math.Hypot(math.Max(qx, 0), math.Max(qy, 0)) - rad
	}

	for py := 0; py < h; py++ {
		for px := 0; px < w; px++ {
			fx := float64(px) + 0.5
			fy := float64(py) + 0.5
			dEdge := sdf(fx, fy)

			// 圆角矩形 alpha：以名义边缘为中心的 1.6px 对称渐隐（经典 SDF AA）。
			// 过窄（1px 偏外）会锯齿，过宽（3.5px）半透明边缘带压在阴影上呈暗环毛边
			alphaF := smoothStep(0.8, -0.8, dEdge)
			if alphaF <= 0 {
				out.Set(px, py, color.RGBA{0, 0, 0, 0})
				continue
			}

			// SDF 外法线（数值梯度）：折射方向垂直于最近边缘，随形状/尺寸自适应
			nx := sdf(fx+1, fy) - sdf(fx-1, fy)
			ny := sdf(fx, fy+1) - sdf(fx, fy-1)
			if nl := math.Hypot(nx, ny); nl > 1e-6 {
				nx /= nl
				ny /= nl
			} else {
				nx, ny = 0, 0
			}

			// === 1. 边缘折射：越靠近边缘越向外取样（外围背景被"压"进边缘环）
			// 最外 5px 收敛到 0：边界处与卡外背景无错位，避免重影拖痕接缝 ===
			mag := t.Refraction * smoothStep(-edgeW*1.5, -edgeW*0.2, dEdge) * smoothStep(2.0, -3.0, dEdge)

			// === 2. 凸透镜放大（核心）：采样区缩小 = 背景被放大 ===
			sx := (fx+nx*mag-cx)/t.Magnify + cx
			sy := (fy+ny*mag-cy)/t.Magnify + cy

			// === 3. RGB 色散：R 前移，B 后移 ===
			ab := t.Dispersion
			r := float64(sampleBilinear(blurback, rect, sx+nx*mag*ab, sy+ny*mag*ab).R)
			g := float64(sampleBilinear(blurback, rect, sx, sy).G)
			b := float64(sampleBilinear(blurback, rect, sx-nx*mag*ab, sy-ny*mag*ab).B)

			// === 4. 轮廓光：SDF 细边缘带（~5px），顶部最亮、侧边次之（环境光反射）===
			band := smoothStep(-7, -1.5, dEdge)
			wr := float64(t.RimAlpha) / 255.0
			spec := band * (0.35 + 0.65*clampF(-ny, 0, 1)) * wr
			r = r*(1-spec) + 255*spec
			g = g*(1-spec) + 255*spec
			b = b*(1-spec) + 255*spec

			// === 5. 底部内阴影（玻璃厚度）===
			bd := band * clampF(ny, 0, 1) * float64(t.BottomDark) / 255.0
			r *= 1 - bd
			g *= 1 - bd
			b *= 1 - bd

			// === 6. 亮度 + 饱和度 ===
			r *= t.Brightness
			g *= t.Brightness
			b *= t.Brightness
			gray := 0.2126*r + 0.7152*g + 0.0722*b
			r = gray + (r-gray)*t.Saturate
			g = gray + (g-gray)*t.Saturate
			b = gray + (b-gray)*t.Saturate

			// === 7. 奶白洗白（液态玻璃 milk 质感）===
			ta := float64(t.TintAlpha) / 255.0
			r = r*(1-ta) + float64(t.Tint.R)*ta
			g = g*(1-ta) + float64(t.Tint.G)*ta
			b = b*(1-ta) + float64(t.Tint.B)*ta

			// === 8. 顶部高光带（SDF 实现，替代 gg Clip+LinearGradient——
			// 该库的渐变填充在圆弧段会写入黑色垃圾像素）===
			hh := bh * 0.4
			if fy < hh {
				ttH := fy / hh
				ha := float64(t.TopLight)
				if ttH < 0.5 {
					ha += (ha/3 - ha) * (ttH * 2)
				} else {
					ha = ha / 3 * (1 - (ttH-0.5)*2)
				}
				inside := smoothStep(0, -2.5, dEdge) // 贴圆角轮廓，向内 2.5px 过渡
				a := ha / 255.0 * inside
				r = r*(1-a) + 255*a
				g = g*(1-a) + 255*a
				b = b*(1-a) + 255*a
			}

			// === 9. 边缘细描边（SDF 带，替代 gg Stroke——该库的矢量描边
			// 在圆弧段会忽略样式写入黑色垃圾像素，即角部黑刺的元凶）===
			sa := float64(t.StrokeAlpha) / 255.0 *
				smoothStep(-1.8, -1.1, dEdge) * smoothStep(0.5, -0.3, dEdge)
			if sa > 0 {
				r = r*(1-sa) + 255*sa
				g = g*(1-sa) + 255*sa
				b = b*(1-sa) + 255*sa
			}

			// 输出必须预乘 alpha（image.RGBA 是预乘格式，否则边缘渐隐像素会被二次相乘变暗）
			aF := 255 * alphaF
			out.Set(px, py, color.RGBA{
				R: uint8(clampF(r*alphaF, 0, 255) + 0.5),
				G: uint8(clampF(g*alphaF, 0, 255) + 0.5),
				B: uint8(clampF(b*alphaF, 0, 255) + 0.5),
				A: uint8(aF + 0.5),
			})
		}
	}
	return out
}

// shadowCache 阴影图缓存（按尺寸），避免每张卡片重复模糊
var (
	shadowCacheMu sync.Mutex
	shadowCache   = map[image.Point]*image.RGBA{}
)

// shadowPad 阴影图四边留白宽度（px）。绘制阴影时按此边距反向偏移贴回卡片位置。
const shadowPad = 28

// getBlurredShadow 生成圆角矩形高斯模糊阴影图（四边各留 shadowPad 边距）
// 阴影矩形相对卡片左右内缩 3px、整体只向下偏移：避免模糊 halo 贴着卡片
// 左右/圆角形成深色环带（浅色背景上呈黑刺/磨损感）
func getBlurredShadow(w, h, radius int) *image.RGBA {
	const pad = shadowPad
	key := image.Point{w, h}
	shadowCacheMu.Lock()
	cached, ok := shadowCache[key]
	shadowCacheMu.Unlock()
	if ok {
		return cached
	}

	sc := gg.NewContext(w+pad*2, h+pad*2)
	sc.SetColor(color.RGBA{R: 15, G: 15, B: 35, A: 50})
	sc.DrawRoundedRectangle(float64(pad)+3, float64(pad), float64(w)-6, float64(h), float64(radius))
	sc.Fill()
	blurred := toRGBA(gpuaccel.Blur(sc.Image(), 12))

	shadowCacheMu.Lock()
	shadowCache[key] = blurred
	shadowCacheMu.Unlock()
	return blurred
}

// drawNewCard 液态玻璃卡片（iOS Liquid Glass）
// 分层（从下到上）：
//  1. 高斯模糊阴影（干净无角部残影）
//  2. 液态玻璃底（凸透镜放大 + 边缘折射 + 色散 + 轮廓光 + 顶部高光 + 细描边 + 奶白洗白）
//
// 注意：不要用 gg 的 Stroke/Clip+Gradient 画描边和高光——FloatTech/gg 的矢量
// 描边与渐变填充在圆角弧段会忽略样式写入黑色垃圾像素（角部黑刺/黑弧的元凶），
// 两者均已改为 renderLiquidGlass 内部的 SDF 距离场实现。
func drawNewCard(c *gg.Context, x, y, w, h int, blurback *image.RGBA, t theme) {
	// === 1. 高斯模糊阴影（内缩+下移落影，无左右 halo）===
	shadow := getBlurredShadow(w, h, cardRadius)
	blitOver(c, shadow, x-shadowPad, y-shadowPad+8)

	// === 2. 液态玻璃底（含高光带与描边）===
	glass := renderLiquidGlass(blurback, x, y, w, h, t)
	blitOver(c, glass, x, y)
}

// fontDataCache 缓存字体文件内容。gg.LoadFontFace 每次调用都要 os.ReadFile
// 整个字体文件（GlowSansSC 约 11MB，单次 5-8ms），而列表页每张卡都要按不同
// 字号装载字体，单页累计占 10% 以上耗时。改为只读一次文件，之后用
// ParseFontFace 从内存字节装载——两者 fontHeight 都取 points*72/96，排版一致。
var (
	fontDataMu sync.Mutex
	fontData   = map[string][]byte{}
)

func fontBytes(path string) []byte {
	fontDataMu.Lock()
	b, ok := fontData[path]
	fontDataMu.Unlock()
	if ok {
		return b
	}
	b, err := os.ReadFile(path)
	if err != nil {
		logrus.Warn("[servicemenu] 读取字体失败:", path, err)
		return nil
	}
	fontDataMu.Lock()
	fontData[path] = b
	fontDataMu.Unlock()
	return b
}

// loadFont 加载字体到上下文，失败时告警（字体随插件打包，加载失败会退回默认
// 字体导致排版错乱，打印日志便于排查部署环境的资源缺失）。
func loadFont(c *gg.Context, path string, size float64) {
	b := fontBytes(path)
	if b == nil {
		return
	}
	if err := c.ParseFontFace(b, size); err != nil {
		logrus.Warnf("[servicemenu] 加载字体失败 %s: %v", path, err)
	}
}

// ellipsizeByWidth 按像素宽度截断文本（rune 安全），超宽以 "..." 结尾。
// 旧的按字节 len(brief)>24 截断有两个问题：中文每字 3 字节导致约 8 个汉字就
// 被省略（远没占满卡片可用宽度），且 brief[:23] 可能切断 UTF-8 多字节字符
// 产生乱码。现改为实测渲染宽度，二分找最长前缀。
func ellipsizeByWidth(c *gg.Context, text, fontPath string, size, maxW float64) string {
	loadFont(c, fontPath, size)
	if tw, _ := c.MeasureString(text); tw <= maxW {
		return text
	}
	const ell = "..."
	runes := []rune(text)
	lo, hi := 0, len(runes)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if w, _ := c.MeasureString(string(runes[:mid]) + ell); w <= maxW {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return string(runes[:lo]) + ell
}

// wrapByWidth 按像素宽度把文本折成最多 maxLines 行（rune 安全，二分找断点）。
// ASCII 单词尽量不从中间断开；末行仍放不下的部分以省略号结尾。
func wrapByWidth(c *gg.Context, text, fontPath string, size, maxW float64, maxLines int) []string {
	loadFont(c, fontPath, size)
	if tw, _ := c.MeasureString(text); tw <= maxW {
		return []string{text}
	}
	runes := []rune(text)
	isWordByte := func(r rune) bool {
		return r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r == '_' || r == '-'
	}
	lines := make([]string, 0, maxLines)
	start := 0
	for start < len(runes) && len(lines) < maxLines {
		rest := runes[start:]
		if maxLines-len(lines) == 1 { // 末行仍放不下：省略号截断
			lines = append(lines, ellipsizeByWidth(c, string(rest), fontPath, size, maxW))
			return lines
		}
		lo, hi := 0, len(rest)
		for lo < hi { // 二分找本行能容纳的最长前缀
			mid := (lo + hi + 1) / 2
			if w, _ := c.MeasureString(string(rest[:mid])); w <= maxW {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		if lo == 0 {
			lo = 1 // 单个 rune 都超宽也要推进，防死循环
		}
		// 命中 ASCII 单词中间时回退到词首，避免 "AnimeTrac/e" 式断行
		if lo < len(rest) && isWordByte(rest[lo-1]) && isWordByte(rest[lo]) {
			ws := lo - 1
			for ws > 0 && isWordByte(rest[ws-1]) {
				ws--
			}
			if ws > 0 {
				lo = ws
			}
		}
		lines = append(lines, strings.TrimRight(string(rest[:lo]), " "))
		start += lo
		for start < len(runes) && runes[start] == ' ' { // 剥掉折行后的行首空格
			start++
		}
	}
	return lines
}

// textMask 预光栅化的文字覆盖度掩码（非预乘，0-255 表示覆盖率）。
type textMask struct {
	pix    []byte // 覆盖率，行距 = w
	w, h   int
	xOff   int // 掩码左边缘相对文字基线起点的水平偏移
	ascent int // 掩码顶边到基线的距离
}

// 掩码两侧各留的空白（防止字形轻微超出实测宽度被裁掉）
const textMaskPad = 2

// textMaskCache 掩码缓存：渲染同一页时同一串文字会被反复绘制（描边 17 次），
// 且重复发送同一命令时全部命中，避免重复光栅化。
var (
	textMaskMu    sync.Mutex
	textMaskCache = map[string]*textMask{}
	textMaskLRU   []string
)

const textMaskCacheMax = 1024

// glyphMask 把一串文字光栅化成覆盖度掩码。
//
// 之所以要自己做：gg 的 drawString 对**每个字形**都调用一次
// draw.BiLinear.Transform 做高质量重采样（哪怕 1:1 也照样重采样），而
// drawTextOutlined 为了模拟描边要对同一串文字画 17 遍，单页占 ~20% CPU。
// 这里只光栅化一次，之后靠查表 Over 混合按偏移贴 17 次。
func glyphMask(text, fontPath string, size float64) *textMask {
	key := fontPath + "|" + fmt.Sprintf("%.2f", size) + "|" + text
	textMaskMu.Lock()
	if m, ok := textMaskCache[key]; ok {
		textMaskMu.Unlock()
		return m
	}
	textMaskMu.Unlock()

	b := fontBytes(fontPath)
	if b == nil {
		return nil
	}
	face, err := gg.ParseFontFace(b, size)
	if err != nil {
		logrus.Warnf("[servicemenu] 解析字体失败 %s: %v", fontPath, err)
		return nil
	}
	fm := face.Metrics()
	ascent := int(math.Ceil(float64(fm.Ascent)/64)) + 1
	descent := int(math.Ceil(float64(fm.Descent)/64)) + 1

	// 先用最小画布量出文本宽度（MeasureString 只依赖 fontFace）
	mc := gg.NewContext(1, 1)
	if err := mc.ParseFontFace(b, size); err != nil {
		return nil
	}
	tw, _ := mc.MeasureString(text)
	if tw <= 0 {
		return nil
	}
	mw := int(math.Ceil(tw)) + textMaskPad*2
	mh := ascent + descent

	sc := gg.NewContext(mw, mh)
	if err := sc.ParseFontFace(b, size); err != nil {
		return nil
	}
	sc.SetRGBA255(255, 255, 255, 255)
	sc.DrawString(text, float64(textMaskPad), float64(ascent))
	src := sc.Image().(*image.RGBA)

	m := &textMask{
		pix:    make([]byte, mw*mh),
		w:      mw,
		h:      mh,
		xOff:   -textMaskPad,
		ascent: ascent,
	}
	for y := 0; y < mh; y++ {
		row := src.Pix[y*src.Stride : y*src.Stride+mw*4]
		d := m.pix[y*mw : y*mw+mw]
		for x := 0; x < mw; x++ {
			d[x] = row[x*4+3] // 白色不透明绘制 → alpha 通道即覆盖率
		}
	}

	textMaskMu.Lock()
	if len(textMaskLRU) >= textMaskCacheMax {
		delete(textMaskCache, textMaskLRU[0])
		textMaskLRU = textMaskLRU[1:]
	}
	if _, ok := textMaskCache[key]; !ok {
		textMaskCache[key] = m
		textMaskLRU = append(textMaskLRU, key)
	}
	textMaskMu.Unlock()
	return m
}

// blendTable 按覆盖率下标预计算的 Over 混合系数（源色预乘 + 目标保留系数）
type blendTable struct {
	r, g, b, a, inv [256]uint8
}

func newBlendTable(col color.RGBA) *blendTable {
	t := &blendTable{}
	ca := uint32(col.A)
	for i := 0; i < 256; i++ {
		sa := uint32(i) * ca / 255
		t.a[i] = uint8(sa)
		t.r[i] = uint8(uint32(col.R) * sa / 255)
		t.g[i] = uint8(uint32(col.G) * sa / 255)
		t.b[i] = uint8(uint32(col.B) * sa / 255)
		t.inv[i] = uint8(255 - sa)
	}
	return t
}

// blend 把掩码以 (x, y) 为左上角、用给定颜色 Over 混合到 dst（预乘 RGBA）。
func (t *blendTable) blend(dst *image.RGBA, m *textMask, x, y int) {
	W, H := dst.Rect.Dx(), dst.Rect.Dy()
	for my := 0; my < m.h; my++ {
		dy := y + my
		if dy < 0 || dy >= H {
			continue
		}
		drow := dst.Pix[dy*dst.Stride : dy*dst.Stride+W*4]
		mrow := m.pix[my*m.w : my*m.w+m.w]
		x0, x1 := 0, m.w
		if x < 0 {
			x0 = -x
		}
		if x+m.w > W {
			x1 = W - x
		}
		for mx := x0; mx < x1; mx++ {
			idx := mrow[mx]
			if idx == 0 {
				continue
			}
			d := drow[(x+mx)*4 : (x+mx)*4+4]
			iv := uint32(t.inv[idx])
			d[0] = t.r[idx] + uint8((uint32(d[0])*iv+127)/255)
			d[1] = t.g[idx] + uint8((uint32(d[1])*iv+127)/255)
			d[2] = t.b[idx] + uint8((uint32(d[2])*iv+127)/255)
			d[3] = t.a[idx] + uint8((uint32(d[3])*iv+127)/255)
		}
	}
}

// 描边偏移：先 1px 实描边（8 向），再 2px 淡晕（8 向）。
// 原实现用 1.8/1.3 的小数偏移，对应的就是"轴向 2px、对角 1px"的环，
// 取整后环形状不变，且省掉每次偏移的重新光栅化。
var (
	outlineRing1 = [8][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}, {-1, -1}, {1, -1}, {-1, 1}, {1, 1}}
	outlineRing2 = [8][2]int{{-2, 0}, {2, 0}, {0, -2}, {0, 2}, {-1, -1}, {1, -1}, {-1, 1}, {1, 1}}
)

// drawTextOutlined 带黑色描边绘制文字。FloatTech/gg 的 Stroke 在曲线
// 字形上会写入垃圾像素（圆角黑弧同源 bug），因此用多向偏移暗色底绘
// 模拟描边再绘主体：1px 实描边 + 2px 淡晕两层，保证白字在奶白玻璃上远看清晰。
func drawTextOutlined(c *gg.Context, text, fontPath string, size float64, x, y float64, fill color.RGBA) {
	m := glyphMask(text, fontPath, size)
	dst, ok := c.Image().(*image.RGBA)
	if m == nil || !ok {
		// 字体缺失等异常情况回退到 gg 原生绘制
		loadFont(c, fontPath, size)
		c.SetColor(fill)
		c.DrawString(text, x, y)
		return
	}
	bx := int(math.Round(x)) + m.xOff
	by := int(math.Round(y)) - m.ascent

	t1 := newBlendTable(color.RGBA{R: 25, G: 28, B: 40, A: 170})
	for _, d := range outlineRing1 {
		t1.blend(dst, m, bx+d[0], by+d[1])
	}
	t2 := newBlendTable(color.RGBA{R: 25, G: 28, B: 40, A: 70})
	for _, d := range outlineRing2 {
		t2.blend(dst, m, bx+d[0], by+d[1])
	}
	newBlendTable(fill).blend(dst, m, bx, by)
}

// ===== 插件图标（纯矢量绘制，无外部图片依赖）=====

// iconSize 图标圆角方形边长
const iconSize = 38.0

// iconPainters 特定插件的矢量图标（白色字形，圆心在 cx,cy）。
// 注意：FloatTech/gg 的 Stroke 在圆角/曲线段会写入垃圾像素（见 drawNewCard 注释），
// 因此字形只能用直线段（MoveTo/LineTo）与填充（圆/三角），不能用圆角矩形描边。
var iconPainters = map[string]func(c *gg.Context, cx, cy float64){
	"hyperv":  drawMonitorIcon,
	"splayer": drawNoteIcon,
}

// iconPalette 图标底色盘（柔和 iOS 系统色），按插件名哈希取色保证每次渲染稳定
var iconPalette = [8][3]uint8{
	{90, 141, 239},  // 蓝
	{155, 109, 243}, // 紫
	{47, 184, 166},  // 青
	{242, 153, 74},  // 橙
	{236, 100, 110}, // 粉红
	{86, 204, 242},  // 天蓝
	{110, 193, 109}, // 绿
	{241, 169, 62},  // 琥珀
}

// iconColor 按插件名哈希从色盘取底色
func iconColor(name string) color.RGBA {
	h := 0
	for _, r := range name {
		h = h*31 + int(r)
	}
	if h < 0 {
		h = -h
	}
	c := iconPalette[h%len(iconPalette)]
	return color.RGBA{R: c[0], G: c[1], B: c[2], A: 255}
}

// drawPluginIcon 在 (x,y) 处绘制插件图标：圆角方形底 + 白色字形。
// 无专属图标的插件用名称首字母头像（通讯录风格）。
func drawPluginIcon(c *gg.Context, x, y float64, name string) {
	c.SetColor(iconColor(name))
	c.DrawRoundedRectangle(x, y, iconSize, iconSize, 11)
	c.Fill()

	cx, cy := x+iconSize/2, y+iconSize/2
	if fn, ok := iconPainters[strings.ToLower(name)]; ok {
		fn(c, cx, cy)
		return
	}
	// 首字母头像
	label := strings.ToUpper(string([]rune(name)[0]))
	loadFont(c, "data/Font/GlowSansSC-Normal-ExtraBold.ttf", 20)
	tw, _ := c.MeasureString(label)
	c.SetColor(color.RGBA{R: 255, G: 255, B: 255, A: 255})
	c.DrawString(label, cx-tw/2, cy+7)
}

// drawMonitorIcon 显示器图标（hyperv）：矩形屏幕 + 支架 + 底座，纯直线段
func drawMonitorIcon(c *gg.Context, cx, cy float64) {
	c.SetStrokeStyle(gg.NewSolidPattern(color.RGBA{R: 255, G: 255, B: 255, A: 255}))
	c.SetLineWidth(2.4)
	c.SetLineCap(gg.LineCapRound)
	// 屏幕（矩形四边，不用圆角矩形描边——gg 曲线描边有垃圾像素 bug）
	c.MoveTo(cx-10, cy-9)
	c.LineTo(cx+10, cy-9)
	c.LineTo(cx+10, cy+4)
	c.LineTo(cx-10, cy+4)
	c.LineTo(cx-10, cy-9)
	c.Stroke()
	// 支架 + 底座
	c.MoveTo(cx, cy+4)
	c.LineTo(cx, cy+9)
	c.Stroke()
	c.MoveTo(cx-6, cy+9)
	c.LineTo(cx+6, cy+9)
	c.Stroke()
}

// drawNoteIcon 音符图标（splayer）：填充符头 + 符干 + 符尾，直线段 + 填充
func drawNoteIcon(c *gg.Context, cx, cy float64) {
	c.SetColor(color.RGBA{R: 255, G: 255, B: 255, A: 255})
	// 符头
	c.DrawCircle(cx-4, cy+6, 4)
	c.Fill()
	// 符干 + 符尾
	c.SetStrokeStyle(gg.NewSolidPattern(color.RGBA{R: 255, G: 255, B: 255, A: 255}))
	c.SetLineWidth(2.4)
	c.SetLineCap(gg.LineCapRound)
	c.MoveTo(cx-0.8, cy+6)
	c.LineTo(cx-0.8, cy-9)
	c.LineTo(cx+6, cy-5)
	c.Stroke()
}

// drawBadgeDot 新插件红点（类手机 app 角标）：白色外环 + iOS 红圆点。
// 固定画在卡片右上角 (cx,cy)，纯 Fill 无 Stroke（规避 gg 描边 bug）。
// 注意：填充色必须不透明——gg 对 α<255 的 SolidPattern 做 α 反缩放时
// R=255 会溢出回绕成垃圾色（实测 255,59,48,250 → 1,64,53）；
// 尺寸相对卡片固定，任意分辨率下渲染一致。
func drawBadgeDot(c *gg.Context, cx, cy float64) {
	c.SetColor(color.RGBA{R: 255, G: 255, B: 255, A: 255})
	c.DrawCircle(cx, cy, 13)
	c.Fill()
	c.SetColor(color.RGBA{R: 255, G: 59, B: 48, A: 255})
	c.DrawCircle(cx, cy, 10.5)
	c.Fill()
}

func drawPluginCardContent(c *gg.Context, x, y, w, h int, name, brief string, enabled, hasBadge bool, no int, t theme) {
	// 状态色条
	if enabled {
		c.SetRGBA255(136, 178, 0, 255)
	} else {
		c.SetRGBA255(204, 51, 51, 255)
	}
	c.DrawRoundedRectangle(float64(x)+7, float64(y+24), float64(6), float64(h-48), 3)
	c.Fill()

	const (
		nameFont     = "data/Font/GlowSansSC-Normal-ExtraBold.ttf"
		briefFont    = "data/Font/regular-bold.ttf"
		nameBaseline = 48 // 名字上移，给两行简介让位
		nameSize     = 34.0
		briefSize    = 17.0
		briefLine1   = 80  // 两行简介首行基线
		briefLine2   = 104 // 次行基线（卡高 120，底部留 ~16px）
		briefSingle  = 92  // 单行简介时垂直居中于简介区
		textLeft     = 76  // 图标 22 + 38 + 间隙 16
	)

	// 插件图标（垂直居中于卡片左区）
	drawPluginIcon(c, float64(x)+22, float64(y)+float64(h)/2-iconSize/2, name)

	// 文本可用宽度：图标区右侧 + 状态徽章区（圆徽 28 + 边距 16 + 间隙 10）
	availW := float64(w) - textLeft - 54

	// 插件名（黑色描边，远看清晰；超宽按像素省略）
	nameText := ellipsizeByWidth(c, name, nameFont, nameSize, availW)
	drawTextOutlined(c, nameText, nameFont, nameSize, float64(x)+textLeft, float64(y+nameBaseline), t.TextMain)

	// Brief：最多两行按像素宽度折行，只有折满两行仍放不下才在末行省略
	briefLines := wrapByWidth(c, brief, briefFont, briefSize, availW, 2)
	if len(briefLines) == 1 {
		drawTextOutlined(c, briefLines[0], briefFont, briefSize, float64(x)+textLeft, float64(y+briefSingle), t.TextSec)
	} else {
		drawTextOutlined(c, briefLines[0], briefFont, briefSize, float64(x)+textLeft, float64(y+briefLine1), t.TextSec)
		drawTextOutlined(c, briefLines[1], briefFont, briefSize, float64(x)+textLeft, float64(y+briefLine2), t.TextSec)
	}

	// 状态徽章：右侧圆点 + 矢量勾/叉（✓/✗ 在 GlowSansSC 无字形，DrawString
	// 永远渲染不出来，改用直线段绘制图标，必然渲染且远看清晰）
	const iconD = 28.0
	cx := float64(x+w) - 16 - iconD/2
	cy := float64(y) + float64(h)/2
	if enabled {
		c.SetRGBA255(104, 166, 0, 240)
	} else {
		c.SetRGBA255(204, 51, 51, 240)
	}
	c.DrawCircle(cx, cy, iconD/2)
	c.Fill()

	r := iconD / 2
	c.SetStrokeStyle(gg.NewSolidPattern(color.RGBA{R: 255, G: 255, B: 255, A: 255}))
	c.SetLineWidth(3)
	c.SetLineCap(gg.LineCapRound)
	if no > 0 {
		// 已禁用列表编号：白色数字画在红色圆徽内，对应「启动插件 N」
		fs := 16.0
		if no >= 10 {
			fs = 13.0
		}
		loadFont(c, "data/Font/regular-bold.ttf", fs)
		c.SetRGBA255(255, 255, 255, 255)
		c.DrawStringAnchored(itoa(no), cx, cy, 0.5, 0.5)
	} else if enabled {
		// 勾：短臂下探到中低点，再长臂扬到右上
		c.MoveTo(cx-0.42*r, cy+0.05*r)
		c.LineTo(cx-0.10*r, cy+0.38*r)
		c.LineTo(cx+0.45*r, cy-0.30*r)
		c.Stroke()
	} else {
		// 叉：两条对角直线
		c.MoveTo(cx-0.30*r, cy-0.30*r)
		c.LineTo(cx+0.30*r, cy+0.30*r)
		c.MoveTo(cx+0.30*r, cy-0.30*r)
		c.LineTo(cx-0.30*r, cy+0.30*r)
		c.Stroke()
	}

	// 新插件红点：卡片右上角（外环压过卡片边缘，呈 app 角标悬浮感）
	if hasBadge {
		drawBadgeDot(c, float64(x+w)-10, float64(y)+10)
	}
}

// fillVerticalGradient 纵向线性渐变填充（(0,0)→(0,h)，两色）。
// gg 的 LinearGradient 是逐像素走 raster 图案画笔 + ColorAt 接口调用，
// 1200×2900 需要 20ms 以上；而纵向渐变每行颜色相同，按同一取色公式算出
// 行色后整行 copy 即可（快一个数量级，结果逐像素一致）。
func fillVerticalGradient(c *gg.Context, from, to [3]uint8, w, h int) {
	dst, ok := c.Image().(*image.RGBA)
	if !ok || w <= 0 || h <= 0 {
		return
	}
	row := make([]byte, w*4)
	for y := 0; y < h; y++ {
		// gg 的 getColor：t = (y - y0) / (y1 - y0) = y / h
		t := float64(y) / float64(h)
		r := gradLerp8(from[0], to[0], t)
		g := gradLerp8(from[1], to[1], t)
		b := gradLerp8(from[2], to[2], t)
		for i := 0; i < w*4; i += 4 {
			row[i], row[i+1], row[i+2], row[i+3] = r, g, b, 255
		}
		copy(dst.Pix[y*dst.Stride:y*dst.Stride+w*4], row)
	}
}

// gradLerp8 复刻 gg 渐变取色的整数运算（16 位分量插值后右移 8 位）。
func gradLerp8(a, b uint8, t float64) uint8 {
	return uint8(int32(float64(a)*257*(1-t)+float64(b)*257*t) >> 8)
}

// buildBackground 构建主题渐变 + 随机本地图（cover 模式）
func buildBackground(w, h int, t theme) *image.RGBA {
	bg := gg.NewContext(w, h)
	fillVerticalGradient(bg, t.BackgroundFrom, t.BackgroundTo, w, h)

	randomImgFiles := listBgFiles()
	if len(randomImgFiles) > 0 {
		if final := bgCover(randomImgFiles[rand.Intn(len(randomImgFiles))], w, h); final != nil {
			blitOver(bg, final, 0, 0)
		}
	}

	return bg.Image().(*image.RGBA)
}

func renderUsageCard(m *zbpctrl.Control[*zero.Ctx]) ([]byte, error) {
	const (
		padX      = 44.0  // 左右留白
		titleSize = 64.0  // 插件名大字
		textSize  = 30.0  // 正文条目
		lineH     = 46.0  // 条目行高
		secRowH   = 54.0  // 分区标题行高
		secGap    = 18.0  // 分区间距
		topH      = 236.0 // 标题区高度（正文起始 y）
		bottomPad = 44.0
		fontEB    = "data/Font/GlowSansSC-Normal-ExtraBold.ttf"
		fontReg   = "data/Font/regular-bold.ttf"
	)

	// 横竖屏布局参数：
	// 横屏 1600 宽双栏（正文单栏过高时按半高切分保持横屏长方形），
	// 竖屏 1080 宽单栏（手机比例，高度下限更大）
	var cardW, colGap, singleMaxH, minH float64
	artFitW := 640 // 右侧立绘适配宽
	if usageLandscape {
		cardW, colGap, singleMaxH, minH = 1600, 40, 440, 654
	} else {
		cardW, colGap, singleMaxH, minH = 1080, 40, 1<<30, 1500
		artFitW = 620
	}

	// 原始正文单元：优先详细用法四分区，未收录回退 Brief + Help
	type rawCell struct {
		header bool
		text   string
	}
	var raws []rawCell
	if sections, ok := usageDetails[strings.ToLower(m.Service)]; ok {
		for _, s := range sections {
			raws = append(raws, rawCell{header: true, text: s.Title})
			for _, ln := range strings.Split(s.Body, "\n") {
				raws = append(raws, rawCell{text: ln})
			}
		}
	} else {
		help := m.Options.Help
		if help == "" {
			help = "该插件无帮助文档。"
		}
		for _, ln := range strings.Split(help, "\n") {
			raws = append(raws, rawCell{text: ln})
		}
	}

	// 按指定宽度折行成渲染单元（像素测量，rune 安全）
	type bodyCell struct {
		header bool
		title  string
		lines  []string
	}
	mc := gg.NewContext(10, 10)
	colW := (cardW - padX*2 - colGap) / 2 // 双栏栏宽（正文全宽，可直接盖住立绘）
	singleW := cardW - padX*2             // 单栏正文宽
	wrap := func(width float64) (cells []bodyCell) {
		for _, r := range raws {
			if r.header {
				cells = append(cells, bodyCell{header: true, title: r.text})
			} else {
				// 双栏栏宽较窄，行数上限放宽到 8 避免正文被截断
				cells = append(cells, bodyCell{lines: wrapByWidth(mc, r.text, fontReg, textSize, width, 8)})
			}
		}
		return
	}
	cellH := func(cells []bodyCell) float64 {
		h := 0.0
		for i, c := range cells {
			if c.header {
				h += secRowH
				if i > 0 {
					h += secGap
				}
			} else {
				h += float64(len(c.lines)) * lineH
			}
		}
		return h
	}

	// 单栏正文过高则分双栏（贪心按半高切分），避免卡高逼近卡宽呈正方形
	cells := wrap(singleW)
	cols := [][]bodyCell{cells}
	if cellH(cells) > singleMaxH {
		two := wrap(colW)
		total := cellH(two)
		acc := 0.0
		split := len(two) - 1
		for i, c := range two {
			if c.header {
				acc += secRowH
				if i > 0 {
					acc += secGap
				}
			} else {
				acc += float64(len(c.lines)) * lineH
			}
			if acc >= total/2 {
				split = i
				break
			}
		}
		if split < 1 {
			split = 1
		}
		cols = [][]bodyCell{two[:split], two[split:]}
	}

	colH := 0.0
	for _, col := range cols {
		if h := cellH(col); h > colH {
			colH = h
		}
	}
	cardH := int(topH + colH + bottomPad)
	if cardH < int(minH) { // 高度下限：横屏 654（参考图比例）/ 竖屏 1500（手机比例）
		cardH = int(minH)
	}

	c := gg.NewContext(int(cardW), cardH)

	// === 第 1 层：背景（henpin 横向图 + 白色 overlay；无图回退纯白底）===
	drawUsageBg(c, int(cardW), cardH)

	// === 第 2 层：人物立绘（右侧、贴底、带投影分离背景）===
	drawUsageArt(c, int(cardW), cardH, artFitW)

	// === 第 3 层：全部文字压在立绘之上，正文不必避让、观感不挤 ===

	// 左上标题块：插件名大字 + 绿色下划线简介 ===
	black := color.RGBA{R: 20, G: 21, B: 24, A: 255}
	c.SetColor(black)
	loadFont(c, fontEB, titleSize)
	c.DrawString(m.Service, padX, 108)
	if m.Options.Brief != "" {
		loadFont(c, fontEB, 30)
		c.SetRGBA255(104, 166, 0, 255)
		c.DrawString(m.Options.Brief, padX, 154)
		if tw, _ := c.MeasureString(m.Options.Brief); tw > 0 {
			c.DrawRectangle(padX, 164, tw, 6)
			c.Fill()
		}
	}

	// === 右上角标识：FloatTech / 项目全名（32 号保证竖屏卡不压到简介） ===
	loadFont(c, fontEB, 32)
	c.SetColor(black)
	for i, ln := range [...]string{"FloatTech", "ZeroBot-Plugin-QQOfficial"} {
		if tw, _ := c.MeasureString(ln); tw > 0 {
			c.DrawString(ln, cardW-padX-tw, float64(70+46*i))
		}
	}

	// === 正文（单栏或双栏；条目首行加 "- " 前缀与参考图一致，折行续行顶格）===
	for ci, col := range cols {
		x := padX
		if ci > 0 {
			x = padX + colW + colGap
		}
		y := topH
		for i, cell := range col {
			if cell.header {
				if i > 0 {
					y += secGap
				}
				loadFont(c, fontEB, 34)
				c.SetColor(black)
				c.DrawString(cell.title, x, y)
				y += secRowH
			} else {
				loadFont(c, fontReg, textSize)
				c.SetColor(black)
				for li, ln := range cell.lines {
					if li == 0 && !strings.HasPrefix(ln, "-") { // Help 自带条目前缀时避免 "- -"
						c.DrawString("- "+ln, x, y)
					} else {
						c.DrawString(ln, x, y)
					}
					y += lineH
				}
			}
		}
	}

	return encodeJPEG(c.Image())
}

// drawUsageBg 用法卡背景：横屏取 data/aifalse/henpin 横向图，竖屏取自检图
// 目录 data/aifalse 的竖向图（无匹配定向时回退该目录任意图），imaging.Fill
// 铺满整卡，再叠白色高透 overlay 保证黑色正文可读；目录为空或无文件时
// 回退纯白底（参考图原始风格）。
func drawUsageBg(c *gg.Context, w, h int) {
	dir, portrait := "data/aifalse/henpin", false
	if !usageLandscape {
		dir, portrait = bgDataDir, true
	}
	if bg := loadUsageBg(dir, portrait); bg != nil {
		blitOver(c, imaging.Fill(bg, w, h, imaging.Center, imaging.Lanczos), 0, 0)
		c.SetRGBA255(255, 255, 255, 216)
	} else {
		c.SetRGBA255(255, 255, 255, 255)
	}
	c.DrawRectangle(0, 0, float64(w), float64(h))
	c.Fill()
}

// loadUsageBg 扫描目录随机返回一张图：优先匹配定向（portrait=true 要竖图，
// false 要横图），先用 DecodeConfig 只读文件头筛选（开销小），再经 bgThumb
// 取磁盘缩略图（原图可达 4997×8006，全量解码要 1s+，缩略图几十 ms）；
// 无匹配定向图时回退目录内任意可解码图，目录不存在或为空返回 nil
func loadUsageBg(dir string, portrait bool) image.Image {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var matched []string
	all := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		p := dir + "/" + e.Name()
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		cfg, _, err := image.DecodeConfig(f)
		f.Close()
		if err != nil {
			continue
		}
		all = append(all, p)
		if (portrait && cfg.Height > cfg.Width) || (!portrait && cfg.Width >= cfg.Height) {
			matched = append(matched, p)
		}
	}
	pool := matched
	if len(pool) == 0 {
		pool = all
	}
	for len(pool) > 0 { // 随机选一张，解码失败顺延剩余
		i := rand.Intn(len(pool))
		if img := bgThumb(pool[i]); img != nil {
			return img
		}
		pool = append(pool[:i], pool[i+1:]...)
	}
	return nil
}

// usageArtCache 立绘成品缓存：kanban.png 是静态资源，但 Fit/Blur 结果随
// (fitW, cardH) 变化；同一尺寸重复渲染（重发命令、同一页多卡）直接命中。
type usageArtPair struct {
	art, sil *image.NRGBA
}

var (
	usageArtMu    sync.Mutex
	usageArtCache = map[[2]int]usageArtPair{}
)

const usageArtCacheMax = 6

// drawUsageArt 用法卡右侧人物立绘（data/control/kanban.png，透明底）：
// 先裁掉画布两侧大量透明区，再按 fitW×卡高盒适配（保持比例），右下对齐；
// 带投影剪影与背景分离。资源缺失或解码失败时跳过（优雅降级）。
func drawUsageArt(c *gg.Context, cardW, cardH, fitW int) {
	key := [2]int{fitW, cardH}
	usageArtMu.Lock()
	pair, ok := usageArtCache[key]
	usageArtMu.Unlock()
	if !ok {
		f, err := os.Open("data/control/kanban.png")
		if err != nil {
			return
		}
		art0, _, err := image.Decode(f)
		f.Close()
		if err != nil {
			logrus.Warn("[servicemenu] 解码人物立绘失败:", err)
			return
		}
		// 1440x1440 方形画布两侧透明区约占 1/3，裁剪后再适配避免立绘偏小
		if b := art0.Bounds(); b.Dx() > 1150 {
			art0 = imaging.CropAnchor(art0, 1150, b.Dy(), imaging.Center)
		}
		art := imaging.Fit(art0, fitW, cardH-8, imaging.Lanczos)
		// 投影剪影：立绘 alpha 形状填暗色后模糊，微偏移画在本体之下
		sil := image.NewNRGBA(art.Bounds())
		draw.DrawMask(sil, art.Bounds(),
			image.NewUniform(color.RGBA{R: 12, G: 14, B: 24, A: 120}),
			image.Point{}, art, image.Point{}, draw.Src)
		sil = imaging.Blur(sil, 9)
		pair = usageArtPair{art: art, sil: sil}

		usageArtMu.Lock()
		if len(usageArtCache) >= usageArtCacheMax {
			for k := range usageArtCache { // map 遍历无序，任取一个淘汰即可
				delete(usageArtCache, k)
				break
			}
		}
		usageArtCache[key] = pair
		usageArtMu.Unlock()
	}
	w, h := pair.art.Bounds().Dx(), pair.art.Bounds().Dy()
	dst, ok := c.Image().(*image.RGBA)
	if !ok {
		return
	}
	x0, y0 := cardW-w-14, cardH-h-10
	draw.Draw(dst, image.Rect(x0+5, y0+7, x0+5+w, y0+7+h), pair.sil, image.Point{}, draw.Over)
	draw.Draw(dst, image.Rect(x0, y0, x0+w, y0+h), pair.art, image.Point{}, draw.Over)
}

// jpegQuality 发送图 JPEG 质量：92 以上肉眼几乎无损（文字边缘依旧锐利），
// 体积仅为 BestSpeed PNG 的 1/5~1/10——base64 后经 websocket 传给 OneBot
// 再由它上传 QQ 服务器，传输耗时与体积成正比，压缩体积是端到端延迟大头。
const jpegQuality = 92

func encodeJPEG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: jpegQuality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
