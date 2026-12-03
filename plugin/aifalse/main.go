// Package aifalse 暂时只有服务器监控
package aifalse

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"io"
	"math"
	"math/rand"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/FloatTech/floatbox/file"
	"github.com/FloatTech/gg"
	"github.com/FloatTech/gg/factory"
	ctrl "github.com/FloatTech/zbpctrl"
	"github.com/FloatTech/zbputils/control"
	"github.com/FloatTech/zbputils/ctxext"
	"github.com/FloatTech/zbputils/img/text"

	"github.com/FloatTech/ZeroBot-Plugin/gpuaccel"
	"github.com/disintegration/imaging"
	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/mem"
	"github.com/shirou/gopsutil/v4/sensors"
	"github.com/sirupsen/logrus"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"

	"github.com/FloatTech/ZeroBot-Plugin/kanban/banner"

	zero "github.com/wdvxdr1123/ZeroBot"
	"github.com/wdvxdr1123/ZeroBot/message"
)

// wmiGPUInfo 运行时初始化：
// - Windows: 通过 PowerShell Get-CimInstance / Get-PnpDevice 查询所有品牌显卡名称和显存
// - Linux/macOS: 通过 lspci 查询 VGA/3D 控制器
// 变量名沿用旧名（原本打算用 WMI 但该库在 Windows Server 上不可用，改用 PowerShell）
var (
	wmiGPUInfo func() []gpuInfo
)

type gpuInfo struct {
	Name     string
	Vendor   string  // "NVIDIA" / "Intel" / "AMD" / "Unknown"
	MemTotal float64 // MiB, 0 = unknown
}

// detectVendor 从显卡名称字符串中识别厂商（全平台通用）。
func detectVendor(name string) string {
	lower := strings.ToLower(name)
	switch {
	case strings.Contains(lower, "nvidia"), strings.Contains(lower, "geforce"),
		strings.Contains(lower, "quadro"), strings.Contains(lower, "tesla"),
		strings.Contains(lower, "rtx"), strings.Contains(lower, "gtx"),
		strings.Contains(lower, "titan"):
		return "NVIDIA"
	case strings.Contains(lower, "amd"), strings.Contains(lower, "radeon"),
		strings.Contains(lower, "firepro"), strings.Contains(lower, "vega"),
		strings.Contains(lower, "ryzen"):
		return "AMD"
	case strings.Contains(lower, "intel"), strings.Contains(lower, "iris"),
		strings.Contains(lower, "uhd"), strings.Contains(lower, "arc"),
		strings.Contains(lower, "hd graphics"):
		return "Intel"
	}
	return "Unknown"
}

const (
	canvasW   = 1280
	cardw     = canvasW - 70 - 70 // 两侧各 70 边距
	topPad    = 70
	titleH    = 250
	basicH    = 380
	gap       = 40
	bottomPad = 70
)

var (
	boottime   = time.Now()
	isday      bool
	lightcolor = [3][4]uint8{{255, 70, 0, 255}, {255, 165, 0, 255}, {145, 240, 145, 255}}
	darkcolor  = [3][4]uint8{{215, 50, 0, 255}, {205, 135, 0, 255}, {115, 200, 115, 255}}

	// 后台 CPU 采样器：避免每次自检都阻塞 1 秒等 cpu.Percent
	cpuMu      sync.RWMutex
	cpuOverall float64
	cpuModel   string
	cpuMhz     float64
	cpuCore    int
	cpuThread  int

	// 资源缓存：头像按 uid 缓存，字体全局加载一次，背景读取本地文件
	avatarCache sync.Map // int64 -> []byte
	fontMu      sync.Mutex
	fontBytes   []byte
	bgMu        sync.Mutex
	bgImage     image.Image

	// 带超时的 HTTP 客户端：floatbox/web.NewDefaultClient 和 http.DefaultClient 均无超时，
	// 头像下载在网络异常时会挂死导致自检迟迟不出图，这里统一设置 10s 超时。
	httpClient = &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			Proxy: http.ProxyFromEnvironment,
		},
	}

	// 数据目录（data/aifalse/），背景图等本地资源存放于此
	dataFolder string
)

func init() { // 插件主体
	startCPUSampler()

	engine := control.AutoRegister(&ctrl.Options[*zero.Ctx]{
		DisableOnDefault:  false,
		Brief:             "自检, 全局限速",
		PrivateDataFolder: "aifalse",
		Help: "- 查询计算机当前活跃度: [检查身体 | 自检 | 启动自检 | 系统状态]\n" +
			"- 设置默认限速为每 m [分钟 | 秒] n 次触发",
	})
	dataFolder = engine.DataFolder()
	c, ok := control.Lookup("aifalse")
	if !ok {
		panic("register aifalse error")
	}
	m := c.GetData(0)
	n := (m >> 16) & 0xffff
	m &= 0xffff
	if m != 0 || n != 0 {
		ctxext.SetDefaultLimiterManagerParam(time.Duration(m)*time.Second, int(n))
		logrus.Infoln("设置默认限速为每", m, "秒触发", n, "次")
	}
	// 机器人头像设置（官方机器人的 SelfID 是合成 ID，拿不到 QQ 头像，由主人发图设置）
	engine.OnRegex(`^设置自检头像$`, zero.SuperUserPermission).SetBlock(true).Handle(setAvatarHandler)

	// 自检不限制权限：官方群消息事件不带 member_role，AdminPermission 只能认出主人，
	// 普通群成员/管理员都会被拦截，这里放开给所有群友使用。
	engine.OnFullMatchGroup([]string{"检查身体", "自检", "启动自检", "系统状态"}).SetBlock(true).
		Handle(func(ctx *zero.Ctx) {
			now := time.Now().Hour()
			isday = now > 7 && now < 19

			botrunstatus := ctx.CallAction("get_status", zero.Params{}).Data
			botverisoninfo := ctx.GetVersionInfo()
			sb := &strings.Builder{}
			sb.WriteString("在线(")
			sb.WriteString(botverisoninfo.Get("app_name").String())
			sb.WriteString("-")
			sb.WriteString(botverisoninfo.Get("app_version").String())
			sb.WriteString(") | 收")
			sb.WriteString(botrunstatus.Get("stat").Get("message_received").String())
			sb.WriteString(" | 发")
			sb.WriteString(botrunstatus.Get("stat").Get("message_sent").String())
			sb.WriteString(" | 群")
			sb.WriteString(strconv.Itoa(len(ctx.GetGroupList().Array())))
			sb.WriteString(" | 好友")
			sb.WriteString(strconv.Itoa(len(ctx.GetFriendList().Array())))

			img, err := drawstatus(ctx.State["manager"].(*ctrl.Control[*zero.Ctx]), ctx.Event.SelfID, zero.BotConfig.NickName[0], sb.String())
			if err != nil {
				ctx.SendChain(message.Text("ERROR: ", err))
				return
			}
			sendimg, err := factory.ToBytes(img)
			if err != nil {
				ctx.SendChain(message.Text("ERROR: ", err))
				return
			}
			if !sendImageWithRetry(ctx, sendimg) {
				ctx.SendChain(message.Text("ERROR: 可能被风控了"))
			}
		})

	engine.OnRegex(`^设置默认限速为每\s*(\d+)\s*(分钟|秒)\s*(\d+)\s*次触发$`, zero.SuperUserPermission).SetBlock(true).
		Handle(func(ctx *zero.Ctx) {
			c, ok := ctx.State["manager"].(*ctrl.Control[*zero.Ctx])
			if !ok {
				ctx.SendChain(message.Text("ERROR: no such plugin"))
				return
			}
			m, err := strconv.ParseInt(ctx.State["regex_matched"].([]string)[1], 10, 64)
			if err != nil {
				ctx.SendChain(message.Text("ERROR: ", err))
				return
			}
			if ctx.State["regex_matched"].([]string)[2] == "分钟" {
				m *= 60
			}
			if m >= 65536 || m <= 0 {
				ctx.SendChain(message.Text("ERROR: interval too big"))
				return
			}
			n, err := strconv.ParseInt(ctx.State["regex_matched"].([]string)[3], 10, 64)
			if err != nil {
				ctx.SendChain(message.Text("ERROR: ", err))
				return
			}
			if n >= 65536 || n <= 0 {
				ctx.SendChain(message.Text("ERROR: burst too big"))
				return
			}
			ctxext.SetDefaultLimiterManagerParam(time.Duration(m)*time.Second, int(n))
			err = c.SetData(0, (m&0xffff)|((n<<16)&0xffff0000))
			if err != nil {
				ctx.SendChain(message.Text("ERROR: ", err))
				return
			}
			ctx.SendChain(message.Text("设置默认限速为每", m, "秒触发", n, "次"))
		})
}

