// Package imgreview 对 QQ 官方机器人发出的图片进行内容审核。
// 通过 official.SetOutboundImageAuditor 注册发送前钩子，违规图片直接拦截、不发送。
//
// 默认使用本地 Zerobot API 的 WD14 审核接口（与 aipainting 插件相同）：
// POST http://127.0.0.1:7860/zerobot/v1/nsfw-check
// 本地服务不可用时回退百度内容审核（若已配置 Key），都不可用则放行。
package imgreview

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Baidu-AIP/golang-sdk/aip/censor"
	log "github.com/sirupsen/logrus"

	"github.com/FloatTech/ZeroBot-Plugin/driver/official"
	ctrl "github.com/FloatTech/zbpctrl"
	"github.com/FloatTech/zbputils/control"
	zero "github.com/wdvxdr1123/ZeroBot"
	"github.com/wdvxdr1123/ZeroBot/message"
)

const helpText = `图片审核
- 图片审核：查看当前状态
- 图片审核 开启 / 关闭：开启或关闭机器人出站图片审核（需群管理员）
- 图片审核 本地 开启 / 关闭：启用或停用本地 WD14 审核
- 图片审核 本地 [地址] [Token]：设置本地审核服务（默认 http://127.0.0.1:7860，仅超级用户）
- 图片审核 配置 [API Key] [Secret Key]：配置百度审核兜底密钥（仅超级用户）
- 默认优先调用本机 Zerobot API 的 /zerobot/v1/nsfw-check（与 ai 绘图插件相同）
- 本地服务异常时回退百度；两者都不可用时放行，避免消息链路被卡住`

const (
	// localAuditTimeout 本地审核（含下载图片）的单次超时
	localAuditTimeout = 8 * time.Second
	// baiduAuditTimeout 百度审核的单次超时
	baiduAuditTimeout = 5 * time.Second

	defaultLocalURL   = "http://127.0.0.1:7860"
	defaultLocalToken = "zerobot-local-token"
)

type config struct {
	Enabled      bool     `json:"enabled"`       // 总开关
	LocalEnabled *bool    `json:"local_enabled"` // 本地 WD14 审核；nil 视为开启
	LocalURL     string   `json:"local_url"`     // Zerobot API 地址
	LocalToken   string   `json:"local_token"`   // X-Zerobot-Token
	BlockRatings []string `json:"block_ratings"` // 拦截的 WD14 rating
	Key1         string   `json:"key1"`          // 百度兜底 Key
	Key2         string   `json:"key2"`
}

var (
	cfgMu   sync.Mutex
	cfg     config
	cfgPath string

	localClient = &http.Client{Timeout: localAuditTimeout}

	// localDownUntil 本地审核服务熔断截止时间（Unix 秒）：
	// 服务不可用时 30 秒内直接走兜底，避免每条消息都等待超时。
	localDownUntil atomic.Int64
)

func init() {
	en := control.AutoRegister(&ctrl.Options[*zero.Ctx]{
		DisableOnDefault:  false,
		Brief:             "出站图片内容审核（本地 WD14 / 百度兜底）",
		Help:              helpText,
		PrivateDataFolder: "imgreview",
	})
	cfgPath = filepath.Join(en.DataFolder(), "config.json")
	loadConfig()
	official.SetOutboundImageAuditor(auditImage)

	en.OnRegex(`^\s*[/／]?\s*图片审核\s*(.*)$`).SetBlock(true).Handle(onCommand)
}

func loadConfig() {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	if b, err := os.ReadFile(cfgPath); err == nil {
		_ = json.Unmarshal(b, &cfg)
	}
	// 未单独配置本地审核地址时，复用 ai 绘图插件的 Zerobot API 地址
	if cfg.LocalURL == "" {
		var shared struct {
			APIBase  string `json:"api_base"`
			APIToken string `json:"api_token"`
		}
		if b, err := os.ReadFile(filepath.Join("data", "aipainting", "config.json")); err == nil {
			if json.Unmarshal(b, &shared) == nil {
				if shared.APIBase != "" {
					cfg.LocalURL = shared.APIBase
				}
				if cfg.LocalToken == "" && shared.APIToken != "" {
					cfg.LocalToken = shared.APIToken
				}
			}
		}
	}
	applyDefaultsLocked()
	// 未单独配置百度 Key 时，复用「百度内容审核」插件已保存的密钥作为兜底
	if cfg.Key1 == "" || cfg.Key2 == "" {
		var shared struct {
			Key1 string `json:"key1"`
			Key2 string `json:"key2"`
		}
		if b, err := os.ReadFile(filepath.Join("data", "baiduaudit", "config.json")); err == nil {
			if json.Unmarshal(b, &shared) == nil {
				if cfg.Key1 == "" {
					cfg.Key1 = shared.Key1
				}
				if cfg.Key2 == "" {
					cfg.Key2 = shared.Key2
				}
			}
		}
	}
}

