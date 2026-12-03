package lexicon

import (
	"encoding/json"
	"fmt"
	"log"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/wdvxdr1123/ZeroBot/message"
)

func imageSegment(raw string) message.Segment {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return message.Text("")
	}
	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") ||
		strings.HasPrefix(raw, "base64://") || strings.HasPrefix(raw, "file://") {
		return message.Image(raw)
	}
	p := resolveLocalFile(raw)
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = p
	}
	return message.Image("file:///" + strings.TrimPrefix(strings.ReplaceAll(abs, "\\", "/"), "/"))
}

func fileOrURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") ||
		strings.HasPrefix(raw, "base64://") || strings.HasPrefix(raw, "file://") {
		return raw
	}
	raw = resolveLocalFile(raw)
	abs, err := filepath.Abs(raw)
	if err != nil {
		return raw
	}
	return "file:///" + strings.TrimPrefix(strings.ReplaceAll(abs, "\\", "/"), "/")
}

func (e *Exec) sendOut() {
	if e.ZCtx == nil || e.ZCtx.Event == nil || len(e.Out) == 0 {
		return
	}
	ev := e.ZCtx.Event
	if ev.GroupID == 0 && ev.UserID == 0 {
		return
	}
	for _, part := range splitMessage(e.Out, cfg.MaxOutputRune) {
		e.ZCtx.Send(part)
		recordSent(e.botUin(), 1)
	}
}