// sendImageWithRetry 发送图片消息，失败间隔 3s 重试一次。
// NapCat 对大图偶发 sendMsg 超时（NTEvent 1200，多为消息队列拥堵而非真风控），
// 稍候重发通常即可成功；两次都失败才返回 false 由调用方兜底提示。
func sendImageWithRetry(ctx *zero.Ctx, img []byte) bool {
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			time.Sleep(3 * time.Second)
		}
		if id := ctx.SendChain(message.ImageBytes(img)); id.ID() != 0 {
			return true
		}
	}
	return false
}

// startCPUSampler 启动一个常驻 goroutine 周期性采样 CPU 占用，
// 这样自检时无需再阻塞 1 秒等待 cpu.Percent 返回，显著加快生成速度。
func startCPUSampler() {
	info, err := cpu.Info()
	if err == nil && len(info) > 0 {
		core, _ := cpu.Counts(false)
		thread, _ := cpu.Counts(true)
		cpuMu.Lock()
		cpuModel = strings.TrimSpace(info[0].ModelName)
		cpuMhz = info[0].Mhz
		cpuCore = core
		cpuThread = thread
		cpuMu.Unlock()
	}
	go func() {
		for {
			p, err := cpu.Percent(time.Second, false)
			if err == nil && len(p) > 0 {
				cpuMu.Lock()
				cpuOverall = p[0]
				cpuMu.Unlock()
			}
			time.Sleep(time.Second)
		}
	}()
}

func drawstatus(m *ctrl.Control[*zero.Ctx], uid int64, botname string, botrunstatus string) (sendimg image.Image, err error) {
	// 并行采集较慢的硬件数据（磁盘、nvidia-smi、温度/风扇/功耗传感器），
	// 同时主流程读取已缓存/快速的资源（字体、头像、背景、内存）。
	gather := &sync.WaitGroup{}
	gather.Add(4)
	var (
		disks     []*status
		moreinfos []*status
		gpus      []*status
		temps     []*status
		fans      []*status
		powers    []*status
		eDisk     error
		eMore     error
		eGPU      error
	)
	go func() { defer gather.Done(); disks, eDisk = diskstate() }()
	go func() { defer gather.Done(); moreinfos, eMore = moreinfo(m) }()
	go func() { defer gather.Done(); gpus, eGPU = gpustate() }()
	// tempstate 不返回 error（失败时返回 nil 切片），所以不需要 eTemp
	go func() { defer gather.Done(); temps, fans, powers = tempstate() }()

	basics, err := basicstate()
	if err != nil {
		return
	}
	back := loadBackground() // 自带兜底背景图，不会失败
	avatarbuf, _ := loadAvatar(uid)
	fontbyte, err := getFont()
	if err != nil {
		return
	}

	gather.Wait()
	// 磁盘 / 详细信息属于"尽量显示"的信息：某一路采集失败时只打日志并降级，
	// 不要让整张自检图变成 "ERROR: xxx"（以前这里直接 return err，任一路失败就全图消失）。
	if eDisk != nil {
		logrus.Warnln("[aifalse] 磁盘信息采集失败:", eDisk)
	}
	if eMore != nil {
		logrus.Warnln("[aifalse] 详细信息采集失败:", eMore)
	}
	// GPU / 温度为可选信息：取不到就跳过对应卡片
	_ = eGPU
	if len(disks) == 0 {
		disks = []*status{{name: "/", text: []string{"无可用磁盘"}}}
	}
	if len(moreinfos) == 0 {
		moreinfos = []*status{{name: "状态", text: []string{"详细信息采集失败"}}}
	}

	var avatarf *factory.Factory
	if len(avatarbuf) > 0 {
		avatar, _, derr := image.Decode(bytes.NewReader(avatarbuf))
		if derr == nil {
			avatarf = factory.Size(avatar, 200, 200)
		}
	}

	// 计算各卡片高度与纵向位置
	diskH := barCardH(len(disks))
	moreH := infoCardH(len(moreinfos))
	var gpuH, tempH, fanH, powerH int
	logininfos := loginAccounts()
	loginH := infoCardH(len(logininfos))
	if len(gpus) > 0 {
		// GPU 统一用 info 卡渲染（左名称右详情），
		// 比 bar 卡更适合展示 Intel/AMD 只有基础信息的场景，
		// 也避免了无利用率数据时显示假的 0% 进度条
		gpuH = infoCardH(len(gpus))
	}
	if len(temps) > 0 {
		tempH = infoCardH(len(temps))
	}
	if len(fans) > 0 {
		fanH = infoCardH(len(fans))
	}
	if len(powers) > 0 {
		powerH = infoCardH(len(powers))
	}

	titleTop := topPad
	basicTop := titleTop + titleH + gap
	diskTop := basicTop + basicH + gap
	y := diskTop + diskH
	advance := func(h int) {
		if h > 0 {
			y += gap + h
		}
	}
	advance(gpuH)
	gpuTop := y - gpuH
	advance(tempH)
	tempTop := y - tempH
	advance(fanH)
	fanTop := y - fanH
	advance(powerH)
	powerTop := y - powerH
	advance(moreH)
	moreTop := y - moreH
	advance(loginH)
	loginTop := y - loginH
	footerTop := y + gap
	totalH := footerTop + bottomPad

	canvas := gg.NewContext(canvasW, totalH)
	cw, ch := float64(canvas.W()), float64(canvas.H())
	bh, bw := float64(back.Bounds().Dy()), float64(back.Bounds().Dx())
	if bh/bw < ch/cw {
		back = factory.Size(back, int(bw*ch/bh), int(bh*ch/bh)).Image()
		canvas.DrawImageAnchored(back, canvas.W()/2, canvas.H()/2, 0.5, 0.5)
	} else {
		back = factory.Size(back, int(bw*cw/bw), int(bh*cw/bw)).Image()
		canvas.DrawImage(back, 0, 0)
	}
	blurback := gpuaccel.Blur(canvas.Image(), 8)
	if !isday {
		canvas.SetRGBA255(0, 0, 0, 50)
		canvas.DrawRectangle(0, 0, cw, ch)
		canvas.Fill()
	}

	// 标题卡片
	titleCard := newCard(titleTop, titleH, blurback)
	if avatarf != nil {
		titleCard.DrawImage(avatarf.Circle(0).Image(), (titleH-avatarf.H())/2, (titleH-avatarf.H())/2)
	}
	if err = titleCard.ParseFontFace(fontbyte, 72); err != nil {
		return
	}
	fw, _ := titleCard.MeasureString(botname)
	titleCard.SetColor(fontcolorswitch())
	titleCard.DrawStringAnchored(botname, float64(titleH)+fw/2, float64(titleH)*0.5/2, 0.5, 0.5)
	if err = titleCard.ParseFontFace(fontbyte, 24); err != nil {
		return
	}
	titleCard.SetColor(fontcolorswitch())
	titleCard.NewSubPath()
	titleCard.MoveTo(float64(titleH), float64(titleH)/2)
	titleCard.LineTo(float64(titleCard.W()-titleH), float64(titleH)/2)
	titleCard.Stroke()
	fw, _ = titleCard.MeasureString(botrunstatus)
	titleCard.DrawStringAnchored(botrunstatus, float64(titleH)+fw/2, float64(titleH)*(0.5+0.25/2), 0.5, 0.5)
	brt, err := botruntime()
	if err != nil {
		return
	}
	fw, _ = titleCard.MeasureString(brt)
	titleCard.DrawStringAnchored(brt, float64(titleH)+fw/2, float64(titleH)*(0.5+0.5/2), 0.5, 0.5)
	bs, err := botstatus()
	if err != nil {
		return
	}
	fw, _ = titleCard.MeasureString(bs)
	titleCard.DrawStringAnchored(bs, float64(titleH)+fw/2, float64(titleH)*(0.5+0.75/2), 0.5, 0.5)

	// 基础状态卡片（CPU / RAM / SWAP 圆环）
	basicCard := newCard(basicTop, basicH, blurback)
	if err = renderBasicCard(basicCard, basics[:], fontbyte); err != nil {
		return
	}

	// 磁盘卡片
	diskCard := newCard(diskTop, diskH, blurback)
	if err = renderBarCard(diskCard, disks, fontbyte); err != nil {
		return
	}

	// GPU 状态卡片（可选）—— info 卡样式（左名称右详情）
	var gpuCard *gg.Context
	if gpuH > 0 {
		gpuCard = newCard(gpuTop, gpuH, blurback)
		if err = renderInfoCard(gpuCard, gpus, fontbyte); err != nil {
			return
		}
	}

	// 硬件温度卡片（可选）
	var tempCard *gg.Context
	if tempH > 0 {
		tempCard = newCard(tempTop, tempH, blurback)
		if err = renderInfoCard(tempCard, temps, fontbyte); err != nil {
			return
		}
	}

	// 风扇转速卡片（可选，需要 LibreHardwareMonitor）
	var fanCard *gg.Context
	if fanH > 0 {
		fanCard = newCard(fanTop, fanH, blurback)
		if err = renderInfoCard(fanCard, fans, fontbyte); err != nil {
			return
		}
	}

	// 功耗卡片（可选，需要 LibreHardwareMonitor）
	var powerCard *gg.Context
	if powerH > 0 {
		powerCard = newCard(powerTop, powerH, blurback)
		if err = renderInfoCard(powerCard, powers, fontbyte); err != nil {
			return
		}
	}

	// 详细信息卡片
	moreCard := newCard(moreTop, moreH, blurback)
	if err = renderInfoCard(moreCard, moreinfos, fontbyte); err != nil {
		return
	}

	// 已登录账号卡片（多台官方机器人）
	loginCard := newCard(loginTop, loginH, blurback)
	if err = renderInfoCard(loginCard, logininfos, fontbyte); err != nil {
		return
	}

	// 卡片阴影
	shadow := gg.NewContext(canvas.W(), canvas.H())
	shadow.SetRGBA255(0, 0, 0, 100)
	shadow.SetLineWidth(12)
	shadow.DrawRoundedRectangle(float64(70), float64(titleTop), float64(cardw), float64(titleH), 16)
	shadow.Stroke()
	shadow.DrawRoundedRectangle(float64(70), float64(basicTop), float64(cardw), float64(basicH), 16)
	shadow.Stroke()
	shadow.DrawRoundedRectangle(float64(70), float64(diskTop), float64(cardw), float64(diskH), 16)
	shadow.Stroke()
	if gpuH > 0 {
		shadow.DrawRoundedRectangle(float64(70), float64(gpuTop), float64(cardw), float64(gpuH), 16)
		shadow.Stroke()
	}
	if tempH > 0 {
		shadow.DrawRoundedRectangle(float64(70), float64(tempTop), float64(cardw), float64(tempH), 16)
		shadow.Stroke()
	}
	if fanH > 0 {
		shadow.DrawRoundedRectangle(float64(70), float64(fanTop), float64(cardw), float64(fanH), 16)
		shadow.Stroke()
	}
	if powerH > 0 {
		shadow.DrawRoundedRectangle(float64(70), float64(powerTop), float64(cardw), float64(powerH), 16)
		shadow.Stroke()
	}
	shadow.DrawRoundedRectangle(float64(70), float64(moreTop), float64(cardw), float64(moreH), 16)
	shadow.Stroke()
	shadow.DrawRoundedRectangle(float64(70), float64(loginTop), float64(cardw), float64(loginH), 16)
	shadow.Stroke()
	canvas.DrawImage(gpuaccel.Blur(shadow.Image(), 24), 0, 0)
	canvas.DrawImage(titleCard.Image(), 70, titleTop)
	canvas.DrawImage(basicCard.Image(), 70, basicTop)
	canvas.DrawImage(diskCard.Image(), 70, diskTop)
	if gpuH > 0 {
		canvas.DrawImage(gpuCard.Image(), 70, gpuTop)
	}
	if tempH > 0 {
		canvas.DrawImage(tempCard.Image(), 70, tempTop)
	}
	if fanH > 0 {
		canvas.DrawImage(fanCard.Image(), 70, fanTop)
	}
	if powerH > 0 {
		canvas.DrawImage(powerCard.Image(), 70, powerTop)
	}
	canvas.DrawImage(moreCard.Image(), 70, moreTop)
	canvas.DrawImage(loginCard.Image(), 70, loginTop)

	if err = canvas.ParseFontFace(fontbyte, 28); err != nil {
		return
	}
	canvas.SetRGBA255(0, 0, 0, 255)
	canvas.DrawStringAnchored("Created By ZeroBot-Plugin-QQOfficial "+banner.Version, float64(canvas.W())/2+3, float64(canvas.H())-float64(bottomPad)/2+3, 0.5, 0.5)
	canvas.SetRGBA255(255, 255, 255, 255)
	canvas.DrawStringAnchored("Created By ZeroBot-Plugin-QQOfficial "+banner.Version, float64(canvas.W())/2, float64(canvas.H())-float64(bottomPad)/2, 0.5, 0.5)

	sendimg = canvas.Image()
	return
}

