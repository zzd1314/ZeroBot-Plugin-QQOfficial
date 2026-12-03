// Package aicover AI 翻唱插件。
//
// 对接本机 SVC Fusion AI 翻唱服务（默认 http://127.0.0.1:8765）：
// 搜索网易云歌曲 → 群内回复序号选择 → AI 声线翻唱 → 语音消息发送成品。
// 支持变调半音、声线模型切换与网易云扫码登录（解锁 VIP 歌曲）。
// 配置持久化于 PrivateDataFolder（data/aicover/config.json），
// 首次运行自动从 SVC Fusion 的 project/aicover_config.json 读取 api_token 与端口。
package aicover

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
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
		Brief:            "AI翻唱",
		Help: "- 翻唱 <歌名> [±半音]: 搜索歌曲回复序号选择, AI 翻唱后以语音发送\n" +
			"- 重新翻唱 <歌名> [±半音]: 忽略缓存重新翻唱, 完成后覆盖原成品\n" +
			"- 音乐列表: 查看已翻唱歌曲, 回复序号发送语音+音频文件\n" +
			"- 翻唱状态: 服务/模型/显存/网易云登录状态\n" +
			"- 翻唱模型: 查看声线模型; 翻唱模型 <名>: 切换(管理员)\n" +
			"- 网易云登录|登出(超管): 扫码登录解锁 VIP 歌曲\n" +
			"- 翻唱设置 服务器|令牌 <值>(管理员)\n" +
			"注: 需 SVC Fusion 服务运行(默认 http://127.0.0.1:8765); 一首约 4~6 分钟, 生成中每阶段播报进度\n" +
			"相同歌曲+声线+变调重复翻唱时直接发送缓存成品",
		PrivateDataFolder: "aicover",
	})

	dataFolder = engine.DataFolder()
	configPath = dataFolder + "config.json"
	cacheDir   = dataFolder + "cache/"

	// busy 进行中的翻唱任务（按用户去重, 防止同一人连发打爆服务队列）
	busy sync.Map

	mu  sync.RWMutex
	cur config

	// reCover 翻唱 <歌名> [±半音]
	reCover = regexp.MustCompile(`^(?:ai翻唱|翻唱)\s+([\s\S]+)$`)
	// reKey 匹配尾缀变调: "孤勇者 -2" → ("孤勇者", -2)
	reKey = regexp.MustCompile(`^(.*?)\s*([+-]\d{1,2})$`)
	// reStatus 翻唱状态
	reStatus = regexp.MustCompile(`^翻唱状态$`)
	// reModelList 翻唱模型
	reModelList = regexp.MustCompile(`^翻唱模型$`)
	// reModelLoad 翻唱模型 <名>
	reModelLoad = regexp.MustCompile(`^翻唱模型\s+(\S+)$`)
	// reSet 翻唱设置 [服务器|令牌 [值]]
	reSet = regexp.MustCompile(`^翻唱设置(?:\s+(服务器|令牌)(?:\s+(\S+))?)?$`)
	// reNeteaseLogin / reNeteaseLogout 网易云扫码登录
	reNeteaseLogin  = regexp.MustCompile(`^网易云登录$`)
	reNeteaseLogout = regexp.MustCompile(`^网易云登出$`)
	// reCoverRedo 重新翻唱 <歌名> [±半音]: 忽略缓存强制重新生成
	reCoverRedo = regexp.MustCompile(`^重新翻唱\s+([\s\S]+)$`)
	// reMusicList 音乐列表/翻唱列表
	reMusicList = regexp.MustCompile(`^(?:音乐列表|翻唱列表)$`)
)

// config 插件配置（持久化于 data/aicover/config.json）
type config struct {
	Server   string `json:"server"`    // SVC Fusion 服务地址
	Token    string `json:"token"`     // X-API-Token
	FFmpeg   string `json:"ffmpeg"`    // ffmpeg 路径(空=不转码直接发 wav)
	HTTPPort int    `json:"http_port"` // 语音文件服务端口(语音经 URL 发送, 避免刷 base64 日志)
	Slug     string `json:"slug"`      // 文件服务访问密钥(URL 段, 防局域网随意下载)
}