func splitMessage(msg message.Message, max int) []message.Message {
	total := 0
	for _, seg := range msg {
		if seg.Type == "text" {
			total += len([]rune(seg.Data["text"]))
		} else {
			total += 1
		}
	}
	if total <= max || max <= 0 {
		return []message.Message{msg}
	}
	var out []message.Message
	cur := message.Message{}
	curLen := 0
	for _, seg := range msg {
		if seg.Type != "text" {
			cur = append(cur, seg)
			continue
		}
		runes := []rune(seg.Data["text"])
		for len(runes) > 0 {
			if curLen >= max {
				out = append(out, cur)
				cur = message.Message{}
				curLen = 0
			}
			space := max - curLen
			if space > len(runes) {
				space = len(runes)
			}
			cur = append(cur, message.Text(string(runes[:space])))
			curLen += space
			runes = runes[space:]
		}
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out
}

func (e *Exec) sendText(text string) {
	if e.ZCtx == nil || e.ZCtx.Event == nil {
		return
	}
	if e.ZCtx.Event.GroupID == 0 && e.ZCtx.Event.UserID == 0 {
		return
	}
	e.ZCtx.Send(message.Text(text))
	recordSent(e.botUin(), 1)
}

func (e *Exec) sendGroup(group int64, msg message.Message) message.ID {
	if e.ZCtx == nil || group == 0 {
		return message.ID{}
	}
	id := e.ZCtx.SendGroupMessage(group, msg)
	recordSent(e.botUin(), 1)
	return message.NewMessageIDFromInteger(id)
}

func (e *Exec) sendPrivate(user int64, msg message.Message) message.ID {
	if e.ZCtx == nil || user == 0 {
		return message.ID{}
	}
	id := e.ZCtx.SendPrivateMessage(user, msg)
	recordSent(e.botUin(), 1)
	return message.NewMessageIDFromInteger(id)
}

type msgBuilder struct {
	Group   bool
	GroupID int64
	AtUin   int64
	AtName  string
	Text    string
	Img     string
	Reply   bool
	Dat     string
}

func (e *Exec) builder(name string) *msgBuilder {
	if b, ok := e.builders[name]; ok {
		return b
	}
	b := &msgBuilder{}
	e.builders[name] = b
	return b
}

func (e *Exec) runBuilder(b *msgBuilder) message.ID {
	var segs message.Message
	if b.Reply && e.ZCtx != nil && e.ZCtx.Event != nil && e.ZCtx.Event.MessageID != nil {
		segs = append(segs, message.Reply(e.ZCtx.Event.MessageID))
	}
	if b.AtUin != 0 {
		segs = append(segs, message.At(b.AtUin))
		if b.AtName != "" {
			segs = append(segs, message.Text(" "))
		}
	}
	if b.Text != "" {
		segs = append(segs, message.Text(unescapeText(b.Text)))
	}
	if b.Img != "" {
		segs = append(segs, imageSegment(b.Img))
	}
	if len(segs) == 0 {
		return message.ID{}
	}
	if b.Group {
		gid := b.GroupID
		if gid == 0 && e.ZCtx != nil && e.ZCtx.Event != nil {
			gid = e.ZCtx.Event.GroupID
		}
		return e.sendGroup(gid, segs)
	}
	if e.ZCtx == nil {
		return message.ID{}
	}
	id := e.ZCtx.Send(segs)
	recordSent(e.botUin(), 1)
	return id
}

func (e *Exec) sendOfficial(dat string) message.ID {
	var payload map[string]any
	if err := json.Unmarshal([]byte(dat), &payload); err != nil {
		if e.ZCtx != nil {
			id := e.ZCtx.Send(message.Text(unescapeText(dat)))
			recordSent(e.botUin(), 1)
			return id
		}
		return message.ID{}
	}
	var segs message.Message
	if mt, ok := payload["msg_type"].(float64); ok && int(mt) == 2 {
		if label, ok := payload["label"].(string); ok && label != "" {
			segs = append(segs, message.Text(label))
		}
	}
	if content, ok := payload["content"].(string); ok && content != "" {
		segs = append(segs, message.Text(content))
	}
	if md, ok := payload["markdown"].(map[string]any); ok {
		if content, ok := md["content"].(string); ok && content != "" {
			segs = append(segs, message.Text(unescapeText(content)))
		}
	}
	if ark, ok := payload["ark"].(map[string]any); ok {
		segs = append(segs, arkSegments(ark)...)
	}
	if len(segs) == 0 {
		// 兜底：把能读到的文本原样发出
		if s, ok := payload["content"].(string); ok && s != "" {
			segs = append(segs, message.Text(s))
		}
	}
	if len(segs) == 0 {
		return message.ID{}
	}
	if e.ZCtx == nil {
		return message.ID{}
	}
	id := e.ZCtx.Send(segs)
	recordSent(e.botUin(), 1)
	return id
}

func arkSegments(ark map[string]any) message.Message {
	var segs message.Message
	tpl, _ := ark["template_id"].(float64)
	kvs, _ := ark["kv"].([]any)
	kv := map[string]any{}
	for _, item := range kvs {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		k, _ := m["key"].(string)
		if k != "" {
			kv[k] = m["value"]
		}
	}
	get := func(k string) string {
		if v, ok := kv[k]; ok {
			return jsonToStr(v)
		}
		return ""
	}
	cover := get("#METACOVER#")
	title := get("#METATITLE#")
	subtitle := get("#METASUBTITLE#")
	prompt := get("#PROMPT#")
	switch int(tpl) {
	case 37:
		if cover != "" {
			segs = append(segs, imageSegment(cover))
		}
		var text []string
		if title != "" {
			text = append(text, title)
		}
		if subtitle != "" {
			text = append(text, subtitle)
		}
		if prompt != "" {
			text = append(text, prompt)
		}
		if len(text) > 0 {
			segs = append(segs, message.Text(strings.Join(text, "\n")))
		}
	case 23:
		var lines []string
		if d := get("#DESC#"); d != "" {
			lines = append(lines, d)
		}
		if list, ok := kv["#LIST#"].(map[string]any); ok {
			if objs, ok2 := list["obj"].([]any); ok2 {
				for _, obj := range objs {
					om, _ := obj.(map[string]any)
					objKVs, _ := om["obj_kv"].([]any)
					for _, p := range objKVs {
						pm, _ := p.(map[string]any)
						if d, ok3 := pm["value"].(string); ok3 && d != "" {
							lines = append(lines, d)
						}
					}
				}
			}
		}
		if len(lines) > 0 {
			segs = append(segs, message.Text(unescapeText(strings.Join(lines, "\n"))))
		}
	case 24:
		if img := get("#IMG#"); img != "" {
			segs = append(segs, imageSegment(img))
		}
		var text []string
		for _, k := range []string{"#TITLE#", "#METADESC#", "#SUBTITLE#", "#LINK#"} {
			if v := get(k); v != "" {
				text = append(text, v)
			}
		}
		if len(text) > 0 {
			segs = append(segs, message.Text(strings.Join(text, "\n")))
		}
	default:
		if cover != "" {
			segs = append(segs, imageSegment(cover))
		}
		if d := get("#DESC#"); d != "" {
			segs = append(segs, message.Text(unescapeText(d)))
		}
		if title != "" || prompt != "" {
			segs = append(segs, message.Text(strings.TrimSpace(title+"\n"+prompt)))
		}
	}
	return segs
}

func parseI64Default(s string, def int64) int64 {
	v, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return def
	}
	return v
}

func (e *Exec) logf(level, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	switch strings.ToLower(level) {
	case "red":
		log.Printf("[lexicon][ERROR] %s", msg)
	case "green":
		log.Printf("[lexicon][OK] %s", msg)
	case "blue":
		log.Printf("[lexicon][INFO] %s", msg)
	default:
		log.Printf("[lexicon] %s", msg)
	}
}