// newCard 创建一张带毛玻璃背景与描边的卡片画布。
func newCard(topY, h int, blurback image.Image) *gg.Context {
	c := gg.NewContext(cardw, h)
	c.DrawRoundedRectangle(1, 1, float64(c.W()-2), float64(h-2), 16)
	c.ClipPreserve()
	c.DrawImage(blurback, -70, -topY)
	c.SetColor(colorswitch(140))
	c.FillPreserve()
	c.SetLineWidth(3)
	c.SetColor(colorswitch(100))
	c.ResetClip()
	c.Stroke()
	return c
}

// renderBasicCard 渲染 CPU / RAM / SWAP 圆环卡片。
func renderBasicCard(card *gg.Context, state []*status, fontbyte []byte) error {
	bslen := len(state)
	for i, v := range state {
		offset := float64(i) * ((float64(card.W())-200*float64(bslen))/float64(bslen+1) + 200)
		cx := (float64(card.W())-200*float64(bslen))/float64(bslen+1) + 200/2 + offset
		cy := float64(20 + 200/2)

		card.SetRGBA255(57, 57, 57, 255)
		if isday {
			card.SetRGBA255(235, 235, 235, 255)
		}
		card.DrawCircle(cx, cy, 100)
		card.Fill()

		colors := darkcolor
		if isday {
			colors = lightcolor
		}
		switch {
		case v.precent > 90:
			card.SetColor(slice2color(colors[0]))
		case v.precent > 70:
			card.SetColor(slice2color(colors[1]))
		default:
			card.SetColor(slice2color(colors[2]))
		}
		card.NewSubPath()
		card.MoveTo(cx, cy)
		card.DrawEllipticalArc(cx, cy, 100, 100, -0.5*math.Pi, -0.5*math.Pi+2*v.precent*0.01*math.Pi)
		card.Fill()

		card.SetColor(colorswitch(255))
		card.DrawCircle(cx, cy, 80)
		card.Fill()

		if err := card.ParseFontFace(fontbyte, 42); err != nil {
			return err
		}
		card.SetRGBA255(213, 213, 213, 255)
		card.DrawStringAnchored(strconv.FormatFloat(v.precent, 'f', 0, 64)+"%", cx, cy, 0.5, 0.5)

		card.SetColor(fontcolorswitch())
		_, fw := card.MeasureString(v.name)
		card.DrawStringAnchored(v.name, cx, 20+200+15+card.FontHeight()/2, 0.5, 0.5)

		if err := card.ParseFontFace(fontbyte, 20); err != nil {
			return err
		}
		card.SetColor(fontcolorswitch())
		textoffsety := card.FontHeight() + 10
		for k, s := range v.text {
			card.DrawStringAnchored(s, cx, 20+200+15+fw+15+card.FontHeight()/2+float64(k)*textoffsety, 0.5, 0.5)
		}
	}
	return nil
}