func init() {
	mu.Lock()
	cur = loadConfig()
	mu.Unlock()
	// 首次运行落盘自动探测到的配置, 便于用户查看/修改
	if _, err := os.Stat(configPath); os.IsNotExist(err) {
		c := getConfig()
		_ = saveConfig(&c)
	}

	engine.OnRegex(reCover.String()).Limit(ctxext.LimitByGroup).SetBlock(true).
		Handle(func(ctx *zero.Ctx) { handleCover(ctx, false) })
	engine.OnRegex(reCoverRedo.String()).Limit(ctxext.LimitByGroup).SetBlock(true).
		Handle(func(ctx *zero.Ctx) { handleCover(ctx, true) })
	engine.OnRegex(reMusicList.String()).SetBlock(true).
		Handle(func(ctx *zero.Ctx) { handleMusicList(ctx) })
	engine.OnRegex(reStatus.String()).SetBlock(true).
		Handle(func(ctx *zero.Ctx) { handleStatus(ctx) })
	engine.OnRegex(reModelList.String()).SetBlock(true).
		Handle(func(ctx *zero.Ctx) { handleModelList(ctx) })
	engine.OnRegex(reModelLoad.String(), zero.UserOrGrpAdmin).SetBlock(true).
		Handle(func(ctx *zero.Ctx) { handleModelLoad(ctx) })
	engine.OnRegex(reSet.String(), zero.UserOrGrpAdmin).SetBlock(true).
		Handle(func(ctx *zero.Ctx) { handleSet(ctx) })
	engine.OnRegex(reNeteaseLogin.String(), zero.SuperUserPermission).SetBlock(true).
		Handle(func(ctx *zero.Ctx) { handleNeteaseLogin(ctx) })
	engine.OnRegex(reNeteaseLogout.String(), zero.SuperUserPermission).SetBlock(true).
		Handle(func(ctx *zero.Ctx) { handleNeteaseLogout(ctx) })

	startFileServer()
}

// defaults 出厂配置：自动探测 SVC Fusion 安装目录的 api_token/端口与 ffmpeg 路径
func defaults() config {
	c := config{Server: "http://127.0.0.1:8765", HTTPPort: 8766}
	if token, server := readSvcFusionConfig(); token != "" {
		c.Token = token
		if server != "" {
			c.Server = server
		}
	}
	if ff := detectFFmpeg(); ff != "" {
		c.FFmpeg = ff
	}
	return c
}

// readSvcFusionConfig 从 SVC Fusion 常见安装位置读取 api_token 与监听地址
func readSvcFusionConfig() (token, server string) {
	for _, p := range []string{
		`D:\Program Files\SVC Fusion\project\aicover_config.json`,
		`C:\Program Files\SVC Fusion\project\aicover_config.json`,
		filepath.Join("project", "aicover_config.json"),
	} {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var c struct {
			APIToken string `json:"api_token"`
			Host     string `json:"host"`
			Port     int    `json:"port"`
		}
		if json.Unmarshal(data, &c) != nil || c.APIToken == "" {
			continue
		}
		if c.Host != "" && c.Port > 0 {
			server = "http://" + c.Host + ":" + strconv.Itoa(c.Port)
		}
		return c.APIToken, server
	}
	return "", ""
}

// detectFFmpeg 探测 ffmpeg 可执行文件（优先 SVC Fusion 自带）
func detectFFmpeg() string {
	if _, err := os.Stat(`D:\Program Files\SVC Fusion\ffmpeg.exe`); err == nil {
		return `D:\Program Files\SVC Fusion\ffmpeg.exe`
	}
	if p, err := exec.LookPath("ffmpeg"); err == nil {
		return p
	}
	return ""
}

// loadConfig 从磁盘读取配置, 缺失/损坏时用默认值
func loadConfig() config {
	c := defaults()
	data, err := os.ReadFile(configPath)
	if err == nil && json.Unmarshal(data, &c) != nil {
		logrus.Warn("[aicover] 配置文件损坏, 已回退默认值")
		c = defaults()
	}
	if c.Server == "" {
		c.Server = defaults().Server
	}
	if c.HTTPPort == 0 {
		c.HTTPPort = 8766
	}
	if c.Slug == "" {
		// 旧版配置文件无 slug 字段: 生成并补写, 保证重启后地址不变
		c.Slug = newSlug()
		_ = saveConfig(&c)
	}
	return c
}

