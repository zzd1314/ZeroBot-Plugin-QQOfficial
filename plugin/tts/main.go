// Package tts GPT-SoVITS 语音合成插件。
//
// 通过 HTTP 驱动 GPT-SoVITS 推理 WebUI（gradio，默认 http://127.0.0.1:9872）
// 的 /upload 与 /call/get_tts_wav 接口完成中文文本转语音，以语音消息回复。
// 参考音频/参考文本决定音色与语调，默认使用纳西妲中文音色。
//
// 资源控制：单实例并发闸 + 群级冷却 + 文本长度上限 + 内容签名缓存（7 天）。
// 配置持久化于 PrivateDataFolder（data/tts/），支持命名配置方案（预设）。
package tts

import (
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	ctrl "github.com/FloatTech/zbpctrl"
	"github.com/FloatTech/zbputils/control"
	"github.com/FloatTech/zbputils/ctxext"
	"github.com/sirupsen/logrus"
	zero "github.com/wdvxdr1123/ZeroBot"
	"github.com/wdvxdr1123/ZeroBot/message"
)

var (
	engine = control.AutoRegister(&ctrl.Options[*zero.Ctx]{
		DisableOnDefault: false,
		Brief:            "TTS语音合成",
		Help: "- tts <文本> / 语音合成 <文本>: 合成并发送语音\n" +
			"- tts设置: 查看参数; tts设置 <键> <值>: 修改(管理员)\n" +
			"  键: 服务器 自动匹配 参考音频目录 参考音频 参考文本 语种 参考语种 切分 语速 停顿 top_k top_p 温度 采样步数 无参考文本 冻结参数 超分 上限\n" +
			"- tts语种 [文本]: 语种检测与参考音频匹配验证\n" +
			"- tts方案保存|加载|删除 <名>(管理员); tts方案列表\n" +
			"- tts重置(管理员); tts状态; tts帮助\n" +
			"注: 需 GPT-SoVITS 推理WebUI 运行于服务器地址(默认 http://127.0.0.1:9872); 自动匹配按文本语种切换参考音频(默认开); 相同文本+参数直接复用缓存",
		PrivateDataFolder: "tts",
	})

	dataFolder = engine.DataFolder()
	configPath = dataFolder + "config.json"
	presetDir  = dataFolder + "presets/"
	cachePath  = dataFolder + "cache/"

	// genSem 单实例并发闸: 同时只允许一次合成, 防止并发请求打满 GPU
	genSem = make(chan struct{}, 1)

	// reTTS 触发命令: tts <文本> / TTS <文本> / 语音合成 <文本>
	reTTS = regexp.MustCompile(`^(?:[tT][tT][sS]|语音合成)\s+([\s\S]+)$`)
	// reSet tts设置 [键 [值]]
	reSet = regexp.MustCompile(`^tts设置(?:\s+([^\s]+)(?:\s+([\s\S]+))?)?$`)
	// rePreset tts方案保存/加载/删除 <名>
	rePreset = regexp.MustCompile(`^tts方案(保存|加载|删除)\s+(\S+)$`)
	// rePresetList tts方案列表
	rePresetList = regexp.MustCompile(`^tts方案列表$`)
	// reReset tts重置
	reReset = regexp.MustCompile(`^tts重置$`)
	// reStatus tts状态
	reStatus = regexp.MustCompile(`^tts状态$`)
	// reHelp tts帮助 / tts
	reHelp = regexp.MustCompile(`^tts(?:帮助)?$`)
	// reLang tts语种 [文本] — 语种检测与参考音频匹配验证
	reLang = regexp.MustCompile(`^tts语种(?:\s+([\s\S]+))?$`)

	// languages 语种下拉的合法值（服务端按标签查表）
	languages = []string{"中文", "英文", "日语", "粤语", "韩语", "中英混合", "日英混合", "粤英混合", "韩英混合", "多语种混合", "多语种混合(粤语)"}
	// cutMethods 怎么切下拉的合法值
	cutMethods = []string{"不切", "凑四句一切", "凑50字一切", "按中文句号。切", "按英文句号.切", "按标点符号切"}
	// cutAliases 设置切分时的宽容别名
	cutAliases = map[string]string{
		"不切": "不切", "凑四句": "凑四句一切", "凑四句一切": "凑四句一切",
		"凑50字": "凑50字一切", "凑50字一切": "凑50字一切",
		"中文句号": "按中文句号。切", "按中文句号切": "按中文句号。切", "按中文句号。切": "按中文句号。切",
		"英文句号": "按英文句号.切", "按英文句号切": "按英文句号.切", "按英文句号.切": "按英文句号.切",
		"标点": "按标点符号切", "按标点切": "按标点符号切", "按标点符号切": "按标点符号切",
	}

	mu       sync.RWMutex
	cur      config
	coomu    sync.Mutex
	cool     = make(map[int64]time.Time)
	upmu     sync.Mutex
	upcached = make(map[string]string) // 参考音频签名 -> gradio 缓存路径
)

