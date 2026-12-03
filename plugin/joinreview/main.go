// Package joinreview 提供 QQ 官方机器人进群审核功能：
// 群管理员开启后，机器人收到入群申请会发送带头像与详细信息的 markdown 卡片，
// 支持「管理员一键审批」与「群成员投票」两种模式。
package joinreview

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/FloatTech/ZeroBot-Plugin/driver/official"
	"github.com/FloatTech/ZeroBot-Plugin/driver/official/qmsg"
	ctrl "github.com/FloatTech/zbpctrl"
	"github.com/FloatTech/zbputils/control"
	zero "github.com/wdvxdr1123/ZeroBot"
	"github.com/wdvxdr1123/ZeroBot/message"
)

const helpText = `进群审核
- 进群审核 开启 / 关闭：开启或关闭当前群的进群审核（需群管理员）
- 进群审核 模式 投票：切换为群成员投票模式，每人一票，同意票净领先达标即通过
- 进群审核 模式 管理员：切换为管理员一键审批模式
- 进群审核 票数 3：设置投票模式通过所需的净支持票数
- 开启后收到入群申请会发送带头像、申请标识与验证信息的卡片`

// defaultThreshold 投票模式默认通过票数（同意票减去反对票）
const defaultThreshold = 3

type config struct {
	Groups     map[string]bool   `json:"groups"`               // 群号 -> 是否开启
	Modes      map[string]string `json:"modes,omitempty"`      // 群号 -> admin / vote
	Thresholds map[string]int    `json:"thresholds,omitempty"` // 群号 -> 通过所需净支持票数
}

var (
	cfgMu   sync.Mutex
	cfg     = config{Groups: map[string]bool{}}
	cfgPath string
)

// voteRecord 是一条入群申请的投票记录（key = join_request_id）
type voteRecord struct {
	name    string
	approve map[string]struct{} // 投同意的群成员 openid
	decline map[string]struct{} // 投反对的群成员 openid
	decided bool
	at      time.Time
}

var (
	voteMu sync.Mutex
	votes  = map[string]*voteRecord{}
)

func init() {
	en := control.AutoRegister(&ctrl.Options[*zero.Ctx]{
		DisableOnDefault:  false,
		Brief:             "进群审核（管理员审批 / 群成员投票）",
		Help:              helpText,
		PrivateDataFolder: "joinreview",
	})
	cfgPath = filepath.Join(en.DataFolder(), "config.json")
	loadConfig()
	official.SetJoinReviewVoteHandler(onVote)

	en.On("request/group/add").SetBlock(true).Handle(onJoinRequest)
	// 同时兼容「进群审核」「/进群审核 开启」以及快捷发送带的尾部空格
	en.OnRegex(`^\s*[/／]?\s*进群审核\s*(.*)$`).SetBlock(true).Handle(onCommand)
}

func loadConfig() {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	initMapsLocked()
	b, err := os.ReadFile(cfgPath)
	if err != nil {
		return
	}
	_ = json.Unmarshal(b, &cfg)
	initMapsLocked()
}