// renderBarCard 渲染横向进度条卡片（磁盘 / GPU 复用）。
func renderBarCard(card *gg.Context, state []*status, fontbyte []byte) error {
	if err := card.ParseFontFace(fontbyte, 32); err != nil {
		return err
	}
	dslen := len(state)
	if dslen == 1 {
		v := state[0]
		card.SetRGBA255(57, 57, 57, 255)
		if isday {
			card.SetRGBA255(192, 192, 192, 255)
		}
		card.DrawRoundedRectangle(40, 40, float64(card.W())-40-100, 50, 12)
		card.ClipPreserve()
		card.Fill()

		colors := darkcolor
		if isday {
			colors = lightcolor
		}
		switch {
		case v.precent > 90:
			card.SetColor(slice2color(colors[0]))
		case v.precent > 70:
			card.SetColor(slice2color(colors[1]))
		default:
			card.SetColor(slice2color(colors[2]))
		}
		card.DrawRoundedRectangle(40, 40, (float64(card.W())-40-100)*v.precent*0.01, 50, 12)
		card.Fill()
		card.ResetClip()

		card.SetColor(fontcolorswitch())
		fw, _ := card.MeasureString(v.name)
		fw1, _ := card.MeasureString(v.text[0])
		card.DrawStringAnchored(v.name, 40+10+fw/2, 40+50/2, 0.5, 0.5)
		card.DrawStringAnchored(v.text[0], (float64(card.W())-100-10)-fw1/2, 40+50/2, 0.5, 0.5)
		card.DrawStringAnchored(strconv.FormatFloat(v.precent, 'f', 0, 64)+"%", float64(card.W())-100/2, 40+50/2, 0.5, 0.5)
	} else {
		for i, v := range state {
			offset := float64(i)*(50+20) - 20
			barY := 40 + (float64(card.H()-40*2)-50*float64(dslen))/float64(dslen-1) + offset

			card.SetRGBA255(57, 57, 57, 255)
			if isday {
				card.SetRGBA255(192, 192, 192, 255)
			}
			card.DrawRoundedRectangle(40, barY, float64(card.W())-40-100, 50, 12)
			card.ClipPreserve()
			card.Fill()

			colors := darkcolor
			if isday {
				colors = lightcolor
			}
			switch {
			case v.precent > 90:
				card.SetColor(slice2color(colors[0]))
			case v.precent > 70:
				card.SetColor(slice2color(colors[1]))
			default:
				card.SetColor(slice2color(colors[2]))
			}
			card.DrawRoundedRectangle(40, barY, (float64(card.W())-40-100)*v.precent*0.01, 50, 12)
			card.Fill()
			card.ResetClip()

			card.SetColor(fontcolorswitch())
			fw, _ := card.MeasureString(v.name)
			fw1, _ := card.MeasureString(v.text[0])
			card.DrawStringAnchored(v.name, 40+10+fw/2, barY+50/2, 0.5, 0.5)
			card.DrawStringAnchored(v.text[0], (float64(card.W())-100-10)-fw1/2, barY+50/2, 0.5, 0.5)
			card.DrawStringAnchored(strconv.FormatFloat(v.precent, 'f', 0, 64)+"%", float64(card.W())-100/2, barY+50/2, 0.5, 0.5)
		}
	}
	return nil
}

// renderInfoCard 渲染左侧名称 / 右侧数值的信息卡片（详细信息 / 温度复用）。
func renderInfoCard(card *gg.Context, state []*status, fontbyte []byte) error {
	if err := card.ParseFontFace(fontbyte, 32); err != nil {
		return err
	}
	milen := len(state)
	for i, v := range state {
		if v == nil || len(v.text) == 0 {
			continue // 防御：空条目直接跳过，避免 v.text[0] panic 让整张图失败
		}
		offset := float64(i)*(20+card.FontHeight()) - 20
		card.SetColor(fontcolorswitch())
		var y float64
		if milen == 1 {
			y = float64(card.H()) / 2
		} else {
			y = 30 + (float64(card.H()-30*2)-card.FontHeight()*float64(milen))/float64(milen-1) + card.FontHeight()/2 + offset
		}
		// 防重叠：名称与详情总宽超出可用宽度时按比例截断（如长显卡名 + 长状态提示）
		name, detail := v.name, v.text[0]
		avail := float64(card.W()) - 20*2
		fw, _ := card.MeasureString(name)
		fw1, _ := card.MeasureString(detail)
		if fw+fw1 > avail-30 {
			name = ellipsizeCard(card, name, (avail-30)*0.55)
			fw, _ = card.MeasureString(name)
			detail = ellipsizeCard(card, detail, avail-30-fw)
			fw1, _ = card.MeasureString(detail) // 截断后重测，否则右对齐锚点仍用旧宽度导致重叠
		}
		card.DrawStringAnchored(name, 20+fw/2, y, 0.5, 0.5)
		card.DrawStringAnchored(detail, float64(card.W())-20-fw1/2, y, 0.5, 0.5)
	}
	return nil
}

// ellipsizeCard 按像素宽度截断文本（rune 安全），超宽时尾部加省略号。
func ellipsizeCard(card *gg.Context, s string, maxw float64) string {
	if w, _ := card.MeasureString(s); w <= maxw {
		return s
	}
	dots := "…"
	for i := len(s); i > 0; {
		_, size := utf8.DecodeLastRuneInString(s[:i])
		i -= size
		cut := s[:i] + dots
		if w, _ := card.MeasureString(cut); w <= maxw {
			return cut
		}
	}
	return dots
}

// loginAccounts 汇总当前所有已登录的官方机器人，
// 每台都按标题卡「在线(平台-版本)」的样式展示在线情况。
func loginAccounts() []*status {
	type login struct {
		nick string
		ver  string
		uid  int64
	}
	var logins []login
	zero.RangeBot(func(id int64, ctx *zero.Ctx) bool {
		nick, ver := queryLogin(ctx)
		logins = append(logins, login{nick: nick, ver: ver, uid: id})
		return true
	})
	list := make([]*status, 0, len(logins)+1)
	list = append(list, &status{name: "已登录账号", text: []string{fmt.Sprintf("共 %d 个", len(logins))}})
	for _, l := range logins {
		nick := l.nick
		if nick == "" {
			nick = "未知昵称"
		}
		text := strconv.FormatInt(l.uid, 10)
		if l.ver != "" {
			text += " | 在线(" + l.ver + ")"
		} else {
			text += " | 在线"
		}
		list = append(list, &status{name: nick, text: []string{text}})
	}
	return list
}

// queryLogin 带超时地获取某个账号的昵称和平台版本（取自 get_login_info / get_version_info），
// 避免某个驱动无响应拖慢自检出图。
func queryLogin(ctx *zero.Ctx) (nick, ver string) {
	type info struct{ nick, ver string }
	ch := make(chan info, 1)
	go func() {
		login := ctx.GetLoginInfo()
		version := ctx.GetVersionInfo()
		name := version.Get("app_name").String()
		versionNum := version.Get("app_version").String()
		v := name
		if name != "" && versionNum != "" {
			v = name + "-" + versionNum
		}
		ch <- info{nick: login.Get("nickname").String(), ver: v}
	}()
	select {
	case i := <-ch:
		return i.nick, i.ver
	case <-time.After(3 * time.Second):
		return "", ""
	}
}

func botruntime() (string, error) {
	// host.Info 在部分 Windows 环境下可能失败；这里只用于显示开机时长，
	// 失败时降级为 0，绝不因为一行文本让整张自检图失败。
	uptime := int64(0)
	if hostinfo, herr := host.Info(); herr != nil || hostinfo == nil {
		logrus.Debugln("[aifalse] host.Info 失败(运行时长降级):", herr)
	} else {
		uptime = int64(hostinfo.Uptime)
	}
	t := &strings.Builder{}
	t.WriteString("ZeroBot-Plugin-QQOfficial 已运行 ")
	t.WriteString(strconv.FormatInt((time.Now().Unix()-boottime.Unix())/86400, 10))
	t.WriteString(" 天 ")
	t.WriteString(time.Unix(time.Now().Unix()-boottime.Unix(), 0).UTC().Format("15:04:05"))
	t.WriteString(" | 系统运行 ")
	t.WriteString(strconv.FormatInt(uptime/86400, 10))
	t.WriteString(" 天 ")
	t.WriteString(time.Unix(uptime, 0).UTC().Format("15:04:05"))
	return t.String(), nil
}

func botstatus() (string, error) {
	// 同 botruntime：host.Info 失败时用 runtime.GOOS 兜底，保证这一行始终能渲染。
	osname := runtime.GOOS
	if hostinfo, herr := host.Info(); herr != nil || hostinfo == nil {
		logrus.Debugln("[aifalse] host.Info 失败(系统名降级):", herr)
	} else if hostinfo.OS != "" {
		osname = hostinfo.OS
	}
	t := &strings.Builder{}
	t.WriteString(time.Now().Format("2006-01-02 15:04:05"))
	t.WriteString(" | Compiled by ")
	t.WriteString(runtime.Version())
	t.WriteString(" | ")
	t.WriteString(cases.Title(language.English).String(osname))
	t.WriteString(" ")
	t.WriteString(runtime.GOARCH)
	return t.String(), nil
}

type status struct {
	precent float64
	name    string
	text    []string
}

func basicstate() (stateinfo [3]*status, err error) {
	cpuMu.RLock()
	overall := cpuOverall
	mhz := cpuMhz
	core := cpuCore
	thread := cpuThread
	cpuMu.RUnlock()

	cores := strconv.Itoa(core) + "C" + strconv.Itoa(thread) + "T"
	times := "未知"
	if mhz > 0 {
		times = "最大 " + strconv.FormatFloat(mhz/1000, 'f', 1, 64) + "Ghz"
	}
	stateinfo[0] = &status{
		precent: math.Round(overall),
		name:    "CPU",
		text:    []string{cores, times},
	}

	raminfo, err := mem.VirtualMemory()
	if err != nil {
		return
	}
	stateinfo[1] = &status{
		precent: math.Round(raminfo.UsedPercent),
		name:    "RAM",
		text: []string{
			"总共 " + storagefmt(float64(raminfo.Total)),
			"已用 " + storagefmt(float64(raminfo.Used)),
			"剩余 " + storagefmt(float64(raminfo.Free)),
		},
	}

	swapinfo, err := mem.SwapMemory()
	if err != nil {
		return
	}
	stateinfo[2] = &status{
		precent: math.Round(swapinfo.UsedPercent),
		name:    "SWAP",
		text: []string{
			"总共 " + storagefmt(float64(swapinfo.Total)),
			"已用 " + storagefmt(float64(swapinfo.Used)),
			"剩余 " + storagefmt(float64(swapinfo.Free)),
		},
	}
	return
}