// saveConfig 持久化当前配置
func saveConfig(c *config) error {
	if err := os.MkdirAll(dataFolder, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(configPath, data, 0o644)
}

func getConfig() config {
	mu.RLock()
	defer mu.RUnlock()
	return cur
}

// ExportConfigJSON 返回当前配置的 JSON (供 adminapi 管理端读取)
func ExportConfigJSON() []byte {
	mu.RLock()
	defer mu.RUnlock()
	b, _ := json.MarshalIndent(cur, "", "  ")
	return b
}

// ImportConfigJSON 应用并持久化外部传入的配置 (供 adminapi 管理端修改, 即时生效)
func ImportConfigJSON(data []byte) error {
	c := defaults()
	if err := json.Unmarshal(data, &c); err != nil {
		return err
	}
	mu.Lock()
	defer mu.Unlock()
	if err := saveConfig(&c); err != nil {
		return err
	}
	cur = c
	return nil
}

// handleCover 翻唱主流程：搜索 → 序号选择 → 提交任务 → 轮询进度 → 下载发送语音
// force=true 时(重新翻唱)跳过缓存查询, 完成后覆盖原缓存成品
func handleCover(ctx *zero.Ctx, force bool) {
	args := strings.TrimSpace(ctx.State["regex_matched"].([]string)[1])
	// 尾缀变调: 翻唱 孤勇者 -2
	keychange := 0
	if m := reKey.FindStringSubmatch(args); m != nil {
		if n, e := strconv.Atoi(m[2]); e == nil {
			keychange, args = n, strings.TrimSpace(m[1])
		}
	}
	if args == "" {
		ctx.SendChain(message.Text("用法: 翻唱 歌名 [±半音]"))
		return
	}
	if _, loaded := busy.LoadOrStore(ctx.Event.UserID, struct{}{}); loaded {
		ctx.SendChain(message.Text("你已有翻唱任务进行中, 请等待完成后再发起"))
		return
	}
	defer busy.Delete(ctx.Event.UserID)

	songs, err := searchSongs(args, 5)
	if err != nil {
		ctx.SendChain(message.Text("搜索失败: ", err))
		return
	}
	if len(songs) == 0 {
		ctx.SendChain(message.Text("没找到相关歌曲: ", args))
		return
	}

	var sel song
	if len(songs) == 1 {
		sel = songs[0]
	} else {
		var b strings.Builder
		b.WriteString("「")
		b.WriteString(args)
		b.WriteString("」搜索结果, 回复序号选择(60秒内有效, 发送「取消」退出):\n")
		for i, s := range songs {
			b.WriteString(strconv.Itoa(i + 1))
			b.WriteString(". ")
			b.WriteString(s.Name)
			b.WriteString(" - ")
			b.WriteString(s.Artists)
			if s.FeeText != "" {
				b.WriteString(" [")
				b.WriteString(s.FeeText)
				b.WriteString("]")
			}
			b.WriteString(" ")
			b.WriteString(msToDur(s.DurationMs))
			b.WriteString("\n")
		}
		b.WriteString("标注 [VIP] 的歌曲需超管先完成「网易云登录」")
		ctx.SendChain(message.Text(b.String()))

		// 等待同会话下一条消息作为序号选择
		next := zero.NewFutureEvent("message", 999, false, ctx.CheckSession())
		recv, cancel := next.Repeat()
	pick:
		for {
			select {
			case <-time.After(60 * time.Second):
				cancel()
				ctx.SendChain(message.Text("选择超时, 翻唱已取消"))
				return
			case ct := <-recv:
				txt := strings.TrimSpace(ct.Event.Message.ExtractPlainText())
				if txt == "取消" {
					cancel()
					ctx.SendChain(message.Text("已取消翻唱"))
					return
				}
				n, e := strconv.Atoi(txt)
				if e != nil || n < 1 || n > len(songs) {
					ctx.SendChain(message.Text("请回复 1~", strconv.Itoa(len(songs)), " 的序号, 或发送「取消」"))
					continue
				}
				sel = songs[n-1]
				break pick
			}
		}
		cancel()
	}

	// 翻唱缓存: 相同歌曲 + 同一声线模型 + 同变调 直接发送已生成的成品
	modelName := ""
	if st, e := getStatus(); e == nil {
		modelName = st.CurrentModel
	}
	key := cacheKey(sel.ID, modelName, keychange)
	if !force {
		if hit := findCache(key); hit != "" {
			ctx.SendChain(message.Text("「", sel.Name, " - ", sel.Artists, "」之前翻唱过, 直接发送缓存~"))
			sendAudio(ctx, hit)
			return
		}
	}

	if keychange != 0 {
		ctx.SendChain(message.Text("开始翻唱: ", sel.Name, " - ", sel.Artists, " (变调 ", signed(keychange), "), 预计 4~6 分钟..."))
	} else {
		ctx.SendChain(message.Text("开始翻唱: ", sel.Name, " - ", sel.Artists, ", 预计 4~6 分钟..."))
	}
	taskID, err := submitCover(sel.ID, keychange)
	if err != nil {
		ctx.SendChain(message.Text("提交失败: ", err))
		return
	}

	// 轮询任务状态, 阶段变化时播报进度（一首约 4~6 分钟）
	lastStage := ""
	lastNotify := time.Now()
	deadline := time.Now().Add(15 * time.Minute)
	var done *taskInfo
	for time.Now().Before(deadline) {
		time.Sleep(10 * time.Second)
		t, err := getTask(taskID)
		if err != nil {
			continue
		}
		if t.State == "success" {
			done = &t
			break
		}
		if t.State == "failed" {
			ctx.SendChain(message.Text("翻唱失败: ", t.Error))
			return
		}
		if t.Stage != lastStage && time.Since(lastNotify) > 45*time.Second {
			lastStage = t.Stage
			lastNotify = time.Now()
			ctx.SendChain(message.Text("♪ ", sel.Name, " ", stageText(t.Stage), " ", pct(t.Progress)))
		}
	}
	if done == nil {
		ctx.SendChain(message.Text("等待超时, 任务 ", taskID, " 可能仍在后台进行, 可稍后再试"))
		return
	}

	if err = os.MkdirAll(cacheDir, 0o755); err != nil {
		ctx.SendChain(message.Text("创建缓存目录失败: ", err))
		return
	}
	wavPath := filepath.Join(cacheDir, taskID+".wav")
	defer os.Remove(wavPath)
	if err = downloadAudio(taskID, "final", wavPath); err != nil {
		ctx.SendChain(message.Text("下载成品失败: ", err))
		return
	}
	// 有 ffmpeg 时转 mp3 大幅减小体积, 失败则直接发 wav
	audio := wavPath
	if mp3, ok := convertToMP3(wavPath); ok {
		audio = mp3
		defer os.Remove(mp3)
	}
	// 成品存入缓存, 下次同歌曲+同模型+同变调直接发送
	saveCache(key, audio, coverMeta{
		SongID: sel.ID, Name: sel.Name, Artists: sel.Artists,
		Model: modelName, Keychange: keychange,
	})

	name := done.Detail.Name
	if name == "" {
		name = sel.Name
	}
	ctx.SendChain(message.Text("翻唱完成: ", name))
	sendAudio(ctx, audio)
}

// handleStatus 服务状态总览
func handleStatus(ctx *zero.Ctx) {
	st, err := getStatus()
	if err != nil {
		ctx.SendChain(message.Text("翻唱服务未连接: ", err, "\n请确认 SVC Fusion 服务已启动"))
		return
	}
	var b strings.Builder
	b.WriteString("AI 翻唱服务 (SVC Fusion)\n")
	if st.ModelLoaded {
		b.WriteString("模型: " + st.CurrentModel + " (已加载)\n")
	} else {
		b.WriteString("模型: 未加载 (提交任务时自动加载)\n")
	}
	if len(st.Spks) > 0 {
		b.WriteString("声线: " + strings.Join(st.Spks, "、") + "\n")
	}
	if t := st.CurrentTask; t != nil {
		name := t.Detail.Name
		if name == "" {
			name = t.TaskID
		}
		b.WriteString("当前任务: " + name + " " + stageText(t.Stage) + " " + pct(t.Progress) + "\n")
	} else {
		b.WriteString("当前任务: 无\n")
	}
	b.WriteString("队列: " + strconv.Itoa(st.QueueSize) + " 个任务\n")
	b.WriteString("显存: " + strconv.Itoa(st.Vram.UsedMB) + " / " + strconv.Itoa(st.Vram.TotalMB) + " MB\n")
	if acc, e := getNeteaseStatus(); e == nil && acc != nil {
		vip := "普通"
		if acc.IsVIP {
			vip = "VIP"
		}
		b.WriteString("网易云: 已登录 " + acc.Nickname + " (" + vip + ")")
	} else {
		b.WriteString("网易云: 未登录 (VIP 歌曲不可用, 超管可发「网易云登录」)")
	}
	ctx.SendChain(message.Text(b.String()))
}

// handleModelList 列出声线模型
func handleModelList(ctx *zero.Ctx) {
	ms, err := getModels()
	if err != nil {
		ctx.SendChain(message.Text("获取模型失败: ", err))
		return
	}
	var b strings.Builder
	b.WriteString("可用声线模型 (管理员「翻唱模型 <名>」切换):\n")
	for _, m := range ms {
		b.WriteString("- " + m.Name)
		if m.Loaded {
			b.WriteString(" (已加载)")
		}
		if len(m.Spks) > 0 {
			b.WriteString(" 声线: " + strings.Join(m.Spks, "、"))
		}
		b.WriteString("\n")
	}
	ctx.SendChain(message.Text(b.String()))
}

// handleModelLoad 切换/加载模型
func handleModelLoad(ctx *zero.Ctx) {
	name := ctx.State["regex_matched"].([]string)[1]
	ctx.SendChain(message.Text("正在加载模型 ", name, ", 首次加载约 30~60 秒..."))
	if err := loadModel(name); err != nil {
		ctx.SendChain(message.Text("加载失败: ", err))
		return
	}
	ctx.SendChain(message.Text("模型 ", name, " 已加载"))
}

// handleSet 查看/修改服务器与令牌
func handleSet(ctx *zero.Ctx) {
	m := ctx.State["regex_matched"].([]string)
	if m[1] == "" || m[2] == "" {
		cfg := getConfig()
		token := cfg.Token
		if len(token) > 10 {
			token = token[:6] + "****"
		}
		ctx.SendChain(message.Text("当前配置:\n服务器: ", cfg.Server, "\n令牌: ", token,
			"\nffmpeg: ", cfg.FFmpeg, "\n\n修改: 翻唱设置 服务器|令牌 <值>"))
		return
	}
	mu.Lock()
	switch m[1] {
	case "服务器":
		cur.Server = strings.TrimRight(m[2], "/")
	case "令牌":
		cur.Token = m[2]
	}
	c := cur
	mu.Unlock()
	if err := saveConfig(&c); err != nil {
		ctx.SendChain(message.Text("保存失败: ", err))
		return
	}
	ctx.SendChain(message.Text("已设置", m[1], "并保存"))
}

// handleNeteaseLogin 扫码登录网易云（超管）：发二维码 → 轮询状态 → 报告结果
func handleNeteaseLogin(ctx *zero.Ctx) {
	unikey, pngB64, err := qrLoginStart()
	if err != nil {
		ctx.SendChain(message.Text("生成登录二维码失败: ", err))
		return
	}
	png, err := base64.StdEncoding.DecodeString(pngB64)
	if err != nil {
		ctx.SendChain(message.Text("二维码解码失败: ", err))
		return
	}
	// base64 直传：NapCat 对 file:// 本机路径解析不稳定（ENOENT）
	ctx.SendChain(message.Text("请使用网易云音乐 APP 扫码登录 (5 分钟内有效):"),
		message.Image("base64://"+base64.StdEncoding.EncodeToString(png)))
	scanned := false
	hinted := false
	var scannedAt time.Time
	deadline := time.Now().Add(5 * time.Minute)
	for time.Now().Before(deadline) {
		time.Sleep(2 * time.Second)
		state, _, err := qrLoginState(unikey)
		if err != nil {
			continue
		}
		switch state {
		case "scanned":
			if !scanned {
				scanned = true
				scannedAt = time.Now()
				ctx.SendChain(message.Text("已扫码, 请在手机上确认登录"))
			} else if !hinted && time.Since(scannedAt) > 90*time.Second {
				// 网易云偶发确认不生效（状态一直停在已扫码），提示重试
				hinted = true
				ctx.SendChain(message.Text("仍未收到确认结果, 请在手机上重新确认; 若多次无反应请重发「网易云登录」换一张二维码"))
			}
		case "success":
			// 同步登录态给聚合解析插件 (共享 cookie, 免二次扫码)
			syncSharedCookie()
			if acc, e := getNeteaseStatus(); e == nil && acc != nil {
				ctx.SendChain(message.Text("网易云登录成功: ", acc.Nickname, ", VIP 歌曲已解锁"))
			} else {
				ctx.SendChain(message.Text("网易云登录成功"))
			}
			return
		case "expired":
			ctx.SendChain(message.Text("二维码已过期, 请重新发送「网易云登录」"))
			return
		}
	}
	ctx.SendChain(message.Text("等待超时, 未收到登录成功结果, 请重发「网易云登录」重试"))
}

// handleNeteaseLogout 退出网易云登录（超管）
func handleNeteaseLogout(ctx *zero.Ctx) {
	if err := neteaseLogout(); err != nil {
		ctx.SendChain(message.Text("退出失败: ", err))
		return
	}
	// 同步清除聚合解析插件的共享登录态
	_ = os.Remove(sharedCookiePath)
	ctx.SendChain(message.Text("已退出网易云登录"))
}

// sharedCookiePath 聚合解析插件 (linkparse) 的共享网易云 cookie 文件
var sharedCookiePath = filepath.Join("data", "netease_cookie.json")

// syncSharedCookie 从 SVC Fusion 配置读取 MUSIC_U, 写入共享 cookie 文件供 linkparse 使用
func syncSharedCookie() {
	musicU := readSvcCookie()
	if musicU == "" {
		return
	}
	type sharedCookie struct {
		Cookie    string `json:"cookie"`
		Nickname  string `json:"nickname"`
		LoginTime int64  `json:"login_time"`
	}
	c := sharedCookie{Cookie: musicU, LoginTime: time.Now().Unix()}
	if acc, e := getNeteaseStatus(); e == nil && acc != nil {
		c.Nickname = acc.Nickname
	}
	if data, err := json.MarshalIndent(c, "", "  "); err == nil {
		_ = os.MkdirAll(filepath.Dir(sharedCookiePath), 0o755)
		_ = os.WriteFile(sharedCookiePath, data, 0o644)
	}
}

// readSvcCookie 从 SVC Fusion 配置读取 netease.cookie (MUSIC_U=xxx)
func readSvcCookie() string {
	for _, p := range []string{
		`D:\Program Files\SVC Fusion\project\aicover_config.json`,
		`C:\Program Files\SVC Fusion\project\aicover_config.json`,
		filepath.Join("project", "aicover_config.json"),
	} {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var cfg struct {
			Netease struct {
				Cookie string `json:"cookie"`
			} `json:"netease"`
		}
		if json.Unmarshal(data, &cfg) != nil {
			continue
		}
		if cfg.Netease.Cookie != "" {
			return cfg.Netease.Cookie
		}
	}
	return ""
}

// ---------- 语音文件服务与缓存 ----------

// startFileServer 启动语音文件下载服务: /aicover/<slug>/<文件名>。
// NapCat 与本机不在同一台机器, 语音用 http:// URL 发送由 NapCat 自行下载,
// 避免 CQ 码与控制台日志刷出整段 base64 (占空间且拖慢发送)。
func startFileServer() {
	mu.RLock()
	port, slug := cur.HTTPPort, cur.Slug
	mu.RUnlock()
	if port == 0 || slug == "" {
		return
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/aicover/", func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(parts) != 3 || parts[1] != slug {
			http.NotFound(w, r)
			return
		}
		// 只允许取缓存目录下的文件 (Base 防目录穿越)
		name := filepath.Base(parts[2])
		p := filepath.Join(cacheDir, name)
		if _, err := os.Stat(p); err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "audio/wav")
		if strings.HasSuffix(name, ".mp3") {
			w.Header().Set("Content-Type", "audio/mpeg")
		}
		http.ServeFile(w, r, p)
	})
	logrus.Infof("[aicover] 语音文件服务已监听 :%d (语音经 URL 发送, 不再刷 base64 日志)", port)
	go func() {
		if err := http.ListenAndServe(fmt.Sprintf(":%d", port), mux); err != nil {
			logrus.Warnf("[aicover] 语音文件服务启动失败: %v, 语音将回退 base64 直传", err)
		}
	}()
}

