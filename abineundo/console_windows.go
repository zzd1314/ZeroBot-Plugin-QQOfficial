package abineundo

import (
	"bytes"
	"fmt"
	"os"
	"regexp"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/sirupsen/logrus"

	"github.com/FloatTech/ZeroBot-Plugin/kanban/banner"
)

var (
	//go:linkname modkernel32 golang.org/x/sys/windows.modkernel32
	modkernel32         *windows.LazyDLL
	procSetConsoleTitle = modkernel32.NewProc("SetConsoleTitleW")
)

//go:linkname errnoErr golang.org/x/sys/windows.errnoErr
func errnoErr(e syscall.Errno) error

func setConsoleTitle(title string) (err error) {
	var p0 *uint16
	p0, err = syscall.UTF16PtrFromString(title)
	if err != nil {
		return
	}
	r1, _, e1 := syscall.Syscall(procSetConsoleTitle.Addr(), 1, uintptr(unsafe.Pointer(p0)), 0, 0)
	if r1 == 0 {
		err = errnoErr(e1)
	}
	return
}

func init() {
	debugMode := os.Getenv("DEBUG_MODE") == "1"
	stdin := windows.Handle(os.Stdin.Fd())

	var mode uint32
	err := windows.GetConsoleMode(stdin, &mode)
	if err != nil {
		if debugMode {
			logrus.Warnf("调试模式下忽略控制台模式获取失败: %v", err)
			logrus.SetFormatter(&logFormat{hasColor: false})
			return // 调试模式下直接返回，跳过后续配置
		} else {
			panic(err) // 非调试模式下 panic
		}
	}

	mode &^= windows.ENABLE_QUICK_EDIT_MODE // 禁用快速编辑模式
	mode |= windows.ENABLE_EXTENDED_FLAGS   // 启用扩展标志

	mode &^= windows.ENABLE_MOUSE_INPUT    // 禁用鼠标输入
	mode |= windows.ENABLE_PROCESSED_INPUT // 启用控制输入

	mode &^= windows.ENABLE_INSERT_MODE                           // 禁用插入模式
	mode |= windows.ENABLE_ECHO_INPUT | windows.ENABLE_LINE_INPUT // 启用输入回显&逐行输入

	mode &^= windows.ENABLE_WINDOW_INPUT           // 禁用窗口输入
	mode &^= windows.ENABLE_VIRTUAL_TERMINAL_INPUT // 禁用虚拟终端输入

	err = windows.SetConsoleMode(stdin, mode)
	if err != nil {
		panic(err)
	}

	stdout := windows.Handle(os.Stdout.Fd())
	err = windows.GetConsoleMode(stdout, &mode)
	if err != nil {
		if debugMode {
			logrus.Warnf("调试模式下忽略控制台模式获取失败: %v", err)
			logrus.SetFormatter(&logFormat{hasColor: false})
			return
		}
		panic(err)
	}

	mode |= windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING // 启用虚拟终端处理
	mode |= windows.ENABLE_PROCESSED_OUTPUT            // 启用处理后的输出

	err = windows.SetConsoleMode(stdout, mode)
	// windows 带颜色 log 自定义格式
	logrus.SetFormatter(&logFormat{hasColor: err == nil})
	if err != nil {
		logrus.Warnln("VT100设置失败, 将以无色模式输出")
	}

	err = setConsoleTitle("ZeroBot-Plugin " + banner.Version + " " + banner.Copyright)
	if err != nil {
		panic(err)
	}
}

const (
	colorCodePanic = "\x1b[1;31m" // color.Style{color.Bold, color.Red}.String()
	colorCodeFatal = "\x1b[1;31m" // color.Style{color.Bold, color.Red}.String()
	colorCodeError = "\x1b[31m"   // color.Style{color.Red}.String()
	colorCodeWarn  = "\x1b[33m"   // color.Style{color.Yellow}.String()
	colorCodeInfo  = "\x1b[37m"   // color.Style{color.White}.String()
	colorCodeDebug = "\x1b[32m"   // color.Style{color.Green}.String()
	colorCodeTrace = "\x1b[36m"   // color.Style{color.Cyan}.String()
	colorReset     = "\x1b[0m"
)

// logFormat specialize for zbp
type logFormat struct {
	hasColor bool
}

// msgPrefixRe 匹配消息自带的前缀段, 如 "[api] 发送群消息..." 中的 "[api]"、
// "[dish]加载..." 中的 "[dish]" (前缀后可不带空格)
var msgPrefixRe = regexp.MustCompile(`(?s)^\[([A-Za-z0-9_-]+)\]\s*(.*)$`)

// maxAPILogRunes 限制 [api] 日志的最大长度，避免长消息/卡片刷屏
const maxAPILogRunes = 200

// compactAPILog 把 [api] 日志压成单行并截断过长内容
func compactAPILog(s string) string {
	if !strings.HasPrefix(s, "[api]") {
		return s
	}
	s = strings.NewReplacer("\r\n", " ⏎ ", "\n", " ⏎ ", "\r", " ⏎ ").Replace(s)
	r := []rune(s)
	if len(r) <= maxAPILogRunes {
		return s
	}
	return fmt.Sprintf("%s…(%d字)…%s", string(r[:150]), len(r), string(r[len(r)-40:]))
}

// Format implements logrus.Formatter
func (f logFormat) Format(entry *logrus.Entry) ([]byte, error) {
	buf := new(bytes.Buffer)

	buf.WriteByte('[')
	if f.hasColor {
		buf.WriteString(getLogLevelColorCode(entry.Level))
	}
	buf.WriteString(strings.ToUpper(entry.Level.String()))
	if f.hasColor {
		buf.WriteString(colorReset)
	}
	// 统一时间戳：每条日志都带月-日 时:分:秒, 便于排查定时任务与发送延迟
	buf.WriteString("] [")
	buf.WriteString(entry.Time.Format("01-02 15:04:05"))
	buf.WriteString("] ")
	msg := compactAPILog(entry.Message)
	// 插件名注入: 消息自带 [xxx] 前缀时将插件名插在其后, 否则置于消息最前
	plugin, _ := entry.Data["plugin"].(string)
	if m := msgPrefixRe.FindStringSubmatch(msg); m != nil {
		buf.WriteByte('[')
		buf.WriteString(m[1])
		buf.WriteByte(']')
		if plugin != "" && plugin != m[1] {
			buf.WriteString(" [")
			buf.WriteString(plugin)
			buf.WriteByte(']')
		}
		buf.WriteByte(' ')
		buf.WriteString(m[2])
	} else {
		if plugin != "" {
			buf.WriteByte('[')
			buf.WriteString(plugin)
			buf.WriteString("] ")
		}
		buf.WriteString(msg)
	}
	buf.WriteString(" \n")

	return buf.Bytes(), nil
}

// getLogLevelColorCode 获取日志等级对应色彩code
func getLogLevelColorCode(level logrus.Level) string {
	switch level {
	case logrus.PanicLevel:
		return colorCodePanic
	case logrus.FatalLevel:
		return colorCodeFatal
	case logrus.ErrorLevel:
		return colorCodeError
	case logrus.WarnLevel:
		return colorCodeWarn
	case logrus.InfoLevel:
		return colorCodeInfo
	case logrus.DebugLevel:
		return colorCodeDebug
	case logrus.TraceLevel:
		return colorCodeTrace

	default:
		return colorCodeInfo
	}
}