func storagefmt(num float64) string {
	if num /= 1024; num < 1 {
		return strconv.FormatFloat(num*1024, 'f', 2, 64) + "B"
	}
	if num /= 1024; num < 1 {
		return strconv.FormatFloat(num*1024, 'f', 2, 64) + "KB"
	}
	if num /= 1024; num < 1 {
		return strconv.FormatFloat(num*1024, 'f', 2, 64) + "MB"
	}
	if num /= 1024; num < 1 {
		return strconv.FormatFloat(num*1024, 'f', 2, 64) + "GB"
	}
	return strconv.FormatFloat(num, 'f', 2, 64) + "TB"
}

func diskstate() (stateinfo []*status, err error) {
	parts, err := disk.Partitions(false)
	if err != nil {
		return
	}
	stateinfo = make([]*status, 0, len(parts))
	for _, v := range parts {
		mp := v.Mountpoint
		if strings.HasPrefix(mp, "/snap/") || strings.HasPrefix(mp, "/apex/") {
			continue
		}
		diskusage, err := disk.Usage(mp)
		if err != nil {
			continue
		}
		stateinfo = append(stateinfo, &status{
			precent: math.Round(diskusage.UsedPercent),
			name:    mp,
			text:    []string{storagefmt(float64(diskusage.Used)) + " / " + storagefmt(float64(diskusage.Total))},
		})
	}
	return stateinfo, nil
}

// gpustate 采集 GPU 状态，合并 nvidia-smi（NVIDIA 详细数据）和全量显卡列表（所有品牌）。
// 优先级：先拿全量列表（含 Intel/AMD/NVIDIA），再用 nvidia-smi 的详细数据覆盖匹配的 NVIDIA 卡。
// 没有可用 GPU 时返回 nil，调用方跳过 GPU 卡片。
func gpustate() (stateinfo []*status, err error) {
	// 1. 先拿 nvidia-smi 的 NVIDIA 详细数据（利用率/温度/功耗）
	nvidiaList, _ := nvidiaGPU()
	logrus.Debugf("[aifalse] nvidia-smi 返回 %d 块", len(nvidiaList))

	// 2. 再拿全量显卡列表（所有品牌，跨平台）
	var allGPUs []gpuInfo
	if wmiGPUInfo != nil {
		allGPUs = wmiGPUInfo()
		logrus.Debugf("[aifalse] 全量 GPU 列表 %d 个", len(allGPUs))
	}

	// 3. 构建 NVIDIA 名称 → status 的映射，用于合并
	nvidiaByName := make(map[string]*status, len(nvidiaList))
	for _, s := range nvidiaList {
		nvidiaByName[s.name] = s
	}

	// 4. 按全量列表顺序输出，匹配到 NVIDIA 的用 nvidia-smi 详细数据覆盖
	usedNvidia := make(map[string]bool, len(nvidiaList))
	for _, g := range allGPUs {
		vendor := g.Vendor
		name := g.Name

		if vendor == "NVIDIA" {
			// 尝试用 nvidia-smi 匹配（名称精确匹配或模糊包含）
			var matched *status
			if s, ok := nvidiaByName[name]; ok {
				matched = s
			} else {
				// 模糊匹配：全量列表可能带 "NVIDIA Corporation" 前缀，nvidia-smi 返回纯净名
				for nName, nS := range nvidiaByName {
					if strings.Contains(strings.ToLower(name), strings.ToLower(nName)) ||
						strings.Contains(strings.ToLower(nName), strings.ToLower(name)) {
						matched = nS
						break
					}
				}
			}
			if matched != nil {
				stateinfo = append(stateinfo, matched)
				usedNvidia[matched.name] = true
				continue
			}
			// NVIDIA 但 nvidia-smi 没数据 —— 驱动未装或该卡未被驱动接管
			stateinfo = append(stateinfo, basicGPUStatus(vendor, name, g.MemTotal, "驱动未就绪"))
			continue
		}

		// Intel / AMD / Unknown —— 展示基础信息
		stateinfo = append(stateinfo, basicGPUStatus(vendor, name, g.MemTotal, ""))
	}

	// 5. 全量列表可能漏掉某些 NVIDIA 卡（PowerShell 过滤等），确保 nvidia-smi 找到的也加上
	for nName, nS := range nvidiaByName {
		if !usedNvidia[nName] {
			stateinfo = append(stateinfo, nS)
		}
	}

	logrus.Infof("[aifalse] 最终 GPU 列表 %d 个 (nvidia-smi=%d, 全量=%d)",
		len(stateinfo), len(nvidiaList), len(allGPUs))
	return stateinfo, nil
}

// basicGPUStatus 构造一张基础 GPU 状态卡（无利用率/温度等详细指标时使用）。
func basicGPUStatus(vendor, name string, memMiB float64, extraNote string) *status {
	displayName := name
	// WMI 返回的名称常自带厂商前缀（如 "NVIDIA GeForce MX350"、"Intel(R) HD Graphics"），
	// 拼接前先去重，避免出现 "NVIDIA NVIDIA ..." / "Intel Intel(R) ..." 双前缀
	if vendor != "Unknown" && !strings.HasPrefix(strings.ToLower(name), strings.ToLower(vendor)) {
		displayName = vendor + " " + name
	}
	var detail string
	switch {
	case memMiB > 0 && extraNote != "":
		detail = "显存 " + strconv.FormatFloat(memMiB, 'f', 0, 64) + " MiB · " + extraNote
	case memMiB > 0:
		detail = "显存 " + strconv.FormatFloat(memMiB, 'f', 0, 64) + " MiB"
	case extraNote != "":
		detail = extraNote
	default:
		detail = "共享显存 · 温度见下方传感器"
	}
	return &status{
		precent: 0, // 无利用率数据
		name:    displayName,
		text:    []string{detail},
	}
}

// nvidiaGPU 通过 nvidia-smi 采集 NVIDIA GPU 状态。
func nvidiaGPU() ([]*status, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "nvidia-smi",
		"--query-gpu=name,utilization.gpu,memory.used,memory.total,temperature.gpu,power.draw",
		"--format=csv,noheader,nounits").Output()
	if err != nil {
		logrus.Warnln("[aifalse] nvidia-smi 执行失败:", err, "输出:", string(out))
		return nil, err
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	stateinfo := make([]*status, 0, len(lines))
	for _, line := range lines {
		if line == "" {
			continue
		}
		fields := strings.Split(line, ",")
		if len(fields) < 6 {
			logrus.Warnf("[aifalse] nvidia-smi 字段数不足: %d, 行: %s", len(fields), line)
			continue
		}
		for i := range fields {
			fields[i] = strings.TrimSpace(fields[i])
		}
		util, _ := strconv.ParseFloat(fields[1], 64)
		memUsed, _ := strconv.ParseFloat(fields[2], 64)
		memTotal, _ := strconv.ParseFloat(fields[3], 64)
		temp, _ := strconv.ParseFloat(fields[4], 64)
		power, _ := strconv.ParseFloat(fields[5], 64)
		// info 卡样式下 precent 不单独显示，把利用率放进详情文本
		detail := fmt.Sprintf("%.0f%% · %s / %s MiB · %.0f°C · %.1f W",
			util,
			strconv.FormatFloat(memUsed, 'f', 0, 64),
			strconv.FormatFloat(memTotal, 'f', 0, 64),
			temp, power)
		stateinfo = append(stateinfo, &status{
			precent: util,
			name:    fields[0],
			text:    []string{detail},
		})
	}
	logrus.Infof("[aifalse] nvidiaGPU 解析完成: %d 块 GPU", len(stateinfo))
	return stateinfo, nil
}

// lhmSetupOnce 保证 LHM 自动配置在进程内只触发一次
var lhmSetupOnce sync.Once

// lhmRepairUntil 限制 LHM 自愈的频率（unix 秒），避免反复下载/启动
var lhmRepairUntil atomic.Int64

