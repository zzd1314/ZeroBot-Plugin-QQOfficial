// stats.go 数据总览统计核心：全局消息观察者 + 命令字典 + 资源采样 + 按日 JSON 持久化。
//
// 采集口径：
//   - 消息量/用户/群活跃：FirstPriority 全局观察者，每条消息精确计数
//   - 功能调用：观察者按「命令字典」前缀匹配归类到插件（与插件实际触发方式一致）
//   - 响应耗时：aifalse 自有命令精确计时 + bot 自发消息回显 FIFO 关联（近似端到端，OneBot 不回显时无数据）
//   - 渲染耗时：图片卡片渲染埋点（素材加载 / 绘制 / PNG 编码三段，对应 FCP/LCP 概念）
//   - 资源占用：复用 startCPUSampler 的 CPU 读数，另采系统内存与 bot 进程内存，逐时聚合
package aifalse

import (
	"encoding/json"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/mem"
	"github.com/sirupsen/logrus"
	zero "github.com/wdvxdr1123/ZeroBot"
	"github.com/wdvxdr1123/ZeroBot/message"
)

const (
	statsDirName        = "stats"          // data/aifalse/stats/
	respSampleCap       = 200              // 每命令每日响应耗时水库采样上限
	renderSampleCap     = 200              // 每日渲染样本上限
	renderStatsCap      = 64               // 汇总视图里每类卡片保留的样本数
	pendingCmdCap       = 8                // 回显关联 FIFO 队列长度
	stalePendingSec     = 90               // 命令消息过期秒数（超过则不再关联回显）
	flushInterval       = 3 * time.Minute  // 统计落盘周期
	retentionDays       = 90               // 统计文件保留天数
	resourceSampleEvery = 60 * time.Second // 资源采样周期
	echoMaxLatencySec   = 300              // 回显关联的响应耗时上限（秒），超过视为无效配对
)

// cmdStat 单命令当日调用统计
type cmdStat struct {
	Count int64 `json:"count"`
	Err   int64 `json:"err"`
}

// respStat 响应耗时统计（毫秒），Samples 为水库采样用于近似 p95
type respStat struct {
	Count   int64     `json:"count"`
	Sum     float64   `json:"sum"`
	Max     float64   `json:"max"`
	Samples []float32 `json:"samples"`
}

func (r *respStat) add(ms float64, rng *rand.Rand) {
	if ms < 0 {
		ms = 0
	}
	r.Count++
	r.Sum += ms
	if ms > r.Max {
		r.Max = ms
	}
	if len(r.Samples) < respSampleCap {
		r.Samples = append(r.Samples, float32(ms))
	} else if n := r.Count; rng != nil && int64(rng.Intn(int(n))) < respSampleCap {
		// 水库采样：以 cap/count 概率替换随机位置，保证任意时刻样本对全天均匀
		r.Samples[rng.Intn(respSampleCap)] = float32(ms)
	}
}

func (r *respStat) avg() float64 {
	if r.Count == 0 {
		return 0
	}
	return r.Sum / float64(r.Count)
}

func (r *respStat) p95() float64 {
	if len(r.Samples) == 0 {
		return 0
	}
	s := make([]float64, len(r.Samples))
	for i, v := range r.Samples {
		s[i] = float64(v)
	}
	sort.Float64s(s)
	// 最近邻排名法（nearest-rank）：取第 ceil(0.95*n) 个样本
	idx := int(math.Ceil(0.95*float64(len(s)))) - 1
	if idx >= len(s) {
		idx = len(s) - 1
	}
	if idx < 0 {
		idx = 0
	}
	return s[idx]
}

// renderSample 渲染耗时样本（毫秒）
type renderSample struct {
	Card   string  `json:"card"`
	Asset  float64 `json:"asset"`
	Draw   float64 `json:"draw"`
	Encode float64 `json:"encode"`
	Total  float64 `json:"total"`
}

