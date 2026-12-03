// Package botmanager QQ官方机器人多账号管理
//
// 每台官方机器人的凭证保存在 data/<官机QQ号>/official_bot.json，
// 启动时自动加载，无需再改 config.json 的 official 段。
package botmanager

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/FloatTech/ZeroBot-Plugin/driver/official"
	"github.com/FloatTech/ZeroBot-Plugin/driver/official/qmsg"
	ctrl "github.com/FloatTech/zbpctrl"
	"github.com/FloatTech/zbputils/control"
	"github.com/sirupsen/logrus"

	zero "github.com/wdvxdr1123/ZeroBot"
	"github.com/wdvxdr1123/ZeroBot/message"
)

// botConfig 是单台官方机器人的持久化配置。
type botConfig struct {
	AppID           string `json:"app_id"`
	ClientSecret    string `json:"client_secret"`
	SelfID          int64  `json:"self_id"`
	Nickname        string `json:"nickname"`
	Sandbox         bool   `json:"sandbox"`
	AllMessagesToMe bool   `json:"all_messages_to_me"`
}

type botState struct {
	mu     sync.Mutex
	cfg    botConfig
	driver *official.Driver
}

var (
	regs    sync.Map // int64 -> *botState
	startMu sync.Mutex
)

// DataDir 返回某台官方机器人的数据目录 data/<官机QQ号>。
func DataDir(selfID int64) string {
	return filepath.Join("data", strconv.FormatInt(selfID, 10))
}

func configPath(selfID int64) string {
	return filepath.Join(DataDir(selfID), "official_bot.json")
}

func readConfig(selfID int64) (botConfig, error) {
	var bc botConfig
	b, err := os.ReadFile(configPath(selfID))
	if err != nil {
		return bc, err
	}
	err = json.Unmarshal(b, &bc)
	if bc.SelfID == 0 {
		bc.SelfID = selfID
	}
	return bc, err
}

func newDriver(bc botConfig) *official.Driver {
	nickname := make([]string, 0, 1)
	if strings.TrimSpace(bc.Nickname) != "" {
		nickname = append(nickname, strings.TrimSpace(bc.Nickname))
	}
	return official.New(&official.Config{
		AppID:           bc.AppID,
		ClientSecret:    bc.ClientSecret,
		SelfID:          bc.SelfID,
		Nickname:        nickname,
		Sandbox:         bc.Sandbox,
		AllMessagesToMe: bc.AllMessagesToMe,
	})
}

// LoadAll 扫描 data/<官机QQ号>/official_bot.json，把官方机器人追加为额外驱动。
// 需要在 zero.RunAndBlock 之前调用。
func LoadAll(cfg *zero.Config) {
	entries, err := os.ReadDir("data")
	if err != nil {
		return
	}
	// 已在 config.json official 段配置的 AppID 不重复加载，避免同一台机器连两次
	existing := make(map[string]bool)
	for _, dr := range cfg.Driver {
		if od, ok := dr.(*official.Driver); ok {
			existing[od.Conf().AppID] = true
		}
	}
	var drivers []zero.Driver
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		selfID, err := strconv.ParseInt(e.Name(), 10, 64)
		if err != nil || selfID <= 0 {
			continue
		}
		bc, err := readConfig(selfID)
		if err != nil {
			continue
		}
		if existing[bc.AppID] {
			logrus.Warnf("[official] 官机 %d 的 AppID %s 已在 config.json 中配置，跳过 data 中的副本", selfID, bc.AppID)
			continue
		}
		d := newDriver(bc)
		drivers = append(drivers, d)
		regs.Store(selfID, &botState{cfg: bc, driver: d})
		existing[bc.AppID] = true
	}
	if len(drivers) == 0 {
		return
	}
	// 官方驱动放前面，让主驱动最后阻塞，避免官机掉线导致进程退出
	cfg.Driver = append(drivers, cfg.Driver...)
	logrus.Infof("[official] 已从 data/ 加载 %d 台官方机器人", len(drivers))
}

