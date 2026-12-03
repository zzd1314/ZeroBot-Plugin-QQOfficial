// Package memepack 表情包收藏：按分类把表情包保存到本地文件夹并编号，
// 支持「添加XX表情包」直接附图或引用消息添加，「查看XX表情包」编号汇总成图。
// 编号为唯一数字标识，预留后续删除、排序等操作。
package memepack

import (
	"errors"
	"fmt"
	"image"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	_ "image/gif"  // 注册解码器
	_ "image/jpeg" // 注册解码器
	_ "image/png"  // 注册解码器

	"github.com/FloatTech/floatbox/web"
	"github.com/FloatTech/gg/factory"
	ctrl "github.com/FloatTech/zbpctrl"
	"github.com/FloatTech/zbputils/control"
	"github.com/FloatTech/zbputils/ctxext"
	zero "github.com/wdvxdr1123/ZeroBot"
	"github.com/wdvxdr1123/ZeroBot/message"
)

const (
	maxCategoryRunes = 16       // 分类名长度上限（符文数）
	maxImagesPerCat  = 500      // 单分类表情包数量上限
	maxBytesPerImage = 10 << 20 // 单张图片大小上限（10MB）
	maxAddPerCmd     = 5        // 单次命令最多添加张数
)

// 匹配串含 CQ 码：引用回复时 [CQ:reply] 前缀、附图时 [CQ:image] 后缀，
// 因此前缀可选、后缀不锚定。
var (
	reAdd = regexp.MustCompile(`^(?:\[CQ:reply,id=-?\d+\])?添加(.{1,16}?)表情包`)
	// 查看可带可选编号：带编号时直接发送对应原图，不带则发送编号汇总图
	reView = regexp.MustCompile(`^(?:\[CQ:reply,id=-?\d+\])?查看(.{1,16}?)表情包\s*(\d{1,4})?`)
)

var (
	addMu      sync.Mutex // 串行化编号分配，避免并发写同号
	dataFolder string
)

var engine = control.AutoRegister(&ctrl.Options[*zero.Ctx]{
	DisableOnDefault: false,
	Brief:            "表情包收藏",
	Help: "- 添加XX表情包：随命令附带图片，或引用一条含图片的消息，收藏到本地 XX 分类\n" +
		"- 查看XX表情包：把该分类所有表情包编号后以小图汇总成一张图\n" +
		"- 查看XX表情包 编号：直接发送对应编号表情包的原图\n" +
		"- 命名XX表情包 编号 名字：给第 编号 张起自定义名称（保存到本地，重复命名会覆盖）\n" +
		"- 取消命名XX表情包 编号：移除第 编号 张的自定义名称\n" +
		"- 表情包列表：查看已收藏的全部分类（文件夹名+张数）\n" +
		"- 表情包列表XX [名称|时间|大小] [N页] [搜关键词]：仅列出已命名的表情包（缩略图+名称），排序/翻页/搜索可组合",
	PrivateDataFolder: "memepack",
})

func init() {
	dataFolder = engine.DataFolder()
}

// memeItem 单个表情包条目，Num 即唯一数字标识
type memeItem struct {
	Num  int
	Path string
	Size int64     // 字节数
	Mod  time.Time // 添加时间（文件写入时间）
}

// sanitizeCategory 清洗分类名：去掉文件系统非法字符与空白，非法或超长返回空串
func sanitizeCategory(raw string) string {
	cat := strings.TrimSpace(raw)
	cat = strings.Map(func(r rune) rune {
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|', '[', ']', '\n', '\r', '\t':
			return -1
		}
		return r
	}, cat)
	cat = strings.TrimSpace(cat)
	if cat == "" || utf8.RuneCountInString(cat) > maxCategoryRunes {
		return ""
	}
	return cat
}

func catDir(cat string) string {
	return filepath.Join(dataFolder, cat)
}

// listMemes 列出分类下全部表情包，按编号升序
func listMemes(cat string) ([]memeItem, error) {
	entries, err := os.ReadDir(catDir(cat))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	items := make([]memeItem, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		switch ext {
		case ".jpg", ".jpeg", ".png", ".gif":
		default:
			continue
		}
		n, err := strconv.Atoi(strings.TrimSuffix(e.Name(), ext))
		if err != nil || n <= 0 {
			continue
		}
		item := memeItem{Num: n, Path: filepath.Join(catDir(cat), e.Name())}
		if info, ierr := e.Info(); ierr == nil {
			item.Size = info.Size()
			item.Mod = info.ModTime()
		}
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Num < items[j].Num })
	return items, nil
}

// saveMeme 把图片字节保存到分类，自动分配下一个编号（编号只增不减，删除不回收）
func saveMeme(cat string, data []byte) (num int, err error) {
	if len(data) == 0 {
		return 0, errors.New("图片内容为空")
	}
	if len(data) > maxBytesPerImage {
		return 0, errors.New("图片超过 10MB 限制")
	}
	var ext string
	switch http.DetectContentType(data) {
	case "image/png":
		ext = ".png"
	case "image/jpeg":
		ext = ".jpg"
	case "image/gif":
		ext = ".gif"
	default:
		return 0, errors.New("仅支持 jpg/png/gif 图片")
	}
	addMu.Lock()
	defer addMu.Unlock()
	items, err := listMemes(cat)
	if err != nil {
		return 0, err
	}
	if len(items) >= maxImagesPerCat {
		return 0, fmt.Errorf("该分类已达 %d 张上限", maxImagesPerCat)
	}
	num = 1
	if len(items) > 0 {
		num = items[len(items)-1].Num + 1
	}
	if err = os.MkdirAll(catDir(cat), 0755); err != nil {
		return 0, err
	}
	return num, os.WriteFile(filepath.Join(catDir(cat), fmt.Sprintf("%03d%s", num, ext)), data, 0644)
}