// fileURL 生成语音文件的 HTTP 下载地址 (文件服务未启用或拿不到局域网 IP 时返回空)
func fileURL(path string) string {
	mu.RLock()
	port, slug := cur.HTTPPort, cur.Slug
	mu.RUnlock()
	if port == 0 || slug == "" {
		return ""
	}
	ip := lanIP()
	if ip == "" {
		return ""
	}
	return fmt.Sprintf("http://%s:%d/aicover/%s/%s",
		ip, port, slug, url.PathEscape(filepath.Base(path)))
}

// lanIP 探测本机局域网 IP (NapCat 在另一台机器, 127.0.0.1 对其不可达)
func lanIP() string {
	// 1. 优先取与翻唱服务通信所用的本机地址
	if u, err := url.Parse(getConfig().Server); err == nil && u.Host != "" {
		if conn, err := net.Dial("udp", u.Host); err == nil {
			ip := conn.LocalAddr().(*net.UDPAddr).IP.String()
			conn.Close()
			if ip != "127.0.0.1" && ip != "::1" {
				return ip
			}
		}
	}
	// 2. 翻唱服务在本机时(127.0.0.1): 按默认路由取出口网卡地址 (UDP 连接不会真正发包)
	if conn, err := net.Dial("udp", "8.8.8.8:80"); err == nil {
		ip := conn.LocalAddr().(*net.UDPAddr).IP.String()
		conn.Close()
		if ip != "127.0.0.1" && ip != "::1" {
			return ip
		}
	}
	// 3. 兜底: 取第一块非回环网卡的 IPv4
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok && !ipn.IP.IsLoopback() && ipn.IP.To4() != nil {
			return ipn.IP.String()
		}
	}
	return ""
}

