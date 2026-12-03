package lexicon

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/wdvxdr1123/ZeroBot/message"
)

func (b *BotState) matchEntry(text string, groupOnly bool, isGroup bool) *Entry {
	if groupOnly && !isGroup {
		return nil
	}
	var catch *Entry
	for _, lex := range b.currentLexicons() {
		for _, en := range lex.Entries {
			if en.Re == nil || en.Kind == "内部" || en.Kind == "系统消息" || en.Kind == "群通知" {
				continue
			}
			if en.Kind == "群聊消息" || en.Kind == "私聊消息" {
				continue
			}
			if en.Catch {
				if catch == nil {
					catch = en
				}
				continue
			}
			if en.Re.MatchString(text) {
				return en
			}
		}
	}
	return catch
}

func (e *Exec) run() {
	for e.ip >= 0 && e.ip < len(e.Entry.Lines) && !e.stopped {
		e.steps++
		if e.steps > 500000 {
			e.logf("red", "词库 %s 执行步数超限，已中断", e.Lex.Name)
			break
		}
		l := e.Entry.Lines[e.ip]
		switch l.Kind {
		case LineComment, LineLabel, LineIfEnd:
			e.ip++
		case LineIf:
			if e.evalCond(l.Value) {
				e.ip++
			} else {
				end := e.findIfEnd(e.ip)
				if end < 0 {
					e.stopped = true
				} else {
					e.ip = end + 1
				}
			}
		case LineIf2:
			if e.evalCond(l.Value) {
				e.ip++
			} else {
				alt := e.findElse(e.ip)
				if alt < 0 {
					e.stopped = true
				} else {
					e.ip = alt + 1
				}
			}
		case LineElse:
			// if/else 链的结尾，当前分支执行完直接结束
			e.stopped = true
		case LineReturn:
			e.stopped = true
		case LineOutput:
			e.addText(e.eval(l.Value))
			e.ip++
		case LineAssign:
			e.Vars[l.Name] = e.eval(l.Value)
			e.ip++
		case LineCommand:
			out, next, stop := e.execCommand(l)
			if out != "" {
				e.addText(out)
			}
			if l.Trailing != "" {
				e.addText(e.eval(l.Trailing))
			}
			if stop {
				e.stopped = true
			} else if next >= 0 {
				e.ip = next
			} else {
				e.ip++
			}
		default:
			e.ip++
		}
	}
}

func (e *Exec) findIfEnd(from int) int {
	depth := 0
	for i := from + 1; i < len(e.Entry.Lines); i++ {
		switch e.Entry.Lines[i].Kind {
		case LineIf:
			depth++
		case LineIfEnd:
			if depth == 0 {
				return i
			}
			depth--
		}
	}
	return -1
}

func (e *Exec) findElse(from int) int {
	depth := 0
	for i := from + 1; i < len(e.Entry.Lines); i++ {
		switch e.Entry.Lines[i].Kind {
		case LineIf2:
			depth++
		case LineElse:
			if depth == 0 {
				return i
			}
			depth--
		}
	}
	return -1
}

func (e *Exec) callByName(arg string) {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		return
	}
	en := e.findCallable(arg)
	if en == nil {
		e.addText(arg)
		return
	}
	e.invoke(en, arg)
}

func (e *Exec) findCallable(arg string) *Entry {
	var candidates []*Entry
	if e.Lex != nil {
		for _, en := range e.Lex.Entries {
			if en.Re != nil && en.Kind != "系统消息" && en.Kind != "群通知" && !en.Catch {
				candidates = append(candidates, en)
			}
		}
	}
	for _, lex := range e.Bot.currentLexicons() {
		if lex == e.Lex {
			continue
		}
		for _, en := range lex.Entries {
			if en.Re != nil && en.Kind != "系统消息" && en.Kind != "群通知" && !en.Catch {
				candidates = append(candidates, en)
			}
		}
	}
	// 内部词条优先
	for _, en := range candidates {
		if en.Kind == "内部" && en.Re.MatchString(arg) {
			return en
		}
	}
	for _, en := range candidates {
		if en.Kind != "内部" && en.Re.MatchString(arg) {
			return en
		}
	}
	return nil
}

