package aipainting

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"time"
)

// Config 是插件的全局配置，保存在 data/aipainting/config.json。
// 修改后可以用「#ap设置全局 key=value」热更新，无需重启。
type Config struct {
	APIBase         string  `json:"api_base"`                // Zerobot API 地址
	APIToken        string  `json:"api_token"`               // X-Zerobot-Token
	DefaultNegative string  `json:"default_negative"`        // 默认负面提示词
	DefaultSampler  string  `json:"default_sampler"`         // 默认采样器
	DefaultSteps    int     `json:"default_steps"`           // 默认迭代步数
	DefaultCFG      float64 `json:"default_cfg"`             // 默认提示词相关性
	DefaultWidth    int     `json:"default_width"`           // 默认宽（0 = 由 API 按竖图自动决定）
	DefaultHeight   int     `json:"default_height"`          // 默认高（0 = 由 API 按竖图自动决定）
	MaxN            int     `json:"max_n"`                   // 一次最多几张
	MaxSteps        int     `json:"max_steps"`               // 步数上限
	MaxSide         int     `json:"max_side"`                // 边长上限（仅用于提示，服务端会再裁一次）
	CooldownSeconds int     `json:"cooldown_seconds"`        // 同一用户绘图冷却秒数
	DailyLimit      int     `json:"daily_limit"`             // 每人每天最多绘图张数，0 = 不限制
	TimeoutSeconds  int     `json:"request_timeout_seconds"` // 单次请求超时
	Translate       bool    `json:"translate"`               // 是否让服务端翻译中文提示词
	SaveLocal       bool    `json:"save_local"`              // 是否把图片保存到本地目录
	LocalDir        string  `json:"local_dir"`               // 本地保存目录，空 = data/aipainting/images

	// 画质：生成后直接超分，比高清修复快一个数量级（6G 卡上性价最高）
	UpscaleAfter float64 `json:"upscale_after"` // 生成后放大倍数，0/1 = 不放大
	UpscaleModel string  `json:"upscale_model"` // 放大模型，默认 R-ESRGAN 4x+ Anime6B

	// 图片违规检测（不检测的话，机器人把擦边/露点图发到 QQ 容易封号）
	NSFWCheck        bool     `json:"nsfw_check"`         // 总开关：出图后、发送前逐张检查
	NSFWCheckInput   bool     `json:"nsfw_check_input"`   // 图生图/头像/放大前的输入图也检查
	NSFWBlockRatings []string `json:"nsfw_block_ratings"` // 拦截哪些 WD14 rating
	NSFWStrict       bool     `json:"nsfw_strict"`        // 检测器不可用时宁可错杀（默认放行并提示）

	// 金币消耗（签到获得，来自 plugin/wallet；0 = 不收费）
	CoinDraw        int `json:"coin_draw"`        // 每次绘图/重绘/再来一张/二次元的我
	CoinUpscale     int `json:"coin_upscale"`     // 每次大清晰术/高清化
	CoinInterrogate int `json:"coin_interrogate"` // 每次鉴赏/反推
}

func defaultConfig() Config {
	return Config{
		APIBase:          "http://127.0.0.1:7860",
		APIToken:         "zerobot-local-token",
		DefaultNegative:  "lowres, bad anatomy, bad hands, missing fingers, extra digit, fewer digits, worst quality, low quality, normal quality, jpeg artifacts, signature, watermark, username, blurry",
		DefaultSampler:   "DPM++ 2M Karras",
		DefaultSteps:     14,
		DefaultCFG:       7,
		DefaultWidth:     0,
		DefaultHeight:    0,
		MaxN:             2,
		MaxSteps:         40,
		MaxSide:          1536,
		CooldownSeconds:  10,
		DailyLimit:       0,
		TimeoutSeconds:   900,
		Translate:        true,
		UpscaleAfter:     2,
		UpscaleModel:     "R-ESRGAN 4x+ Anime6B",
		NSFWCheck:        true,
		NSFWCheckInput:   true,
		NSFWBlockRatings: []string{"questionable", "explicit"},
		CoinDraw:         10,
		CoinUpscale:      5,
		CoinInterrogate:  5,
	}
}

