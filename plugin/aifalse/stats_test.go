// stats_test.go 数据总览统计核心与图表渲染的单元/集成测试。
// 覆盖：命令字典匹配、响应统计（均值/p95/水库采样）、消息记录与跨日聚合查询、
// 回显关联、CSV 导出、阈值预警、配置持久化，以及总览图渲染冒烟测试（含空数据）。
package aifalse

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestMain go test 的工作目录设为项目根，data/Font 相对路径才能加载
func TestMain(m *testing.M) {
	_ = os.Chdir("../..")
	os.Exit(m.Run())
}

// withTempDataFolder 将 dataFolder 指向临时目录并重置内存统计，测试结束还原
func withTempDataFolder(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	oldFolder, oldCur := dataFolder, stats.cur
	dataFolder = dir
	stats.cur = newDayStats(time.Now().Format("2006-01-02"))
	stats.pending = stats.pending[:0]
	t.Cleanup(func() {
		dataFolder = oldFolder
		stats.cur = oldCur
	})
	return dir
}

func TestMatchCommand(t *testing.T) {
	cases := []struct {
		text   string
		cmd    string
		plugin string
		ok     bool
	}{
		{"数据总览 周", "数据总览", "aifalse", true},
		{"词云 2000", "词云", "wordcloud", true},
		{"开启词云", "开启词云", "wordcloud", true},
		{"tts语种 大家好", "tts语种", "tts", true},
		{"tts 大家好", "tts", "tts", true},
		{"虚拟机列表", "虚拟机列表", "hyperv", true},
		{"今天天气不错", "", "", false},
		{"", "", "", false},
	}
	for _, c := range cases {
		cmd, plugin, ok := matchCommand(c.text)
		if ok != c.ok || cmd != c.cmd || plugin != c.plugin {
			t.Errorf("matchCommand(%q) = (%q,%q,%v), 期望 (%q,%q,%v)", c.text, cmd, plugin, ok, c.cmd, c.plugin, c.ok)
		}
	}
	// 字典最长前缀优先：tts语种 必须先于 tts 命中
	if cmd, _, _ := matchCommand("tts设置 自动匹配 关"); cmd != "tts设置" {
		t.Errorf("最长前缀匹配失败: %q", cmd)
	}
}

func TestDictEntriesValid(t *testing.T) {
	for cmd, plugin := range cmdDict {
		if cmd == "" || plugin == "" {
			t.Errorf("字典存在空条目: %q -> %q", cmd, plugin)
		}
	}
}

func TestRespStatAvgP95(t *testing.T) {
	r := &respStat{}
	for _, ms := range []float64{100, 200, 300, 400, 500, 600, 700, 800, 900, 1000} {
		r.add(ms, nil)
	}
	if got := r.avg(); got != 550 {
		t.Errorf("avg = %v, 期望 550", got)
	}
	if got := r.p95(); got != 1000 {
		t.Errorf("p95 = %v, 期望 1000", got)
	}
	if r.Max != 1000 || r.Count != 10 {
		t.Errorf("max/count = %v/%v, 期望 1000/10", r.Max, r.Count)
	}
	// 负值钳制
	r.add(-5, nil)
	if r.Max != 1000 {
		t.Errorf("负值不应影响 max, got %v", r.Max)
	}
}

func TestRespStatReservoirCap(t *testing.T) {
	r := &respStat{}
	for i := 0; i < respSampleCap+100; i++ {
		r.add(float64(i), nil)
	}
	if len(r.Samples) != respSampleCap {
		t.Fatalf("样本应封顶在 %d, 实际 %d", respSampleCap, len(r.Samples))
	}
	if r.Count != respSampleCap+100 {
		t.Errorf("count = %d, 期望 %d", r.Count, respSampleCap+100)
	}
}

