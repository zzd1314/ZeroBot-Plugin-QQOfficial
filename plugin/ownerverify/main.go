// Package ownerverify 通过控制台验证码把用户添加为超级用户（主人）。
//
// 流程：
//  1. 群聊/私聊发送「申请主人」，插件在控制台打印一次性验证码，群内不显示验证码；
//  2. 服务器管理员查看控制台，把验证码私下交给申请人；
//  3. 申请人发送「验证主人 123456」，验证码只对申请人有效，通过后写入 data/superusers.txt，
//     并即时加入 zero.BotConfig.SuperUsers，无需重启。
package ownerverify

import (
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	ctrl "github.com/FloatTech/zbpctrl"
	"github.com/FloatTech/zbputils/control"
	"github.com/sirupsen/logrus"
	zero "github.com/wdvxdr1123/ZeroBot"
	"github.com/wdvxdr1123/ZeroBot/message"
)

const (
	codeTTL         = 10 * time.Minute // 验证码有效期
	requestCooldown = time.Minute      // 同一用户两次申请的间隔
	maxVerifyTries  = 5                // 同一验证码允许输错的次数
	maxPending      = 100              // 同时待验证的申请上限，防止刷爆内存/控制台
	superusersFile  = "data/superusers.txt"
)

type claim struct {
	userID    int64
	groupID   int64
	nickname  string
	code      string
	createdAt time.Time
	attempts  int
}

var (
	engine = control.AutoRegister(&ctrl.Options[*zero.Ctx]{
		DisableOnDefault: false,
		Brief:            "主人验证",
		Help: "申请主人：生成仅控制台可见的验证码（10 分钟内有效）\n" +
			"验证主人 <验证码>：凭验证码把自己添加为超级用户\n" +
			"取消主人申请：作废当前待验证的申请",
	})

	mu          sync.Mutex
	pending     = map[int64]*claim{}    // key: 申请人 UserID
	lastRequest = map[int64]time.Time{} // key: 申请人 UserID
)

func init() {
	// 同时兼容带 /、！、! 前缀与不带前缀的写法。
	engine.OnPrefixGroup([]string{"申请主人", "/申请主人", "！申请主人", "!申请主人"}).SetBlock(true).
		Handle(handleRequest)
	engine.OnPrefixGroup([]string{"验证主人", "/验证主人", "！验证主人", "!验证主人"}).SetBlock(true).
		Handle(handleVerify)
	engine.OnPrefixGroup([]string{"取消主人申请", "/取消主人申请", "！取消主人申请", "!取消主人申请"}).SetBlock(true).
		Handle(handleCancel)
}

func handleRequest(ctx *zero.Ctx) {
	userID := ctx.Event.UserID
	if userID == 0 {
		return
	}
	if isSuperUser(userID) {
		ctx.SendChain(message.Text("你已经是主人了，无需重复申请。"))
		return
	}
	if strings.TrimSpace(argString(ctx)) != "" {
		ctx.SendChain(message.Text("用法：申请主人（不需要填写其他内容）"))
		return
	}

	now := time.Now()
	code, err := randomCode()
	if err != nil {
		logrus.Errorln("[ownerverify] 生成验证码失败:", err)
		ctx.SendChain(message.Text("生成验证码失败，请稍后再试。"))
		return
	}

	mu.Lock()
	cleanupLocked(now)
	if last, ok := lastRequest[userID]; ok {
		if wait := requestCooldown - now.Sub(last); wait > 0 {
			mu.Unlock()
			ctx.SendChain(message.Text("申请太频繁了，请 ", int(wait.Seconds())+1, " 秒后再试。"))
			return
		}
	}
	if _, ok := pending[userID]; !ok && len(pending) >= maxPending {
		mu.Unlock()
		ctx.SendChain(message.Text("当前申请人数过多，请稍后再试。"))
		return
	}
	c := &claim{
		userID:    userID,
		groupID:   ctx.Event.GroupID,
		nickname:  safeNickname(ctx.Event.Sender.NickName),
		code:      code,
		createdAt: now,
	}
	pending[userID] = c
	lastRequest[userID] = now
	mu.Unlock()

	logClaim(c)
	ctx.SendChain(message.Text(
		"已生成验证码，但只输出在机器人控制台（群内不会显示）。\n",
		"请在 10 分钟内让服务器管理员查看控制台，把验证码私下发给你，",
		"然后发送「验证主人 验证码」完成确认。\n",
		"验证码只对本次申请人有效，其他人拿到也无法使用。"))
}

