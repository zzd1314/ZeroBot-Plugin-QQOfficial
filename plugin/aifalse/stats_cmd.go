// stats_cmd.go 数据总览命令层：查询/导出/订阅/阈值设置 + 每日定时推送 + 指标预警。
//
// 命令（免 @ 直接触发，按群启用状态过滤）：
//
//	数据总览 [日|周|月]  完整总览长图
//	数据排行 [日|周|月]  仅功能调用排行
//	数据响应 [日|周|月]  仅响应速度折线
//	数据导出 [日|周|月]  导出 CSV 文件
//	总览订阅 开|关       （群管理员）每日定时向本群推送总览图
//	总览设置 ...         （超级用户）阈值与订阅时刻
package aifalse

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/FloatTech/zbputils/control"
	"github.com/shirou/gopsutil/v4/mem"
	"github.com/sirupsen/logrus"
	zero "github.com/wdvxdr1123/ZeroBot"
	"github.com/wdvxdr1123/ZeroBot/message"
)

// overviewCfgT 总览配置（持久化到 data/aifalse/overview_cfg.json）
type overviewCfgT struct {
	CPU          float64 `json:"cpu_threshold"`     // CPU 占用预警阈值 %
	Mem          float64 `json:"mem_threshold"`     // 系统内存预警阈值 %
	Err          float64 `json:"errrate_threshold"` // 错误率预警阈值 %
	PushTime     string  `json:"push_time"`         // 订阅推送时刻 HH:MM
	SubGroups    []int64 `json:"sub_groups"`        // 订阅群列表
	LastPushDate string  `json:"last_push_date"`    // 最近推送日期，防重发
}

func defaultOverviewCfg() *overviewCfgT {
	return &overviewCfgT{CPU: 90, Mem: 90, Err: 15, PushTime: "08:30"}
}

var (
	overviewMu  sync.Mutex
	overviewCfg = defaultOverviewCfg()
)

const overviewCfgName = "overview_cfg.json"

func loadOverviewCfgLocked() {
	if dataFolder == "" {
		return
	}
	b, err := os.ReadFile(filepath.Join(dataFolder, overviewCfgName))
	if err != nil {
		return
	}
	cfg := defaultOverviewCfg()
	if err = json.Unmarshal(b, cfg); err != nil {
		logrus.Warnln("[aifalse] 解析总览配置失败:", err)
		return
	}
	overviewCfg = cfg
}

func saveOverviewCfgLocked() {
	if dataFolder == "" {
		return
	}
	b, err := json.Marshal(overviewCfg)
	if err != nil {
		return
	}
	tmp := filepath.Join(dataFolder, overviewCfgName+".tmp")
	if err = os.WriteFile(tmp, b, 0644); err != nil {
		logrus.Warnln("[aifalse] 保存总览配置失败:", err)
		return
	}
	_ = os.Rename(tmp, filepath.Join(dataFolder, overviewCfgName))
}

// snapshotOverviewCfg 带锁读取配置副本
func snapshotOverviewCfg() overviewCfgT {
	overviewMu.Lock()
	defer overviewMu.Unlock()
	return *overviewCfg
}

// alertItem 预警条目
type alertItem struct {
	Text string
}

// evaluateAlerts 检查实时 CPU / 内存与范围错误率是否超阈值
func evaluateAlerts(v *RangeView) []alertItem {
	cfg := snapshotOverviewCfg()
	var alerts []alertItem
	if cfg.CPU > 0 {
		cpuMu.RLock()
		cpuNow := cpuOverall
		cpuMu.RUnlock()
		if cpuNow >= cfg.CPU {
			alerts = append(alerts, alertItem{Text: fmt.Sprintf("CPU 占用 %.0f%%，超过阈值 %.0f%%", cpuNow, cfg.CPU)})
		}
	}
	if cfg.Mem > 0 {
		if vm, err := mem.VirtualMemory(); err == nil && vm.UsedPercent >= cfg.Mem {
			alerts = append(alerts, alertItem{Text: fmt.Sprintf("系统内存占用 %.0f%%，超过阈值 %.0f%%", vm.UsedPercent, cfg.Mem)})
		}
	}
	if cfg.Err > 0 && v != nil && v.TotalCalls > 0 {
		if rate := rangeErrRate(v); rate >= cfg.Err {
			alerts = append(alerts, alertItem{Text: fmt.Sprintf("近%d天错误率 %.1f%%，超过阈值 %.0f%%", v.Days, rate, cfg.Err)})
		}
	}
	return alerts
}