func TestRecordMessageAndQuery(t *testing.T) {
	withTempDataFolder(t)
	now := time.Now()
	stats.recordMessage(111, 1001, "数据总览 周", now)
	stats.recordMessage(111, 1001, "今天天气不错", now)
	stats.recordMessage(111, 1002, "词云 2000", now)
	stats.recordMessage(0, 1001, "私聊消息", now) // 私聊不计群

	if stats.cur.MsgTotal != 4 {
		t.Fatalf("MsgTotal = %d, 期望 4", stats.cur.MsgTotal)
	}
	if stats.cur.Users[1001] != 3 || stats.cur.Users[1002] != 1 {
		t.Errorf("用户计数错误: %+v", stats.cur.Users)
	}
	if stats.cur.Groups[111] != 3 {
		t.Errorf("群计数错误: %v", stats.cur.Groups)
	}
	if stats.cur.Cmds["数据总览"].Count != 1 || stats.cur.Cmds["词云"].Count != 1 {
		t.Errorf("命令计数错误: %+v", stats.cur.Cmds)
	}

	v := Query(1)
	if v.TotalMsgs != 4 || v.TotalCalls != 2 {
		t.Errorf("Query: msgs=%d calls=%d, 期望 4/2", v.TotalMsgs, v.TotalCalls)
	}
	if v.UniqueUsers != 2 {
		t.Errorf("UniqueUsers = %d, 期望 2", v.UniqueUsers)
	}
	if len(v.Points) != 1 || v.Points[0].DAU != 2 || v.Points[0].Groups != 1 {
		t.Errorf("Points 错误: %+v", v.Points)
	}
	foundRank := false
	for _, r := range v.Rank {
		if r.Name == "数据总览" && r.Plugin == "aifalse" && r.Count == 1 {
			foundRank = true
		}
	}
	if !foundRank {
		t.Errorf("排行缺少 数据总览: %+v", v.Rank)
	}
}

func TestCrossDayAggregation(t *testing.T) {
	dir := withTempDataFolder(t)
	// 构造昨天与前天的统计文件
	for i, calls := range []int64{5, 3} {
		date := time.Now().AddDate(0, 0, -(i + 1)).Format("2006-01-02")
		d := newDayStats(date)
		d.MsgTotal = calls * 10
		d.Users = map[int64]int64{1001: 3, 1002: 2}
		d.Groups = map[int64]int64{888: calls * 10}
		d.Cmds = map[string]*cmdStat{"自检": {Count: calls, Err: 1}}
		r := &respStat{}
		for j := 0; j < int(calls); j++ {
			r.add(100+float64(j*10), nil)
		}
		d.Resp = map[string]*respStat{"自检": r}
		b, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		sd := filepath.Join(dir, statsDirName)
		if err = os.MkdirAll(sd, 0755); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(sd, date+".json"), b, 0644); err != nil {
			t.Fatal(err)
		}
	}
	v := Query(3)
	if v.TotalMsgs != 80 { // 50 + 30 + 今日 0
		t.Errorf("TotalMsgs = %d, 期望 80", v.TotalMsgs)
	}
	if v.TotalCalls != 8 {
		t.Errorf("TotalCalls = %d, 期望 8", v.TotalCalls)
	}
	if v.TotalErrs != 2 {
		t.Errorf("TotalErrs = %d, 期望 2", v.TotalErrs)
	}
	if v.UniqueUsers != 2 {
		t.Errorf("UniqueUsers = %d, 期望 2", v.UniqueUsers)
	}
	var rank *CmdRankItem
	for i := range v.Rank {
		if v.Rank[i].Name == "自检" {
			rank = &v.Rank[i]
		}
	}
	if rank == nil || rank.Count != 8 || rank.Plugin != "aifalse" {
		t.Fatalf("跨日排行聚合错误: %+v", v.Rank)
	}
	if len(v.Points) != 3 {
		t.Errorf("Points 数量 = %d, 期望 3", len(v.Points))
	}
}