func initMapsLocked() {
	if cfg.Groups == nil {
		cfg.Groups = map[string]bool{}
	}
	if cfg.Modes == nil {
		cfg.Modes = map[string]string{}
	}
	if cfg.Thresholds == nil {
		cfg.Thresholds = map[string]int{}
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

func groupKey(groupID int64) string { return strconv.FormatInt(groupID, 10) }

func isEnabled(groupID int64) bool {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	return cfg.Groups[groupKey(groupID)]
}

func setEnabled(groupID int64, on bool) {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	key := groupKey(groupID)
	if on {
		cfg.Groups[key] = true
	} else {
		delete(cfg.Groups, key)
	}
	saveConfigLocked()
}

// groupMode 返回审批模式：vote 为群成员投票，其余为管理员审批
func groupMode(groupID int64) string {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	if cfg.Modes[groupKey(groupID)] == "vote" {
		return "vote"
	}
	return "admin"
}

func setGroupMode(groupID int64, mode string) {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	key := groupKey(groupID)
	if mode == "vote" {
		cfg.Modes[key] = "vote"
	} else {
		delete(cfg.Modes, key)
	}
	saveConfigLocked()
}

// groupThreshold 返回当前群投票通过所需的净支持票数
func groupThreshold(groupID int64) int {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	if n := cfg.Thresholds[groupKey(groupID)]; n > 0 {
		return n
	}
	return defaultThreshold
}

func setGroupThreshold(groupID int64, n int) {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	key := groupKey(groupID)
	if n == defaultThreshold {
		delete(cfg.Thresholds, key)
	} else {
		cfg.Thresholds[key] = n
	}
	saveConfigLocked()
}

func requireAdmin(ctx *zero.Ctx) bool {
	if !zero.AdminPermission(ctx) {
		ctx.SendChain(message.Text("仅群管理员或机器人主人可以修改进群审核设置"))
		return false
	}
	return true
}

func onCommand(ctx *zero.Ctx) {
	if ctx.Event.GroupID == 0 {
		ctx.SendChain(message.Text("进群审核只能在群聊中使用"))
		return
	}
	arg := ""
	if m, ok := ctx.State["regex_matched"].([]string); ok && len(m) > 1 {
		arg = strings.TrimSpace(m[1])
	}
	gid := ctx.Event.GroupID
	fields := strings.Fields(arg)
	if len(fields) == 0 {
		ctx.SendChain(message.Text(statusText(gid)))
		return
	}

	switch fields[0] {
	case "开启", "开", "on":
		if !requireAdmin(ctx) {
			return
		}
		setEnabled(gid, true)
		ctx.SendChain(message.Text(fmt.Sprintf("已开启进群审核。\n当前模式：%s\n请确认机器人是群管理员，否则收不到入群申请事件。", modeText(gid))))
	case "关闭", "关", "off":
		if !requireAdmin(ctx) {
			return
		}
		setEnabled(gid, false)
		ctx.SendChain(message.Text("已关闭本群的进群审核"))
	case "投票":
		if !requireAdmin(ctx) {
			return
		}
		setGroupMode(gid, "vote")
		ctx.SendChain(message.Text(fmt.Sprintf("已切换为群成员投票模式。\n每人一票，同意票净领先 %d 票即通过。", groupThreshold(gid))))
	case "管理员", "审批":
		if !requireAdmin(ctx) {
			return
		}
		setGroupMode(gid, "admin")
		ctx.SendChain(message.Text("已切换为管理员一键审批模式，按钮仅群管理员可点击。"))
	case "模式":
		if len(fields) < 2 {
			ctx.SendChain(message.Text("当前模式：" + modeText(gid)))
			return
		}
		if !requireAdmin(ctx) {
			return
		}
		switch fields[1] {
		case "投票", "vote":
			setGroupMode(gid, "vote")
			ctx.SendChain(message.Text(fmt.Sprintf("已切换为群成员投票模式。\n每人一票，同意票净领先 %d 票即通过。", groupThreshold(gid))))
		case "管理员", "审批", "admin":
			setGroupMode(gid, "admin")
			ctx.SendChain(message.Text("已切换为管理员一键审批模式，按钮仅群管理员可点击。"))
		default:
			ctx.SendChain(message.Text("未知模式，可用：模式 投票 / 模式 管理员"))
		}
	case "票数":
		if len(fields) < 2 {
			ctx.SendChain(message.Text(fmt.Sprintf("当前投票通过票数：净支持 %d 票", groupThreshold(gid))))
			return
		}
		if !requireAdmin(ctx) {
			return
		}
		n, err := strconv.Atoi(fields[1])
		if err != nil || n < 1 || n > 50 {
			ctx.SendChain(message.Text("票数需为 1~50 之间的整数"))
			return
		}
		setGroupThreshold(gid, n)
		ctx.SendChain(message.Text(fmt.Sprintf("已设置投票通过票数：同意票净领先 %d 票", n)))
	default:
		ctx.SendChain(message.Text(statusText(gid)))
	}
}

func modeText(groupID int64) string {
	if groupMode(groupID) == "vote" {
		return fmt.Sprintf("群成员投票（净支持 %d 票通过）", groupThreshold(groupID))
	}
	return "管理员审批"
}

func statusText(groupID int64) string {
	status := "未开启"
	if isEnabled(groupID) {
		status = "已开启"
	}
	return fmt.Sprintf("本群进群审核：%s\n审批模式：%s\n\n"+
		"进群审核 开启 / 关闭\n"+
		"进群审核 模式 投票 / 模式 管理员\n"+
		"进群审核 票数 3", status, modeText(groupID))
}

func onJoinRequest(ctx *zero.Ctx) {
	gid := ctx.Event.GroupID
	if gid == 0 || !isEnabled(gid) {
		return
	}
	memberOpenID, requestID, ok := splitFlag(ctx.Event.Flag)
	if !ok {
		return
	}
	name := "未知用户"
	if ctx.Event.Sender != nil {
		if n := strings.TrimSpace(ctx.Event.Sender.Name()); n != "" {
			name = n
		}
	}
	name = strings.ReplaceAll(name, "\n", " ")

	mode := groupMode(gid)
	threshold := groupThreshold(gid)
	if mode == "vote" {
		ensureVoteRecord(requestID, name)
	}

	content := buildJoinCard(name, memberOpenID, ctx.Event.Time, ctx.Event.Comment, mode, threshold)

	approveLabel, denyLabel := "✅ 同意入群", "❌ 拒绝"
	perm := qmsg.PermissionAdmin
	if mode == "vote" {
		approveLabel, denyLabel = "✅ 投同意", "❌ 投反对"
		perm = qmsg.PermissionEveryone
	}

	approve := qmsg.Callback(approveLabel, official.JoinReviewButtonDataForMode("approve", memberOpenID, requestID, mode))
	approve.Action.Permission = qmsg.Permission{Type: perm}
	approve.RenderData.Style = qmsg.StyleWhiteOnBlue

	deny := qmsg.Callback(denyLabel, official.JoinReviewButtonDataForMode("decline", memberOpenID, requestID, mode))
	deny.Action.Permission = qmsg.Permission{Type: perm}
	deny.RenderData.Style = qmsg.StyleRedOnWhite

	ctx.SendChain(
		qmsg.Markdown(content),
		qmsg.Keyboard(qmsg.Row(approve, deny)),
	)
}

// buildJoinCard 生成入群申请卡片：头像 + 昵称 + 申请标识 + 时间 + 申请方式 + 验证信息。
func buildJoinCard(name, memberOpenID string, unix int64, comment, mode string, threshold int) string {
	var sb strings.Builder
	sb.WriteString("## 📥 入群申请\n\n")
	if avatar := official.AvatarURL(memberOpenID); avatar != "" {
		sb.WriteString("![申请人头像](")
		sb.WriteString(avatar)
		sb.WriteString(")\n\n")
	}
	sb.WriteString("**申请人**：")
	sb.WriteString(name)
	sb.WriteString("\n")
	sb.WriteString("**申请标识**：")
	sb.WriteString(openIDShort(memberOpenID))
	sb.WriteString("\n")
	if unix > 0 {
		sb.WriteString("**申请时间**：")
		sb.WriteString(time.Unix(unix, 0).Format("2006-01-02 15:04"))
		sb.WriteString("\n")
	}

	source, details := splitApplyComment(comment)
	if source != "" {
		sb.WriteString("**申请方式**：")
		sb.WriteString(source)
		sb.WriteString("\n")
	}
	if len(details) > 0 {
		sb.WriteString("\n")
		for _, line := range details {
			sb.WriteString("> ")
			sb.WriteString(line)
			sb.WriteString("\n")
		}
	}

	sb.WriteString("\n")
	if mode == "vote" {
		sb.WriteString("> 🗳️ 群成员投票：每人一票，同意票净领先 ")
		sb.WriteString(strconv.Itoa(threshold))
		sb.WriteString(" 票即通过")
	} else {
		sb.WriteString("> 请群管理员点击下方按钮审批（仅管理员可操作）")
	}
	content := []rune(sb.String())
	if len(content) > 1500 {
		content = content[:1500]
	}
	return string(content)
}

// splitApplyComment 把驱动汇总的申请信息拆成申请方式与其余明细
func splitApplyComment(comment string) (source string, details []string) {
	for _, line := range strings.Split(comment, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "申请方式：") {
			source = strings.TrimSpace(strings.TrimPrefix(line, "申请方式："))
			continue
		}
		details = append(details, line)
	}
	return source, details
}

// openIDShort 展示 openid 尾部，便于区分同名申请人
func openIDShort(openID string) string {
	r := []rune(strings.TrimSpace(openID))
	if len(r) == 0 {
		return "未知"
	}
	if len(r) <= 8 {
		return string(r)
	}
	return "…" + string(r[len(r)-8:])
}

// ensureVoteRecord 为申请准备投票记录（已存在则保留）
func ensureVoteRecord(requestID, name string) {
	if requestID == "" {
		return
	}
	voteMu.Lock()
	defer voteMu.Unlock()
	cleanupVotesLocked()
	if rec := votes[requestID]; rec != nil {
		if name != "" && rec.name == "" {
			rec.name = name
		}
		return
	}
	votes[requestID] = &voteRecord{
		name:    name,
		approve: map[string]struct{}{},
		decline: map[string]struct{}{},
		at:      time.Now(),
	}
}

// cleanupVotesLocked 清理超过 1 小时的投票记录（调用方需持有 voteMu）
func cleanupVotesLocked() {
	for k, rec := range votes {
		if time.Since(rec.at) > time.Hour {
			delete(votes, k)
		}
	}
}

// onVote 处理投票模式下的按钮点击：记录票数，达到净支持阈值时交由驱动审批。
func onVote(ev official.JoinReviewVoteEvent) official.JoinReviewVoteResult {
	// 管理员模式的旧卡片仍按管理员一键审批处理（按钮本身受平台管理员权限保护）
	if ev.Mode != "vote" {
		return official.JoinReviewVoteResult{}
	}
	// 非投票群走默认管理员审批逻辑
	if groupMode(ev.GroupID) != "vote" {
		return official.JoinReviewVoteResult{}
	}
	if ev.RequestID == "" || ev.OperatorOpenID == "" || (ev.Op != "approve" && ev.Op != "decline") {
		return official.JoinReviewVoteResult{Handled: true}
	}
	threshold := groupThreshold(ev.GroupID)
	who := openIDShort(ev.OperatorOpenID)

	voteMu.Lock()
	cleanupVotesLocked()
	rec := votes[ev.RequestID]
	if rec == nil {
		rec = &voteRecord{
			approve: map[string]struct{}{},
			decline: map[string]struct{}{},
			at:      time.Now(),
		}
		votes[ev.RequestID] = rec
	}
	rec.at = time.Now()

	if rec.decided {
		voteMu.Unlock()
		return official.JoinReviewVoteResult{Handled: true, Reply: "该入群申请已处理完毕"}
	}
	if _, ok := rec.approve[ev.OperatorOpenID]; ok {
		voteMu.Unlock()
		return official.JoinReviewVoteResult{Handled: true, Reply: "你已投过票，同一申请每人只能投一次"}
	}
	if _, ok := rec.decline[ev.OperatorOpenID]; ok {
		voteMu.Unlock()
		return official.JoinReviewVoteResult{Handled: true, Reply: "你已投过票，同一申请每人只能投一次"}
	}
	if ev.Op == "approve" {
		rec.approve[ev.OperatorOpenID] = struct{}{}
	} else {
		rec.decline[ev.OperatorOpenID] = struct{}{}
	}
	a, d := len(rec.approve), len(rec.decline)
	lead := a - d
	name := rec.name
	if name == "" {
		name = "该申请人"
	}

	final := ""
	if lead >= threshold {
		final = "approve"
	} else if -lead >= threshold {
		final = "decline"
	}
	if final != "" {
		rec.decided = true
	}
	voteMu.Unlock()

	voteLabel := "同意"
	if ev.Op == "decline" {
		voteLabel = "反对"
	}
	var reply string
	switch final {
	case "approve":
		reply = fmt.Sprintf("🗳️ %s 投了「%s」\n📊 ✅ %d · ❌ %d，已达到通过票数，正在同意「%s」入群…",
			who, voteLabel, a, d, name)
	case "decline":
		reply = fmt.Sprintf("🗳️ %s 投了「%s」\n📊 ✅ %d · ❌ %d，已达到拒绝票数，正在拒绝「%s」入群…",
			who, voteLabel, a, d, name)
	default:
		reply = fmt.Sprintf("🗳️ %s 投了「%s」\n📊 当前 ✅ %d · ❌ %d，净支持 %d 票（需 %d 票通过）",
			who, voteLabel, a, d, lead, threshold)
	}
	return official.JoinReviewVoteResult{Handled: true, Reply: reply, Final: final}
}

// splitFlag 解析驱动生成的 "member_openid|join_request_id"。
func splitFlag(flag string) (memberOpenID, requestID string, ok bool) {
	parts := strings.SplitN(flag, "|", 2)
	if len(parts) != 2 {
		return "", "", false
	}
	memberOpenID = strings.TrimSpace(parts[0])
	requestID = strings.TrimSpace(parts[1])
	if memberOpenID == "" || requestID == "" {
		return "", "", false
	}
	return memberOpenID, requestID, true
}