// collectImageURLs 取图片直链：优先命令消息自带图片，否则取引用消息里的图片
func collectImageURLs(ctx *zero.Ctx) []string {
	var urls []string
	for _, seg := range ctx.Event.Message {
		if seg.Type == "image" && seg.Data["url"] != "" {
			urls = append(urls, seg.Data["url"])
		}
	}
	if len(urls) > 0 {
		return urls
	}
	for _, seg := range ctx.Event.Message {
		if seg.Type != "reply" {
			continue
		}
		id, err := strconv.ParseInt(seg.Data["id"], 10, 64)
		if err != nil || id <= 0 {
			continue
		}
		src := ctx.GetMessage(id)
		if src.Elements == nil {
			continue
		}
		for _, s := range src.Elements {
			if s.Type == "image" && s.Data["url"] != "" {
				urls = append(urls, s.Data["url"])
			}
		}
	}
	return urls
}

func init() { // 命令注册
	engine.OnRegex(reAdd.String()).SetBlock(true).Limit(ctxext.LimitByUser).Handle(func(ctx *zero.Ctx) {
		cat := sanitizeCategory(ctx.State["regex_matched"].([]string)[1])
		if cat == "" {
			ctx.SendChain(message.Text("分类名不合法：请使用 1~16 位文字或数字，且不包含特殊符号"))
			return
		}
		urls := collectImageURLs(ctx)
		if len(urls) == 0 {
			ctx.SendChain(message.Text("没有找到图片：请随「添加", cat, "表情包」一起发送图片，或引用一条含图片的消息"))
			return
		}
		first, saved, total := 0, 0, 0
		for _, u := range urls {
			if saved >= maxAddPerCmd {
				break
			}
			data, err := web.GetData(u)
			if err != nil {
				ctx.SendChain(message.Text("下载图片失败: ", err))
				continue
			}
			num, err := saveMeme(cat, data)
			if err != nil {
				ctx.SendChain(message.Text("保存失败: ", err))
				continue
			}
			if first == 0 {
				first = num
			}
			saved++
		}
		items, _ := listMemes(cat)
		total = len(items)
		switch {
		case saved == 0:
			// 下载/保存全程失败时前面已逐条报错
		case saved == 1:
			ctx.SendChain(message.Text("已收藏到「", cat, "」第 ", first, " 张，当前共 ", total, " 张\n发送「查看", cat, "表情包」查看全部"))
		default:
			ctx.SendChain(message.Text("已收藏到「", cat, "」第 ", first, "~", first+saved-1, " 张（本次 ", saved, " 张），当前共 ", total, " 张\n发送「查看", cat, "表情包」查看全部"))
		}
	})

	engine.OnRegex(reView.String()).SetBlock(true).Limit(ctxext.LimitByUser).Handle(func(ctx *zero.Ctx) {
		m := ctx.State["regex_matched"].([]string)
		cat := sanitizeCategory(m[1])
		if cat == "" {
			ctx.SendChain(message.Text("分类名不合法：请使用 1~16 位文字或数字，且不包含特殊符号"))
			return
		}
		num := 0
		if m[2] != "" {
			num, _ = strconv.Atoi(m[2])
		}
		items, err := listMemes(cat)
		if err != nil {
			ctx.SendChain(message.Text("ERROR: ", err))
			return
		}
		if len(items) == 0 {
			ctx.SendChain(message.Text("「", cat, "」还没有表情包，发送「添加", cat, "表情包」并附带图片开始收藏"))
			return
		}
		// 带编号：直接发送对应原图（base64 内联，协议端跨机也能发送；原字节直传，动图不丢帧）
		if num > 0 {
			path := ""
			for _, it := range items {
				if it.Num == num {
					path = it.Path
					break
				}
			}
			if path == "" {
				ctx.SendChain(message.Text("「", cat, "」没有第 ", num, " 张表情包，发送「查看", cat, "表情包」确认编号"))
				return
			}
			data, rerr := os.ReadFile(path)
			if rerr != nil {
				ctx.SendChain(message.Text("读取原图失败: ", rerr))
				return
			}
			if id := ctx.SendChain(message.ImageBytes(data)); id.ID() == 0 {
				ctx.SendChain(message.Text("ERROR: 可能被风控了"))
			}
			return
		}
		img, err := renderMemeGrid(cat, items)
		if err != nil {
			ctx.SendChain(message.Text("渲染失败: ", err))
			return
		}
		sendimg, err := factory.ToBytes(img)
		if err != nil {
			ctx.SendChain(message.Text("ERROR: ", err))
			return
		}
		if id := ctx.SendChain(message.ImageBytes(sendimg)); id.ID() == 0 {
			ctx.SendChain(message.Text("ERROR: 可能被风控了"))
		}
	})
}

// renderMemeGrid 见 render.go
func renderMemeGrid(cat string, items []memeItem) (image.Image, error) {
	return renderGrid(cat, items)
}