const cooldown = 3 * time.Second

// config 合成参数, 与推理 WebUI 控件一一对应
type config struct {
	Server      string  `json:"server"`       // 推理 WebUI 地址
	RefAudio    string  `json:"ref_audio"`    // 参考音频路径（服务器本机路径）
	PromptText  string  `json:"prompt_text"`  // 参考文本
	TextLang    string  `json:"text_lang"`    // 需要合成的语种
	PromptLang  string  `json:"prompt_lang"`  // 参考音频的语种
	Cut         string  `json:"cut"`          // 怎么切
	Speed       float64 `json:"speed"`        // 语速 0.6~1.65
	Pause       float64 `json:"pause"`        // 句间停顿秒数 0.1~0.5
	TopK        int     `json:"top_k"`        // 1~100
	TopP        float64 `json:"top_p"`        // 0~1
	Temperature float64 `json:"temperature"`  // 0~1
	Steps       int     `json:"sample_steps"` // 采样步数 4/8/16/32（v3/v4）
	RefFree     bool    `json:"ref_free"`     // 无参考文本模式（v2 专用）
	Freeze      bool    `json:"freeze"`       // 直接对上次合成结果调整语速和音色
	SuperRes    bool    `json:"super_res"`    // v3 超分
	MaxChars    int     `json:"max_chars"`    // 单次合成文本上限
	AutoMatch   bool    `json:"auto_match"`   // 语言检测自动匹配参考音频
	RefDir      string  `json:"ref_dir"`      // 参考音频根目录（含 中文/日语 等语言子目录）
}

// defaults 出厂默认配置（纳西妲中文音色）
func defaults() config {
	return config{
		Server:      "http://127.0.0.1:9872",
		RefAudio:    `C:\Users\Administrator\Downloads\纳西妲_ZH\reference_audios\中文\emotions\【默认】很抱歉地告诉大家，根据我们的调查，在梦境的背后隐藏着某种阴谋。.wav`,
		PromptText:  "我们所做的事情，不过是重复前人所做的事情罢了",
		TextLang:    "中文",
		PromptLang:  "中文",
		Cut:         "按标点符号切",
		Speed:       1.0,
		Pause:       0.3,
		TopK:        15,
		TopP:        1.0,
		Temperature: 1.0,
		Steps:       8,
		RefFree:     false,
		Freeze:      false,
		SuperRes:    false,
		MaxChars:    200,
		AutoMatch:   true,
		RefDir:      `C:\Users\Administrator\Downloads\纳西妲_ZH\reference_audios`,
	}
}

// settingKeys tts设置 支持的键（dump 顺序）
var settingKeys = []string{"服务器", "自动匹配", "参考音频目录", "参考音频", "参考文本", "语种", "参考语种", "切分", "语速", "停顿", "top_k", "top_p", "温度", "采样步数", "无参考文本", "冻结参数", "超分", "上限"}