// parseRangeDays 解析时间维度参数（默认一周）
func parseRangeDays(s string) int {
	switch s {
	case "日":
		return 1
	case "月":
		return 30
	default:
		return 7
	}
}

func setDaylight() {
	h := time.Now().Hour()
	isday = h > 7 && h < 19
}

// sendPNG 以图片消息发送 PNG，失败自动重试一次，两次都失败才提示
func sendPNG(ctx *zero.Ctx, png []byte) bool {
	if !sendImageWithRetry(ctx, png) {
		ctx.SendChain(message.Text("ERROR: 可能被风控了"))
		return false
	}
	return true
}

// overviewHandler 构造总览类命令的 handler（sect 指定渲染分区）
func overviewHandler(sect int, cmdName string) func(ctx *zero.Ctx) {
	return func(ctx *zero.Ctx) {
		start := time.Now()
		setDaylight()
		m := ctx.State["regex_matched"].([]string)
		days := parseRangeDays(m[len(m)-1])
		view := Query(days)
		alerts := evaluateAlerts(view)
		png, err := renderOverviewTimed(view, alerts, sect, ctx.Event.SelfID, ctx.Event.GroupID)
		if err != nil {
			stats.recordCmdErr(cmdName)
			ctx.SendChain(message.Text("ERROR: ", err))
			return
		}
		sendPNG(ctx, png)
		stats.recordOwnDuration(cmdName, float64(time.Since(start).Milliseconds()))
	}
}

// buildCSV 生成统计 CSV（UTF-8 BOM 便于 Excel 识别中文）
func buildCSV(v *RangeView) []byte {
	buf := &bytes.Buffer{}
	buf.WriteString("\xEF\xBB\xBF")
	w := csv.NewWriter(buf)
	_ = w.Write([]string{"日期", "消息量", "活跃用户", "活跃群", "命令调用", "错误数", "错误率%", "平均响应ms", "P95响应ms", "CPU均值%", "内存均值%", "进程内存MB"})
	for _, p := range v.Points {
		_ = w.Write([]string{
			p.Date,
			strconv.FormatInt(p.Msgs, 10),
			strconv.Itoa(p.DAU),
			strconv.Itoa(p.Groups),
			strconv.FormatInt(p.Calls, 10),
			strconv.FormatInt(int64(p.ErrRate/100*float64(p.Calls)+0.5), 10),
			fmt.Sprintf("%.2f", p.ErrRate),
			fmt.Sprintf("%.1f", p.AvgMS),
			fmt.Sprintf("%.1f", p.P95MS),
			fmt.Sprintf("%.1f", p.CPUAvg),
			fmt.Sprintf("%.1f", p.MemAvg),
			fmt.Sprintf("%.1f", p.ProcAvg),
		})
	}
	w.Flush() // 先落日汇总段，再写空行分隔，避免 bufio 缓冲打乱行序
	buf.WriteString("\n")
	_ = w.Write([]string{"命令", "所属插件", "调用次数", "错误次数", "平均响应ms", "P95响应ms"})
	for _, r := range v.Rank {
		_ = w.Write([]string{
			r.Name,
			r.Plugin,
			strconv.FormatInt(r.Count, 10),
			strconv.FormatInt(r.Err, 10),
			fmt.Sprintf("%.1f", r.AvgMS),
			fmt.Sprintf("%.1f", r.P95MS),
		})
	}
	w.Flush()
	return buf.Bytes()
}

