// Package wordcloud 群聊词云图
//
// 默认关闭：注册时 DisableOnDefault=true，各群需由群管理员或超级用户发送
// 「开启词云」显式激活，服务列表中的状态色条随框架启用状态自动显示。
//
// 渲染管线：拉取群历史消息 → jieba 分词 → 停用词过滤 → 词频统计 →
// 螺旋布局 + gg 绘制；背景 bokeh 高斯模糊走 gpuaccel（OpenCL/NVIDIA），
// 无 N 卡环境自动回退 CPU，页脚标注实际渲染来源与耗时。
//
// 资源控制：单实例并发闸（同时只生成一张）、按内容签名缓存 24h、
// 历史消息条数上限 10000、群级速率限制。
package wordcloud

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/FloatTech/ZeroBot-Plugin/gpuaccel"
	"github.com/FloatTech/floatbox/file"
	ctrl "github.com/FloatTech/zbpctrl"
	"github.com/FloatTech/zbputils/control"
	"github.com/FloatTech/zbputils/ctxext"
	"github.com/fumiama/jieba"
	"github.com/sirupsen/logrus"
	"github.com/tidwall/gjson"
	zero "github.com/wdvxdr1123/ZeroBot"
	"github.com/wdvxdr1123/ZeroBot/message"
)

// maxTopWords 词云最多绘制的词数
const maxTopWords = 60

var (
	engine = control.AutoRegister(&ctrl.Options[*zero.Ctx]{
		DisableOnDefault:  true,
		Brief:             "词云图",
		Help:              "- 开启词云 | 关闭词云 (管理员)\n- 词云 [条数] [配色1-4]\n注:默认统计最近1000条群消息，上限10000；相同内容24小时内直接返回缓存",
		PrivateDataFolder: "wordcloud",
	})

	// re 只统计纯中文词（与聊天热词插件同规则）
	re = regexp.MustCompile(`^[一-龥]+$`)

	// genSem 单实例并发闸：同时只允许一张词云在生成，防止重复请求打满 CPU
	genSem = make(chan struct{}, 1)

	cachePath = engine.DataFolder() + "cache/"

	segOnce sync.Once
	seg     *jieba.Segmenter
	segErr  error
)

// stopwords 停用词表（内嵌，无需联网拉取），按空格/换行切分后二分查找过滤
var stopwords = buildStopwords()

func buildStopwords() []string {
	ws := strings.Fields(stopwordText)
	sort.Strings(ws)
	return ws
}

func init() {
	go func() {
		if err := os.MkdirAll(cachePath, 0755); err != nil {
			logrus.Warn("[wordcloud] 创建缓存目录失败:", err)
			return
		}
		// 清理 2 天前的缓存图
		files, err := os.ReadDir(cachePath)
		if err != nil {
			return
		}
		deadline := time.Now().AddDate(0, 0, -2).Unix()
		for _, f := range files {
			if fi, e := f.Info(); e == nil && fi.ModTime().Unix() < deadline {
				_ = os.Remove(cachePath + f.Name())
			}
		}
	}()

	// 门控命令注册在全局 matcher 上（不经 engine），因为插件被禁用时
	// engine 的 handler 收不到任何消息，无法自举开启。
	// 命令名避开框架「启用/禁用」前缀（其需 @bot 且按英文名匹配服务）。
	zero.OnCommandGroup([]string{"开启词云", "词云开启"}, zero.OnlyGroup, zero.UserOrGrpAdmin).SetBlock(true).
		Handle(func(ctx *zero.Ctx) {
			toggleWordCloud(ctx, true)
		})
	zero.OnCommandGroup([]string{"关闭词云", "词云关闭"}, zero.OnlyGroup, zero.UserOrGrpAdmin).SetBlock(true).
		Handle(func(ctx *zero.Ctx) {
			toggleWordCloud(ctx, false)
		})

	// 生成命令：engine 注册，受框架启用状态过滤（默认关闭 → 静默不响应）
	engine.OnRegex(`^词云\s?(\d*)\s?([1-4]?)$`, zero.OnlyGroup).Limit(ctxext.LimitByGroup).SetBlock(true).
		Handle(func(ctx *zero.Ctx) {
			generate(ctx)
		})
}

// toggleWordCloud 开关本群词云功能（仅群管理员/超级用户可调用）
func toggleWordCloud(ctx *zero.Ctx, enable bool) {
	m, ok := control.Lookup("wordcloud")
	if !ok {
		ctx.SendChain(message.Text("ERROR: 未找到词云服务"))
		return
	}
	gid := ctx.Event.GroupID
	if enable {
		if m.IsEnabledIn(gid) {
			ctx.SendChain(message.Text("词云功能已处于开启状态"))
			return
		}
		m.Enable(gid)
		ctx.SendChain(message.Text("词云功能已开启，发送「词云 [条数] [配色1-4]」生成群聊词云图"))
	} else {
		if !m.IsEnabledIn(gid) {
			ctx.SendChain(message.Text("词云功能已处于关闭状态"))
			return
		}
		m.Disable(gid)
		ctx.SendChain(message.Text("词云功能已关闭"))
	}
}