// sendAudio 发送语音: 优先 HTTP URL (NapCat 自行下载, 控制台不再刷 base64), 失败回退 base64 直传
func sendAudio(ctx *zero.Ctx, path string) {
	if u := fileURL(path); u != "" {
		// 大语音偶发发送超时, 重试一次
		for attempt := 0; attempt < 2; attempt++ {
			if attempt > 0 {
				time.Sleep(2 * time.Second)
			}
			if id := ctx.SendChain(message.Record(u)); id.ID() != 0 {
				return
			}
		}
		logrus.Warn("[aicover] URL 方式发送语音失败, 回退 base64 直传")
	}
	// base64 直传兜底：NapCat 对 file:// 本机路径解析不稳定（ENOENT），base64 与宿主无关
	data, err := os.ReadFile(path)
	if err != nil {
		ctx.SendChain(message.Text("读取语音文件失败: ", err))
		return
	}
	record := "base64://" + base64.StdEncoding.EncodeToString(data)
	if id := ctx.SendChain(message.Record(record)); id.ID() == 0 {
		ctx.SendChain(message.Text("语音发送失败, 可能文件过大或被风控"))
	}
}

// newSlug 生成文件服务访问密钥
func newSlug() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// cacheKey 翻唱缓存键: 歌曲 ID + 声线模型 + 变调
func cacheKey(songID int64, model string, keychange int) string {
	sum := md5.Sum([]byte(fmt.Sprintf("%d|%s|%d", songID, model, keychange)))
	return hex.EncodeToString(sum[:])
}

