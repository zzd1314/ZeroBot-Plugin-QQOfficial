package lexicon

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	zero "github.com/wdvxdr1123/ZeroBot"
	"github.com/wdvxdr1123/ZeroBot/message"
)

// Exec 一次词库执行上下文
type Exec struct {
	Bot   *BotState
	Lex   *Lexicon
	Entry *Entry
	ZCtx  *zero.Ctx

	Vars     map[string]string
	Out      message.Message
	captures []string
	ip       int
	stopped  bool

	depth      int
	callDepth  int
	steps      int
	tempCanvas string
	loopIndex  int
	jsonMode   bool
	builders   map[string]*msgBuilder
	canvases   map[string]*canvasState
}

func newExec(zc *zero.Ctx, bot *BotState, lex *Lexicon, entry *Entry, vars map[string]string) *Exec {
	if vars == nil {
		vars = map[string]string{}
	}
	return &Exec{
		Bot:      bot,
		Lex:      lex,
		Entry:    entry,
		ZCtx:     zc,
		Vars:     vars,
		builders: map[string]*msgBuilder{},
		canvases: map[string]*canvasState{},
	}
}

func (e *Exec) eval(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		switch s[i] {
		case '$':
			j := strings.IndexByte(s[i+1:], '$')
			if j < 0 {
				if i == 0 {
					b.WriteString(e.callFunc(s[1:]))
					i = len(s)
					continue
				}
				b.WriteByte(s[i])
				i++
				continue
			}
			content := s[i+1 : i+1+j]
			b.WriteString(e.callFunc(content))
			i = i + 1 + j + 1
		case '%':
			j := strings.IndexByte(s[i+1:], '%')
			if j < 0 {
				b.WriteString(s[i:])
				i = len(s)
				continue
			}
			name := s[i+1 : i+1+j]
			if v, ok := e.lookupVar(name); ok {
				b.WriteString(v)
			} else {
				b.WriteString("%" + name + "%")
			}
			i = i + 1 + j + 1
		case '@':
			if v, n, ok := e.evalAtVar(s[i:]); ok && n > 0 {
				b.WriteString(v)
				i += n
			} else {
				b.WriteByte('@')
				i++
			}
		case '[':
			if inner, n, ok := bracketSpan(s[i:]); ok {
				processed := e.eval(inner)
				if out, ok2 := evalBracket(processed); ok2 {
					b.WriteString(out)
				} else {
					b.WriteString("[" + processed + "]")
				}
				i += n
			} else {
				b.WriteByte('[')
				i++
			}
		default:
			b.WriteByte(s[i])
			i++
		}
	}
	return b.String()
}

func bracketSpan(s string) (inner string, n int, ok bool) {
	depth := 0
	inQuote := byte(0)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inQuote != 0 {
			if c == inQuote {
				inQuote = 0
			}
			continue
		}
		switch c {
		case '\'', '"':
			inQuote = c
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return s[1:i], i + 1, true
			}
		}
	}
	return "", 0, false
}

func (e *Exec) evalAtVar(s string) (string, int, bool) {
	if len(s) < 2 || s[0] != '@' {
		return "", 0, false
	}
	i := 1
	for i < len(s) && isVarChar(rune(s[i])) {
		i++
	}
	name := s[1:i]
	if name == "" {
		return "", 0, false
	}
	rest := s[i:]
	var pathStr string
	if strings.HasPrefix(rest, "[") {
		var parts []string
		cur := rest
		for strings.HasPrefix(cur, "[") {
			inner, n, ok := bracketSpan(cur)
			if !ok {
				break
			}
			parts = append(parts, e.eval(inner))
			cur = cur[n:]
		}
		pathStr = strings.Join(parts, "\x00")
		rest = cur
	} else {
		return "", 0, false
	}
	raw, ok := e.lookupRawVar(name)
	if !ok {
		return "", 0, false
	}
	v, ok := jsonParse(raw)
	if !ok {
		return "", 0, false
	}
	path := []string{}
	if pathStr != "" {
		path = strings.Split(pathStr, "\x00")
	}
	got, ok := jsonGetPath(v, path)
	if !ok {
		return "", len(s) - len(rest), true
	}
	return jsonToStr(got), len(s) - len(rest), true
}

func (e *Exec) lookupRawVar(name string) (string, bool) {
	if v, ok := e.Vars[name]; ok {
		return v, true
	}
	if idx := strings.IndexByte(name, ':'); idx > 0 {
		base := name[:idx]
		sub := name[idx+1:]
		if raw, ok := e.Vars[base]; ok {
			if v, ok2 := jsonParse(raw); ok2 {
				if got, ok3 := jsonGetPath(v, splitDotPath(sub)); ok3 {
					return jsonToStr(got), true
				}
			}
			return "", true
		}
	}
	if e.Bot != nil {
		if v, ok := e.Bot.globalGet(name); ok {
			return v, true
		}
	}
	return "", false
}