func (e *Exec) invoke(en *Entry, text string) bool {
	if e.depth > 64 {
		e.logf("red", "词库调用层级过深，已中断")
		return false
	}
	caps := en.Re.FindStringSubmatch(text)
	if caps == nil {
		return false
	}
	oldEntry, oldLex, oldIP, oldStopped := e.Entry, e.Lex, e.ip, e.stopped
	oldCaps := e.captures
	e.Entry, e.Lex, e.ip, e.stopped = en, en.Lex, 0, false
	e.depth++
	e.bindCaptures(caps)
	e.run()
	e.depth--
	e.Entry, e.Lex, e.ip, e.stopped = oldEntry, oldLex, oldIP, oldStopped
	e.captures = oldCaps
	return true
}

func (e *Exec) bindCaptures(caps []string) {
	e.captures = caps
	if len(caps) <= 1 {
		return
	}
	for i := 1; i < len(caps); i++ {
		e.Vars["括号"+strconv.Itoa(i)] = caps[i]
	}
}

func cloneVars(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func (e *Exec) callLater(delay time.Duration, arg string) {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		return
	}
	en := e.findCallable(arg)
	if en == nil {
		e.logf("red", "调用词条不存在: %s", arg)
		return
	}
	vars := cloneVars(e.Vars)
	zc := e.ZCtx
	bot := e.Bot
	go func() {
		defer func() {
			if r := recover(); r != nil {
				e.logf("red", "异步调用 %s 崩溃: %v", arg, r)
			}
		}()
		if delay > 0 {
			time.Sleep(delay)
		}
		child := newExec(zc, bot, en.Lex, en, vars)
		caps := en.Re.FindStringSubmatch(arg)
		if caps == nil {
			return
		}
		child.bindCaptures(caps)
		child.run()
		child.sendOut()
	}()
}

