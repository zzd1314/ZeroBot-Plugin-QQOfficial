package lexicon

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

var commentPrefix = "//"

var (
	reloadMu     sync.Mutex
	reloadExecMu sync.Mutex
	lastLexSig   string
	lastLexCheck time.Time
)

// LoadAll 加载词库目录下的全部词库
func LoadAll() {
	reloadLexicons(false)
}

// maybeReloadLexicons 词库文件有变动时自动重载，最多每 2 秒检查一次
func maybeReloadLexicons() {
	reloadMu.Lock()
	if time.Since(lastLexCheck) < 2*time.Second {
		reloadMu.Unlock()
		return
	}
	lastLexCheck = time.Now()
	reloadMu.Unlock()

	reloadExecMu.Lock()
	defer reloadExecMu.Unlock()

	root := cfg.lexiconRoot()
	sig := lexiconSignature(root)
	reloadMu.Lock()
	changed := sig != lastLexSig
	reloadMu.Unlock()
	if !changed {
		return
	}
	reloadLexicons(true)
}

// reloadLexicons 重新解析并替换全部词库；auto 为 true 表示运行中自动重载
func reloadLexicons(auto bool) {
	root := cfg.lexiconRoot()
	st, err := os.Stat(root)
	if err != nil || !st.IsDir() {
		if !auto {
			log.Printf("[lexicon] 词库目录不存在: %s", root)
		}
		reloadMu.Lock()
		lastLexSig = ""
		reloadMu.Unlock()
		return
	}
	files := collectLexiconFiles(root)
	sig := lexiconFilesSignature(root, files)

	genericNew := make([]*Lexicon, 0, len(files))
	byBotNew := map[int64][]*Lexicon{}
	for _, path := range files {
		lex := parseLexiconFile(path, 0)
		if lex == nil || len(lex.Entries) == 0 {
			continue
		}
		if lex.BotUin == 0 {
			genericNew = append(genericNew, lex)
		} else {
			byBotNew[lex.BotUin] = append(byBotNew[lex.BotUin], lex)
		}
		if !auto {
			log.Printf("[lexicon] 已加载 %s（%d 条指令）", lex.Name, len(lex.Entries))
		}
	}

	lexMu.Lock()
	generic = genericNew
	byBot = byBotNew
	lexMu.Unlock()

	reloadMu.Lock()
	lastLexSig = sig
	reloadMu.Unlock()

	refreshBotLexicons()

	if auto {
		total := len(genericNew)
		for _, list := range byBotNew {
			total += len(list)
		}
		log.Printf("[lexicon] 检测到词库变动，已自动重载 %d 个词库", total)
	}
}

// refreshBotLexicons 把新词库同步到已加载的机器人账号
func refreshBotLexicons() {
	botMu.Lock()
	list := make([]*BotState, 0, len(bots))
	for _, b := range bots {
		list = append(list, b)
	}
	botMu.Unlock()
	for _, b := range list {
		lex := lexiconsFor(b.Uin)
		b.mu.Lock()
		b.Lexicons = lex
		b.mu.Unlock()
	}
}

// collectLexiconFiles 收集根目录与数字QQ子目录下的全部 .txt 词库
func collectLexiconFiles(root string) []string {
	var files []string
	_ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() {
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(info.Name()), ".txt") {
			return nil
		}
		if !isLexiconPath(root, path) {
			return nil
		}
		files = append(files, path)
		return nil
	})
	sort.Strings(files)
	return files
}

func isLexiconPath(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	dir := filepath.Dir(rel)
	if dir == "." {
		return true
	}
	parts := strings.Split(filepath.ToSlash(dir), "/")
	// 只允许 lexicon/<QQ>/*.txt 与 lexicon/*.txt 两层
	if len(parts) > 1 {
		return false
	}
	_, err = parseI64(parts[0])
	return err == nil
}

// lexiconSignature 生成词库目录签名，路径/大小/修改时间任一变化都会触发重载
func lexiconSignature(root string) string {
	return lexiconFilesSignature(root, collectLexiconFiles(root))
}