// exportHandler CSV 导出：写本地文件后通过 OneBot 上传群文件/私聊文件
func exportHandler(ctx *zero.Ctx) {
	setDaylight()
	m := ctx.State["regex_matched"].([]string)
	days := parseRangeDays(m[len(m)-1])
	v := Query(days)
	data := buildCSV(v)
	name := "zbp_overview_" + time.Now().Format("20060102_150405") + ".csv"
	if err := os.MkdirAll(dataFolder, 0755); err != nil {
		ctx.SendChain(message.Text("ERROR: ", err))
		return
	}
	path := filepath.Join(dataFolder, name)
	if err := os.WriteFile(path, data, 0644); err != nil {
		ctx.SendChain(message.Text("ERROR: ", err))
		return
	}
	abs, _ := filepath.Abs(path)
	var ok bool
	if gid := ctx.Event.GroupID; gid != 0 {
		ret := ctx.CallAction("upload_group_file", zero.Params{
			"group_id": gid, "file": abs, "name": name,
		})
		ok = ret.RetCode == 0
	} else {
		ret := ctx.CallAction("upload_private_file", zero.Params{
			"user_id": ctx.Event.UserID, "file": abs, "name": name,
		})
		ok = ret.RetCode == 0
	}
	if !ok {
		// 上传失败兜底：直接以文本发送（截断）
		text := string(bytes.TrimPrefix(data, []byte("\xEF\xBB\xBF")))
		if len(text) > 3000 {
			text = text[:3000] + "\n…（内容过长，已截断）"
		}
		ctx.SendChain(message.Text("文件上传失败，改为文本发送：\n", text))
		return
	}
	ctx.SendChain(message.Text("已导出近", days, "天统计数据（CSV），共 ", len(v.Points), " 天 × 命令明细 ",
		len(v.Rank), " 条"))
}

// subHandler 订阅开关（群管理员）
func subHandler(ctx *zero.Ctx) {
	gid := ctx.Event.GroupID
	if gid == 0 {
		ctx.SendChain(message.Text("请在群聊中使用订阅功能"))
		return
	}
	on := ctx.State["regex_matched"].([]string)[1] == "开"
	overviewMu.Lock()
	defer overviewMu.Unlock()
	found := false
	for _, g := range overviewCfg.SubGroups {
		if g == gid {
			found = true
			break
		}
	}
	if on && !found {
		overviewCfg.SubGroups = append(overviewCfg.SubGroups, gid)
	}
	if !on && found {
		sub := overviewCfg.SubGroups[:0]
		for _, g := range overviewCfg.SubGroups {
			if g != gid {
				sub = append(sub, g)
			}
		}
		overviewCfg.SubGroups = sub
	}
	saveOverviewCfgLocked()
	if on {
		ctx.SendChain(message.Text("已开启本群数据总览订阅，每日 ", overviewCfg.PushTime, " 自动推送（总览设置 订阅时刻 HH:MM 可调整）"))
	} else {
		ctx.SendChain(message.Text("已关闭本群数据总览订阅"))
	}
}

// thresholdHandler 阈值设置（超级用户）
func thresholdHandler(ctx *zero.Ctx) {
	m := ctx.State["regex_matched"].([]string)
	val, err := strconv.ParseFloat(m[2], 64)
	if err != nil || val < 0 || val > 100 {
		ctx.SendChain(message.Text("ERROR: 阈值需在 0-100 之间"))
		return
	}
	overviewMu.Lock()
	defer overviewMu.Unlock()
	switch m[1] {
	case "cpu", "CPU", "Cpu":
		overviewCfg.CPU = val
	case "内存":
		overviewCfg.Mem = val
	case "错误率":
		overviewCfg.Err = val
	}
	saveOverviewCfgLocked()
	ctx.SendChain(message.Text("已设置阈值：", alertThresholdSummary()))
}

// pushTimeHandler 订阅推送时刻设置（超级用户）
func pushTimeHandler(ctx *zero.Ctx) {
	m := ctx.State["regex_matched"].([]string)
	h, e1 := strconv.Atoi(m[1])
	mi, e2 := strconv.Atoi(m[2])
	if e1 != nil || e2 != nil || h > 23 || mi > 59 {
		ctx.SendChain(message.Text("ERROR: 时刻格式应为 HH:MM"))
		return
	}
	overviewMu.Lock()
	overviewCfg.PushTime = fmt.Sprintf("%02d:%02d", h, mi)
	saveOverviewCfgLocked()
	pushTime := overviewCfg.PushTime
	overviewMu.Unlock()
	ctx.SendChain(message.Text("已设置订阅推送时刻为每日 ", pushTime))
}