func TestEchoLatency(t *testing.T) {
	withTempDataFolder(t)
	now := time.Now()
	stats.recordMessage(111, 1001, "自检", now)
	stats.recordBotSent(now.Add(800 * time.Millisecond)) // 正常回显
	r := stats.cur.Resp["自检"]
	if r == nil || r.Count != 1 || r.Max < 700 || r.Max > 900 {
		t.Errorf("回显耗时记录错误: %+v", r)
	}
	// 过期配对：pending 为空后自发消息不再记录
	before := stats.cur.BotSent
	stats.recordBotSent(now.Add(2 * time.Second))
	if stats.cur.BotSent != before+1 {
		t.Errorf("BotSent 计数错误")
	}
	if r.Count != 1 {
		t.Errorf("过期回显不应新增样本, count = %d", r.Count)
	}
}

func TestStaleEchoDropped(t *testing.T) {
	withTempDataFolder(t)
	now := time.Now()
	stats.recordMessage(111, 1001, "点歌 晴天", now)
	// 人为把 pending 时间调老，超过 echoMaxLatencySec
	stats.mu.Lock()
	stats.pending[0].t = now.Add(-(echoMaxLatencySec + 10) * time.Second)
	stats.mu.Unlock()
	stats.recordBotSent(now)
	if r := stats.cur.Resp["点歌"]; r != nil {
		t.Errorf("过期配对应被丢弃, got %+v", r)
	}
}

func TestRecordOwnDurationAndErr(t *testing.T) {
	withTempDataFolder(t)
	stats.recordOwnDuration("数据总览", 1234)
	stats.recordOwnDuration("数据总览", 2345)
	stats.recordCmdErr("数据总览")
	r := stats.cur.Resp["数据总览"]
	if r == nil || r.Count != 2 {
		t.Fatalf("自有计时记录错误: %+v", r)
	}
	if got := r.p95(); got != 2345 {
		t.Errorf("p95 = %v, 期望 2345", got)
	}
	if stats.cur.Cmds["数据总览"].Err != 1 {
		t.Errorf("错误计数错误: %+v", stats.cur.Cmds["数据总览"])
	}
}

func TestTrackRenderCap(t *testing.T) {
	withTempDataFolder(t)
	for i := 0; i < renderSampleCap+10; i++ {
		trackRender("测试卡", 10, 20, 30)
	}
	if len(stats.cur.Renders) != renderSampleCap {
		t.Errorf("渲染样本应封顶在 %d, 实际 %d", renderSampleCap, len(stats.cur.Renders))
	}
	s := stats.cur.Renders[0]
	if s.Total != 60 {
		t.Errorf("Total = %v, 期望 60", s.Total)
	}
}

func TestFlushLoadRoundtrip(t *testing.T) {
	dir := withTempDataFolder(t)
	stats.recordMessage(111, 1001, "服务列表", time.Now())
	stats.flush()
	path := filepath.Join(dir, statsDirName, time.Now().Format("2006-01-02")+".json")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("落盘文件不存在: %v", err)
	}
	// 模拟重启恢复
	stats.cur = newDayStats(time.Now().Format("2006-01-02"))
	stats.loadToday()
	if stats.cur.Cmds["服务列表"] == nil || stats.cur.Cmds["服务列表"].Count != 1 {
		t.Errorf("恢复后命令计数丢失: %+v", stats.cur.Cmds)
	}
}

func TestBuildCSV(t *testing.T) {
	v := &RangeView{Days: 2}
	v.Points = append(v.Points,
		DayPoint{Date: "2026-09-19", Msgs: 100, DAU: 8, Groups: 2, Calls: 10, ErrRate: 10, AvgMS: 120, P95MS: 300, CPUAvg: 30, MemAvg: 60, ProcAvg: 120},
		DayPoint{Date: "2026-09-20", Msgs: 200, DAU: 12, Groups: 3, Calls: 20, ErrRate: 5, AvgMS: 150, P95MS: 400, CPUAvg: 40, MemAvg: 65, ProcAvg: 130},
	)
	v.Rank = append(v.Rank, CmdRankItem{Name: "自检", Plugin: "aifalse", Count: 30, Err: 3, AvgMS: 135, P95MS: 350})
	data := buildCSV(v)
	text := string(data)
	if !strings.HasPrefix(text, "\xEF\xBB\xBF") {
		t.Error("CSV 缺少 UTF-8 BOM")
	}
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(lines) != 6 { // BOM并入首行: 表头 + 2 天 + 空行 + 命令表头 + 1 命令
		t.Fatalf("CSV 行数 = %d, 期望 6", len(lines))
	}
	if !strings.Contains(lines[0], "日期") || !strings.Contains(lines[4], "命令") {
		t.Errorf("CSV 表头错误: %q / %q", lines[0], lines[4])
	}
	if !strings.Contains(lines[5], "自检,aifalse,30,3") {
		t.Errorf("命令行错误: %q", lines[5])
	}
}