func applyDefaultsLocked() {
	if cfg.LocalURL == "" {
		cfg.LocalURL = defaultLocalURL
	}
	if cfg.LocalToken == "" {
		cfg.LocalToken = defaultLocalToken
	}
	if cfg.BlockRatings == nil {
		cfg.BlockRatings = []string{"questionable", "explicit"}
	}
}

func saveConfigLocked() {
	_ = os.MkdirAll(filepath.Dir(cfgPath), 0o755)
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return
	}
	tmp := cfgPath + ".tmp"
	if err = os.WriteFile(tmp, b, 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, cfgPath)
}

func (c config) localOn() bool {
	if c.LocalEnabled == nil {
		return true
	}
	return *c.LocalEnabled
}

func onCommand(ctx *zero.Ctx) {
	arg := ""
	if m, ok := ctx.State["regex_matched"].([]string); ok && len(m) > 1 {
		arg = strings.TrimSpace(m[1])
	}
	fields := strings.Fields(arg)
	if len(fields) == 0 {
		ctx.SendChain(message.Text(statusText()))
		return
	}
	switch fields[0] {
	case "开启", "开", "on":
		if !zero.AdminPermission(ctx) {
			ctx.SendChain(message.Text("仅群管理员或机器人主人可以修改图片审核设置"))
			return
		}
		cfgMu.Lock()
		cfg.Enabled = true
		saveConfigLocked()
		cfgMu.Unlock()
		ctx.SendChain(message.Text("已开启出站图片审核。\n" + keyStatusText()))
	case "关闭", "关", "off":
		if !zero.AdminPermission(ctx) {
			ctx.SendChain(message.Text("仅群管理员或机器人主人可以修改图片审核设置"))
			return
		}
		cfgMu.Lock()
		cfg.Enabled = false
		saveConfigLocked()
		cfgMu.Unlock()
		ctx.SendChain(message.Text("已关闭出站图片审核，机器人图片将直接发送"))
	case "本地":
		if len(fields) < 2 {
			ctx.SendChain(message.Text("本地审核：" + localStatusText()))
			return
		}
		if !zero.SuperUserPermission(ctx) {
			ctx.SendChain(message.Text("仅机器人超级用户可以配置审核服务"))
			return
		}
		switch fields[1] {
		case "开启", "开", "on":
			cfgMu.Lock()
			on := true
			cfg.LocalEnabled = &on
			saveConfigLocked()
			cfgMu.Unlock()
			ctx.SendChain(message.Text("已启用本地 WD14 审核。"))
		case "关闭", "关", "off":
			cfgMu.Lock()
			off := false
			cfg.LocalEnabled = &off
			saveConfigLocked()
			cfgMu.Unlock()
			ctx.SendChain(message.Text("已停用本地 WD14 审核，将只使用百度兜底（如已配置）。"))
		default:
			if len(fields) < 3 {
				ctx.SendChain(message.Text("用法：图片审核 本地 [地址] [Token]，例如\n图片审核 本地 http://127.0.0.1:7860 zerobot-local-token"))
				return
			}
			cfgMu.Lock()
			cfg.LocalURL = strings.TrimRight(fields[1], "/")
			cfg.LocalToken = fields[2]
			on := true
			cfg.LocalEnabled = &on
			saveConfigLocked()
			cfgMu.Unlock()
			ctx.SendChain(message.Text("本地审核服务已更新。\n" + localStatusText()))
		}
	case "档位":
		if !zero.AdminPermission(ctx) {
			ctx.SendChain(message.Text("仅群管理员或机器人主人可以修改图片审核设置"))
			return
		}
		if len(fields) < 2 {
			ctx.SendChain(message.Text("用法：图片审核 档位 宽松（仅拦 explicit）| 严格（questionable + explicit）"))
			return
		}
		var list []string
		switch fields[1] {
		case "宽松", "loose":
			list = []string{"explicit"}
		case "严格", "strict":
			list = []string{"questionable", "explicit"}
		default:
			ctx.SendChain(message.Text("用法：图片审核 档位 宽松|严格"))
			return
		}
		cfgMu.Lock()
		cfg.BlockRatings = list
		saveConfigLocked()
		cfgMu.Unlock()
		ctx.SendChain(message.Text("已切换拦截档位：" + strings.Join(list, "/")))
	case "配置":
		if !zero.SuperUserPermission(ctx) {
			ctx.SendChain(message.Text("仅机器人超级用户可以配置审核密钥"))
			return
		}
		if len(fields) < 3 {
			ctx.SendChain(message.Text("用法：图片审核 配置 [API Key] [Secret Key]"))
			return
		}
		cfgMu.Lock()
		cfg.Key1 = fields[1]
		cfg.Key2 = fields[2]
		saveConfigLocked()
		cfgMu.Unlock()
		ctx.SendChain(message.Text("百度兜底密钥已更新。\n" + keyStatusText()))
	default:
		ctx.SendChain(message.Text(statusText()))
	}
}