// startDriver 热上线一个官方机器人驱动，无需重启进程。
func startDriver(d *official.Driver) {
	startMu.Lock()
	defer startMu.Unlock()
	prev := zero.BotConfig
	cfg := prev
	cfg.Driver = []zero.Driver{d}
	zero.Run(&cfg)        // 内部 Connect 并异步 Listen
	zero.BotConfig = prev // 恢复全局配置（昵称/前缀/超管等）
}

func appIDExists(appID string) bool {
	found := false
	regs.Range(func(_, v any) bool {
		if v.(*botState).cfg.AppID == appID {
			found = true
			return false
		}
		return true
	})
	return found
}

func addBot(bc botConfig) error {
	cf := &official.Config{
		AppID:           bc.AppID,
		ClientSecret:    bc.ClientSecret,
		SelfID:          bc.SelfID,
		Nickname:        []string{bc.Nickname},
		Sandbox:         bc.Sandbox,
		AllMessagesToMe: bc.AllMessagesToMe,
	}
	if err := cf.Check(); err != nil {
		return err
	}
	if _, ok := regs.Load(bc.SelfID); ok {
		return fmt.Errorf("官机QQ号 %d 已存在", bc.SelfID)
	}
	if appIDExists(bc.AppID) {
		return fmt.Errorf("AppID %s 已存在", bc.AppID)
	}
	if err := os.MkdirAll(DataDir(bc.SelfID), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(bc, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(configPath(bc.SelfID), b, 0o600); err != nil {
		return err
	}
	d := newDriver(bc)
	regs.Store(bc.SelfID, &botState{cfg: bc, driver: d})
	go startDriver(d)
	return nil
}

func lookup(key string) (*botState, bool) {
	if id, err := strconv.ParseInt(key, 10, 64); err == nil {
		if v, ok := regs.Load(id); ok {
			return v.(*botState), true
		}
	}
	var found *botState
	regs.Range(func(_, v any) bool {
		st := v.(*botState)
		if st.cfg.AppID == key {
			found = st
			return false
		}
		return true
	})
	return found, found != nil
}

func removeBot(key string) (botConfig, error) {
	st, ok := lookup(key)
	if !ok {
		return botConfig{}, fmt.Errorf("未找到官机 %s", key)
	}
	st.mu.Lock()
	d := st.driver
	st.driver = nil
	st.mu.Unlock()
	if d != nil {
		d.Close()
	}
	regs.Delete(st.cfg.SelfID)
	_ = os.Remove(configPath(st.cfg.SelfID))
	_ = os.Remove(DataDir(st.cfg.SelfID)) // 目录非空时删除失败，属正常
	return st.cfg, nil
}

func reconnectBot(key string) error {
	st, ok := lookup(key)
	if !ok {
		return fmt.Errorf("未找到官机 %s", key)
	}
	st.mu.Lock()
	if st.driver != nil {
		st.driver.Close()
	}
	d := newDriver(st.cfg)
	st.driver = d
	st.mu.Unlock()
	go startDriver(d)
	return nil
}

func listText() string {
	var rows []*botState
	regs.Range(func(_, v any) bool {
		rows = append(rows, v.(*botState))
		return true
	})
	sort.Slice(rows, func(i, j int) bool { return rows[i].cfg.SelfID < rows[j].cfg.SelfID })
	online := 0
	for _, st := range rows {
		if _, ok := zero.APICallers.Load(st.cfg.SelfID); ok {
			online++
		}
	}
	sb := &strings.Builder{}
	fmt.Fprintf(sb, "**官方机器人** 共 %d 台，在线 %d\n\n", len(rows), online)
	if len(rows) == 0 {
		sb.WriteString("暂无官机，发送「添加官机 <AppID> <ClientSecret> <官机QQ号> [昵称]」添加")
		return sb.String()
	}
	for i, st := range rows {
		status := "离线"
		if _, ok := zero.APICallers.Load(st.cfg.SelfID); ok {
			status = "在线"
		}
		nick := st.cfg.Nickname
		if nick == "" {
			nick = "未命名"
		}
		fmt.Fprintf(sb, "%d. **%s**（%d）%s\n", i+1, nick, st.cfg.SelfID, status)
		fmt.Fprintf(sb, "　　AppID：%s · data/%d\n", st.cfg.AppID, st.cfg.SelfID)
	}
	return sb.String()
}

// keyboard 返回官机管理常用的快捷按钮。
func keyboard() message.Segment {
	return qmsg.Keyboard(
		qmsg.Row(
			qmsg.Command("刷新列表", "官机列表"),
			qmsg.Command("功能菜单", "服务列表"),
		),
	)
}

// managerRule 管理指令权限：超管，或私聊发送（官机没有真实 QQ 号，私聊是最省事的管理入口）。
func managerRule(ctx *zero.Ctx) bool {
	return zero.SuperUserPermission(ctx) || ctx.Event.MessageType == "private"
}

func init() {
	engine := control.AutoRegister(&ctrl.Options[*zero.Ctx]{
		DisableOnDefault:  false,
		Brief:             "QQ官方机器人多账号管理",
		PrivateDataFolder: "official_botmanager",
		Help: "- 添加官机 <AppID> <ClientSecret> <官机QQ号> [昵称]\n" +
			"- 删除官机 <AppID或官机QQ号>\n" +
			"- 重连官机 <AppID或官机QQ号>\n" +
			"- 官机列表",
	})

	engine.OnRegex(`^/?添加官机\s+(\S+)\s+(\S+)\s+(\d+)(?:\s+(.+))?$`, managerRule).SetBlock(true).
		Handle(func(ctx *zero.Ctx) {
			m := ctx.State["regex_matched"].([]string)
			selfID, err := strconv.ParseInt(m[3], 10, 64)
			if err != nil || selfID <= 0 {
				ctx.SendChain(message.Text("ERROR: 官机QQ号必须是正整数"))
				return
			}
			bc := botConfig{
				AppID:        strings.TrimSpace(m[1]),
				ClientSecret: strings.TrimSpace(m[2]),
				SelfID:       selfID,
			}
			if len(m) > 4 {
				bc.Nickname = strings.TrimSpace(m[4])
			}
			if err := addBot(bc); err != nil {
				ctx.SendChain(message.Text("ERROR: ", err))
				return
			}
			ctx.SendChain(message.Text("已添加官机 ", selfID, "，正在上线，稍后用「官机列表」查看状态"))
			// 消息里常有 ClientSecret，尽量撤回
			go ctx.DeleteMessage(ctx.Event.MessageID)
		})

	engine.OnRegex(`^/?删除官机\s+(\S+)$`, managerRule).SetBlock(true).
		Handle(func(ctx *zero.Ctx) {
			m := ctx.State["regex_matched"].([]string)
			bc, err := removeBot(strings.TrimSpace(m[1]))
			if err != nil {
				ctx.SendChain(message.Text("ERROR: ", err))
				return
			}
			ctx.SendChain(message.Text("已删除官机 ", bc.SelfID, "（data/", bc.SelfID, "）"))
		})

	engine.OnRegex(`^/?重连官机\s+(\S+)$`, managerRule).SetBlock(true).
		Handle(func(ctx *zero.Ctx) {
			m := ctx.State["regex_matched"].([]string)
			if err := reconnectBot(strings.TrimSpace(m[1])); err != nil {
				ctx.SendChain(message.Text("ERROR: ", err))
				return
			}
			ctx.SendChain(message.Text("正在重连官机 ", m[1]))
		})

	engine.OnFullMatchGroup([]string{"官机列表", "/官机列表"}, managerRule).SetBlock(true).
		Handle(func(ctx *zero.Ctx) {
			ctx.SendChain(qmsg.Markdown(listText()), keyboard())
		})
}