// findCache 查找缓存成品 (优先 mp3, 其次 wav)
func findCache(key string) string {
	for _, ext := range []string{".mp3", ".wav"} {
		p := filepath.Join(cacheDir, key+ext)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// coverMeta 翻唱成品缓存元信息（「音乐列表」展示用）
type coverMeta struct {
	SongID    int64  `json:"song_id"`
	Name      string `json:"name"`
	Artists   string `json:"artists"`
	Model     string `json:"model"`
	Keychange int    `json:"keychange"`
}

// cacheEntry 缓存目录中的一项翻唱成品
type cacheEntry struct {
	Key     string
	Path    string
	ModTime time.Time
	Meta    coverMeta
}

// saveCache 成品存入缓存, 同歌曲+同模型+同变调下次直接发送; 元信息 JSON 供「音乐列表」展示
func saveCache(key, audio string, meta coverMeta) {
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return
	}
	data, err := os.ReadFile(audio)
	if err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(cacheDir, key+strings.ToLower(filepath.Ext(audio))), data, 0o644)
	if m, e := json.Marshal(meta); e == nil {
		_ = os.WriteFile(filepath.Join(cacheDir, key+".json"), m, 0o644)
	}
}

// listCache 列出缓存中的翻唱成品 (按缓存时间倒序)
func listCache() []cacheEntry {
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		return nil
	}
	var out []cacheEntry
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		var m coverMeta
		data, err := os.ReadFile(filepath.Join(cacheDir, e.Name()))
		if err != nil || json.Unmarshal(data, &m) != nil || m.Name == "" {
			continue
		}
		key := strings.TrimSuffix(e.Name(), ".json")
		p := filepath.Join(cacheDir, key+".mp3")
		if _, err = os.Stat(p); err != nil {
			p = filepath.Join(cacheDir, key+".wav")
			if _, err = os.Stat(p); err != nil {
				continue
			}
		}
		ainfo, err := os.Stat(p)
		if err != nil {
			continue
		}
		out = append(out, cacheEntry{Key: key, Path: p, ModTime: ainfo.ModTime(), Meta: m})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ModTime.After(out[j].ModTime) })
	return out
}