func statusText() string {
	cfgMu.Lock()
	enabled := cfg.Enabled
	cfgMu.Unlock()
	status := "已关闭"
	if enabled {
		status = "已开启"
	}
	return "出站图片审核：" + status + "\n" +
		"本地审核：" + localStatusText() + "\n" +
		keyStatusText() +
		"\n\n图片审核 开启 / 关闭\n图片审核 本地 开启 / 关闭\n图片审核 本地 [地址] [Token]\n图片审核 配置 [API Key] [Secret Key]"
}

func localStatusText() string {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	if !cfg.localOn() {
		return "已停用"
	}
	return fmt.Sprintf("已启用（%s，拦截 %s）", cfg.LocalURL, strings.Join(cfg.BlockRatings, "/"))
}

func keyStatusText() string {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	if cfg.Key1 == "" || cfg.Key2 == "" {
		return "百度兜底：未配置（本地服务不可用时放行）"
	}
	return "百度兜底：已配置"
}

// auditImage 是注册到官方驱动的出站图片审核器：返回 false 时图片被拦截。
func auditImage(img official.OutboundImage) bool {
	cfgMu.Lock()
	c := cfg
	cfgMu.Unlock()
	if !c.Enabled {
		return true
	}
	// 1) 本地 WD14 审核（与 ai 绘图插件同一个接口）
	if c.localOn() {
		if passed, decided := localCheck(c, img.File); decided {
			return passed
		}
	}
	// 2) 本地不可用时回退百度
	if c.Key1 != "" && c.Key2 != "" {
		return baiduCheckWithTimeout(c, img.File)
	}
	return true
}