func (e *Exec) execCommand(l *Line) (string, int, bool) {
	name := l.Name
	rawRest := ""
	if idx := strings.Index(l.Value, name); idx >= 0 {
		rawRest = strings.TrimSpace(l.Value[idx+len(name):])
	}
	switch name {
	case "跳转":
		target := e.eval(rawRest)
		if strings.HasPrefix(target, ":") {
			if idx := e.findLabel(strings.TrimPrefix(target, ":")); idx >= 0 {
				return "", idx, false
			}
			return "", -1, false
		}
		n, err := strconv.Atoi(strings.TrimSpace(target))
		if err != nil {
			if idx := e.findLabel(strings.TrimSpace(target)); idx >= 0 {
				return "", idx, false
			}
			return "", -1, false
		}
		cur := l.No
		return "", e.findLineNo(cur + n), false
	case "jump", "标签跳转":
		target := strings.TrimPrefix(strings.TrimSpace(e.eval(rawRest)), ":")
		if idx := e.findLabel(target); idx >= 0 {
			return "", idx, false
		}
		return "", -1, false
	case "中断":
		return "", -1, true
	case "休眠", "延时":
		ms := parseI64Default(e.eval(rawRest), 0)
		if ms > 0 && ms <= 600000 {
			time.Sleep(time.Duration(ms) * time.Millisecond)
		}
		return "", -1, false
	case "调用":
		args := smartSplit(e.eval(rawRest))
		if len(args) == 0 {
			return "", -1, false
		}
		delay := int64(0)
		start := 0
		if v, err := strconv.ParseInt(args[0], 10, 64); err == nil {
			delay = v
			start = 1
		}
		target := strings.Join(args[start:], " ")
		go e.callLater(time.Duration(delay)*time.Millisecond, target)
		return "", -1, false
	case "回调":
		e.callByName(strings.TrimSpace(e.eval(rawRest)))
		return "", -1, false
	case "写":
		args := strings.SplitN(e.eval(rawRest), " ", 3)
		if len(args) >= 3 {
			_ = storeSet(e.botUin(), args[0], args[1], args[2])
		} else if len(args) == 2 {
			_ = storeSet(e.botUin(), args[0], args[1], "")
		}
		return "", -1, false
	case "读":
		return e.callFunc("读 " + e.eval(rawRest)), -1, false
	case "删除":
		p := e.eval(rawRest)
		if err := storeDeletePath(p); err != nil {
			e.logf("red", "删除失败 %s: %v", p, err)
		}
		return "", -1, false
	case "全局变量":
		args := smartSplit(e.eval(rawRest))
		if len(args) == 0 {
			return "", -1, false
		}
		if len(args) == 1 {
			v, _ := e.Bot.globalGet(args[0])
			return v, -1, false
		}
		e.Bot.globalSet(args[0], strings.Join(args[1:], " "))
		return "", -1, false
	case "变量":
		args := smartSplit(e.eval(rawRest))
		if len(args) == 0 {
			return "", -1, false
		}
		if len(args) == 1 {
			return e.Vars[args[0]], -1, false
		}
		e.Vars[args[0]] = strings.Join(args[1:], " ")
		return "", -1, false
	case "JSON":
		return e.execJSON(e.eval(rawRest)), -1, false
	case "循环":
		args := smartSplit(e.eval(rawRest))
		if len(args) < 2 {
			return "", -1, false
		}
		count := parseI64Default(args[0], 0)
		bodyN := parseI64Default(args[1], 0)
		if count <= 0 || bodyN <= 0 {
			return "", -1, false
		}
		body := e.nextStatements(e.ip+1, int(bodyN))
		end := e.ip + 1 + len(body)
		if end > len(e.Entry.Lines) {
			end = len(e.Entry.Lines)
		}
		for k := 0; k < int(count) && !e.stopped; k++ {
			e.Vars["循环索"] = strconv.Itoa(k)
			e.Vars["执行索"] = strconv.Itoa(k)
			e.runLines(body)
		}
		return "", end, false
	case "图片":
		e.addImage(strings.TrimSpace(e.eval(rawRest)))
		return "", -1, false
	case "发送视频":
		args := smartSplit(e.eval(rawRest))
		if len(args) >= 2 && e.ZCtx != nil {
			e.ZCtx.Send(messageVideo(fileOrURL(args[1])))
			recordSent(e.botUin(), 1)
		} else if len(args) == 1 && e.ZCtx != nil {
			e.ZCtx.Send(messageVideo(fileOrURL(args[0])))
			recordSent(e.botUin(), 1)
		}
		return "", -1, false
	case "语音":
		args := smartSplit(e.eval(rawRest))
		if len(args) >= 2 {
			if e.ZCtx != nil {
				e.ZCtx.Send(messageRecord(fileOrURL(args[1])))
				recordSent(e.botUin(), 1)
			}
		}
		return "", -1, false
	case "发送":
		e.cmdSend(rawRest)
		return "", -1, false
	case "撤回":
		e.cmdRecall(rawRest)
		return "", -1, false
	case "踢":
		args := smartSplit(e.eval(rawRest))
		if len(args) >= 2 && e.ZCtx != nil {
			e.ZCtx.SetGroupKick(parseI64Default(args[0], 0), parseI64Default(args[1], 0), false)
		}
		return "", -1, false
	case "禁":
		args := smartSplit(e.eval(rawRest))
		if len(args) >= 3 && e.ZCtx != nil {
			e.ZCtx.SetGroupBan(parseI64Default(args[0], 0), parseI64Default(args[1], 0), parseI64Default(args[2], 0))
		}
		return "", -1, false
	case "改":
		args := smartSplit(e.eval(rawRest))
		if len(args) >= 3 && e.ZCtx != nil {
			e.ZCtx.SetGroupCard(parseI64Default(args[0], 0), parseI64Default(args[1], 0), strings.Join(args[2:], " "))
		}
		return "", -1, false
	case "改专属":
		args := smartSplit(e.eval(rawRest))
		if len(args) >= 3 && e.ZCtx != nil {
			e.ZCtx.SetGroupSpecialTitle(parseI64Default(args[0], 0), parseI64Default(args[1], 0), strings.Join(args[2:], " "))
		}
		return "", -1, false
	case "全体禁言":
		args := smartSplit(e.eval(rawRest))
		if len(args) >= 2 && e.ZCtx != nil {
			enable := args[0] == "开启" || args[0] == "开" || args[0] == "1" || strings.EqualFold(args[0], "true")
			e.ZCtx.SetGroupWholeBan(parseI64Default(args[1], 0), enable)
		}
		return "", -1, false
	case "艾特全体成员":
		e.Out = append(e.Out, messageAtAll())
		return "", -1, false
	case "群通知":
		e.cmdGroupNotice(rawRest)
		return "", -1, false
	case "添加主人":
		qq := parseI64Default(strings.TrimSpace(e.eval(rawRest)), 0)
		if qq != 0 {
			e.Bot.addOwner(qq)
		}
		return "", -1, false
	case "下载":
		args := smartSplit(e.eval(rawRest))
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
		return "", -1, false
	case "画布":
		e.canvasOp(e.eval(rawRest))
		return "", -1, false
	case "状态卡":
		return e.fnStatusCard(), -1, false
	case "Markdown", "markdown":
		e.cmdMarkdown(e.eval(rawRest))
		return "", -1, false
	case "Keyboard", "keyboard":
		e.cmdKeyboard(e.eval(rawRest))
		return "", -1, false
	case "新建消息":
		name := strings.TrimSpace(e.eval(rawRest))
		if name != "" {
			e.builders[name] = &msgBuilder{}
			e.Vars[name] = "{}"
		}
		return "", -1, false
	case "添加消息":
		e.cmdAddMessage(rawRest)
		return "", -1, false
	case "发送消息":
		return e.cmdSendMessage(rawRest), -1, false
	case "GroupListGet":
		e.cmdGroupListGet(rawRest)
		return "", -1, false
	case "GroupMemberListGet":
		e.cmdGroupMemberListGet(rawRest)
		return "", -1, false
	case "访问":
		resp := e.access(smartSplit(e.eval(rawRest)))
		if e.jsonMode && resp != "" {
			e.addText(resp)
		}
		return "", -1, false
	case "json", "JSON卡片":
		e.jsonMode = true
		return "", -1, false
	case "百度分享":
		e.cmdBaiduShare(rawRest)
		return "", -1, false
	case "执行":
		e.logf("blue", "忽略 $执行 %s", e.eval(rawRest))
		return "", -1, false
	case "绿色日志":
		e.logf("green", "%s", e.eval(rawRest))
		return "", -1, false
	case "红色日志":
		e.logf("red", "%s", e.eval(rawRest))
		return "", -1, false
	case "蓝色日志", "日志":
		e.logf("blue", "%s", e.eval(rawRest))
		return "", -1, false
	case "添加消息SilkEncode":
		return "", -1, false
	}
	if isValueFunc(name) {
		return e.callFunc(l.Value), -1, false
	}
	if cfg.Debug {
		e.logf("blue", "未知命令 $%s", l.Value)
	}
	return "", -1, false
}