func TestEvaluateAlerts(t *testing.T) {
	withTempDataFolder(t)
	overviewMu.Lock()
	overviewCfg = &overviewCfgT{CPU: 90, Mem: 95, Err: 10}
	overviewMu.Unlock()
	t.Cleanup(func() {
		overviewMu.Lock()
		overviewCfg = defaultOverviewCfg()
		overviewMu.Unlock()
	})
	// CPU 超阈值
	cpuMu.Lock()
	old := cpuOverall
	cpuOverall = 95
	cpuMu.Unlock()
	t.Cleanup(func() {
		cpuMu.Lock()
		cpuOverall = old
		cpuMu.Unlock()
	})
	alerts := evaluateAlerts(nil)
	if len(alerts) == 0 || !strings.Contains(alerts[0].Text, "CPU") {
		t.Errorf("CPU 预警未触发: %+v", alerts)
	}
	// 错误率超阈值
	v := &RangeView{Days: 1, TotalCalls: 10, TotalErrs: 3}
	alerts = evaluateAlerts(v)
	found := false
	for _, a := range alerts {
		if strings.Contains(a.Text, "错误率") {
			found = true
		}
	}
	if !found {
		t.Errorf("错误率预警未触发: %+v", alerts)
	}
	// 正常情况
	v.TotalErrs = 0
	alerts = evaluateAlerts(v)
	found = false
	for _, a := range alerts {
		if strings.Contains(a.Text, "错误率") {
			found = true
		}
	}
	if found {
		t.Error("错误率低于阈值不应预警")
	}
}

func TestOverviewCfgPersistence(t *testing.T) {
	dir := withTempDataFolder(t)
	overviewMu.Lock()
	overviewCfg = &overviewCfgT{CPU: 85, Mem: 92, Err: 20, PushTime: "09:15", SubGroups: []int64{123, 456}}
	saveOverviewCfgLocked()
	// 模拟重启加载
	overviewCfg = defaultOverviewCfg()
	loadOverviewCfgLocked()
	cfg := *overviewCfg
	overviewMu.Unlock()
	if cfg.CPU != 85 || cfg.Mem != 92 || cfg.Err != 20 || cfg.PushTime != "09:15" {
		t.Errorf("配置持久化往返失败: %+v", cfg)
	}
	if len(cfg.SubGroups) != 2 {
		t.Errorf("订阅群丢失: %+v", cfg.SubGroups)
	}
	_ = dir
}

func TestParseRangeDays(t *testing.T) {
	if parseRangeDays("") != 7 || parseRangeDays("日") != 1 || parseRangeDays("周") != 7 || parseRangeDays("月") != 30 {
		t.Error("parseRangeDays 结果错误")
	}
}

// ---------- 渲染冒烟测试 ----------