// UserSettings 是单个用户的默认绘图参数，对应「#ap设置默认」。
type UserSettings struct {
	Width       int     `json:"width"`
	Height      int     `json:"height"`
	Orientation string  `json:"orientation"`
	Steps       int     `json:"steps"`
	CFG         float64 `json:"cfg"`
	Sampler     string  `json:"sampler"`
	Negative    string  `json:"negative"`
}

// lastDraw 记录用户上一次绘图参数，用于「#再来一张」。
type lastDraw struct {
	Prompt      string  `json:"prompt"`
	Negative    string  `json:"negative"`
	Width       int     `json:"width"`
	Height      int     `json:"height"`
	Orientation string  `json:"orientation"`
	Steps       int     `json:"steps"`
	CFG         float64 `json:"cfg"`
	Sampler     string  `json:"sampler"`
	Denoise     float64 `json:"denoise"`
	Seed        int64   `json:"seed"`
	Image       bool    `json:"image"`
	UpdatedAt   int64   `json:"updated_at"`
}

type dailyCounter struct {
	Date  string `json:"date"`
	Count int    `json:"count"`
}

// store 负责所有持久化数据，文件都很小，直接整文件读写。
type store struct {
	mu      sync.RWMutex
	dir     string
	cfg     Config
	users   map[string]*UserSettings
	presets map[string]string
	daily   map[string]*dailyCounter
	last    map[string]lastDraw
	cd      map[string]time.Time
}

func newStore(dir string) *store {
	s := &store{
		dir:     dir,
		cfg:     defaultConfig(),
		users:   map[string]*UserSettings{},
		presets: map[string]string{},
		daily:   map[string]*dailyCounter{},
		last:    map[string]lastDraw{},
		cd:      map[string]time.Time{},
	}
	_ = os.MkdirAll(dir, 0o755)
	s.loadJSON("config.json", &s.cfg)
	s.loadJSON("users.json", &s.users)
	s.loadJSON("presets.json", &s.presets)
	// 缺省字段补齐
	base := defaultConfig()
	if s.cfg.APIBase == "" {
		s.cfg.APIBase = base.APIBase
	}
	if s.cfg.APIToken == "" {
		s.cfg.APIToken = base.APIToken
	}
	if s.cfg.MaxN <= 0 {
		s.cfg.MaxN = base.MaxN
	}
	if s.cfg.MaxSteps <= 0 {
		s.cfg.MaxSteps = base.MaxSteps
	}
	if s.cfg.TimeoutSeconds <= 0 {
		s.cfg.TimeoutSeconds = base.TimeoutSeconds
	}
	if s.cfg.DefaultSteps <= 0 {
		s.cfg.DefaultSteps = base.DefaultSteps
	}
	if s.cfg.DefaultCFG <= 0 {
		s.cfg.DefaultCFG = base.DefaultCFG
	}
	// 老配置文件没有超分字段，补上新默认值（有 upscale_model 就认为用户已配置过）
	if s.cfg.UpscaleModel == "" {
		s.cfg.UpscaleModel = base.UpscaleModel
		s.cfg.UpscaleAfter = base.UpscaleAfter
	}
	// 老配置文件没有金币字段，三个都为 0 时补上默认费用
	if s.cfg.CoinDraw == 0 && s.cfg.CoinUpscale == 0 && s.cfg.CoinInterrogate == 0 {
		s.cfg.CoinDraw = base.CoinDraw
		s.cfg.CoinUpscale = base.CoinUpscale
		s.cfg.CoinInterrogate = base.CoinInterrogate
	}
	if s.cfg.DefaultSampler == "" {
		s.cfg.DefaultSampler = base.DefaultSampler
	}
	s.saveJSON("config.json", s.cfg)
	return s
}