// maybeRepairLHM LHM 进程可能被系统清理/手动关掉，此时 HTTP 拿不到任何传感器。
// 这里做一次带节流的自愈（5 分钟内最多一次），让「详细信息」不会因为
// LHM 悄悄退出而永久缺失。
func maybeRepairLHM(healthy bool) {
	if healthy {
		return
	}
	now := time.Now().Unix()
	if now < lhmRepairUntil.Load() {
		return
	}
	lhmRepairUntil.Store(time.Now().Add(5 * time.Minute).Unix())
	logrus.Infoln("[aifalse] LHM 无传感器数据，尝试后台自愈")
	go lhmAutoSetup()
}

// 温度 / 风扇 / 功耗采集的总超时与熔断窗口。
// 注意跑在这个服务器上的 powershell 冷启动要 3~4s（WMI 与 HWiNFO 都靠它），
// 3s 的总超时必然把慢的那一路整批丢掉，所以放宽到 5s。
const (
	tempCollectTimeout = 5 * time.Second
	tempCollectGrace   = 700 * time.Millisecond // 超时后再宽限这么久，收「就差一点」的结果
	tempSourceSkip     = 10 * time.Minute       // 某一路返回空/超时后，这段时间内直接跳过它
)

// 采集熔断时间点（unix 秒）：早于该时刻则跳过对应数据源。
// Windows Server 上 Get-CimInstance root/LibreHardwareMonitor 常常返回 0 条，
// HWiNFO 没装时注册表也永远为空，每次都白等一次 powershell 启动毫无意义。
var (
	lhmWMISkipUntil atomic.Int64
	hwiSkipUntil    atomic.Int64
)

// sourceSkipped 判断某个数据源是否处于熔断期。
func sourceSkipped(until *atomic.Int64) bool {
	return time.Now().Unix() < until.Load()
}

// markSource 记录某个数据源的采集结果：没数据 → 熔断一段时间；有数据 → 解除熔断。
func markSource(until *atomic.Int64, empty bool) {
	if empty {
		until.Store(time.Now().Add(tempSourceSkip).Unix())
		return
	}
	until.Store(0)
}

// tempstate 采集各硬件温度、风扇转速、CPU功耗。
// 并行尝试四种途径，每路独立上报，互不等待（单路最多给 5s，总超时 5s + 0.7s 宽限）：
//  1. HWiNFO64 注册表 HKLM\SOFTWARE\HWiNFO64\VSB —— Windows 专属，最优先
//  2. LibreHardwareMonitor HTTP REST http://127.0.0.1:8085/data.json —— 最快最稳，实际主力
//  3. LibreHardwareMonitor WMI root/LibreHardwareMonitor/Sensor —— 慢且常为空，只作补充
//  4. gopsutil.SensorsTemperatures() —— 跨平台通用，Windows 上只能拿到 ACPI 热区
//
// 关键：以前必须等 WMI 和 HTTP 两路都返回才上报，WMI 卡到 3s+ 撞上总超时，
// 已经拿到的 HTTP 传感器被整批丢弃，自检图上就只剩「主板温度 #1/#2」，风扇/功耗卡片直接消失。
//
// 如果 HWiNFO / LHM 提供了真实的 CPU 温度/风扇/功耗数据，会自动过滤掉 gopsutil 返回的
// ACPI 主板热区（那些 25-30°C 的值很容易误导）。
func tempstate() (temps []*status, fans []*status, powers []*status) {
	// Windows 上异步触发 LHM 自动配置（下载 + 启动），不阻塞当前采集。
	// 进程内只触发一次，避免并发自检时重复启动 LHM / 重复探测 HTTP
	lhmSetupOnce.Do(func() {
		// 给首次自动配置留出 5 分钟，避免自愈逻辑与它并发启动两份 LHM
		lhmRepairUntil.Store(time.Now().Add(5 * time.Minute).Unix())
		go lhmAutoSetup()
	})

	type gopsutilResult struct {
		ts []sensors.TemperatureStat
	}
	type hwiResult struct {
		temps, fans, powers []*status
	}

	runWMI := !sourceSkipped(&lhmWMISkipUntil)
	runHWi := !sourceSkipped(&hwiSkipUntil)

	gopsCh := make(chan gopsutilResult, 1)
	go func() {
		ts, _ := sensors.SensorsTemperatures()
		gopsCh <- gopsutilResult{ts}
	}()

	httpCh := make(chan []lhmSensor, 1)
	go func() { httpCh <- queryLibreHardwareMonitorHTTP() }()

	wmiCh := make(chan []lhmSensor, 1)
	if runWMI {
		go func() { wmiCh <- queryLibreHardwareMonitor() }()
	}

	hwiCh := make(chan hwiResult, 1)
	if runHWi {
		go func() {
			t, f, p := queryHWiNFO()
			hwiCh <- hwiResult{t, f, p}
		}()
	}

	var (
		gpTs                         []sensors.TemperatureStat
		lhmWMI, lhmHTTP              []lhmSensor
		hwiTemps, hwiFans, hwiPowers []*status
	)
	left := 2 // gopsutil + LHM HTTP，这两个永远跑
	if runWMI {
		left++
	}
	if runHWi {
		left++
	}

	// 每路各自 select，任何一路先回来就立刻收下，不必等别人。
	timer := time.NewTimer(tempCollectTimeout)
	defer timer.Stop()
	timerCh := timer.C
	graceStarted := false
collect:
	for left > 0 {
		select {
		case r := <-gopsCh:
			gpTs = r.ts
			left--
		case r := <-httpCh:
			lhmHTTP = r
			left--
		case r := <-wmiCh:
			lhmWMI = r
			left--
		case r := <-hwiCh:
			hwiTemps, hwiFans, hwiPowers = r.temps, r.fans, r.powers
			left--
		case <-timerCh:
			if !graceStarted {
				// 到点还没收齐：再宽限一小会儿，避免把「就差几十毫秒」的 HTTP 结果丢掉
				graceStarted = true
				timerCh = time.After(tempCollectGrace)
				logrus.Warnln("[aifalse] 温度采集超时，进入宽限期")
				continue
			}
			break collect
		}
	}

	// 熔断记录：没拿到 / 拿到空 → 后续 10 分钟直接跳过；拿到真实数据 → 解除熔断
	if runWMI {
		markSource(&lhmWMISkipUntil, len(lhmWMI) == 0)
		if len(lhmWMI) == 0 {
			logrus.Debugln("[aifalse] LHM WMI 无数据，10 分钟内跳过该数据源")
		}
	}
	if runHWi {
		markSource(&hwiSkipUntil, len(hwiTemps)+len(hwiFans)+len(hwiPowers) == 0)
	}
	lhmSensors := mergeLHMSensors(lhmWMI, lhmHTTP)
	// LHM 进程可能在运行期间被清理掉，HTTP 完全没数据时后台自愈一次
	maybeRepairLHM(len(lhmSensors) > 0)

	// === HWiNFO 优先 ===
	realSensorSource := false
	if len(hwiTemps)+len(hwiFans)+len(hwiPowers) > 0 {
		temps = append(temps, hwiTemps...)
		fans = append(fans, hwiFans...)
		powers = append(powers, hwiPowers...)
		realSensorSource = true
		logrus.Infof("[aifalse] HWiNFO: 温度 %d, 风扇 %d, 功耗 %d",
			len(hwiTemps), len(hwiFans), len(hwiPowers))
	}

	// === LibreHardwareMonitor 次优先 ===
	if len(lhmSensors) > 0 {
		logrus.Infof("[aifalse] LibreHardwareMonitor 返回 %d 个传感器", len(lhmSensors))
		for _, s := range lhmSensors {
			switch s.SensorType {
			case "Temperature":
				temps = append(temps, &status{
					name:    lhmSensorDisplayName(s),
					text:    []string{fmt.Sprintf("%.1f°C", s.Value)},
					precent: 0,
				})
				realSensorSource = true
			case "Fan":
				fans = append(fans, &status{
					name:    lhmSensorDisplayName(s),
					text:    []string{fmt.Sprintf("%.0f RPM", s.Value)},
					precent: 0,
				})
				realSensorSource = true
			case "Power":
				powers = append(powers, &status{
					name:    lhmSensorDisplayName(s),
					text:    []string{fmt.Sprintf("%.1f W", s.Value)},
					precent: 0,
				})
				realSensorSource = true
			}
		}
	}

	// === gopsutil 最后 ===
	if len(gpTs) > 0 {
		if realSensorSource {
			// 有真实传感器数据了，过滤掉 ACPI 主板热区（25-30°C 误导人）
			gpTs = filterACPIThermalZones(gpTs)
		}
		temps = append(temps, cleanGopsutilTemps(gpTs)...)
	}

	// 简化温度卡片：只保留 CPU Core 相关温度，去掉 Package/Average/Max/主板热区等
	temps = simplifyTemps(temps)

	logrus.Infof("[aifalse] 最终: 温度 %d, 风扇 %d, 功耗 %d (realSensorSource=%v)",
		len(temps), len(fans), len(powers), realSensorSource)
	return temps, fans, powers
}