func init() {
	go func() {
		if err := os.MkdirAll(presetDir, 0755); err != nil {
			logrus.Warn("[tts] 创建预设目录失败:", err)
			return
		}
		if err := os.MkdirAll(cachePath, 0755); err != nil {
			logrus.Warn("[tts] 创建缓存目录失败:", err)
			return
		}
		// 清理 7 天前的音频缓存
		files, err := os.ReadDir(cachePath)
		if err != nil {
			return
		}
		deadline := time.Now().AddDate(0, 0, -7).Unix()
		for _, f := range files {
			if fi, e := f.Info(); e == nil && fi.ModTime().Unix() < deadline {
				_ = os.Remove(cachePath + f.Name())
			}
		}
	}()

	mu.Lock()
	cur = loadConfig()
	mu.Unlock()

	// 合成命令
	engine.OnRegex(reTTS.String()).Limit(ctxext.LimitByGroup).SetBlock(true).
		Handle(func(ctx *zero.Ctx) {
			handleSynthesize(ctx)
		})
	// 帮助/状态/方案列表
	engine.OnRegex(reHelp.String()).SetBlock(true).
		Handle(func(ctx *zero.Ctx) { handleHelp(ctx) })
	engine.OnRegex(reStatus.String()).SetBlock(true).
		Handle(func(ctx *zero.Ctx) { handleStatus(ctx) })
	engine.OnRegex(rePresetList.String()).SetBlock(true).
		Handle(func(ctx *zero.Ctx) { handlePresetList(ctx) })
	engine.OnRegex(reLang.String()).SetBlock(true).
		Handle(func(ctx *zero.Ctx) { handleLang(ctx) })
	// 管理员命令
	engine.OnRegex(reSet.String(), zero.UserOrGrpAdmin).SetBlock(true).
		Handle(func(ctx *zero.Ctx) { handleSet(ctx) })
	engine.OnRegex(rePreset.String(), zero.UserOrGrpAdmin).SetBlock(true).
		Handle(func(ctx *zero.Ctx) { handlePreset(ctx) })
	engine.OnRegex(reReset.String(), zero.UserOrGrpAdmin).SetBlock(true).
		Handle(func(ctx *zero.Ctx) { handleReset(ctx) })
}

// loadConfig 从磁盘读取配置, 缺失/损坏时落盘默认值
func loadConfig() config {
	c := defaults()
	data, err := os.ReadFile(configPath)
	if err == nil && json.Unmarshal(data, &c) != nil {
		logrus.Warn("[tts] 配置文件损坏, 已回退默认值")
		c = defaults()
	}
	if c.RefDir == "" {
		c.RefDir = defaults().RefDir
	}
	sanitizeConfig(&c)
	return c
}