func (e *Exec) findLabel(name string) int {
	name = strings.TrimSpace(name)
	for i, l := range e.Entry.Lines {
		if l.Kind == LineLabel && l.Name == name {
			return i
		}
	}
	return -1
}

func (e *Exec) findLineNo(no int) int {
	if no < 0 {
		return 0
	}
	for i, l := range e.Entry.Lines {
		if l.No >= no {
			return i
		}
	}
	return len(e.Entry.Lines)
}

func (e *Exec) nextStatements(from, n int) []*Line {
	var out []*Line
	for i := from; i < len(e.Entry.Lines) && len(out) < n; i++ {
		if e.Entry.Lines[i].Kind == LineComment {
			continue
		}
		out = append(out, e.Entry.Lines[i])
	}
	return out
}

func (e *Exec) runLines(lines []*Line) {
	if len(lines) == 0 {
		return
	}
	savedLines, savedIP, savedStopped := e.Entry.Lines, e.ip, e.stopped
	e.Entry.Lines, e.ip, e.stopped = lines, 0, false
	e.run()
	e.stopped = savedStopped
	e.Entry.Lines, e.ip = savedLines, savedIP
}

func (e *Exec) addImage(raw string) {
	if raw == "" {
		return
	}
	e.Out = append(e.Out, imageSegment(raw))
}