// sendCoverFile 以文件消息发送翻唱音频 (语音之外的音频文件)
func sendCoverFile(ctx *zero.Ctx, path string) {
	name := filepath.Base(path)
	if u := fileURL(path); u != "" {
		if id := ctx.SendChain(message.File(u, name)); id.ID() != 0 {
			return
		}
		ctx.SendChain(message.Text("文件发送失败, 尝试 base64 直传..."))
	}
	data, err := os.ReadFile(path)
	if err != nil {
		ctx.SendChain(message.Text("读取音频文件失败: ", err))
		return
	}
	if id := ctx.SendChain(message.File("base64://"+base64.StdEncoding.EncodeToString(data), name)); id.ID() == 0 {
		ctx.SendChain(message.Text("文件发送失败, 可能文件过大或被风控"))
	}
}

// handleMusicList 音乐列表: 查看已翻唱歌曲, 回复序号发送语音+音频文件
func handleMusicList(ctx *zero.Ctx) {
	entries := listCache()
	if len(entries) == 0 {
		ctx.SendChain(message.Text("还没有翻唱记录, 先来一首「翻唱 歌名」吧"))
		return
	}
	if len(entries) > 20 {
		entries = entries[:20]
	}
	var b strings.Builder
	b.WriteString("已翻唱的歌曲, 回复序号发送语音+文件(60秒内有效, 发送「取消」退出):\n")
	for i, e := range entries {
		b.WriteString(strconv.Itoa(i + 1))
		b.WriteString(". ")
		b.WriteString(e.Meta.Name)
		b.WriteString(" - ")
		b.WriteString(e.Meta.Artists)
		if e.Meta.Keychange != 0 {
			b.WriteString(" (")
			b.WriteString(signed(e.Meta.Keychange))
			b.WriteString(")")
		}
		b.WriteString(" ")
		b.WriteString(e.ModTime.Format("01-02 15:04"))
		b.WriteString("\n")
	}
	ctx.SendChain(message.Text(b.String()))

	next := zero.NewFutureEvent("message", 999, false, ctx.CheckSession())
	recv, cancel := next.Repeat()
	for {
		select {
		case <-time.After(60 * time.Second):
			cancel()
			ctx.SendChain(message.Text("选择超时, 已退出"))
			return
		case ct := <-recv:
			txt := strings.TrimSpace(ct.Event.Message.ExtractPlainText())
			if txt == "取消" {
				cancel()
				ctx.SendChain(message.Text("已退出"))
				return
			}
			n, e := strconv.Atoi(txt)
			if e != nil || n < 1 || n > len(entries) {
				ctx.SendChain(message.Text("请回复 1~", strconv.Itoa(len(entries)), " 的序号, 或发送「取消」"))
				continue
			}
			item := entries[n-1]
			cancel()
			ctx.SendChain(message.Text("发送翻唱: ", item.Meta.Name, " - ", item.Meta.Artists))
			sendAudio(ctx, item.Path)
			sendCoverFile(ctx, item.Path)
			return
		}
	}
}