// saveConfig 持久化当前配置
func saveConfig(c *config) error {
	if err := os.MkdirAll(dataFolder, 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(configPath, data, 0644)
}

// sanitizeConfig 修正越界/非法值, 保证调用服务端时契约合法
func sanitizeConfig(c *config) {
	d := defaults()
	if c.Server == "" {
		c.Server = d.Server
	}
	if c.RefAudio == "" {
		c.RefAudio = d.RefAudio
	}
	c.TextLang = normalizeLang(c.TextLang)
	c.PromptLang = normalizeLang(c.PromptLang)
	if !inSlice(c.TextLang, languages) {
		c.TextLang = d.TextLang
	}
	if !inSlice(c.PromptLang, languages) {
		c.PromptLang = d.PromptLang
	}
	if !inSlice(c.Cut, cutMethods) {
		c.Cut = d.Cut
	}
	c.Speed = clampFloat(c.Speed, 0.6, 1.65)
	c.Pause = clampFloat(c.Pause, 0.1, 0.5)
	c.TopK = int(clampFloat(float64(c.TopK), 1, 100))
	c.TopP = clampFloat(c.TopP, 0, 1)
	c.Temperature = clampFloat(c.Temperature, 0, 1)
	if c.Steps != 4 && c.Steps != 8 && c.Steps != 16 && c.Steps != 32 {
		c.Steps = d.Steps
	}
	if c.MaxChars < 10 || c.MaxChars > 1000 {
		c.MaxChars = d.MaxChars
	}
}

func inSlice(s string, list []string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// setConfigKey 按中文键名设置单项参数（宽容解析, 含别名归一化）
func setConfigKey(c *config, key, value string) error {
	switch key {
	case "服务器":
		if !strings.HasPrefix(value, "http://") && !strings.HasPrefix(value, "https://") {
			return fmt.Errorf("地址需以 http:// 或 https:// 开头")
		}
		c.Server = strings.TrimSuffix(value, "/")
	case "参考音频":
		if value == "" {
			return fmt.Errorf("路径不能为空")
		}
		c.RefAudio = value
	case "自动匹配":
		b, e := parseBool(value)
		if e != nil {
			return e
		}
		c.AutoMatch = b
	case "参考音频目录":
		if value == "" {
			return fmt.Errorf("路径不能为空")
		}
		c.RefDir = value
	case "参考文本":
		if value == "" {
			return fmt.Errorf("参考文本不能为空")
		}
		c.PromptText = value
	case "语种":
		value = normalizeLang(value)
		if !inSlice(value, languages) {
			return fmt.Errorf("语种仅支持: %s", strings.Join(languages, " "))
		}
		c.TextLang = value
	case "参考语种":
		value = normalizeLang(value)
		if !inSlice(value, languages) {
			return fmt.Errorf("参考语种仅支持: %s", strings.Join(languages, " "))
		}
		c.PromptLang = value
	case "切分":
		normalized, ok := cutAliases[value]
		if !ok {
			return fmt.Errorf("切分仅支持: %s", strings.Join(cutMethods, " "))
		}
		c.Cut = normalized
	case "语速":
		v, e := strconv.ParseFloat(value, 64)
		if e != nil || v < 0.6 || v > 1.65 {
			return fmt.Errorf("语速需在 0.6~1.65 之间")
		}
		c.Speed = v
	case "停顿":
		v, e := strconv.ParseFloat(value, 64)
		if e != nil || v < 0.1 || v > 0.5 {
			return fmt.Errorf("停顿需在 0.1~0.5 之间")
		}
		c.Pause = v
	case "top_k":
		v, e := strconv.Atoi(value)
		if e != nil || v < 1 || v > 100 {
			return fmt.Errorf("top_k 需在 1~100 之间")
		}
		c.TopK = v
	case "top_p":
		v, e := strconv.ParseFloat(value, 64)
		if e != nil || v < 0 || v > 1 {
			return fmt.Errorf("top_p 需在 0~1 之间")
		}
		c.TopP = v
	case "温度":
		v, e := strconv.ParseFloat(value, 64)
		if e != nil || v < 0 || v > 1 {
			return fmt.Errorf("温度需在 0~1 之间")
		}
		c.Temperature = v
	case "采样步数":
		v, e := strconv.Atoi(value)
		if e != nil || (v != 4 && v != 8 && v != 16 && v != 32) {
			return fmt.Errorf("采样步数仅支持: 4 8 16 32")
		}
		c.Steps = v
	case "无参考文本":
		b, e := parseBool(value)
		if e != nil {
			return e
		}
		c.RefFree = b
	case "冻结参数":
		b, e := parseBool(value)
		if e != nil {
			return e
		}
		c.Freeze = b
	case "超分":
		b, e := parseBool(value)
		if e != nil {
			return e
		}
		c.SuperRes = b
	case "上限":
		v, e := strconv.Atoi(value)
		if e != nil || v < 10 || v > 1000 {
			return fmt.Errorf("上限需在 10~1000 之间")
		}
		c.MaxChars = v
	default:
		return fmt.Errorf("未知键 %q, 可用键: %s", key, strings.Join(settingKeys, " "))
	}
	return nil
}

func parseBool(v string) (bool, error) {
	switch strings.ToLower(v) {
	case "开", "是", "true", "1", "on", "yes":
		return true, nil
	case "关", "否", "false", "0", "off", "no":
		return false, nil
	}
	return false, fmt.Errorf("布尔值需为 开/关 或 true/false")
}

// dumpConfig 渲染当前配置为可读文本
func dumpConfig(c *config) string {
	var b strings.Builder
	b.WriteString("TTS参数（tts设置 <键> <值> 修改）\n")
	fmt.Fprintf(&b, "服务器: %s\n", c.Server)
	fmt.Fprintf(&b, "自动匹配: %v（按文本语种自动切换参考音频）\n", c.AutoMatch)
	fmt.Fprintf(&b, "参考音频目录: %s\n", c.RefDir)
	fmt.Fprintf(&b, "参考音频: %s\n", c.RefAudio)
	fmt.Fprintf(&b, "参考文本: %s\n", c.PromptText)
	fmt.Fprintf(&b, "语种(合成/参考): %s / %s\n", c.TextLang, c.PromptLang)
	fmt.Fprintf(&b, "切分: %s · 语速: %v · 停顿: %v\n", c.Cut, c.Speed, c.Pause)
	fmt.Fprintf(&b, "top_k: %d · top_p: %v · 温度: %v · 采样步数: %d\n", c.TopK, c.TopP, c.Temperature, c.Steps)
	fmt.Fprintf(&b, "无参考文本: %v · 冻结参数: %v · 超分: %v · 上限: %d 字\n", c.RefFree, c.Freeze, c.SuperRes, c.MaxChars)
	return b.String()
}

// synthesizeText 完整合成流程: 上传参考音频 -> 调用推理 -> 取回音频 -> 落缓存
func synthesizeText(c *config, text string) (audio []byte, elapsed time.Duration, err error) {
	start := time.Now()
	calibrateLangMap(c.Server) // 语种标签映射校准（含限频）
	ref, err := ensureRefUploaded(c)
	if err != nil {
		return nil, 0, err
	}
	audioPath, audioURL, err := gradioSynthesize(c.Server, c, ref, text)
	if err != nil {
		// gradio 临时缓存可能在服务重启后被清理, 失效则重传一次再试
		logrus.Debugln("[tts] 首次合成失败, 重传参考音频后重试:", err)
		invalidateUpload()
		if ref, e := ensureRefUploaded(c); e == nil {
			audioPath, audioURL, err = gradioSynthesize(c.Server, c, ref, text)
		}
	}
	if err != nil {
		return nil, time.Since(start), err
	}
	audio, err = fetchAudio(audioPath, audioURL)
	if err != nil {
		return nil, time.Since(start), fmt.Errorf("获取音频失败: %w", err)
	}
	if len(audio) < 44 || string(audio[:4]) != "RIFF" {
		return nil, time.Since(start), fmt.Errorf("服务器返回了非音频内容 (%d bytes)", len(audio))
	}
	elapsed = time.Since(start)
	cacheFile := cachePath + cacheKey(c, text) + ".wav"
	if werr := os.WriteFile(cacheFile, audio, 0644); werr != nil {
		logrus.Warn("[tts] 写缓存失败:", werr)
	}
	return audio, elapsed, nil
}

// ensureRefUploaded 上传参考音频到 gradio 缓存（按内容签名去重）
func ensureRefUploaded(c *config) (string, error) {
	fi, err := os.Stat(c.RefAudio)
	if err != nil {
		return "", fmt.Errorf("参考音频不存在: %s\n请管理员发送「tts设置 参考音频 <服务器本机wav路径>」修正", c.RefAudio)
	}
	sig := fmt.Sprintf("%s|%d|%d", c.RefAudio, fi.Size(), fi.ModTime().UnixNano())
	upmu.Lock()
	defer upmu.Unlock()
	if p, ok := upcached[sig]; ok {
		return p, nil
	}
	p, err := gradioUpload(c.Server, c.RefAudio)
	if err != nil {
		return "", err
	}
	for k := range upcached {
		delete(upcached, k)
	}
	upcached[sig] = p
	return p, nil
}

func invalidateUpload() {
	upmu.Lock()
	upcached = make(map[string]string)
	upmu.Unlock()
}

// cacheKey 内容签名: 相同文本+参数直接复用缓存
func cacheKey(c *config, text string) string {
	h := md5.Sum([]byte(fmt.Sprintf("tts|%s|%s|%s|%s|%s|%v|%v|%d|%v|%v|%d|%v|%v|%v|%s",
		text, c.RefAudio, c.PromptText, c.TextLang, c.PromptLang,
		c.Speed, c.Pause, c.TopK, c.TopP, c.Temperature, c.Steps,
		c.RefFree, c.Freeze, c.SuperRes, c.Cut)))
	return hex.EncodeToString(h[:])
}

// ---------- 命令处理 ----------

func handleSynthesize(ctx *zero.Ctx) {
	text := strings.TrimSpace(ctx.State["regex_matched"].([]string)[1])
	if text == "" {
		ctx.SendChain(message.Text("用法: tts <文本>"))
		return
	}
	mu.RLock()
	c := cur
	mu.RUnlock()
	if n := len([]rune(text)); n > c.MaxChars {
		ctx.SendChain(message.Text("ERROR: 文本过长 (", n, " 字), 当前上限 ", c.MaxChars, " 字\n管理员可用「tts设置 上限 <10-1000>」调整"))
		return
	}
	// 群级冷却
	key := ctx.Event.GroupID
	if key == 0 {
		key = -ctx.Event.UserID
	}
	coomu.Lock()
	if t, ok := cool[key]; ok && time.Since(t) < cooldown {
		coomu.Unlock()
		ctx.SendChain(message.Text("合成太频繁, 请稍后再试"))
		return
	}
	cool[key] = time.Now()
	coomu.Unlock()
	// 并发闸
	select {
	case genSem <- struct{}{}:
		defer func() { <-genSem }()
	default:
		ctx.SendChain(message.Text("已有语音正在合成, 请稍后再试"))
		return
	}
	// 语言检测与参考音频自动匹配（无缝切换参考音频/参考文本/语种）
	eff, primary, matched, note := resolveRef(&c, text)
	if note != "" {
		ctx.SendChain(message.Text("⚠ ", note))
	}
	// 缓存命中直接发送（预览）
	cacheFile := cachePath + cacheKey(&eff, text) + ".wav"
	if data, err := os.ReadFile(cacheFile); err == nil {
		ctx.SendChain(message.Record("base64://" + base64.StdEncoding.EncodeToString(data)))
		return
	}
	ctx.SendChain(message.Text("正在合成语音…"))
	audio, elapsed, err := synthesizeText(&eff, text)
	if err != nil {
		logrus.Warn("[tts] 合成失败:", err)
		ctx.SendChain(message.Text("ERROR: ", err))
		return
	}
	logrus.Infof("[tts] 合成 %d 字耗时 %s", len([]rune(text)), elapsed)
	langTag := ""
	if matched {
		langTag = primary + " · "
	}
	ctx.SendChain(
		message.Record("base64://"+base64.StdEncoding.EncodeToString(audio)),
		message.Text(fmt.Sprintf("▸ %s合成耗时 %.1fs · 已缓存 %s.wav", langTag, elapsed.Seconds(), cacheKey(&eff, text)[:12])),
	)
}

func handleHelp(ctx *zero.Ctx) {
	mu.RLock()
	c := cur
	mu.RUnlock()
	var b strings.Builder
	b.WriteString("TTS语音合成（GPT-SoVITS 推理WebUI）\n")
	b.WriteString("- tts <文本> / 语音合成 <文本>: 合成并发送语音\n")
	b.WriteString("- tts设置: 查看参数; tts设置 <键> <值>: 修改(管理员)\n")
	b.WriteString("  键: 服务器 参考音频 参考文本 语种 参考语种 切分 语速 停顿 top_k top_p 温度 采样步数 无参考文本 冻结参数 超分 上限\n")
	b.WriteString("- tts方案保存|加载|删除 <名>(管理员); tts方案列表\n")
	b.WriteString("- tts重置(管理员); tts状态; tts帮助\n")
	b.WriteString("参数对应WebUI: 语种=需要合成的语种, 参考语种=参考音频的语种, 切分=怎么切\n")
	b.WriteString("范围: 语速 0.6~1.65 · 停顿 0.1~0.5 · top_k 1~100 · top_p/温度 0~1 · 采样步数 4/8/16/32(仅v3/v4)\n")
	b.WriteString("故障排除:\n")
	b.WriteString("① 服务器不可达 → 确认 GPT-SoVITS 推理WebUI 已启动（" + c.Server + "）\n")
	b.WriteString("② 参考音频不存在 → 路径必须是服务器本机可读的 wav 文件\n")
	b.WriteString("③ 合成报错 → 参考音频需 3~10 秒, 参考文本需与音频内容一致\n")
	b.WriteString("④ v3/v4 模型不支持「无参考文本」模式, 勿开启\n")
	b.WriteString("⑤ 相同文本+参数 7 天内直接复用缓存（data/tts/cache/）\n")
	b.WriteString("参考图: 将推理WebUI截图保存为 data/tts/参考图.png, 本命令会一并展示")
	ctx.SendChain(message.Text(b.String()))
	// 展示参考图（若已放置）
	if img, err := os.ReadFile(dataFolder + "参考图.png"); err == nil {
		ctx.SendChain(message.ImageBytes(img))
	}
}

func handleStatus(ctx *zero.Ctx) {
	mu.RLock()
	c := cur
	mu.RUnlock()
	var b strings.Builder
	b.WriteString(dumpConfig(&c))
	ok, detail := serverReachable(c.Server)
	if !ok {
		fmt.Fprintf(&b, "服务器: ✗ 不可达 (%s)\n请确认推理WebUI已启动: %s", detail, c.Server)
		ctx.SendChain(message.Text(b.String()))
		return
	}
	gpt, sovits := queryModels(c.Server)
	fmt.Fprintf(&b, "服务器: ✓ 可达 (%s)\n", detail)
	if gpt != "" {
		fmt.Fprintf(&b, "GPT模型: %s\n", filepath.Base(gpt))
	}
	if sovits != "" {
		fmt.Fprintf(&b, "SoVITS模型: %s\n", filepath.Base(sovits))
	}
	if _, err := os.Stat(c.RefAudio); err != nil {
		fmt.Fprintf(&b, "⚠ 参考音频在本机不可读: %s", c.RefAudio)
	} else {
		b.WriteString("参考音频: ✓ 就绪")
	}
	ctx.SendChain(message.Text(b.String()))
}

// handleLang 语种检测与参考音频匹配验证。
// tts语种 <文本>: 展示检测过程与匹配到的参考音频/参考文本;
// tts语种: 展示语种→目录映射表与参考目录就绪状态。
func handleLang(ctx *zero.Ctx) {
	mu.RLock()
	c := cur
	mu.RUnlock()
	m := ctx.State["regex_matched"].([]string)
	text := strings.TrimSpace(m[1])
	if text == "" {
		var b strings.Builder
		b.WriteString("语种 → 参考音频目录映射（自动匹配: ")
		if c.AutoMatch {
			b.WriteString("✓ 已开启")
		} else {
			b.WriteString("✗ 已关闭, tts设置 自动匹配 开")
		}
		b.WriteString("）\n")
		for _, lang := range langDirMapping {
			fmt.Fprintf(&b, "%s → %s\n", lang, filepath.Join(c.RefDir, lang))
			wav, prompt, err := findDefaultWav(filepath.Join(c.RefDir, lang))
			if err != nil {
				b.WriteString("  ✗ 无可用参考音频\n")
				continue
			}
			if pr := []rune(prompt); len(pr) > 24 {
				prompt = string(pr[:24]) + "…"
			}
			fmt.Fprintf(&b, "  ✓ %s\n  ✓ 参考文本: %s\n", filepath.Base(wav), prompt)
		}
		b.WriteString("发送「tts语种 <文本>」可验证检测与匹配结果")
		ctx.SendChain(message.Text(b.String()))
		return
	}
	lr := detectLanguage(text)
	eff, primary, matched, note := resolveRef(&c, text)
	var b strings.Builder
	b.WriteString("语种检测: ")
	if lr.Primary == "" {
		b.WriteString("无法判断（保留手动配置）")
		ctx.SendChain(message.Text(b.String()))
		return
	}
	fmt.Fprintf(&b, "%s → 合成语种 %s\n", lr.Primary, lr.TextLang)
	fmt.Fprintf(&b, "占比: 汉字 %.0f%% · 假名 %.0f%% · 谚文 %.0f%% · 拉丁 %.0f%%\n", lr.Hanzi*100, lr.Kana*100, lr.Hangul*100, lr.Latin*100)
	if matched {
		fmt.Fprintf(&b, "匹配结果: ✓ 「%s」参考音频（服务端语种标签: %s）\n参考音频: %s\n参考文本: %s\n参考语种: %s", primary, serverLabel(eff.PromptLang), eff.RefAudio, eff.PromptText, eff.PromptLang)
	} else {
		b.WriteString("匹配结果: 使用手动配置参考音频\n")
		if note != "" {
			fmt.Fprintf(&b, "说明: %s\n", note)
		}
		fmt.Fprintf(&b, "参考音频: %s\n参考语种: %s", c.RefAudio, c.PromptLang)
	}
	ctx.SendChain(message.Text(b.String()))
}

func handleSet(ctx *zero.Ctx) {
	m := ctx.State["regex_matched"].([]string)
	key, value := m[1], strings.TrimSpace(m[2])
	mu.Lock()
	c := cur
	if key == "" {
		mu.Unlock()
		ctx.SendChain(message.Text(dumpConfig(&c)))
		return
	}
	if value == "" {
		mu.Unlock()
		ctx.SendChain(message.Text("用法: tts设置 <键> <值>\n可用键: ", strings.Join(settingKeys, " ")))
		return
	}
	if err := setConfigKey(&c, key, value); err != nil {
		mu.Unlock()
		ctx.SendChain(message.Text("ERROR: ", err))
		return
	}
	sanitizeConfig(&c)
	if err := saveConfig(&c); err != nil {
		mu.Unlock()
		ctx.SendChain(message.Text("ERROR: 保存配置失败: ", err))
		return
	}
	cur = c
	mu.Unlock()
	ctx.SendChain(message.Text("已设置 ", key, " 成功\n发送「tts设置」查看全部参数"))
}

func handlePreset(ctx *zero.Ctx) {
	m := ctx.State["regex_matched"].([]string)
	action, name := m[1], sanitizeName(m[2])
	if name == "" {
		ctx.SendChain(message.Text("ERROR: 方案名不合法"))
		return
	}
	switch action {
	case "保存":
		mu.RLock()
		data, _ := json.MarshalIndent(cur, "", "  ")
		mu.RUnlock()
		if err := os.MkdirAll(presetDir, 0755); err != nil {
			ctx.SendChain(message.Text("ERROR: ", err))
			return
		}
		if err := os.WriteFile(filepath.Join(presetDir, name+".json"), data, 0644); err != nil {
			ctx.SendChain(message.Text("ERROR: 保存方案失败: ", err))
			return
		}
		ctx.SendChain(message.Text("已保存方案「", name, "」, 发送「tts方案加载 ", name, "」使用"))
	case "加载":
		data, err := os.ReadFile(filepath.Join(presetDir, name+".json"))
		if err != nil {
			ctx.SendChain(message.Text("ERROR: 方案「", name, "」不存在, 发送「tts方案列表」查看"))
			return
		}
		var c config
		if err := json.Unmarshal(data, &c); err != nil {
			ctx.SendChain(message.Text("ERROR: 方案文件损坏: ", err))
			return
		}
		sanitizeConfig(&c)
		mu.Lock()
		cur = c
		err = saveConfig(&c)
		mu.Unlock()
		if err != nil {
			ctx.SendChain(message.Text("ERROR: 保存配置失败: ", err))
			return
		}
		ctx.SendChain(message.Text("已加载方案「", name, "」\n", dumpConfig(&c)))
	case "删除":
		if err := os.Remove(filepath.Join(presetDir, name+".json")); err != nil {
			ctx.SendChain(message.Text("ERROR: 方案「", name, "」不存在"))
			return
		}
		ctx.SendChain(message.Text("已删除方案「", name, "」"))
	}
}

func handlePresetList(ctx *zero.Ctx) {
	files, err := os.ReadDir(presetDir)
	if err != nil || len(files) == 0 {
		ctx.SendChain(message.Text("暂无配置方案, 管理员可发送「tts方案保存 <名>」创建"))
		return
	}
	names := make([]string, 0, len(files))
	for _, f := range files {
		if !f.IsDir() && strings.HasSuffix(f.Name(), ".json") {
			names = append(names, strings.TrimSuffix(f.Name(), ".json"))
		}
	}
	ctx.SendChain(message.Text("可用配置方案:\n", strings.Join(names, "\n")))
}

func handleReset(ctx *zero.Ctx) {
	c := defaults()
	mu.Lock()
	err := saveConfig(&c)
	if err == nil {
		cur = c
	}
	mu.Unlock()
	if err != nil {
		ctx.SendChain(message.Text("ERROR: 保存配置失败: ", err))
		return
	}
	ctx.SendChain(message.Text("已恢复默认配置\n", dumpConfig(&c)))
}

// sanitizeName 方案名过滤路径分隔符等不安全字符
func sanitizeName(name string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|', '.', ' ':
			return -1
		}
		return r
	}, name))
}
