package lexicon

import (
	"math/rand"
	"os"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

func splitFirst(s string) (string, string) {
	s = strings.TrimSpace(s)
	for i, r := range s {
		if r == ' ' || r == '\t' || r == '\n' {
			return s[:i], strings.TrimSpace(s[i:])
		}
	}
	return s, ""
}

func smartSplit(s string) []string {
	var out []string
	var cur strings.Builder
	depth := 0
	inQuote := rune(0)
	for _, r := range s {
		if inQuote != 0 {
			cur.WriteRune(r)
			if r == inQuote {
				inQuote = 0
			}
			continue
		}
		switch r {
		case '\'', '"':
			inQuote = r
			cur.WriteRune(r)
		case '{', '[', '(':
			depth++
			cur.WriteRune(r)
		case '}', ']', ')':
			if depth > 0 {
				depth--
			}
			cur.WriteRune(r)
		case ' ', '\t', '\n':
			if depth == 0 {
				if cur.Len() > 0 {
					out = append(out, cur.String())
					cur.Reset()
				}
			} else {
				cur.WriteRune(r)
			}
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

func (e *Exec) callFunc(content string) string {
	name, rest := splitFirst(content)
	if name == "" {
		return ""
	}
	if name == "替换" {
		return e.fnReplace(rest)
	}
	rest = e.eval(rest)
	switch name {
	case "访问":
		return e.access(smartSplit(rest))
	case "读":
		args := smartSplit(rest)
		if len(args) >= 2 {
			def := "0"
			if len(args) >= 3 {
				def = strings.Join(args[2:], " ")
			}
			return storeGet(e.botUin(), args[0], args[1], def)
		}
		return ""
	case "写":
		args := smartSplit(rest)
		if len(args) >= 3 {
			_ = storeSet(e.botUin(), args[0], args[1], strings.Join(args[2:], " "))
		}
		return ""
	case "正则":
		args := smartSplit(rest)
		if len(args) >= 2 {
			ok, err := regexp.MatchString(args[1], args[0])
			if err != nil {
				return "false"
			}
			return strconv.FormatBool(ok)
		}
		return "false"
	case "取括号":
		args := smartSplit(rest)
		if len(args) >= 2 {
			re, err := regexp.Compile(args[1])
			if err == nil {
				m := re.FindStringSubmatch(args[0])
				if len(m) > 1 {
					return m[1]
				}
			}
		}
		return ""
	case "取中间":
		args := smartSplit(rest)
		if len(args) >= 3 {
			return between(args[0], args[1], strings.Join(args[2:], " "))
		}
		return ""
	case "存在":
		args := smartSplit(rest)
		if len(args) >= 2 {
			return strconv.FormatBool(strings.Contains(args[0], strings.Join(args[1:], " ")))
		}
		return "false"
	case "字符长度":
		return strconv.Itoa(len(rest))
	case "文件大小":
		path := mapEnginePath(strings.TrimSpace(rest))
		st, err := os.Stat(path)
		if err != nil {
			return "0"
		}
		return strconv.FormatInt(st.Size(), 10)
	case "文件行数":
		path := mapEnginePath(strings.TrimSpace(rest))
		data, err := os.ReadFile(path)
		if err != nil {
			return "0"
		}
		return strconv.Itoa(strings.Count(string(data), "\n") + 1)
	case "MD5":
		return md5Hex(strings.TrimSpace(rest))
	case "小写":
		return strings.ToLower(strings.TrimSpace(rest))
	case "大写":
		return strings.ToUpper(strings.TrimSpace(rest))
	case "时间":
		args := smartSplit(rest)
		if len(args) >= 1 {
			ts := parseI64Default(args[0], 0)
			layout := ""
			if len(args) >= 2 {
				layout = strings.Join(args[1:], " ")
			}
			return timestampToLayout(ts, layout)
		}
		return ""
	case "计算":
		return e.fnCalc(rest)
	case "随机数":
		return e.fnRandom(rest)
	case "JSON":
		return e.execJSON(rest)
	case "全局变量":
		args := smartSplit(rest)
		if len(args) == 0 {
			return ""
		}
		if len(args) == 1 {
			if v, ok := e.Bot.globalGet(args[0]); ok {
				return v
			}
			return ""
		}
		e.Bot.globalSet(args[0], strings.Join(args[1:], " "))
		return ""
	case "变量":
		args := smartSplit(rest)
		if len(args) == 0 {
			return ""
		}
		if len(args) == 1 {
			return e.Vars[args[0]]
		}
		e.Vars[args[0]] = strings.Join(args[1:], " ")
		return ""
	case "取变量":
		return e.Vars[strings.TrimSpace(rest)]
	case "消息数量":
		return e.fnMsgCount(rest)
	case "获取消息":
		return e.fnGetMsg(rest)
	case "群聊成员昵称":
		return e.fnGroupMemberNick(rest)
	case "Profile":
		return e.fnProfile(rest)
	case "图链":
		v := strings.TrimSpace(rest)
		return `{"Url":` + strconv.Quote(v) + `}`
	case "prop":
		return e.fnProp(rest)
	case "GTK":
		return "0"
	case "pskey":
		return "0"
	case "SEC会话":
		return ""
	case "未授权":
		return ""
	case "管理员":
		return e.fnIsAdmin(rest)
	case "主人":
		return e.fnIsOwner(rest)
	case "键列表":
		return e.fnKeyList(rest)
	case "排行榜":
		return e.fnRank(rest)
	case "图片":
		e.addImage(strings.TrimSpace(rest))
		return ""
	case "回调":
		e.callByName(strings.TrimSpace(rest))
		return ""
	case "画布":
		e.canvasOp(rest)
		return ""
	case "状态卡":
		return e.fnStatusCard()
	case "下载":
		args := smartSplit(rest)
		if len(args) >= 2 {
			ok := e.download(args[0], args[1])
			if len(args) >= 3 {
				if ok {
					e.Vars[args[2]] = "1"
				} else {
					e.Vars[args[2]] = "0"
				}
			}
		}
		return ""
	default:
		if cfg.Debug {
			e.logf("blue", "未知函数 $%s$", name)
		}
		return ""
	}
}

func between(s, left, right string) string {
	i := strings.Index(s, left)
	if i < 0 {
		return ""
	}
	i += len(left)
	j := strings.Index(s[i:], right)
	if j < 0 {
		return ""
	}
	return s[i : i+j]
}

func (e *Exec) botUin() int64 {
	if e.Bot != nil {
		return e.Bot.Uin
	}
	return 0
}

func (e *Exec) fnReplace(rest string) string {
	parts := strings.SplitN(strings.TrimSpace(rest), " ", 3)
	text := e.eval(parts[0])
	if len(parts) < 2 {
		return text
	}
	old := e.eval(parts[1])
	newVal := ""
	if len(parts) >= 3 {
		// 保留 \n、\u000A 等转义，交给输出阶段或 JSON 解析阶段处理
		newVal = strings.TrimSpace(parts[2])
	}
	return strings.ReplaceAll(text, old, newVal)
}

func (e *Exec) fnCalc(rest string) string {
	args := smartSplit(rest)
	if len(args) == 0 {
		return "0"
	}
	decimals := 0
	expr := rest
	if len(args) >= 2 {
		if d, err := strconv.Atoi(args[len(args)-1]); err == nil {
			decimals = d
			expr = strings.TrimSpace(strings.TrimSuffix(rest, args[len(args)-1]))
		}
	}
	v, ok := calcExpr(expr)
	if !ok {
		return "0"
	}
	return strconv.FormatFloat(v, 'f', decimals, 64)
}

func (e *Exec) fnRandom(rest string) string {
	args := smartSplit(rest)
	if len(args) == 0 {
		return "0"
	}
	if len(args) >= 2 {
		first := strings.TrimSpace(args[0])
		if _, err := strconv.ParseFloat(first, 64); err != nil {
			if raw, ok := e.lookupRawVar(first); ok {
				first = raw
			}
		}
		if arr, ok := jsonParse(first); ok {
			if list, ok2 := arr.([]any); ok2 && len(list) > 0 {
				n, _ := strconv.Atoi(strings.TrimSpace(args[1]))
				if n <= 0 {
					n = 1
				}
				var sb strings.Builder
				for i := 0; i < n; i++ {
					sb.WriteString(jsonToStr(list[rand.Intn(len(list))]))
				}
				return sb.String()
			}
		}
		a, err1 := strconv.Atoi(strings.TrimSpace(args[0]))
		b, err2 := strconv.Atoi(strings.TrimSpace(args[1]))
		if err1 == nil && err2 == nil {
			if b < a {
				a, b = b, a
			}
			return strconv.Itoa(rand.Intn(b-a+1) + a)
		}
	}
	n, err := strconv.Atoi(strings.TrimSpace(args[0]))
	if err == nil {
		return strconv.Itoa(rand.Intn(n + 1))
	}
	return "0"
}

func (e *Exec) execJSON(rest string) string {
	args := smartSplit(rest)
	if len(args) == 0 {
		return ""
	}
	op := args[0]
	if len(args) < 2 {
		return ""
	}
	name := args[1]
	raw, _ := e.lookupRawVar(name)
	val, _ := jsonParse(raw)
	if val == nil {
		val = map[string]any{}
	}
	switch op {
	case "长度", "len", "LEN":
		return strconv.Itoa(jsonLen(val))
	case "获取", "get", "GET":
		if len(args) >= 3 {
			path := splitDotPath(args[2])
			if v, ok := jsonGetPath(val, path); ok {
				return jsonToStr(v)
			}
			if len(args) >= 4 {
				return strings.Join(args[3:], " ")
			}
			return ""
		}
		return ""
	case "添加", "add", "ADD", "设置", "set":
		if len(args) == 3 {
			val = jsonAppendItem(val, jsonValueOf(args[2]))
		} else if len(args) >= 4 {
			val = jsonSetKey(val, args[2], jsonValueOf(strings.Join(args[3:], " ")))
		}
		e.Vars[name] = jsonToStr(val)
		return ""
	case "删除", "del", "DEL":
		if len(args) >= 3 {
			val = jsonDeleteKey(val, args[2])
			e.Vars[name] = jsonToStr(val)
		}
		return ""
	case "替换", "replace", "REPLACE":
		if len(args) >= 4 {
			newVal, changed := jsonReplaceValue(val, jsonValueOf(args[2]), jsonValueOf(strings.Join(args[3:], " ")))
			if !changed {
				s := jsonToStr(val)
				s = strings.ReplaceAll(s, args[2], strings.Join(args[3:], " "))
				e.Vars[name] = s
			} else {
				e.Vars[name] = jsonToStr(newVal)
			}
		}
		return ""
	}
	return ""
}

func (e *Exec) fnMsgCount(rest string) string {
	args := smartSplit(rest)
	if len(args) == 0 {
		return "0"
	}
	raw, ok := e.lookupRawVar(args[0])
	if !ok {
		return "0"
	}
	v, ok := jsonParse(raw)
	if !ok {
		if strings.TrimSpace(raw) == "" {
			return "0"
		}
		return "1"
	}
	if len(args) >= 2 {
		if list, ok2 := v.([]any); ok2 {
			n := 0
			for _, item := range list {
				if m, ok3 := item.(map[string]any); ok3 {
					if s, ok4 := m[args[1]]; ok4 && jsonToStr(s) != "" {
						n++
					}
				}
			}
			return strconv.Itoa(n)
		}
	}
	return strconv.Itoa(jsonLen(v))
}

func (e *Exec) fnGetMsg(rest string) string {
	args := smartSplit(rest)
	if len(args) < 2 {
		return ""
	}
	raw, ok := e.lookupRawVar(args[0])
	if !ok {
		return ""
	}
	v, ok := jsonParse(raw)
	if !ok {
		return ""
	}
	path := []string{args[1]}
	if len(args) >= 3 {
		path = append(path, args[2])
	}
	if got, ok2 := jsonGetPath(v, path); ok2 {
		return jsonToStr(got)
	}
	return ""
}

func (e *Exec) fnGroupMemberNick(rest string) string {
	args := smartSplit(rest)
	if len(args) < 2 || e.ZCtx == nil {
		return ""
	}
	group := parseI64Default(args[0], 0)
	qq := parseI64Default(args[1], 0)
	if group == 0 || qq == 0 {
		return ""
	}
	res := e.ZCtx.GetGroupMemberInfo(group, qq, false)
	if card := res.Get("card").String(); card != "" {
		return card
	}
	if nick := res.Get("nickname").String(); nick != "" {
		return nick
	}
	return args[1]
}

func (e *Exec) fnProfile(rest string) string {
	args := smartSplit(rest)
	if len(args) < 2 || e.ZCtx == nil {
		return ""
	}
	qq := parseI64Default(args[1], 0)
	if qq == 0 {
		return args[1]
	}
	if e.ZCtx.Event != nil && qq == e.ZCtx.Event.SelfID {
		if nick := e.ZCtx.GetLoginInfo().Get("nickname").String(); nick != "" {
			return nick
		}
	}
	res := e.ZCtx.GetStrangerInfo(qq, false)
	if nick := res.Get("nickname").String(); nick != "" {
		return nick
	}
	return args[1]
}

func (e *Exec) fnProp(rest string) string {
	key := strings.TrimSpace(rest)
	switch key {
	case "操作系统":
		if runtime.GOOS == "windows" {
			return "Windows"
		}
		return runtime.GOOS
	case "处理器利用":
		return strconv.FormatFloat(sysCPUUsage(), 'f', 0, 64)
	case "内存利用":
		used, _, _ := sysMemory()
		return strconv.FormatFloat(used, 'f', 1, 64)
	case "内存可用":
		_, avail, _ := sysMemory()
		return strconv.FormatFloat(avail, 'f', 2, 64)
	case "内存总共":
		_, _, total := sysMemory()
		return strconv.FormatFloat(total, 'f', 2, 64)
	case "储存利用":
		used, _, _ := sysDisk(processDir)
		return strconv.FormatFloat(used, 'f', 1, 64)
	case "储存可用":
		_, avail, _ := sysDisk(processDir)
		return strconv.FormatFloat(avail, 'f', 2, 64)
	case "储存总共":
		_, _, total := sysDisk(processDir)
		return strconv.FormatFloat(total, 'f', 2, 64)
	case "运行时间":
		return formatStatusUptime(time.Since(processStart))
	case "用户数量", "使用群数", "今接收", "总接收", "今发送", "总发送", "签到人数":
		st := getStatusStats(e.botUin())
		switch key {
		case "用户数量":
			return strconv.FormatInt(st.users, 10)
		case "使用群数":
			return strconv.FormatInt(st.groups, 10)
		case "今接收":
			return strconv.FormatInt(st.todayRecv, 10)
		case "总接收":
			return strconv.FormatInt(st.totalRecv, 10)
		case "今发送":
			return strconv.FormatInt(st.todaySent, 10)
		case "总发送":
			return strconv.FormatInt(st.totalSent, 10)
		default:
			return strconv.FormatInt(statusStoreInt(e.botUin(), "atri/全体签到", "sum"), 10)
		}
	case "电池百分":
		return "100"
	case "电池电源":
		return "AC"
	case "电池状态":
		return "充电中"
	case "电池温度":
		return "0"
	case "网络类型":
		return "WIFI"
	case "冷启动时间":
		return strconv.FormatInt(processStart.Unix(), 10)
	}
	return ""
}

func (e *Exec) fnIsAdmin(rest string) string {
	args := smartSplit(rest)
	if len(args) < 2 || e.ZCtx == nil {
		return "0"
	}
	group := parseI64Default(args[0], 0)
	qq := parseI64Default(args[1], 0)
	if group == 0 || qq == 0 {
		return "0"
	}
	role := e.ZCtx.GetGroupMemberInfo(group, qq, false).Get("role").String()
	if role == "admin" || role == "owner" {
		return "1"
	}
	return "0"
}

func (e *Exec) fnIsOwner(rest string) string {
	qq := parseI64Default(strings.TrimSpace(rest), 0)
	if e.Bot != nil && e.Bot.isOwner(qq) {
		return "1"
	}
	return "0"
}

func (e *Exec) fnKeyList(rest string) string {
	args := smartSplit(rest)
	if len(args) == 0 {
		return ""
	}
	path := args[0]
	if len(args) == 1 {
		return strconv.Itoa(len(storeMap(e.botUin(), path)))
	}
	op := args[1]
	m := storeMap(e.botUin(), path)
	switch op {
	case "存在", "has":
		if len(args) >= 3 {
			if _, ok := m[args[2]]; ok {
				return "true"
			}
			return "false"
		}
		return "false"
	case "数量", "count":
		return strconv.Itoa(len(m))
	case "列表", "list":
		if len(args) >= 3 {
			return formatKVList(m, strings.Join(args[2:], " "), false)
		}
		return formatKVList(m, "[序]：[键]", false)
	case "清空", "clear":
		_ = storeClear(e.botUin(), path)
		return ""
	case "删除", "del":
		if len(args) >= 3 {
			_ = storeDel(e.botUin(), path, args[2])
		}
		return ""
	case "添加", "add":
		if len(args) >= 4 {
			_ = storeSet(e.botUin(), path, args[2], strings.Join(args[3:], " "))
		}
		return ""
	default:
		if len(args) >= 3 {
			_ = storeSet(e.botUin(), path, op, strings.Join(args[2:], " "))
		}
		return ""
	}
}

func formatKVList(m map[string]string, format string, numeric bool) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var sb strings.Builder
	for i, k := range keys {
		line := strings.ReplaceAll(format, "[序]", strconv.Itoa(i+1))
		line = strings.ReplaceAll(line, "[键]", k)
		line = strings.ReplaceAll(line, "[值]", m[k])
		sb.WriteString(unescapeText(line))
	}
	_ = numeric
	return sb.String()
}

type rankItem struct {
	key string
	val float64
	str string
}

func (e *Exec) fnRank(rest string) string {
	args := smartSplit(rest)
	if len(args) < 2 {
		return ""
	}
	path := args[0]
	desc := false
	limit := 10
	format := ""
	idx := 1
	for idx < len(args) {
		a := args[idx]
		switch a {
		case "反序", "倒序", "desc":
			desc = true
			idx++
			continue
		case "正序", "升序", "asc":
			desc = false
			idx++
			continue
		}
		if n, err := strconv.Atoi(a); err == nil {
			limit = n
			idx++
			continue
		}
		format = strings.Join(args[idx:], " ")
		break
	}
	if format == "" {
		format = "[序]：[键] [值]"
	}
	m := storeMap(e.botUin(), path)
	items := make([]rankItem, 0, len(m))
	for k, v := range m {
		f, _ := strconv.ParseFloat(strings.TrimSpace(v), 64)
		items = append(items, rankItem{key: k, val: f, str: v})
	}
	sort.Slice(items, func(i, j int) bool {
		if desc {
			return items[i].val > items[j].val
		}
		return items[i].val < items[j].val
	})
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}
	var sb strings.Builder
	for i, it := range items {
		line := strings.ReplaceAll(format, "[序]", strconv.Itoa(i+1))
		line = strings.ReplaceAll(line, "[键]", it.key)
		line = strings.ReplaceAll(line, "[值]", it.str)
		sb.WriteString(unescapeText(line))
	}
	return sb.String()
}