// dayStats 单日统计，持久化为 data/aifalse/stats/YYYY-MM-DD.json
type dayStats struct {
	Date      string          `json:"date"`
	MsgTotal  int64           `json:"msg_total"`
	MsgHourly [24]int64       `json:"msg_hourly"`
	Users     map[int64]int64 `json:"users"`
	Groups    map[int64]int64 `json:"groups"`
	// GroupCmds 按群统计命令调用：群号 -> 命令 -> 次数
	GroupCmds map[int64]map[string]int64 `json:"group_cmds"`
	BotSent   int64                      `json:"bot_sent"`
	Cmds      map[string]*cmdStat        `json:"cmds"`
	Resp      map[string]*respStat       `json:"resp"`
	Renders   []renderSample             `json:"renders"`
	CPUSum    [24]float64                `json:"cpu_sum"`
	CPUN      [24]int64                  `json:"cpu_n"`
	MemSum    [24]float64                `json:"mem_sum"`
	MemN      [24]int64                  `json:"mem_n"`
	ProcSum   [24]float64                `json:"proc_sum"`
	ProcN     [24]int64                  `json:"proc_n"`
}

func newDayStats(date string) *dayStats {
	return &dayStats{
		Date:      date,
		Users:     map[int64]int64{},
		Groups:    map[int64]int64{},
		GroupCmds: map[int64]map[string]int64{},
		Cmds:      map[string]*cmdStat{},
		Resp:      map[string]*respStat{},
	}
}

// pendingCmd 回显关联队列元素：最近一次命令消息
type pendingCmd struct {
	cmd string
	t   time.Time
}

// statsStore 统计存储（内存 + 定时落盘）
type statsStore struct {
	mu       sync.Mutex
	cur      *dayStats
	rng      *rand.Rand
	pending  []pendingCmd
	lastPrun time.Time
}

var stats = &statsStore{cur: newDayStats(time.Now().Format("2006-01-02")), rng: rand.New(rand.NewSource(time.Now().UnixNano()))}

func statsDir() string {
	return filepath.Join(dataFolder, statsDirName)
}

func (s *statsStore) today() *dayStats { // 需持有 s.mu
	date := time.Now().Format("2006-01-02")
	if s.cur.Date != date {
		s.flushLocked()
		s.cur = newDayStats(date)
	}
	return s.cur
}

// recordMessage 记录一条用户消息：消息量 / 用户 / 群活跃 / 命令调用
func (s *statsStore) recordMessage(gid, uid int64, text string, now time.Time) {
	cmd, _, hasCmd := matchCommand(text)
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.today()
	d.MsgTotal++
	d.MsgHourly[now.Hour()]++
	if uid != 0 {
		d.Users[uid]++
	}
	if gid != 0 {
		d.Groups[gid]++
	}
	if hasCmd {
		c := d.Cmds[cmd]
		if c == nil {
			c = &cmdStat{}
			d.Cmds[cmd] = c
		}
		c.Count++
		// 按群记录命令调用，供总览展示「当前群聊调用排行」
		if gid != 0 {
			if d.GroupCmds == nil {
				d.GroupCmds = map[int64]map[string]int64{}
			}
			gc := d.GroupCmds[gid]
			if gc == nil {
				gc = map[string]int64{}
				d.GroupCmds[gid] = gc
			}
			gc[cmd]++
		}
		s.pending = append(s.pending, pendingCmd{cmd: cmd, t: now})
		if len(s.pending) > pendingCmdCap {
			s.pending = s.pending[len(s.pending)-pendingCmdCap:]
		}
	}
}

// recordBotSent 记录 bot 自身发出的一条消息（回显）
func (s *statsStore) recordBotSent(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.today()
	d.BotSent++
	if len(s.pending) == 0 {
		return
	}
	p := s.pending[0]
	s.pending = s.pending[1:]
	latency := now.Sub(p.t)
	if latency <= 0 || latency > echoMaxLatencySec*time.Second {
		return // 过期配对或时钟异常，丢弃
	}
	r := d.Resp[p.cmd]
	if r == nil {
		r = &respStat{}
		d.Resp[p.cmd] = r
	}
	r.add(float64(latency.Milliseconds()), s.rng)
}