// localCheck 调用本地 /zerobot/v1/nsfw-check。
// decided=false 表示本地服务不可用/未启用审核，交由兜底方案判断。
func localCheck(c config, file string) (passed, decided bool) {
	if time.Now().Unix() < localDownUntil.Load() {
		return true, false
	}
	b64, err := imageBase64(file)
	if err != nil {
		log.Warnf("[imgreview] 读取待审核图片失败，尝试兜底: %v", err)
		return true, false
	}
	payload := map[string]any{"image": b64}
	if len(c.BlockRatings) > 0 {
		payload["block_ratings"] = c.BlockRatings
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return true, false
	}
	url := strings.TrimRight(c.LocalURL, "/") + "/zerobot/v1/nsfw-check"
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return true, false
	}
	req.Header.Set("Content-Type", "application/json")
	if c.LocalToken != "" {
		req.Header.Set("X-Zerobot-Token", c.LocalToken)
	}
	resp, err := localClient.Do(req)
	if err != nil {
		localDownUntil.Store(time.Now().Add(30 * time.Second).Unix())
		log.Warnf("[imgreview] 本地审核服务不可用，30 秒内使用兜底: %v", err)
		return true, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		log.Warnf("[imgreview] 本地审核返回 %d", resp.StatusCode)
		return true, false
	}
	var out struct {
		OK           bool     `json:"ok"`
		Disabled     bool     `json:"disabled"`
		NSFW         bool     `json:"nsfw"`
		Blocked      bool     `json:"blocked"`
		Rating       string   `json:"rating"`
		BlockRatings []string `json:"block_ratings"`
		Error        string   `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		log.Warnf("[imgreview] 解析本地审核结果失败: %v", err)
		return true, false
	}
	localDownUntil.Store(0)
	if !out.OK || out.Disabled {
		return true, false
	}
	blocked := out.Blocked || out.NSFW
	if !blocked && ratingBlocked(out.Rating, out.BlockRatings) {
		blocked = true
	}
	if !blocked && ratingBlocked(out.Rating, c.BlockRatings) {
		blocked = true
	}
	if blocked {
		log.Infof("[imgreview] 本地审核拦截图片: rating=%s file=%.100s", out.Rating, file)
		return false, true
	}
	return true, true
}

// ratingBlocked 判断 WD14 rating 是否在拦截名单中
func ratingBlocked(rating string, list []string) bool {
	rating = strings.ToLower(strings.TrimSpace(rating))
	if rating == "" {
		return false
	}
	for _, r := range list {
		if strings.EqualFold(strings.TrimSpace(r), rating) {
			return true
		}
	}
	return false
}

// imageBase64 把图片统一转成纯 base64（本地接口要求）
func imageBase64(file string) (string, error) {
	switch {
	case strings.HasPrefix(file, "base64://"):
		return strings.TrimPrefix(file, "base64://"), nil
	case strings.HasPrefix(file, "http://") || strings.HasPrefix(file, "https://"):
		resp, err := localClient.Get(file)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return "", fmt.Errorf("下载图片返回 %d", resp.StatusCode)
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, 10<<20))
		if err != nil {
			return "", err
		}
		return base64.StdEncoding.EncodeToString(data), nil
	default:
		data, err := os.ReadFile(file)
		if err != nil {
			return "", err
		}
		return base64.StdEncoding.EncodeToString(data), nil
	}
}

// baiduCheckWithTimeout 带超时的百度审核：超时或异常放行
func baiduCheckWithTimeout(c config, file string) bool {
	done := make(chan bool, 1)
	go func() {
		done <- baiduCheck(c, file)
	}()
	select {
	case ok := <-done:
		return ok
	case <-time.After(baiduAuditTimeout):
		log.Warnln("[imgreview] 百度审核超时，已放行")
		return true
	}
}

// baiduCheck 调用百度图片审核：支持 http(s) 地址、base64:// 数据与本地文件。
func baiduCheck(c config, file string) (passed bool) {
	defer func() {
		if r := recover(); r != nil {
			log.Warnf("[imgreview] 审核请求异常，已放行: %v", r)
			passed = true
		}
	}()
	client := censor.NewClient(c.Key1, c.Key2)
	var raw string
	switch {
	case strings.HasPrefix(file, "http://") || strings.HasPrefix(file, "https://"):
		raw = client.ImgCensorUrl(file, nil)
	case strings.HasPrefix(file, "base64://"):
		raw = client.ImgCensor(strings.TrimPrefix(file, "base64://"), nil)
	default:
		data, err := os.ReadFile(file)
		if err != nil {
			log.Warnf("[imgreview] 读取待审核图片失败，已放行: %v", err)
			return true
		}
		raw = client.ImgCensor(base64.StdEncoding.EncodeToString(data), nil)
	}
	var res struct {
		ConclusionType int `json:"conclusionType"`
	}
	if err := json.Unmarshal([]byte(raw), &res); err != nil {
		log.Warnf("[imgreview] 解析审核结果失败，已放行: %.200s", raw)
		return true
	}
	if res.ConclusionType == 2 || res.ConclusionType == 3 {
		log.Infof("[imgreview] 百度审核拦截图片(conclusionType=%d): %.100s", res.ConclusionType, file)
		return false
	}
	return true
}