// simplifyTemps 只保留 CPU Core 相关温度，过滤掉：
//   - CPU Package / CPU 封装温度（通常和 Core Max 接近，冗余）
//   - Core Average / Core Max（Core #1/2/3/4 已经覆盖）
//   - 主板温度 / ACPI 热区（没有真实传感器时的兜底，已经被上面过滤掉了）
//   - GPU 温度（GPU 卡片自己已经显示了，冗余）
//
// 保留：CPU Core #1, CPU Core #2, CPU Core #3, CPU Core #4 ...（各核心温度）
// 如果没有 Core 温度（比如老 CPU 或 Linux），则退而保留 Package 或其他 CPU 温度。
func simplifyTemps(temps []*status) []*status {
	if len(temps) <= 1 {
		return temps // 只有一个，不管它是什么都留着
	}

	// 第一遍：优先挑 "Core" 相关
	var coreOnly []*status
	var cpuFallback []*status
	for _, t := range temps {
		if t == nil || len(t.text) == 0 {
			continue
		}
		name := strings.ToLower(strings.TrimSpace(t.name))
		// GPU 温度已在 GPU 卡片里显示（如 "GPU Core 52.0°C"），温度卡里去掉，避免重复占行
		if strings.Contains(name, "gpu") || strings.Contains(name, "nvidia") ||
			strings.Contains(name, "radeon") || strings.Contains(name, "graphics") {
			continue
		}
		switch {
		case strings.Contains(name, "core") && !strings.Contains(name, "average") && !strings.Contains(name, "max"):
			coreOnly = append(coreOnly, t)
		case strings.Contains(name, "package"):
			cpuFallback = append(cpuFallback, t)
		case strings.Contains(name, "cpu"):
			cpuFallback = append(cpuFallback, t)
		}
	}

	if len(coreOnly) > 0 {
		return coreOnly
	}
	if len(cpuFallback) > 0 {
		return cpuFallback
	}
	return temps // 什么都没匹配上，原样返回
}

// filterACPIThermalZones 过滤掉 gopsutil 返回的 ACPI ThermalZone 条目。
// 当 HWiNFO / LHM 提供了真实的 CPU/GPU 温度时，ACPI 主板热区（通常 25-30°C）是多余的。
func filterACPIThermalZones(ts []sensors.TemperatureStat) []sensors.TemperatureStat {
	var filtered []sensors.TemperatureStat
	for _, t := range ts {
		key := strings.ToLower(strings.TrimSpace(t.SensorKey))
		if strings.Contains(key, "acpi") || strings.Contains(key, "thermalzone") {
			continue // 跳过 ACPI 主板热区
		}
		filtered = append(filtered, t)
	}
	if len(filtered) < len(ts) {
		logrus.Debugf("[aifalse] 过滤掉 %d 个 ACPI 热区", len(ts)-len(filtered))
	}
	return filtered
}

// cleanGopsutilTemps 清洗 gopsutil 温度数据，ACPI ThermalZone 条目重命名。
// 清洗后若出现同名条目（如多个 ACPI 热区都叫"主板温度"），自动加编号后缀。
func cleanGopsutilTemps(ts []sensors.TemperatureStat) []*status {
	var result []*status
	// 第一步：清洗名称
	type rawEntry struct {
		displayName string
		temp        float64
	}
	var cleaned []rawEntry
	seen := make(map[string]bool, len(ts))
	for _, t := range ts {
		if t.Temperature <= 0 {
			continue
		}
		key := strings.TrimSpace(t.SensorKey)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		cleaned = append(cleaned, rawEntry{
			displayName: sanitizeSensorName(key, t.Temperature),
			temp:        t.Temperature,
		})
	}

	// 第二步：处理同名冲突 → 加编号后缀
	nameCount := make(map[string]int)
	for _, e := range cleaned {
		nameCount[e.displayName]++
	}
	nameIdx := make(map[string]int)
	for _, e := range cleaned {
		if nameCount[e.displayName] > 1 {
			nameIdx[e.displayName]++
			result = append(result, &status{
				name:    fmt.Sprintf("%s #%d", e.displayName, nameIdx[e.displayName]),
				text:    []string{fmt.Sprintf("%.1f°C", e.temp)},
				precent: 0,
			})
		} else {
			result = append(result, &status{
				name:    e.displayName,
				text:    []string{fmt.Sprintf("%.1f°C", e.temp)},
				precent: 0,
			})
		}
	}
	return result
}

// sanitizeSensorName 把 gopsutil 的传感器 key（如 "ACPI\ThermalZone\TZ00_0"）改成对用户友好的名字。
func sanitizeSensorName(key string, temp float64) string {
	// ACPI ThermalZone：主板环境温度，温度通常 25-40°C
	if strings.Contains(key, "ACPI") || strings.Contains(key, "ThermalZone") ||
		strings.Contains(key, "TZ00") || strings.Contains(key, "TZ01") ||
		strings.Contains(key, "TZ02") {
		if temp < 45 {
			return "主板温度"
		}
		return "主板热区"
	}
	// hwmon 下的常见命名
	if strings.Contains(key, "coretemp") {
		return "CPU " + key
	}
	if strings.Contains(key, "k10temp") {
		return "AMD " + key
	}
	if strings.Contains(key, "nouveau") || strings.Contains(key, "nvrm") {
		return "GPU " + key
	}
	return key
}

func moreinfo(m *ctrl.Control[*zero.Ctx]) (stateinfo []*status, err error) {
	var mems runtime.MemStats
	runtime.ReadMemStats(&mems)
	fmtmem := storagefmt(float64(mems.Alloc))

	// host.Info 在 Windows Server / WMI 异常时会失败。详细信息卡是固定要显示的，
	// 这里失败就用 runtime 兜底，保证 OS/Version 两行始终有内容。
	platform, platformVer := runtime.GOOS, "未知"
	if hostinfo, herr := host.Info(); herr != nil || hostinfo == nil {
		logrus.Warnln("[aifalse] host.Info 失败(详细信息降级):", herr)
	} else {
		if hostinfo.Platform != "" {
			platform = hostinfo.Platform
		}
		if hostinfo.PlatformVersion != "" {
			platformVer = hostinfo.PlatformVersion
		}
	}
	cpuMu.RLock()
	modelName := cpuModel
	cpuMu.RUnlock()
	if modelName == "" {
		modelName = "未知"
	}

	count := len(m.Manager.M)
	stateinfo = []*status{
		{name: "OS", text: []string{platform}},
		{name: "CPU", text: []string{modelName}},
		{name: "Version", text: []string{platformVer}},
		{name: "Plugin", text: []string{"共 " + strconv.Itoa(count) + " 个"}},
		{name: "Memory", text: []string{"已用 " + fmtmem}},
	}
	return
}

// barCardH 返回横向进度条卡片的高度（磁盘 / GPU）。
func barCardH(n int) int {
	if n < 1 {
		n = 1
	}
	return 60 + 70*n
}

// infoCardH 返回信息行卡片的高度（详细信息 / 温度）。
func infoCardH(n int) int {
	if n < 1 {
		n = 1
	}
	return 40 + 44*n
}

// loadBackground 从本地 data/aifalse/ 目录随机挑选一张背景图。
// 不再依赖网络下载，避免因图片服务不可用导致自检迟迟不出图。
// 若目录下没有可用图片，返回兜底纯色背景。
func loadBackground() image.Image {
	bgMu.Lock()
	defer bgMu.Unlock()

	imgs := listBackgroundImages()
	if len(imgs) == 0 {
		logrus.Warnln("[aifalse] data/aifalse/ 下没有找到背景图，使用兜底背景")
		if bgImage != nil {
			return bgImage
		}
		return fallbackBackground()
	}
	// 随机选一张
	path := imgs[rand.Intn(len(imgs))]
	// 按路径缓存缩放结果：原图可达 4997×8006（解码 1s+），而自检图画布
	// 只有 ~800 宽，缩到长边 1600 后再模糊肉眼无差别。loadBackground 全程
	// 持有 bgMu，map 无需额外加锁。
	if img, ok := bgDecoded[path]; ok {
		return img
	}
	data, err := os.ReadFile(path)
	if err != nil {
		logrus.Warnln("[aifalse] 读取背景图失败:", err)
		if bgImage != nil {
			return bgImage
		}
		return fallbackBackground()
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		logrus.Warnln("[aifalse] 解码背景图失败:", path, err)
		if bgImage != nil {
			return bgImage
		}
		return fallbackBackground()
	}
	img = imaging.Fit(img, 1600, 1600, imaging.Box)
	if len(bgDecoded) >= 8 {
		for k := range bgDecoded {
			delete(bgDecoded, k)
			break
		}
	}
	bgDecoded[path] = img
	return img
}