func sampleView(days int) *RangeView {
	v := &RangeView{Days: days, TotalMsgs: 0}
	now := time.Now()
	for i := days - 1; i >= 0; i-- {
		msgs := int64(300 + i*17)
		calls := int64(20 + i*3)
		p := DayPoint{
			Date: now.AddDate(0, 0, -i).Format("2006-01-02"),
			Msgs: msgs, DAU: 5 + i, Groups: 2, Calls: calls,
			AvgMS:   float64(200 + i*30),
			P95MS:   float64(500 + i*45),
			RespN:   calls,
			ErrRate: float64(i%5) * 1.5,
			CPUAvg:  20 + float64(i)*2, MemAvg: 55 + float64(i), ProcAvg: 120 + float64(i),
		}
		v.Points = append(v.Points, p)
		v.TotalMsgs += msgs
		v.TotalCalls += calls
		v.TotalErrs += int64(float64(calls) * p.ErrRate / 100)
	}
	v.UniqueUsers = 25
	for i, name := range []string{"词云", "tts", "数据总览", "自检", "服务列表", "点歌", "音乐歌词", "一言", "用法"} {
		v.Rank = append(v.Rank, CmdRankItem{
			Name: name, Plugin: "test", Count: int64(100 - i*9), Err: int64(i),
			AvgMS: float64(150 + i*40), P95MS: float64(400 + i*60),
		})
	}
	for _, card := range []string{"数据总览", "数据排行"} {
		v.Renders = append(v.Renders, renderSample{Card: card, Asset: 180, Draw: 900, Encode: 120, Total: 1200})
	}
	for h := 0; h < 24; h++ {
		v.CPUHourly[h] = 15 + float64(h%8)*5
		v.MemHourly[h] = 55 + float64(h%5)
	}
	v.ProcMB = 130
	return v
}

func TestRenderOverviewSmokeAllSections(t *testing.T) {
	withTempDataFolder(t)
	glow, err := getFont()
	if err != nil {
		t.Skipf("字体缺失，跳过: %v", err)
	}
	_ = glow
	setDaylight()
	isday = true
	view := sampleView(7)
	png, err := renderOverviewTimed(view, nil, sectAll, 0, 0)
	if err != nil {
		t.Fatalf("渲染失败: %v", err)
	}
	if len(png) < 30*1024 {
		t.Errorf("输出过小: %d bytes", len(png))
	}
	// 渲染埋点应已记录
	if len(stats.cur.Renders) == 0 {
		t.Error("渲染埋点未记录")
	}
	// 目视检查开关：OVERVIEW_PREVIEW=1 时输出预览图到缓存目录
	if os.Getenv("OVERVIEW_PREVIEW") != "" {
		p := filepath.Join(os.TempDir(), "overview_preview_all.png")
		if e := os.WriteFile(p, png, 0644); e == nil {
			t.Logf("预览: %s", p)
		}
	}
}

func TestRenderOverviewSmokeEmptyAndAlerts(t *testing.T) {
	withTempDataFolder(t)
	if _, err := getFont(); err != nil {
		t.Skipf("字体缺失，跳过: %v", err)
	}
	isday = false
	empty := Query(7)
	alerts := []alertItem{{Text: "CPU 占用 95%，超过阈值 90%"}, {Text: "系统内存占用 91%，超过阈值 90%"}}
	for _, sect := range []int{sectAll, sectRank, sectResp} {
		png, err := renderOverviewTimed(empty, alerts, sect, 0, 0)
		if err != nil {
			t.Fatalf("sect=%d 空数据渲染失败: %v", sect, err)
		}
		if len(png) < 10*1024 {
			t.Errorf("sect=%d 输出过小: %d bytes", sect, len(png))
		}
		if os.Getenv("OVERVIEW_PREVIEW") != "" {
			p := filepath.Join(os.TempDir(), fmt.Sprintf("overview_preview_empty_%d.png", sect))
			if e := os.WriteFile(p, png, 0644); e == nil {
				t.Logf("预览: %s", p)
			}
		}
	}
}

func TestExtractText(t *testing.T) {
	if got := extractText(nil); got != "" {
		t.Errorf("nil 消息应返回空, got %q", got)
	}
}

func TestQueryRangeClamp(t *testing.T) {
	withTempDataFolder(t)
	if v := Query(0); v.Days != 1 {
		t.Errorf("Query(0) 应钳制为 1, got %d", v.Days)
	}
	if v := Query(500); v.Days != 92 {
		t.Errorf("Query(500) 应钳制为 92, got %d", v.Days)
	}
}