// RecordBotSent 供外部驱动在一条消息发送成功后调用。
// QQ 官方机器人不会把自发消息作为事件回传给 engine，需要驱动主动上报，
// 否则数据总览里的「发送数」和响应耗时会一直是 0。
func RecordBotSent() {
	stats.recordBotSent(time.Now())
}

// recordOwnDuration 自有命令精确计时（事件到达 → 发送完成）
func (s *statsStore) recordOwnDuration(cmd string, ms float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.today()
	r := d.Resp[cmd]
	if r == nil {
		r = &respStat{}
		d.Resp[cmd] = r
	}
	r.add(ms, s.rng)
}

// recordCmdErr 记录一次命令处理失败
func (s *statsStore) recordCmdErr(cmd string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.today()
	c := d.Cmds[cmd]
	if c == nil {
		c = &cmdStat{}
		d.Cmds[cmd] = c
	}
	c.Err++
}

// trackRender 记录一次图片渲染的分段耗时（毫秒）
func trackRender(card string, assetMS, drawMS, encodeMS float64) {
	stats.mu.Lock()
	defer stats.mu.Unlock()
	d := stats.today()
	if len(d.Renders) >= renderSampleCap {
		return
	}
	d.Renders = append(d.Renders, renderSample{
		Card:   card,
		Asset:  assetMS,
		Draw:   drawMS,
		Encode: encodeMS,
		Total:  assetMS + drawMS + encodeMS,
	})
}

// sampleResources 采集一次系统资源（CPU% / 系统内存% / 进程内存 MB）
func (s *statsStore) sampleResources(cpuPercent, memPercent, procMB float64, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.today()
	h := now.Hour()
	d.CPUSum[h] += cpuPercent
	d.CPUN[h]++
	d.MemSum[h] += memPercent
	d.MemN[h]++
	d.ProcSum[h] += procMB
	d.ProcN[h]++
}

// flush 落盘当前日统计
func (s *statsStore) flush() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.flushLocked()
}

func (s *statsStore) flushLocked() {
	dir := statsDir()
	if dataFolder == "" {
		return
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		logrus.Warnln("[aifalse] 创建统计目录失败:", err)
		return
	}
	b, err := json.Marshal(s.cur)
	if err != nil {
		logrus.Warnln("[aifalse] 统计序列化失败:", err)
		return
	}
	path := filepath.Join(dir, s.cur.Date+".json")
	tmp := path + ".tmp"
	if err = os.WriteFile(tmp, b, 0644); err != nil {
		logrus.Warnln("[aifalse] 统计落盘失败:", err)
		return
	}
	if err = os.Rename(tmp, path); err != nil {
		logrus.Warnln("[aifalse] 统计落盘重命名失败:", err)
		return
	}
	if time.Since(s.lastPrun) > 24*time.Hour {
		s.lastPrun = time.Now()
		pruneStats(dir)
	}
}

// loadToday 启动时恢复当日统计（跨重启累计）
func (s *statsStore) loadToday() {
	s.mu.Lock()
	defer s.mu.Unlock()
	path := filepath.Join(statsDir(), s.cur.Date+".json")
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	d := newDayStats(s.cur.Date)
	if err = json.Unmarshal(b, d); err != nil {
		logrus.Warnln("[aifalse] 恢复当日统计失败:", err)
		return
	}
	s.cur = d
}

// pruneStats 删除超过保留期的统计文件
func pruneStats(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := time.Now().AddDate(0, 0, -retentionDays).Format("2006-01-02")
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".json") || len(name) != 14 {
			continue
		}
		if name[:10] < cutoff {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
}

// ---------- 聚合查询 ----------

// CmdRankItem 功能调用排行条目
type CmdRankItem struct {
	Name   string  `json:"name"`
	Plugin string  `json:"plugin"`
	Count  int64   `json:"count"`
	Err    int64   `json:"err"`
	AvgMS  float64 `json:"avg_ms"`
	P95MS  float64 `json:"p95_ms"`
}