func lexiconFilesSignature(root string, files []string) string {
	var sb strings.Builder
	for _, path := range files {
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			continue
		}
		fmt.Fprintf(&sb, "%s|%d|%d\n", filepath.ToSlash(rel), info.Size(), info.ModTime().UnixNano())
	}
	return sb.String()
}

func parseLexiconFile(path string, botUin int64) *Lexicon {
	b, err := os.ReadFile(path)
	if err != nil {
		log.Printf("[lexicon] 读取 %s 失败: %v", path, err)
		return nil
	}
	text := string(b)
	text = strings.TrimPrefix(text, "\ufeff")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lines := strings.Split(text, "\n")

	lex := &Lexicon{
		Path:   path,
		Name:   filepath.Base(path),
		BotUin: botUin,
	}
	if botUin == 0 {
		rel, _ := filepath.Rel(cfg.lexiconRoot(), path)
		parts := strings.Split(filepath.ToSlash(rel), "/")
		if len(parts) > 1 {
			if id, e := parseI64(parts[0]); e == nil {
				lex.BotUin = id
			}
		}
	}

	type block struct {
		start int
		lines []string
	}
	var blocks []block
	var cur []string
	start := 1
	for i, ln := range lines {
		if strings.TrimSpace(ln) == "" {
			if len(cur) > 0 {
				blocks = append(blocks, block{start: start, lines: cur})
				cur = nil
			}
			continue
		}
		if cur == nil {
			start = i + 1
		}
		cur = append(cur, ln)
	}
	if len(cur) > 0 {
		blocks = append(blocks, block{start: start, lines: cur})
	}

	encrypted := false
	for _, blk := range blocks {
		e := parseBlock(lex, blk.start, blk.lines)
		if e == nil {
			continue
		}
		if isEncryptedEntry(e) {
			encrypted = true
			break
		}
		lex.Entries = append(lex.Entries, e)
	}
	if encrypted {
		log.Printf("[lexicon] 跳过加密词库: %s", lex.Name)
		return nil
	}
	for i, e := range lex.Entries {
		e.Index = i
	}
	return lex
}

func isEncryptedEntry(e *Entry) bool {
	for _, l := range e.Lines {
		s := strings.TrimSpace(l.Raw)
		if s == "" || strings.HasPrefix(s, "//") {
			continue
		}
		if len(s) >= 60 && isHexUpper(s) {
			return true
		}
	}
	return false
}

func isHexUpper(s string) bool {
	for _, r := range s {
		if !(r >= '0' && r <= '9') && !(r >= 'A' && r <= 'F') {
			return false
		}
	}
	return true
}

func parseBlock(lex *Lexicon, start int, lines []string) *Entry {
	// 跳过块首注释，注释块直接忽略
	headerIdx := -1
	for i, ln := range lines {
		t := strings.TrimSpace(ln)
		if t == "" || strings.HasPrefix(t, commentPrefix) {
			continue
		}
		headerIdx = i
		break
	}
	if headerIdx < 0 {
		return nil
	}
	header := strings.TrimSpace(lines[headerIdx])
	kind, name := splitHeader(header)
	if name == "" {
		return nil
	}
	e := &Entry{Lex: lex, Header: header, Kind: kind, Sub: name}
	if kind != "系统消息" && kind != "群通知" {
		e.Pattern = name
		re, err := regexp.Compile("^(?:" + name + ")$")
		if err != nil {
			re, err = regexp.Compile("^" + regexp.QuoteMeta(name))
			if err != nil {
				log.Printf("[lexicon] %s 正则错误 %q: %v", lex.Name, name, err)
				return nil
			}
		}
		e.Re = re
		e.Catch = isCatchAll(name)
	}
	for i := headerIdx + 1; i < len(lines); i++ {
		no := start + i
		e.Lines = append(e.Lines, parseLine(no, lines[i]))
	}
	return e
}

func splitHeader(header string) (kind, name string) {
	if strings.HasPrefix(header, "[") {
		if idx := strings.Index(header, "]"); idx > 0 {
			kind = strings.TrimSpace(header[1:idx])
			name = strings.TrimSpace(header[idx+1:])
			switch kind {
			case "内部", "系统消息", "群聊消息", "私聊消息", "群通知", "群聊事件":
			default:
				// 普通的 [xxx] 标题，按普通正则处理
				kind = ""
				name = header
			}
			return
		}
	}
	return "", header
}

