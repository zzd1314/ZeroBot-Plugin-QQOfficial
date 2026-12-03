// owner_status.go 主人状态命令层：调用本机米环数据监测 API（步数/心率/睡眠），
// 交给 owner_render.go 渲染为横屏毛玻璃卡片后发群。
//
// 命令（免 @ 直接触发，按群启用状态过滤）：
//
//	主人状态                实时健康状态横屏长图
//	主人状态设置 <密码> [API地址]   （超级用户）修改看板密码与 API 地址，即改即存
package aifalse

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/FloatTech/gg/factory"
	"github.com/FloatTech/zbputils/control"
	"github.com/sirupsen/logrus"
	"github.com/tidwall/gjson"
	zero "github.com/wdvxdr1123/ZeroBot"
	"github.com/wdvxdr1123/ZeroBot/message"
)

// ownerCfgT 米环数据 API 配置（持久化到 data/aifalse/owner.json）
type ownerCfgT struct {
	APIBase  string `json:"api_base"` // 服务地址，默认 http://127.0.0.1:3000
	Password string `json:"password"` // 看板密码 = 米环服务 config.json 的 adminPassword
}

// 米环数据监测服务的本机安装配置，首次使用时自动读取密码免手工设置
const ownerExternalCfg = `C:\Users\Administrator\Desktop\米环数据监测\server\config.json`

const ownerCfgName = "owner.json"

var (
	ownerCfgMu sync.Mutex
	ownerCfg   = ownerCfgT{APIBase: "http://127.0.0.1:3000"}
	ownerCfgOK bool // owner.json 是否已成功加载过

	// 登录 token 缓存（有效期 7 天，这里 6 天内直接复用）
	ownerTokMu   sync.Mutex
	ownerToken   string
	ownerTokTime time.Time
)

// loadOwnerCfg 读取配置；owner.json 不存在时尝试从米环服务安装目录自动引导
func loadOwnerCfg() ownerCfgT {
	ownerCfgMu.Lock()
	defer ownerCfgMu.Unlock()
	if ownerCfgOK {
		return ownerCfg
	}
	if dataFolder != "" {
		if b, err := os.ReadFile(filepath.Join(dataFolder, ownerCfgName)); err == nil {
			var cfg ownerCfgT
			if json.Unmarshal(b, &cfg) == nil && cfg.Password != "" {
				if cfg.APIBase == "" {
					cfg.APIBase = "http://127.0.0.1:3000"
				}
				ownerCfg = cfg
				ownerCfgOK = true
				return ownerCfg
			}
		}
	}
	// 首次使用：从米环数据监测服务安装目录读 adminPassword（读不到则保持空，等待主人状态设置命令）
	if b, err := os.ReadFile(ownerExternalCfg); err == nil {
		pass := gjson.GetBytes(b, "adminPassword").String()
		port := gjson.GetBytes(b, "port").Int()
		if pass != "" {
			ownerCfg.Password = pass
			if port > 0 && port != 80 {
				ownerCfg.APIBase = fmt.Sprintf("http://127.0.0.1:%d", port)
			}
			saveOwnerCfgLocked()
		}
	}
	ownerCfgOK = true
	return ownerCfg
}

// saveOwnerCfgLocked 原子写盘（须持有 ownerCfgMu）
func saveOwnerCfgLocked() {
	if dataFolder == "" {
		return
	}
	b, err := json.Marshal(ownerCfg)
	if err != nil {
		return
	}
	tmp := filepath.Join(dataFolder, ownerCfgName+".tmp")
	if err = os.WriteFile(tmp, b, 0644); err != nil {
		logrus.Warnln("[aifalse] 保存主人状态配置失败:", err)
		return
	}
	_ = os.Rename(tmp, filepath.Join(dataFolder, ownerCfgName))
}

// ownerLogin 用看板密码换取 token
func ownerLogin(cfg ownerCfgT) (string, error) {
	body, _ := json.Marshal(map[string]string{"password": cfg.Password})
	resp, err := httpClient.Post(cfg.APIBase+"/api/login", "application/json", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("服务不可达(%s)", cfg.APIBase)
	}
	defer resp.Body.Close()
	buf, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusUnauthorized {
			return "", fmt.Errorf("密码错误")
		}
		return "", fmt.Errorf("登录失败 HTTP %d", resp.StatusCode)
	}
	tok := gjson.GetBytes(buf, "token").String()
	if tok == "" {
		return "", fmt.Errorf("登录响应无 token")
	}
	return tok, nil
}