// DayPoint 单日聚合视图数据点
type DayPoint struct {
	Date    string  `json:"date"`
	Msgs    int64   `json:"msgs"`
	DAU     int     `json:"dau"`
	Groups  int     `json:"groups"`
	AvgMS   float64 `json:"avg_ms"`
	P95MS   float64 `json:"p95_ms"`
	RespN   int64   `json:"resp_n"`
	ErrRate float64 `json:"err_rate"`
	CPUAvg  float64 `json:"cpu_avg"`
	MemAvg  float64 `json:"mem_avg"`
	ProcAvg float64 `json:"proc_avg"`
	Calls   int64   `json:"calls"`
}

// RangeView 时间范围聚合视图（渲染与导出的数据源）
type RangeView struct {
	Days        int                        `json:"days"`
	Points      []DayPoint                 `json:"points"`
	Rank        []CmdRankItem              `json:"rank"`
	TotalCalls  int64                      `json:"total_calls"`
	TotalErrs   int64                      `json:"total_errs"`
	TotalMsgs   int64                      `json:"total_msgs"`
	TotalSent   int64                      `json:"total_sent"` // 区间机器人发送消息数
	GroupCmds   map[int64]map[string]int64 `json:"group_cmds"`
	UniqueUsers int                        `json:"unique_users"`
	Renders     []renderSample             `json:"renders"`
	CPUHourly   [24]float64                `json:"cpu_hourly"`
	MemHourly   [24]float64                `json:"mem_hourly"`
	ProcMB      float64                    `json:"proc_mb"` // 当前进程内存
}

// Query 聚合最近 days 天（含今日）的统计数据
func Query(days int) *RangeView {
	if days < 1 {
		days = 1
	}
	if days > 92 {
		days = 92
	}
	stats.flush() // 先落盘保证今日数据完整

	v := &RangeView{Days: days, GroupCmds: map[int64]map[string]int64{}}
	userSet := map[int64]bool{}
	renderAgg := map[string][]renderSample{}
	rankAgg := map[string]*CmdRankItem{}
	var rankOrder []string

	for i := days - 1; i >= 0; i-- {
		date := time.Now().AddDate(0, 0, -i).Format("2006-01-02")
		d := loadDayStats(date)
		p := DayPoint{Date: date, Msgs: d.MsgTotal, DAU: len(d.Users), Groups: len(d.Groups)}
		v.TotalMsgs += d.MsgTotal
		for uid := range d.Users {
			userSet[uid] = true
		}
		// 命令与响应（跨日聚合）
		var daySum float64
		var dayN int64
		var calls, errs int64
		for name, c := range d.Cmds {
			calls += c.Count
			errs += c.Err
			item := rankAgg[name]
			if item == nil {
				item = &CmdRankItem{Name: name}
				rankAgg[name] = item
				rankOrder = append(rankOrder, name)
			}
			item.Count += c.Count
			item.Err += c.Err
			if r := d.Resp[name]; r != nil {
				item.AvgMS = (item.AvgMS + r.avg()) / 2 // 近似：按日均值再平均
				if p95 := r.p95(); p95 > item.P95MS {
					item.P95MS = p95
				}
			}
		}
		v.TotalCalls += calls
		v.TotalErrs += errs
		v.TotalSent += d.BotSent
		for gid, cmds := range d.GroupCmds {
			gc := v.GroupCmds[gid]
			if gc == nil {
				gc = map[string]int64{}
				v.GroupCmds[gid] = gc
			}
			for name, n := range cmds {
				gc[name] += n
			}
		}
		for _, r := range d.Resp {
			daySum += r.Sum
			dayN += r.Count
		}
		if dayN > 0 {
			p.AvgMS = daySum / float64(dayN)
			p.RespN = dayN
		}
		// p95：合并该日所有命令样本
		var samples []float64
		for _, r := range d.Resp {
			for _, s := range r.Samples {
				samples = append(samples, float64(s))
			}
		}
		if len(samples) > 0 {
			sort.Float64s(samples)
			p.P95MS = samples[int(float64(len(samples)-1)*0.95)]
		}
		if calls > 0 {
			p.ErrRate = float64(errs) / float64(calls) * 100
		}
		p.Calls = calls
		// 资源日均值
		p.CPUAvg = hourlyAvg(d.CPUSum, d.CPUN)
		p.MemAvg = hourlyAvg(d.MemSum, d.MemN)
		p.ProcAvg = hourlyAvg(d.ProcSum, d.ProcN)
		v.Points = append(v.Points, p)
		// 渲染样本
		for _, r := range d.Renders {
			renderAgg[r.Card] = append(renderAgg[r.Card], r)
		}
	}
	v.UniqueUsers = len(userSet)
	// 组装跨日聚合的排行并填充插件名
	for _, name := range rankOrder {
		item := rankAgg[name]
		_, item.Plugin, _ = matchCommand(name)
		v.Rank = append(v.Rank, *item)
	}
	sort.Slice(v.Rank, func(i, j int) bool { return v.Rank[i].Count > v.Rank[j].Count })

	// 渲染耗时按卡片类型聚合为均值样本
	for card, rs := range renderAgg {
		if len(rs) > renderStatsCap {
			rs = rs[len(rs)-renderStatsCap:]
		}
		var asset, draw, encode float64
		for _, r := range rs {
			asset += r.Asset
			draw += r.Draw
			encode += r.Encode
		}
		n := float64(len(rs))
		if n > 0 {
			v.Renders = append(v.Renders, renderSample{
				Card:   card,
				Asset:  asset / n,
				Draw:   draw / n,
				Encode: encode / n,
				Total:  (asset + draw + encode) / n,
			})
		}
	}
	sort.Slice(v.Renders, func(i, j int) bool { return v.Renders[i].Card < v.Renders[j].Card })

	// 资源逐时曲线取最新一天（今日）
	today := loadDayStats(time.Now().Format("2006-01-02"))
	for h := 0; h < 24; h++ {
		if today.CPUN[h] > 0 {
			v.CPUHourly[h] = today.CPUSum[h] / float64(today.CPUN[h])
		}
		if today.MemN[h] > 0 {
			v.MemHourly[h] = today.MemSum[h] / float64(today.MemN[h])
		}
	}
	if n := today.ProcN; n[len(n)-1] > 0 {
		h := len(n) - 1
		v.ProcMB = today.ProcSum[h] / float64(today.ProcN[h])
	}
	return v
}