// generate 生成并发送词云图
func generate(ctx *zero.Ctx) {
	// 并发闸：忙时快速拒绝，避免排队请求堆积
	select {
	case genSem <- struct{}{}:
		defer func() { <-genSem }()
	default:
		ctx.SendChain(message.Text("已有词云正在生成，请稍后再试"))
		return
	}

	gid := ctx.Event.GroupID
	m := ctx.State["manager"].(*ctrl.Control[*zero.Ctx])
	matched := ctx.State["regex_matched"].([]string)

	// 配色：命令参数 > 本群保存值 > 默认
	paletteID := int(m.GetData(gid))
	if paletteID < 1 || paletteID > len(palettes) {
		paletteID = 1
	}
	if matched[2] != "" {
		if n, e := strconv.Atoi(matched[2]); e == nil && n >= 1 && n <= len(palettes) {
			paletteID = n
			if err := m.SetData(gid, int64(n)); err != nil {
				logrus.Warn("[wordcloud] 保存本群配色失败:", err)
			}
		}
	}

	// 统计条数
	p, _ := strconv.ParseInt(matched[1], 10, 64)
	if p <= 0 {
		p = 1000
	}
	if p > 10000 {
		p = 10000
	}

	segs, err := getSegmenter()
	if err != nil {
		ctx.SendChain(message.Text("ERROR: 分词词典加载失败: ", err))
		return
	}

	group := ctx.GetGroupInfo(gid, false)
	if group.MemberCount == 0 {
		ctx.SendChain(message.Text(zero.BotConfig.NickName[0], "未加入本群，无法获取聊天记录"))
		return
	}

	h := ctx.GetGroupMessageHistory(gid, 0, p, false)
	freq := make(map[string]int, 256)
	h.Get("messages").ForEach(func(_, msgObj gjson.Result) bool {
		tex := strings.TrimSpace(message.ParseMessageFromString(msgObj.Get("raw_message").Str).ExtractPlainText())
		if tex != "" {
			for _, word := range segs.Cut(tex, true) {
				word = strings.TrimSpace(word)
				if re.MatchString(word) {
					i := sort.SearchStrings(stopwords, word)
					if i >= len(stopwords) || stopwords[i] != word {
						freq[word]++
					}
				}
			}
		}
		return true
	})

	// 词频阈值：消息量大时只保留出现 ≥2 次的词，抑制刷屏噪声
	minCount := 1
	if len(freq) > 200 {
		minCount = 2
	}
	list := make([]freqPair, 0, 64)
	for w, c := range freq {
		if c >= minCount {
			list = append(list, freqPair{Word: w, Count: c})
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Count != list[j].Count {
			return list[i].Count > list[j].Count
		}
		return list[i].Word < list[j].Word
	})
	if len(list) > maxTopWords {
		list = list[:maxTopWords]
	}
	if len(list) == 0 {
		ctx.SendChain(message.Text("ERROR: 历史消息为空或无法获得历史消息"))
		return
	}

	// 内容签名缓存：同群同条数同词频 → 直接复用已渲染的图
	sig := md5.Sum([]byte(fmt.Sprintf("wordcloud|%d|%d|%v", gid, p, list)))
	cacheFile := cachePath + hex.EncodeToString(sig[:]) + ".jpg"
	if data, err := os.ReadFile(cacheFile); err == nil {
		ctx.SendChain(message.ImageBytes(data))
		return
	}

	data, gpuUsed, elapsed, err := renderWordCloud(list, group.Name, int(p), paletteID, time.Now().UnixNano(), gpuaccel.Blur)
	if err != nil {
		ctx.SendChain(message.Text("ERROR: 词云渲染失败: ", err))
		return
	}
	if err := os.WriteFile(cacheFile, data, 0644); err != nil {
		logrus.Warn("[wordcloud] 写缓存失败:", err)
	}
	logrus.Infof("[wordcloud] 群%d 词云: %d词/%d条消息, 渲染%dms, %s", gid, len(list), p, elapsed.Milliseconds(), gpuLabel(gpuUsed))
	ctx.SendChain(message.ImageBytes(data))
}

// getSegmenter 懒加载 jieba 词典（约 20MB 内存），仅在首次生成时装载
func getSegmenter() (*jieba.Segmenter, error) {
	segOnce.Do(func() {
		dat, err := file.GetLazyData("data/Chat/dict.txt", control.Md5File, true)
		if err != nil {
			segErr = err
			return
		}
		seg, segErr = jieba.LoadDictionary(bytes.NewReader(dat))
	})
	return seg, segErr
}

type freqPair struct {
	Word  string
	Count int
}

// stopwordText 常用中文停用词 + 高频语气/标点词
const stopwordText = `的 了 是 在 我 有 和 就 不 人 都 一 一个 上 也 很 到 说 要 去 你 会 着 没有 看 好 自己 这 那 这个 那个 这些 那些 这样 那样 之 与 及 或 而 其 这么 那么 因为 所以 但是 可是 如果 虽然 然后 不过 而且 并且 或者 还是 就是 只是 只有 关于 按照 通过 根据 除了 何况 以至 以致 以便 以免 以及 甚至 让 叫 使 把 被 给 对 跟 向 往 从 自 于 由 用 以 按 为 为了 因 因此 由于 至于 怎么 怎样 怎么样 什么 为什么 哪 哪个 哪些 哪里 谁 ` +
	`啊 吧 呢 吗 嗯 哦 噢 喔 唉 哎 呀 嘛 啦 咯 呗 哈哈 哈哈哈 哈哈哈哈哈 嘿嘿 嘻嘻 嘿 呵呵 唔 哇 哇塞 哦哦 嗯嗯 好的 好 好了 行 好吧 行吧 喂 请 问 请问 谢谢 不客气 没事 差不多 可能 也许 大概 应该 一下 一些 一点 一会儿 时候 时间 现在 昨天 今天 明天 上午 下午 晚上 白天 地 得 着 过 起来 下去 出来 进来 过去 过来 上去 下来 不是 没什么 别 其他 另外 另外`