func handleVerify(ctx *zero.Ctx) {
	userID := ctx.Event.UserID
	if userID == 0 {
		return
	}
	code := strings.TrimSpace(argString(ctx))
	if len(code) != 6 || !allDigits(code) {
		ctx.SendChain(message.Text("验证码格式不对，请发送「验证主人 123456」这样的 6 位数字。"))
		return
	}

	now := time.Now()
	mu.Lock()
	cleanupLocked(now)
	c := pending[userID]
	if c == nil {
		mu.Unlock()
		ctx.SendChain(message.Text("没有待验证的申请，请先发送「申请主人」。"))
		return
	}
	if c.code != code {
		c.attempts++
		left := maxVerifyTries - c.attempts
		if left <= 0 {
			delete(pending, userID)
			delete(lastRequest, userID)
		}
		mu.Unlock()
		if left <= 0 {
			ctx.SendChain(message.Text("验证码错误次数过多，本次申请已失效，请重新申请。"))
		} else {
			ctx.SendChain(message.Text("验证码错误，还可尝试 ", left, " 次。"))
		}
		return
	}
	if isSuperUser(userID) {
		delete(pending, userID)
		delete(lastRequest, userID)
		mu.Unlock()
		ctx.SendChain(message.Text("你已经是主人了，无需重复添加。"))
		return
	}
	if err := addSuperUser(userID); err != nil {
		mu.Unlock()
		logrus.Errorln("[ownerverify] 写入超级用户失败:", err)
		ctx.SendChain(message.Text("验证码正确，但保存超级用户失败，请查看控制台日志后重试。"))
		return
	}
	delete(pending, userID)
	delete(lastRequest, userID)
	mu.Unlock()

	logrus.Infof("[ownerverify] 用户 %s（ID: %d）已通过控制台验证码成为超级用户",
		c.nickname, userID)
	ctx.SendChain(message.Text(
		"验证成功，你已被添加为超级用户（主人）。\n",
		"本次修改已写入 data/superusers.txt，重启机器人后仍然有效。"))
}

func handleCancel(ctx *zero.Ctx) {
	userID := ctx.Event.UserID
	if userID == 0 {
		return
	}
	mu.Lock()
	_, ok := pending[userID]
	delete(pending, userID)
	delete(lastRequest, userID)
	mu.Unlock()

	if ok {
		ctx.SendChain(message.Text("已取消本次主人申请，验证码同时作废。"))
	} else {
		ctx.SendChain(message.Text("当前没有待验证的主人申请。"))
	}
}

// logClaim 把验证码只打印到控制台，群聊响应中绝不包含验证码。
func logClaim(c *claim) {
	from := "私聊"
	if c.groupID != 0 {
		from = fmt.Sprintf("群 %d", c.groupID)
	}
	// 拆成多行输出，方便管理员在滚动日志中快速定位验证码。
	logrus.Warnf("[ownerverify] 收到主人申请（%s）", from)
	logrus.Warnf("[ownerverify] 申请人：%s（ID: %d）", c.nickname, c.userID)
	logrus.Warnf("[ownerverify] 验证码：%s（%s 内有效，仅限本次申请人）", c.code, codeTTL)
	logrus.Warnf("[ownerverify] 确认方式：让申请人在群聊或私聊发送「验证主人 %s」", c.code)
	logrus.Warnln("[ownerverify] 提醒：验证码仅出现在控制台，请私下交给申请人，不要发到群里")
}

func cleanupLocked(now time.Time) {
	for id, c := range pending {
		if now.Sub(c.createdAt) >= codeTTL {
			delete(pending, id)
		}
	}
	for id, t := range lastRequest {
		if now.Sub(t) >= codeTTL {
			delete(lastRequest, id)
		}
	}
}

func randomCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

func allDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func safeNickname(s string) string {
	s = strings.TrimSpace(strings.NewReplacer("\r", " ", "\n", " ").Replace(s))
	if s == "" {
		return "未知"
	}
	runes := []rune(s)
	if len(runes) > 30 {
		s = string(runes[:30]) + "…"
	}
	return s
}

func argString(ctx *zero.Ctx) string {
	args, _ := ctx.State["args"].(string)
	return args
}

func isSuperUser(id int64) bool {
	for _, su := range zero.BotConfig.SuperUsers {
		if su == id {
			return true
		}
	}
	return false
}

// addSuperUser 先持久化再更新运行时列表；调用方需持有 mu。
func addSuperUser(id int64) error {
	if err := appendSuperUserFile(superusersFile, id); err != nil {
		return err
	}
	if isSuperUser(id) {
		return nil
	}
	users := make([]int64, len(zero.BotConfig.SuperUsers)+1)
	copy(users, zero.BotConfig.SuperUsers)
	users[len(users)-1] = id
	zero.BotConfig.SuperUsers = users
	return nil
}

func appendSuperUserFile(path string, id int64) error {
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	content := string(b)
	if superUserInFile(content, id) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()

	prefix := ""
	if len(content) > 0 && !strings.HasSuffix(content, "\n") {
		prefix = "\n"
	}
	_, err = f.WriteString(prefix + strconv.FormatInt(id, 10) + "\n")
	return err
}

func superUserInFile(content string, id int64) bool {
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if n, err := strconv.ParseInt(line, 10, 64); err == nil && n == id {
			return true
		}
	}
	return false
}