// hourlyAvg 全天小时均值（仅统计有样本的小时）
func hourlyAvg(sum [24]float64, n [24]int64) float64 {
	var s float64
	var c int64
	for h := 0; h < 24; h++ {
		if n[h] > 0 {
			s += sum[h]
			c += n[h]
		}
	}
	if c == 0 {
		return 0
	}
	return s / float64(c)
}

// loadDayStats 读取单日统计文件（不存在返回空结构）
func loadDayStats(date string) *dayStats {
	d := newDayStats(date)
	b, err := os.ReadFile(filepath.Join(statsDir(), date+".json"))
	if err != nil {
		return d
	}
	if err = json.Unmarshal(b, d); err != nil {
		logrus.Warnln("[aifalse] 读取统计", date, "失败:", err)
	}
	return d
}

// ---------- 命令字典 ----------

// cmdDict 命令前缀 → 插件名（显示用）。前缀命中即计一次调用，与插件的 OnPrefix/OnFullMatch
// 触发方式一致；未收录的命令不计入排行（消息量统计不受影响）。后续新插件在此追加。
var cmdDict = map[string]string{
	// servicemenu
	"服务列表": "servicemenu", "主题列表": "servicemenu", "菜单主题": "servicemenu",
	"用法": "servicemenu", "菜单": "servicemenu",
	// aifalse
	"检查身体": "aifalse", "启动自检": "aifalse", "系统状态": "aifalse", "自检": "aifalse",
	"数据总览": "aifalse", "数据排行": "aifalse", "数据响应": "aifalse", "数据导出": "aifalse",
	"总览订阅": "aifalse", "总览设置": "aifalse",
	// wordcloud
	"开启词云": "wordcloud", "关闭词云": "wordcloud", "词云": "wordcloud",
	// tts
	"tts语种": "tts", "tts设置": "tts", "tts状态": "tts", "tts方案保存": "tts", "tts重置": "tts",
	"语音合成": "tts", "tts": "tts",
	// splayer
	"音乐播放": "splayer", "音乐暂停": "splayer", "音乐状态": "splayer", "音乐歌词": "splayer",
	"音乐列表": "splayer", "切歌": "splayer", "音量": "splayer", "跳转": "splayer",
	// hyperv
	"虚拟机列表": "hyperv", "虚拟机状态": "hyperv", "虚拟机开机": "hyperv", "虚拟机关机": "hyperv",
	"虚拟机保存": "hyperv", "虚拟机恢复": "hyperv", "虚拟机强制断电": "hyperv", "虚拟机屏幕": "hyperv",
	"创建检查点": "hyperv", "还原检查点": "hyperv",
	// music
	"点歌": "music",
	// hitokoto
	"一言": "hitokoto",
	// servicemenu 兜底
	"帮助": "servicemenu", "help": "servicemenu",
}