func isCatchAll(pattern string) bool {
	p := strings.TrimSpace(pattern)
	p = strings.ReplaceAll(p, `[\s\S]`, "")
	p = strings.ReplaceAll(p, `[\S\s]`, "")
	p = strings.ReplaceAll(p, `(.|\n)`, "")
	cleaned := strings.Map(func(r rune) rune {
		switch r {
		case '\\', '.', '*', '+', '?', '(', ')', '[', ']', '{', '}', '|', '^', '$', ' ', '\t', ':':
			return -1
		}
		return r
	}, p)
	return strings.TrimSpace(cleaned) == ""
}

func parseLine(no int, raw string) *Line {
	raw = strings.TrimRight(raw, "\r")
	trim := strings.TrimSpace(raw)
	l := &Line{No: no, Raw: raw, Trim: trim}
	if trim == "" || strings.HasPrefix(trim, commentPrefix) {
		l.Kind = LineComment
		return l
	}
	switch {
	case trim == "返回":
		l.Kind = LineReturn
		return l
	case trim == "如果尾" || trim == "endif" || trim == "结束如果":
		l.Kind = LineIfEnd
		return l
	case strings.HasPrefix(trim, "如果:") || strings.HasPrefix(trim, "如果："):
		l.Kind = LineIf
		l.Value = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(trim, "如果:"), "如果："))
		return l
	case hasPrefixFold(trim, "if:") || hasPrefixFold(trim, "if："):
		l.Kind = LineIf2
		idx := strings.IndexAny(trim, ":：")
		l.Value = strings.TrimSpace(trim[idx+1:])
		return l
	case trim == "else" || trim == "否则":
		l.Kind = LineElse
		return l
	case trim == "json:" || trim == "JSON:":
		l.Kind = LineCommand
		l.Name = "json"
		l.Value = "json"
		return l
	}
	if regexp.MustCompile(`^:[^\s:：]+$`).MatchString(trim) {
		l.Kind = LineLabel
		l.Name = trim[1:]
		return l
	}
	if strings.HasPrefix(trim, "$") {
		l.Kind = LineCommand
		body := trim[1:]
		if idx := strings.Index(body, "$"); idx >= 0 {
			l.Value = strings.TrimSpace(body[:idx])
			l.Trailing = body[idx+1:]
		} else {
			l.Value = strings.TrimSpace(body)
		}
		if l.Value != "" {
			fields := strings.Fields(l.Value)
			l.Name = fields[0]
		}
		return l
	}
	if name, value, ok := parseAssign(trim); ok {
		l.Kind = LineAssign
		l.Name = name
		l.Value = value
		return l
	}
	l.Kind = LineOutput
	l.Value = trim
	return l
}

func parseAssign(s string) (string, string, bool) {
	idx := strings.IndexByte(s, ':')
	if idx <= 0 {
		return "", "", false
	}
	name := s[:idx]
	if name == "" || strings.ContainsAny(name, " \t$%[](){}/\\\"'") {
		return "", "", false
	}
	if utf8.RuneCountInString(name) > 12 {
		return "", "", false
	}
	switch strings.ToLower(name) {
	case "http", "https", "ftp", "file", "ws", "wss", "mailto":
		return "", "", false
	}
	if strings.Contains(name, ".") {
		return "", "", false
	}
	return name, strings.TrimSpace(s[idx+1:]), true
}

func hasPrefixFold(s, prefix string) bool {
	if len(s) < len(prefix) {
		return false
	}
	return strings.EqualFold(s[:len(prefix)], prefix)
}

func parseI64(s string) (int64, error) {
	var v int64
	var neg bool
	if s == "" {
		return 0, os.ErrInvalid
	}
	for i, r := range s {
		if i == 0 && (r == '-' || r == '+') {
			neg = r == '-'
			continue
		}
		if r < '0' || r > '9' {
			return 0, os.ErrInvalid
		}
		v = v*10 + int64(r-'0')
	}
	if neg {
		v = -v
	}
	return v, nil
}