func (e *Exec) lookupVar(name string) (string, bool) {
	if v, ok := e.lookupRawVar(name); ok {
		return v, true
	}
	switch name {
	case "时间戳秒":
		return strconv.FormatInt(time.Now().Unix(), 10), true
	case "时间戳毫秒":
		return strconv.FormatInt(time.Now().UnixMilli(), 10), true
	case "时间戳进程":
		return strconv.FormatInt(processStart.UnixMilli(), 10), true
	case "临时画布":
		if e.tempCanvas == "" {
			e.tempCanvas = filepath.Join(os.TempDir(), "zerobot_lexicon", fmt.Sprintf("canvas_%d_%d.png", time.Now().UnixNano(), rand.Int63()))
		}
		return e.tempCanvas, true
	case "引擎目录":
		return processDir + string(filepath.Separator), true
	case "词库路径":
		if e.Lex != nil {
			return e.Lex.Path, true
		}
		return "", true
	case "群号", "群":
		return e.Vars["群号"], true
	case "昵称":
		return e.Vars["昵称"], true
	case "Robot", "用户账号":
		return e.Vars["Robot"], true
	case "群名":
		group := parseI64Default(e.Vars["群号"], 0)
		if group == 0 || e.ZCtx == nil {
			return "", true
		}
		return e.Bot.cached(fmt.Sprintf("group_name_%d", group), time.Minute, func() string {
			return e.ZCtx.GetGroupInfo(group, false).Name
		}), true
	case "群主QQ":
		group := parseI64Default(e.Vars["群号"], 0)
		if group == 0 || e.ZCtx == nil {
			return "", true
		}
		return e.Bot.cached(fmt.Sprintf("group_owner_%d", group), time.Minute, func() string {
			for _, m := range e.ZCtx.GetGroupMemberList(group).Array() {
				if m.Get("role").String() == "owner" {
					return m.Get("user_id").String()
				}
			}
			return ""
		}), true
	}
	if strings.HasPrefix(name, "AtName") {
		return e.Bot.lookupAtName(e, name)
	}
	if strings.HasPrefix(name, "时间") && len(name) > len("时间") {
		return timeLayoutNow(name[len("时间"):]), true
	}
	if strings.HasPrefix(name, "随机数") {
		body := name[len("随机数"):]
		parts := strings.SplitN(body, "-", 2)
		if len(parts) == 2 {
			a, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
			b, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
			if err1 == nil && err2 == nil {
				if b < a {
					a, b = b, a
				}
				return strconv.Itoa(rand.Intn(b-a+1) + a), true
			}
		}
	}
	if strings.HasPrefix(name, "括号") {
		return "", true
	}
	if strings.HasPrefix(name, "AT") {
		return e.Vars[name], true
	}
	return "", false
}