// cmdDictSorted 前缀按长度降序，保证最长优先匹配
var cmdDictSorted = func() []string {
	keys := make([]string, 0, len(cmdDict))
	for k := range cmdDict {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })
	return keys
}()

// matchCommand 匹配命令：优先命令字典（精确、带插件名），
// 其次识别 / # ／ 开头的命令消息（取第一段作为功能名），
// 未收录进字典的插件命令也能进入调用排行。
func matchCommand(text string) (cmd, plugin string, ok bool) {
	if text == "" {
		return
	}
	t := strings.TrimLeft(text, "　 \t")
	for _, p := range cmdDictSorted {
		if strings.HasPrefix(t, p) {
			return p, cmdDict[p], true
		}
	}
	if strings.HasPrefix(t, "/") || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "／") {
		body := strings.TrimLeft(t, "/#／　 \t")
		if body == "" {
			return
		}
		name := body
		if i := strings.IndexAny(body, " 　\t"); i > 0 {
			name = body[:i]
		}
		if name == "" {
			return
		}
		return name, "", true
	}
	return
}

// ---------- 全局观察者 ----------

// extractText 提取消息中第一个非空文本段（不依赖段顺序）
func extractText(msg message.Message) string {
	for _, seg := range msg {
		if seg.Type == "text" {
			if t := strings.TrimSpace(seg.Data["text"]); t != "" {
				return t
			}
		}
	}
	return ""
}

// statsObserverRule 全局消息观察者（FirstPriority，不拦截）：
// 自发消息视作回显用于响应耗时关联，其余消息计入活跃统计与命令调用。
func statsObserverRule(ctx *zero.Ctx) bool {
	ev := ctx.Event
	if ev == nil {
		return false
	}
	now := time.Now()
	if ev.UserID == ev.SelfID {
		stats.recordBotSent(now)
		return false
	}
	stats.recordMessage(ev.GroupID, ev.UserID, extractText(ev.Message), now)
	return false
}

// startResourceSampler 启动资源采样与统计落盘的常驻 goroutine
func startResourceSampler() {
	// 恢复当日已落盘数据
	stats.loadToday()

	go func() {
		tick := time.NewTicker(resourceSampleEvery)
		defer tick.Stop()
		flush := time.NewTicker(flushInterval)
		defer flush.Stop()
		for {
			select {
			case <-tick.C:
				cpuMu.RLock()
				cpuPct := cpuOverall
				cpuMu.RUnlock()
				memPct := 0.0
				if vm, err := mem.VirtualMemory(); err == nil {
					memPct = vm.UsedPercent
				}
				stats.sampleResources(cpuPct, memPct, processMemMB(), time.Now())
			case <-flush.C:
				stats.flush()
			}
		}
	}()
}

func init() {
	// 全局观察者：FirstPriority 与 main.go 的段重排 matcher 同级，二者按注册顺序执行，
	// 本观察者在插件包 init 注册（先于 main 包），自行处理段序无关的文本提取。
	zero.OnMessage(statsObserverRule).FirstPriority().Handle(func(_ *zero.Ctx) {})
	startResourceSampler()
}

// processMemMB 当前进程内存占用（MB）
func processMemMB() float64 {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return float64(ms.HeapAlloc+ms.StackSys+ms.MSpanSys+ms.MCacheSys) / 1024 / 1024
}