func (e *Exec) cmdGroupNotice(raw string) {
	args := smartSplit(e.eval(raw))
	if len(args) < 2 || e.ZCtx == nil || e.ZCtx.Event == nil {
		return
	}
	flag := args[0]
	approve := args[1] == "同意" || args[1] == "1" || strings.EqualFold(args[1], "true")
	sub := e.ZCtx.Event.SubType
	if sub == "" {
		sub = "add"
	}
	e.ZCtx.SetGroupAddRequest(flag, sub, approve, "")
}

func (e *Exec) cmdMarkdown(raw string) {
	var payload map[string]any
	if err := jsonUnmarshal(raw, &payload); err != nil {
		if raw != "" {
			e.addText(unescapeText(raw))
		}
		return
	}
	content, _ := payload["content"].(string)
	if content == "" {
		return
	}
	// 交给 QQ 官方驱动按 msg_type=2 发送 markdown 卡片；个人 QQ 驱动会忽略该段
	e.Out = append(e.Out, message.Segment{
		Type: "markdown",
		Data: map[string]string{"content": unescapeText(content)},
	})
}

func (e *Exec) cmdKeyboard(raw string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return
	}
	var payload map[string]any
	if err := jsonUnmarshal(raw, &payload); err != nil {
		return
	}
	if id, ok := payload["id"].(string); ok && id != "" {
		e.Out = append(e.Out, message.Segment{
			Type: "keyboard",
			Data: map[string]string{"id": id},
		})
		return
	}
	content, ok := payload["content"]
	if !ok {
		return
	}
	var contentStr string
	switch v := content.(type) {
	case string:
		contentStr = v
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return
		}
		contentStr = string(b)
	}
	if contentStr == "" {
		return
	}
	e.Out = append(e.Out, message.Segment{
		Type: "keyboard",
		Data: map[string]string{"content": contentStr},
	})
}

func (e *Exec) cmdAddMessage(raw string) {
	args := smartSplit(e.eval(raw))
	if len(args) < 2 {
		return
	}
	name := args[0]
	b := e.builder(name)
	key := args[1]
	value := ""
	if len(args) >= 3 {
		value = strings.Join(args[2:], " ")
	}
	switch strings.ToLower(key) {
	case "reply":
		b.Reply = true
	case "cmd", "url":
	case "dat":
		b.Dat = value
	case "group":
		b.Group = true
	case "groupid", "group_id":
		b.Group = true
		b.GroupID = parseI64Default(value, 0)
	case "atuin", "at_uin", "at":
		b.AtUin = parseI64Default(value, 0)
	case "atname", "at_name":
		b.AtName = value
	case "text", "content":
		b.Text = value
	case "img", "image":
		b.Img = value
	case "silkencode":
	}
}

func (e *Exec) cmdSendMessage(raw string) string {
	args := smartSplit(e.eval(raw))
	if len(args) == 0 {
		return ""
	}
	name := args[0]
	b := e.builder(name)
	var id = messageIDEmpty()
	if b.Dat != "" {
		id = e.sendOfficial(b.Dat)
	} else {
		id = e.runBuilder(b)
	}
	idStr := id.String()
	var dat any
	if b.Dat != "" {
		if v, ok := jsonParse(b.Dat); ok {
			dat = v
		}
	}
	obj := map[string]any{"MsgId": idStr}
	if dat != nil {
		obj["Dat"] = dat
	}
	js := jsonMarshal(obj)
	e.Vars[name] = js
	if len(args) >= 2 && args[1] != "" {
		e.Vars[args[1]] = js
	}
	return ""
}