// bgDecoded 背景缩放缓存（路径 → 长边 1600 的缩放结果），见 loadBackground。
var bgDecoded = map[string]image.Image{}

// listBackgroundImages 列出 data/aifalse/ 下所有支持的图片文件。
func listBackgroundImages() []string {
	entries, err := os.ReadDir(dataFolder)
	if err != nil {
		return nil
	}
	exts := map[string]bool{
		".jpg":  true,
		".jpeg": true,
		".png":  true,
		".gif":  true,
		".webp": true,
		".bmp":  true,
	}
	var imgs []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if exts[strings.ToLower(filepath.Ext(e.Name()))] {
			imgs = append(imgs, filepath.Join(dataFolder, e.Name()))
		}
	}
	return imgs
}

// fallbackBackground 生成一张兜底的深色背景图。
func fallbackBackground() image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, 1280, 720))
	for y := 0; y < 720; y++ {
		for x := 0; x < 1280; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 25, G: 25, B: 35, A: 255})
		}
	}
	return img
}

// imageURLsOf 提取消息中的图片地址。
func imageURLsOf(m message.Message) []string {
	var urls []string
	for _, seg := range m {
		if seg.Type != "image" {
			continue
		}
		if u := seg.Data["url"]; u != "" {
			urls = append(urls, u)
			continue
		}
		if u := seg.Data["file"]; strings.HasPrefix(u, "http") {
			urls = append(urls, u)
			continue
		}
		if u := seg.Data["path"]; strings.HasPrefix(u, "http") {
			urls = append(urls, u)
		}
	}
	return urls
}

// setAvatarHandler 主人发送/引用一张图片设置机器人头像（自检图、数据总览共用）。
func setAvatarHandler(ctx *zero.Ctx) {
	urls := imageURLsOf(ctx.Event.Message)
	if len(urls) == 0 {
		for _, seg := range ctx.Event.Message {
			if seg.Type == "reply" && seg.Data["id"] != "" {
				urls = append(urls, imageURLsOf(ctx.GetMessage(seg.Data["id"], true).Elements)...)
			}
		}
	}
	if len(urls) == 0 {
		ctx.SendChain(message.Text("请附带一张图片，或引用一张图片后发送「设置自检头像」"))
		return
	}
	resp, err := httpClient.Get(urls[0])
	if err != nil {
		ctx.SendChain(message.Text("头像下载失败：" + err.Error()))
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		ctx.SendChain(message.Text(fmt.Sprintf("头像下载失败：HTTP %d", resp.StatusCode)))
		return
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil || len(data) == 0 {
		ctx.SendChain(message.Text("头像内容读取失败"))
		return
	}
	if err = os.MkdirAll(dataFolder, 0o755); err != nil {
		ctx.SendChain(message.Text("头像保存失败：" + err.Error()))
		return
	}
	if err = os.WriteFile(filepath.Join(dataFolder, "avatar.png"), data, 0o644); err != nil {
		ctx.SendChain(message.Text("头像保存失败：" + err.Error()))
		return
	}
	avatarCache.Range(func(k, _ any) bool {
		avatarCache.Delete(k)
		return true
	})
	ctx.SendChain(message.Text("机器人头像已更新，自检图和数据总览下次刷新生效"))
}

// downloadAvatarURL 下载头像图片，限制大小避免内存被撑爆。
func downloadAvatarURL(u string) []byte {
	resp, err := httpClient.Get(u)
	if err != nil {
		logrus.Warnf("[aifalse] 下载机器人头像失败: %v", err)
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		logrus.Warnf("[aifalse] 机器人头像返回 %d", resp.StatusCode)
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil || len(data) == 0 {
		return nil
	}
	return data
}

// loadOfficialAvatar 获取官方机器人头像：
//  1. 驱动调用 /users/@me 保存的真实头像 URL（data/official/self_avatar_url.txt）；
//  2. 兜底用 app_id + bot openid 拼 thirdqq.qlogo.cn/qqapp/... 接口。
func loadOfficialAvatar() []byte {
	if b, err := os.ReadFile(filepath.Join("data", "official", "self_avatar_url.txt")); err == nil {
		if u := strings.TrimSpace(string(b)); u != "" {
			if data := downloadAvatarURL(u); len(data) > 0 {
				return data
			}
		}
	}
	appID := ""
	if b, err := os.ReadFile(filepath.Join("data", "official", "config.json")); err == nil {
		var cfg struct {
			AppID    string `json:"app_id"`
			Official struct {
				AppID string `json:"app_id"`
			} `json:"official"`
		}
		if json.Unmarshal(b, &cfg) == nil {
			appID = strings.TrimSpace(cfg.Official.AppID)
			if appID == "" {
				appID = strings.TrimSpace(cfg.AppID)
			}
		}
	}
	openid := ""
	if b, err := os.ReadFile(filepath.Join("data", "official", "self_openid.txt")); err == nil {
		openid = strings.TrimSpace(string(b))
	}
	if appID == "" || openid == "" {
		return nil
	}
	return downloadAvatarURL("https://thirdqq.qlogo.cn/qqapp/" + appID + "/" + openid + "/640")
}

// loadLocalAvatar 读取用户自定义的机器人头像：
// 优先 data/aifalse/avatar.{png,jpg,jpeg,webp}，其次 avatar_url.txt 中的下载地址。
// 官方机器人的 SelfID 是合成 ID，无法用 QQ 号头像接口取到头像，故提供本地覆盖。
func loadLocalAvatar() []byte {
	for _, ext := range []string{".png", ".jpg", ".jpeg", ".webp"} {
		if b, err := os.ReadFile(filepath.Join(dataFolder, "avatar"+ext)); err == nil && len(b) > 0 {
			return b
		}
	}
	b, err := os.ReadFile(filepath.Join(dataFolder, "avatar_url.txt"))
	if err != nil {
		return nil
	}
	u := strings.TrimSpace(string(b))
	if u == "" {
		return nil
	}
	resp, err := httpClient.Get(u)
	if err != nil {
		logrus.Warnf("[aifalse] 下载机器人头像失败: %v", err)
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		logrus.Warnf("[aifalse] 机器人头像返回 %d", resp.StatusCode)
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil
	}
	return data
}

// loadAvatar 按 uid 缓存机器人头像。下载失败时返回空（调用方跳过头像绘制）。
// 本地头像（data/aifalse/avatar.* 或 avatar_url.txt）优先于 QQ 号头像。
func loadAvatar(uid int64) ([]byte, error) {
	if v, ok := avatarCache.Load(uid); ok {
		if b, ok := v.([]byte); ok && len(b) > 0 {
			return b, nil
		}
	}
	if local := loadLocalAvatar(); len(local) > 0 {
		avatarCache.Store(uid, local)
		return local, nil
	}
	// 官方机器人的 SelfID 是合成 ID：优先用 READY 事件持久化的 openid +
	// app_id 拼官方头像接口（thirdqq.qlogo.cn/qqapp/...），失败再提示手动设置。
	if uid <= 0 || uid > 10_000_000_000 {
		if b := loadOfficialAvatar(); len(b) > 0 {
			avatarCache.Store(uid, b)
			return b, nil
		}
		return nil, fmt.Errorf("官方机器人头像暂不可用，可使用「设置自检头像」上传")
	}
	url := "https://q4.qlogo.cn/g?b=qq&nk=" + strconv.FormatInt(uid, 10) + "&s=640"
	resp, err := httpClient.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("头像状态码: %d", resp.StatusCode)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	avatarCache.Store(uid, data)
	return data, nil
}

// getFont 全局只加载一次字体。
func getFont() ([]byte, error) {
	fontMu.Lock()
	defer fontMu.Unlock()
	if len(fontBytes) > 0 {
		return fontBytes, nil
	}
	b, err := file.GetLazyData(text.GlowSansFontFile, control.Md5File, true)
	if err != nil {
		return nil, err
	}
	fontBytes = b
	return b, nil
}

func colorswitch(a uint8) color.Color {
	if isday {
		return color.NRGBA{255, 255, 255, a}
	}
	return color.NRGBA{0, 0, 0, a}
}

func fontcolorswitch() color.Color {
	if isday {
		return color.NRGBA{30, 30, 30, 255}
	}
	return color.NRGBA{235, 235, 235, 255}
}

func slice2color(c [4]uint8) color.Color {
	return color.NRGBA{c[0], c[1], c[2], c[3]}
}
