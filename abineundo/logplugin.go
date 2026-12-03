package abineundo

import (
	"regexp"
	"runtime"

	log "github.com/sirupsen/logrus"
)

// pluginFrameRe 从调用帧函数名提取插件包名:
// github.com/FloatTech/ZeroBot-Plugin/plugin/llmchat.handleChat -> llmchat
var pluginFrameRe = regexp.MustCompile(`ZeroBot-Plugin/plugin/([A-Za-z0-9_]+)\.`)

// pluginHook 在每条日志产生时回溯调用栈, 找到触发日志的插件包名,
// 写入 entry.Data["plugin"] 供日志 formatter 展示。
// 对插件自身日志与 ctx.Send 等经插件发起的框架日志([api]等)均有效;
// 收消息([bot])等不经过任何插件的日志则不带插件名。
type pluginHook struct{}

func (pluginHook) Levels() []log.Level { return log.AllLevels }

func (pluginHook) Fire(entry *log.Entry) error {
	if name := findPluginName(); name != "" {
		entry.Data["plugin"] = name
	}
	return nil
}

// findPluginName 回溯调用栈, 返回最近的插件包帧名
func findPluginName() string {
	pc := make([]uintptr, 48)
	n := runtime.Callers(0, pc)
	if n == 0 {
		return ""
	}
	frames := runtime.CallersFrames(pc[:n])
	for {
		frame, more := frames.Next()
		if m := pluginFrameRe.FindStringSubmatch(frame.Function); m != nil {
			return m[1]
		}
		if !more {
			return ""
		}
	}
}

func init() {
	log.AddHook(pluginHook{})
}
