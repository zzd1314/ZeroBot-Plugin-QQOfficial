package lexicon

import (
	"regexp"
	"sync"
	"time"

	zero "github.com/wdvxdr1123/ZeroBot"
)

// Lexicon 一个词库文件
type Lexicon struct {
	Path    string
	Name    string
	Entries []*Entry
	BotUin  int64 // 所属机器人，0 表示通用
}

// Entry 一条词库指令
type Entry struct {
	Lex     *Lexicon
	Header  string // 原始标题行
	Name    string // 标题（去掉 [内部] 等前缀）
	Kind    string // "" | "内部" | "系统消息" | "群聊消息" | "私聊消息" | "群通知"
	Sub     string // 如 群管添加 / 词库初始化
	Pattern string // 正则
	Re      *regexp.Regexp
	Lines   []*Line
	Catch   bool // 兜底匹配项
	Index   int
}

// LineKind 脚本行类型
type LineKind int

const (
	LineComment LineKind = iota
	LineIf
	LineIfEnd
	LineIf2
	LineElse
	LineLabel
	LineReturn
	LineCommand
	LineAssign
	LineOutput
)

// Line 一行脚本
type Line struct {
	No       int
	Raw      string
	Trim     string
	Kind     LineKind
	Name     string // 变量名 / 标签名 / 命令名
	Value    string // 条件 / 变量值 / 命令参数
	Trailing string // $命令$ 后面的附文本
}

// BotState 每个机器人账号的运行状态
type BotState struct {
	Uin      int64
	Globals  map[string]string
	Owners   map[int64]bool
	Lexicons []*Lexicon
	LastCtx  *zero.Ctx

	mu       sync.Mutex
	InitOnce sync.Once
	InitOK   bool
	loaded   bool
	cache    map[string]cacheItem
}

type cacheItem struct {
	value string
	exp   time.Time
}