func isVarChar(r rune) bool {
	return r == '_' || r == ':' || r == '-' || r == '.' ||
		(r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
		(r >= '0' && r <= '9') || r > 127
}

func evalBracket(inner string) (string, bool) {
	t := strings.TrimSpace(inner)
	if t == "" {
		return "", false
	}
	if v, ok := calcExpr(t); ok {
		if math.Abs(v-math.Round(v)) < 1e-9 && math.Abs(v) < 1e15 {
			return strconv.FormatInt(int64(math.Round(v)), 10), true
		}
		return strconv.FormatFloat(v, 'f', -1, 64), true
	}
	if strings.ContainsAny(t, `{},"`) {
		if _, ok := jsonParse("[" + t + "]"); ok {
			return "[" + t + "]", true
		}
	}
	return "", false
}

// calcExpr 四则运算解析
func calcExpr(s string) (float64, bool) {
	p := &exprParser{s: s}
	v, ok := p.parseExpr()
	if !ok {
		return 0, false
	}
	p.skipSpace()
	if p.pos != len(p.s) {
		return 0, false
	}
	return v, true
}

type exprParser struct {
	s   string
	pos int
}

func (p *exprParser) skipSpace() {
	for p.pos < len(p.s) && (p.s[p.pos] == ' ' || p.s[p.pos] == '\t') {
		p.pos++
	}
}

func (p *exprParser) parseExpr() (float64, bool) {
	left, ok := p.parseTerm()
	if !ok {
		return 0, false
	}
	for {
		p.skipSpace()
		if p.pos >= len(p.s) {
			break
		}
		op := p.s[p.pos]
		if op != '+' && op != '-' {
			break
		}
		p.pos++
		right, ok := p.parseTerm()
		if !ok {
			return 0, false
		}
		if op == '+' {
			left += right
		} else {
			left -= right
		}
	}
	return left, true
}

func (p *exprParser) parseTerm() (float64, bool) {
	left, ok := p.parseFactor()
	if !ok {
		return 0, false
	}
	for {
		p.skipSpace()
		if p.pos >= len(p.s) {
			break
		}
		op := p.s[p.pos]
		if op != '*' && op != '/' && op != '%' {
			break
		}
		p.pos++
		right, ok := p.parseFactor()
		if !ok {
			return 0, false
		}
		switch op {
		case '*':
			left *= right
		case '/':
			if right == 0 {
				return 0, false
			}
			left /= right
		case '%':
			if right == 0 {
				return 0, false
			}
			left = math.Mod(left, right)
		}
	}
	return left, true
}

func (p *exprParser) parseFactor() (float64, bool) {
	p.skipSpace()
	if p.pos >= len(p.s) {
		return 0, false
	}
	neg := false
	if p.s[p.pos] == '+' || p.s[p.pos] == '-' {
		neg = p.s[p.pos] == '-'
		p.pos++
		p.skipSpace()
	}
	if p.pos < len(p.s) && p.s[p.pos] == '(' {
		p.pos++
		v, ok := p.parseExpr()
		if !ok {
			return 0, false
		}
		p.skipSpace()
		if p.pos >= len(p.s) || p.s[p.pos] != ')' {
			return 0, false
		}
		p.pos++
		if neg {
			v = -v
		}
		return v, true
	}
	start := p.pos
	for p.pos < len(p.s) {
		c := p.s[p.pos]
		if (c >= '0' && c <= '9') || c == '.' {
			p.pos++
			continue
		}
		break
	}
	if start == p.pos {
		return 0, false
	}
	v, err := strconv.ParseFloat(p.s[start:p.pos], 64)
	if err != nil {
		return 0, false
	}
	if neg {
		v = -v
	}
	return v, true
}

func (e *Exec) evalCond(cond string) bool {
	s := strings.TrimSpace(e.eval(cond))
	if s == "" {
		return false
	}
	ors := splitCond(s, '|')
	for _, part := range ors {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		ands := splitCond(part, '&')
		all := true
		for _, term := range ands {
			if !evalCompare(strings.TrimSpace(term)) {
				all = false
				break
			}
		}
		if all {
			return true
		}
	}
	return false
}

func splitCond(s string, sep byte) []string {
	var out []string
	depth := 0
	inQuote := byte(0)
	start := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inQuote != 0 {
			if c == inQuote {
				inQuote = 0
			}
			continue
		}
		switch c {
		case '\'', '"':
			inQuote = c
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		default:
			if c == sep && depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	out = append(out, s[start:])
	return out
}

var cmpOps = []string{"==", "!=", ">=", "<=", "=", ">", "<"}

func evalCompare(term string) bool {
	term = strings.TrimSpace(term)
	if term == "" {
		return false
	}
	for _, op := range cmpOps {
		if idx := findTopLevelOp(term, op); idx >= 0 {
			left := unquote(strings.TrimSpace(term[:idx]))
			right := unquote(strings.TrimSpace(term[idx+len(op):]))
			return compareValues(left, right, op)
		}
	}
	switch strings.ToLower(term) {
	case "true", "1", "是", "真":
		return true
	case "false", "0", "否", "假":
		return false
	}
	return true
}

func findTopLevelOp(s, op string) int {
	depth := 0
	inQuote := byte(0)
	for i := 0; i+len(op) <= len(s); i++ {
		c := s[i]
		if inQuote != 0 {
			if c == inQuote {
				inQuote = 0
			}
			continue
		}
		switch c {
		case '\'', '"':
			inQuote = c
			continue
		case '(', '[', '{':
			depth++
			continue
		case ')', ']', '}':
			depth--
			continue
		}
		if depth == 0 && strings.HasPrefix(s[i:], op) {
			return i
		}
	}
	return -1
}

func unquote(s string) string {
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			return s[1 : len(s)-1]
		}
	}
	return s
}

func compareValues(a, b, op string) bool {
	af, aerr := strconv.ParseFloat(strings.TrimSpace(a), 64)
	bf, berr := strconv.ParseFloat(strings.TrimSpace(b), 64)
	numeric := aerr == nil && berr == nil
	switch op {
	case "=", "==":
		if numeric {
			return af == bf
		}
		return a == b
	case "!=":
		if numeric {
			return af != bf
		}
		return a != b
	case ">":
		if numeric {
			return af > bf
		}
		return a > b
	case ">=":
		if numeric {
			return af >= bf
		}
		return a >= b
	case "<":
		if numeric {
			return af < bf
		}
		return a < b
	case "<=":
		if numeric {
			return af <= bf
		}
		return a <= b
	}
	return false
}

func (e *Exec) addText(s string) {
	if s == "" {
		return
	}
	if e.jsonMode {
		e.Out = append(e.Out, message.JSON(s))
		e.jsonMode = false
		return
	}
	s = unescapeText(s)
	re := regexp.MustCompile(`±+img=([^±]+)±+`)
	last := 0
	for _, m := range re.FindAllStringSubmatchIndex(s, -1) {
		if m[0] > last {
			e.Out = append(e.Out, message.Text(s[last:m[0]]))
		}
		img := strings.TrimSpace(s[m[2]:m[3]])
		if img != "" {
			e.Out = append(e.Out, imageSegment(img))
		}
		last = m[1]
	}
	if last < len(s) {
		e.Out = append(e.Out, message.Text(s[last:]))
	}
}

func unescapeText(s string) string {
	r := strings.NewReplacer(
		"\\n", "\n",
		"\\u000A", "\n",
		"\\u000a", "\n",
		"\\t", "\t",
	)
	return r.Replace(s)
}

func md5Hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}