// convertToMP3 用 ffmpeg 把 wav 转成 mp3（q:a 4 ≈ 160~190kbps），失败返回 false
func convertToMP3(wavPath string) (string, bool) {
	ff := getConfig().FFmpeg
	if ff == "" {
		return "", false
	}
	mp3Path := strings.TrimSuffix(wavPath, filepath.Ext(wavPath)) + ".mp3"
	cctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(cctx, ff, "-y", "-i", wavPath, "-codec:a", "libmp3lame", "-q:a", "4", mp3Path)
	if out, err := cmd.CombinedOutput(); err != nil {
		logrus.Warnf("[aicover] ffmpeg 转码失败: %v, %s", err, string(out))
		return "", false
	}
	return mp3Path, true
}

// msToDur 毫秒转 mm:ss
func msToDur(ms int64) string {
	if ms <= 0 {
		return ""
	}
	s := ms / 1000
	return fmt.Sprintf("%02d:%02d", s/60, s%60)
}

// stageText 任务阶段中文描述
func stageText(stage string) string {
	switch stage {
	case "queued":
		return "排队中"
	case "init":
		return "开始处理"
	case "load_model":
		return "加载模型"
	case "prepare":
		return "准备素材"
	case "separate":
		return "人声分离"
	case "preprocess":
		return "预处理"
	case "convert":
		return "AI 推理中"
	case "mix":
		return "混音合成"
	case "done":
		return "完成"
	}
	return stage
}

// pct 进度浮点转百分比文本
func pct(p float64) string {
	return strconv.Itoa(int(p*100+0.5)) + "%"
}

// signed 带符号数字文本（+2 / -2）
func signed(n int) string {
	if n > 0 {
		return "+" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}