// getOwnerToken 取缓存 token，过期则重新登录
func getOwnerToken(cfg ownerCfgT) (string, error) {
	ownerTokMu.Lock()
	defer ownerTokMu.Unlock()
	if ownerToken != "" && time.Since(ownerTokTime) < 6*24*time.Hour {
		return ownerToken, nil
	}
	tok, err := ownerLogin(cfg)
	if err != nil {
		return "", err
	}
	ownerToken = tok
	ownerTokTime = time.Now()
	return tok, nil
}

// ownerGet 带 Bearer 鉴权的 GET，401 时重登一次重试
func ownerGet(cfg ownerCfgT, path string, out interface{}) error {
	do := func(tok string) (int, []byte, error) {
		req, err := http.NewRequest(http.MethodGet, cfg.APIBase+path, nil)
		if err != nil {
			return 0, nil, err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := httpClient.Do(req)
		if err != nil {
			return 0, nil, fmt.Errorf("服务不可达(%s)", cfg.APIBase)
		}
		defer resp.Body.Close()
		buf, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return resp.StatusCode, buf, err
	}
	tok, err := getOwnerToken(cfg)
	if err != nil {
		return err
	}
	code, buf, err := do(tok)
	if err == nil && code == http.StatusUnauthorized { // token 失效：重登一次
		ownerTokMu.Lock()
		ownerToken = ""
		ownerTokMu.Unlock()
		if tok, err = getOwnerToken(cfg); err != nil {
			return err
		}
		code, buf, err = do(tok)
	}
	if err != nil {
		return err
	}
	if code == http.StatusUnauthorized {
		return fmt.Errorf("密码错误")
	}
	if code != http.StatusOK {
		return fmt.Errorf("HTTP %d", code)
	}
	return json.Unmarshal(buf, out)
}

// ---------- 米环 API 数据结构 ----------

type mibandSummary struct {
	Now        int64 `json:"now"`
	Online     bool  `json:"online"`
	LastReport struct {
		Ts          int64  `json:"ts"`
		Source      string `json:"source"`
		Steps       int    `json:"steps"`
		HR          int    `json:"hr"`
		BandBattery *int   `json:"band_battery"`
	} `json:"lastReport"`
	Today struct {
		Steps    int     `json:"steps"`
		Distance float64 `json:"distance"`
		Calories float64 `json:"calories"`
	} `json:"today"`
	HR struct {
		Latest   int     `json:"latest"`
		LatestTs int64   `json:"latestTs"`
		Avg24    float64 `json:"avg24"`
		Min24    int     `json:"min24"`
		Max24    int     `json:"max24"`
		Cnt24    int     `json:"cnt24"`
	} `json:"hr"`
	Sleep struct {
		StartTs int64 `json:"start_ts"`
		EndTs   int64 `json:"end_ts"`
		Deep    int   `json:"deep"`
		Light   int   `json:"light"`
		Rem     int   `json:"rem"`
		Awake   int   `json:"awake"`
		Score   *int  `json:"score"`
	} `json:"sleep"`
	StepGoal int `json:"stepGoal"`
}

type mibandStep struct {
	Date     string  `json:"date"`
	Steps    int     `json:"steps"`
	Distance float64 `json:"distance"`
	Calories float64 `json:"calories"`
}

type mibandHRPoint struct {
	Ts    int64 `json:"ts"`
	Value int   `json:"value"`
}

type mibandSleep struct {
	StartTs int64  `json:"start_ts"`
	EndTs   int64  `json:"end_ts"`
	Deep    int    `json:"deep"`
	Light   int    `json:"light"`
	Rem     int    `json:"rem"`
	Awake   int    `json:"awake"`
	Score   *int   `json:"score"`
	Date    string `json:"date"`
}

// mibandHistory 上报明细（/api/history）
type mibandHistory struct {
	ID            int64   `json:"id"`
	Ts            int64   `json:"ts"`
	Source        string  `json:"source"`
	Steps         *int    `json:"steps"`
	Distance      float64 `json:"distance"`
	Calories      float64 `json:"calories"`
	HR            *int    `json:"hr"`
	BandBattery   *int    `json:"band_battery"`
	PhoneBattery  *int    `json:"phone_battery"`
	PhoneCharging int     `json:"phone_charging"`
}

// fetchOwnerData 并行拉取 summary / 24h 心率 / 近 7 日步数 / 最近 14 次睡眠 / 最近上报记录
func fetchOwnerData() (*ownerRenderData, error) {
	cfg := loadOwnerCfg()
	var (
		sum   mibandSummary
		hrs   []mibandHRPoint
		steps []mibandStep
		slps  []mibandSleep
		hist  []mibandHistory
		eSum  error
		wg    sync.WaitGroup
	)
	wg.Add(5)
	go func() { defer wg.Done(); eSum = ownerGet(cfg, "/api/summary", &sum) }()
	go func() { defer wg.Done(); _ = ownerGet(cfg, "/api/hr?hours=24", &hrs) }()
	go func() { defer wg.Done(); _ = ownerGet(cfg, "/api/steps?days=7", &steps) }()
	go func() { defer wg.Done(); _ = ownerGet(cfg, "/api/sleep?limit=14", &slps) }()
	go func() { defer wg.Done(); _ = ownerGet(cfg, "/api/history?limit=10", &hist) }()
	wg.Wait()
	if eSum != nil {
		return nil, eSum
	}
	d := &ownerRenderData{Sum: &sum, HRPoints: hrs, Steps: steps, SleepList: slps, History: hist}
	if len(slps) > 0 {
		d.Sleep = &slps[0]
	} else if sum.Sleep.StartTs > 0 { // summary 里也带最近一次睡眠，兜底
		d.Sleep = &mibandSleep{
			StartTs: sum.Sleep.StartTs, EndTs: sum.Sleep.EndTs,
			Deep: sum.Sleep.Deep, Light: sum.Sleep.Light, Rem: sum.Sleep.Rem, Awake: sum.Sleep.Awake,
			Score: sum.Sleep.Score,
		}
	}
	return d, nil
}

func init() {
	c, ok := control.Lookup("aifalse")
	if !ok {
		logrus.Warnln("[aifalse] 未找到插件控制句柄，主人状态命令未注册")
		return
	}
	// 与 zbputils engine prehandler 相同的按群启用过滤（含黑名单/封禁检查）
	gate := func(ctx *zero.Ctx) bool {
		return c.Handler(ctx.Event.GroupID, ctx.Event.UserID)
	}

	zero.OnRegex(`^主人状态$`, gate).SetBlock(true).
		Handle(func(ctx *zero.Ctx) {
			setDaylight()
			d, err := fetchOwnerData()
			if err != nil {
				if strings.Contains(err.Error(), "密码错误") {
					ctx.SendChain(message.Text("ERROR: 米环看板密码错误，请超管用「主人状态设置 <密码> [API地址]」设置"))
					return
				}
				cfg := loadOwnerCfg()
				ctx.SendChain(message.Text("ERROR: 米环数据服务未启动或不可达（", cfg.APIBase, "）：", err))
				return
			}
			img, err := renderOwnerCard(d)
			if err != nil {
				ctx.SendChain(message.Text("ERROR: ", err))
				return
			}
			png, err := factory.ToBytes(img)
			if err != nil {
				ctx.SendChain(message.Text("ERROR: ", err))
				return
			}
			sendPNG(ctx, png)
		})

	zero.OnRegex(`^主人状态设置\s*(\S+)(?:\s+(\S+))?$`, gate, zero.SuperUserPermission).SetBlock(true).
		Handle(func(ctx *zero.Ctx) {
			m := ctx.State["regex_matched"].([]string)
			ownerCfgMu.Lock()
			ownerCfg.Password = m[1]
			if len(m) > 2 && m[2] != "" {
				ownerCfg.APIBase = strings.TrimRight(m[2], "/")
			}
			saveOwnerCfgLocked()
			ownerCfgOK = true
			ownerCfgMu.Unlock()
			// 密码变更后强制重登
			ownerTokMu.Lock()
			ownerToken = ""
			ownerTokMu.Unlock()
			cfg := loadOwnerCfg()
			if _, err := getOwnerToken(cfg); err != nil {
				ctx.SendChain(message.Text("配置已保存，但验证失败：", err))
				return
			}
			ctx.SendChain(message.Text("主人状态配置已保存并验证成功：", cfg.APIBase))
		})
}