// overviewPushLoop 每日定时推送 goroutine：到点向订阅群推送总览图（含预警文本）
func overviewPushLoop() {
	for {
		time.Sleep(30 * time.Second)
		cfg := snapshotOverviewCfg()
		if len(cfg.SubGroups) == 0 || cfg.PushTime == "" {
			continue
		}
		now := time.Now()
		if now.Format("15:04") != cfg.PushTime || cfg.LastPushDate == now.Format("2006-01-02") {
			continue
		}
		setDaylight()
		view := Query(7)
		alerts := evaluateAlerts(view)
		// 订阅推送是一张图发多个群，不区分群聊排行，只带全局排行 + 数据收发
		png, err := renderOverviewTimed(view, alerts, sectRank|sectTraffic, 0, 0)
		if err != nil {
			logrus.Errorln("[aifalse] 订阅推送渲染失败:", err)
			continue
		}
		overviewMu.Lock()
		overviewCfg.LastPushDate = now.Format("2006-01-02")
		saveOverviewCfgLocked()
		overviewMu.Unlock()
		pushOverviewToGroups(cfg.SubGroups, alerts, png)
	}
}

// pushOverviewToGroups 通过 bot 实例向群组主动推送（zero.RangeBot 取 Ctx 发送）
func pushOverviewToGroups(groups []int64, alerts []alertItem, png []byte) {
	zero.RangeBot(func(_ int64, bot *zero.Ctx) bool {
		if len(alerts) > 0 {
			text := "数据总览预警："
			for i, a := range alerts {
				if i > 0 {
					text += "；"
				}
				text += a.Text
			}
			bot.SendGroupMessage(groups[0], message.Text(text))
		}
		for _, gid := range groups {
			if bot.SendGroupMessage(gid, message.ImageBytes(png)) == 0 {
				logrus.Warnln("[aifalse] 订阅推送到群", gid, "失败（可能被风控）")
			}
		}
		return true
	})
}

func init() {
	c, ok := control.Lookup("aifalse")
	if !ok {
		logrus.Warnln("[aifalse] 未找到插件控制句柄，数据总览命令未注册")
		return
	}
	// 与 zbputils engine prehandler 相同的按群启用过滤（含黑名单/封禁检查）
	gate := func(ctx *zero.Ctx) bool {
		return c.Handler(ctx.Event.GroupID, ctx.Event.UserID)
	}
	loadOverviewCfgLocked()
	go overviewPushLoop()

	zero.OnRegex(`^数据总览\s*(日|周|月)?$`, gate).SetBlock(true).Handle(overviewHandler(sectAll, "数据总览"))
	zero.OnRegex(`^数据排行\s*(日|周|月)?$`, gate).SetBlock(true).Handle(overviewHandler(sectRank, "数据排行"))
	zero.OnRegex(`^数据响应\s*(日|周|月)?$`, gate).SetBlock(true).Handle(overviewHandler(sectResp, "数据响应"))
	zero.OnRegex(`^数据导出\s*(日|周|月)?$`, gate).SetBlock(true).Handle(exportHandler)
	zero.OnRegex(`^总览订阅\s*(开|关)$`, gate, zero.UserOrGrpAdmin).SetBlock(true).Handle(subHandler)
	zero.OnRegex(`(?i)^总览设置\s*(cpu|内存|错误率)阈值\s*(\d{1,3})$`, gate, zero.SuperUserPermission).SetBlock(true).Handle(thresholdHandler)
	zero.OnRegex(`^总览设置\s*订阅时刻\s*(\d{1,2}):(\d{2})$`, gate, zero.SuperUserPermission).SetBlock(true).Handle(pushTimeHandler)
}