func (e *Exec) cmdSend(raw string) {
	args := smartSplit(e.eval(raw))
	if len(args) < 2 {
		return
	}
	kind := args[0]
	if kind == "群" || kind == "group" {
		if len(args) < 3 {
			return
		}
		_ = args[1] // msg 占位
		group := parseI64Default(args[2], 0)
		text := strings.Join(args[3:], " ")
		e.sendGroup(group, messageText(unescapeText(text)))
		return
	}
	if kind == "私聊" || kind == "private" {
		if len(args) < 3 {
			return
		}
		_ = args[1]
		user := parseI64Default(args[2], 0)
		text := strings.Join(args[3:], " ")
		e.sendPrivate(user, messageText(unescapeText(text)))
		return
	}
}

func (e *Exec) cmdRecall(raw string) {
	args := smartSplit(e.eval(raw))
	if len(args) == 0 || e.ZCtx == nil {
		return
	}
	idStr := args[0]
	if len(args) >= 3 {
		idStr = args[2]
	}
	if len(args) >= 2 && (args[0] == "群聊" || args[0] == "group") {
		idStr = args[len(args)-1]
	}
	if idStr == "" || idStr == "0" {
		return
	}
	id := parseI64Default(idStr, 0)
	if id == 0 {
		return
	}
	e.ZCtx.DeleteMessage(id)
}

func (e *Exec) cmdGroupListGet(raw string) {
	args := smartSplit(e.eval(raw))
	if len(args) < 1 || e.ZCtx == nil {
		return
	}
	name := args[0]
	res := e.ZCtx.GetGroupList()
	arr := res.Array()
	list := make([]any, 0, len(arr))
	for _, item := range arr {
		list = append(list, map[string]any{
			"GroupId":   item.Get("group_id").String(),
			"GroupName": item.Get("group_name").String(),
		})
	}
	e.Vars[name] = jsonMarshal(list)
}

func (e *Exec) cmdGroupMemberListGet(raw string) {
	args := smartSplit(e.eval(raw))
	if len(args) < 2 || e.ZCtx == nil {
		return
	}
	group := parseI64Default(args[0], 0)
	name := args[1]
	if group == 0 {
		return
	}
	res := e.ZCtx.GetGroupMemberList(group)
	arr := res.Array()
	list := make([]any, 0, len(arr))
	for _, item := range arr {
		qq := item.Get("user_id").String()
		list = append(list, map[string]any{
			"Uin":      qq,
			"QQ":       qq,
			"Nickname": item.Get("nickname").String(),
			"Card":     item.Get("card").String(),
			"Role":     item.Get("role").String(),
		})
	}
	e.Vars[name] = jsonMarshal(list)
}

func (e *Exec) cmdBaiduShare(raw string) {
	args := smartSplit(e.eval(raw))
	if len(args) < 5 {
		return
	}
	group := parseI64Default(args[0], 0)
	title := args[1]
	desc := args[2]
	pic := args[3]
	link := args[4]
	obj := map[string]any{
		"app":  "com.tencent.structmsg",
		"desc": "新闻",
		"view": "news",
		"meta": map[string]any{
			"news": map[string]any{
				"title":    title,
				"desc":     desc,
				"preview":  pic,
				"jumpUrl":  link,
				"tag":      "百度分享",
				"layout":   "1",
				"tagIcon":  "",
				"source":   "百度",
				"musicUrl": "",
			},
		},
	}
	e.sendGroup(group, messageJSON(jsonMarshal(obj)))
}

func isValueFunc(name string) bool {
	switch name {
	case "替换", "计算", "随机数", "时间", "MD5", "小写", "大写",
		"取括号", "取中间", "取变量", "读", "Profile", "群聊成员昵称", "图链",
		"字符长度", "文件大小", "文件行数", "prop", "键列表", "排行榜",
		"消息数量", "获取消息", "存在", "JSON", "管理员", "主人", "GTK", "pskey", "SEC会话":
		return true
	}
	return false
}