func (s *store) path(name string) string {
	return filepath.Join(s.dir, name)
}

func (s *store) loadJSON(name string, out any) {
	data, err := os.ReadFile(s.path(name))
	if err != nil {
		return
	}
	_ = json.Unmarshal(data, out)
}

func (s *store) saveJSON(name string, value any) {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(s.path(name), data, 0o644)
}

// Config 返回全局配置副本。
func (s *store) Config() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg
}

// UpdateConfig 修改全局配置并落盘，返回修改后的副本。
func (s *store) UpdateConfig(fn func(*Config)) Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(&s.cfg)
	s.saveJSON("config.json", s.cfg)
	return s.cfg
}

func (s *store) userKey(uid int64) string { return strconv.FormatInt(uid, 10) }

// Settings 返回用户默认参数，未设置时返回零值。
func (s *store) Settings(uid int64) UserSettings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if u, ok := s.users[s.userKey(uid)]; ok {
		return *u
	}
	return UserSettings{}
}

// UpdateSettings 修改用户默认参数并落盘。
func (s *store) UpdateSettings(uid int64, fn func(*UserSettings)) UserSettings {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := s.userKey(uid)
	u, ok := s.users[key]
	if !ok {
		u = &UserSettings{}
		s.users[key] = u
	}
	fn(u)
	s.saveJSON("users.json", s.users)
	return *u
}

// ResetSettings 清空用户默认参数。
func (s *store) ResetSettings(uid int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.users, s.userKey(uid))
	s.saveJSON("users.json", s.users)
}

// Presets 返回预设提示词副本。
func (s *store) Presets() map[string]string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]string, len(s.presets))
	for k, v := range s.presets {
		out[k] = v
	}
	return out
}

// PresetNames 返回排序后的预设名。
func (s *store) PresetNames() []string {
	names := make([]string, 0, len(s.presets))
	s.mu.RLock()
	for name := range s.presets {
		names = append(names, name)
	}
	s.mu.RUnlock()
	sort.Strings(names)
	return names
}

func (s *store) Preset(name string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	v, ok := s.presets[name]
	return v, ok
}

func (s *store) AddPreset(name, prompt string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.presets[name] = prompt
	s.saveJSON("presets.json", s.presets)
}

func (s *store) DeletePreset(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.presets[name]
	if ok {
		delete(s.presets, name)
		s.saveJSON("presets.json", s.presets)
	}
	return ok
}

// Remember 记录上一次绘图参数。
func (s *store) Remember(uid int64, d lastDraw) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d.UpdatedAt = time.Now().Unix()
	s.last[s.userKey(uid)] = d
}

func (s *store) Last(uid int64) (lastDraw, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	d, ok := s.last[s.userKey(uid)]
	return d, ok
}

// AllowDraw 检查冷却与每日限额，通过则占用一次额度。
func (s *store) AllowDraw(uid int64, cfg Config) (bool, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := s.userKey(uid)
	now := time.Now()
	if cfg.CooldownSeconds > 0 {
		if t, ok := s.cd[key]; ok {
			if remain := time.Duration(cfg.CooldownSeconds)*time.Second - now.Sub(t); remain > 0 {
				return false, strconv.Itoa(int(remain.Seconds())+1) + " 秒后才能再次绘图"
			}
		}
	}
	if cfg.DailyLimit > 0 {
		today := now.Format("2006-01-02")
		c := s.daily[key]
		if c == nil || c.Date != today {
			c = &dailyCounter{Date: today}
			s.daily[key] = c
		}
		if c.Count >= cfg.DailyLimit {
			return false, "今天的绘图次数已用完（上限 " + strconv.Itoa(cfg.DailyLimit) + " 次）"
		}
		c.Count++
	}
	s.cd[key] = now
	return true, ""
}
