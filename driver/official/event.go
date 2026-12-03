package official

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	log "github.com/sirupsen/logrus"
	"github.com/tidwall/gjson"

	zero "github.com/wdvxdr1123/ZeroBot"
)

// 官方消息中的 @ 占位符：<@!openid> 或 <@openid>
var mentionPattern = regexp.MustCompile(`<@!?([^>\s]+)>`)

// errIgnoreMessage 表示该事件不需要交给插件处理（例如机器人自己发的消息）。
var errIgnoreMessage = errors.New("忽略该消息")

// qqUser 对应官方文档中的 User 对象，同时用于 author 与 mentions。
type qqUser struct {
	ID               string `json:"id"`
	Username         string `json:"username"`
	Bot              bool   `json:"bot"`
	MemberOpenID     string `json:"member_openid"`
	UserOpenID       string `json:"user_openid"`
	UnionOpenID      string `json:"union_openid"`
	UnionUserAccount string `json:"union_user_account"`
	MemberRole       string `json:"member_role"`
}

type qqAttachment struct {
	ContentType string `json:"content_type"`
	Filename    string `json:"filename"`
	URL         string `json:"url"`
	Size        int64  `json:"size"`
}

type qqGroupMessage struct {
	ID          string         `json:"id"`
	Content     string         `json:"content"`
	GroupOpenID string         `json:"group_openid"`
	Author      qqUser         `json:"author"`
	Timestamp   string         `json:"timestamp"`
	Attachments []qqAttachment `json:"attachments"`
	Mentions    []qqUser       `json:"mentions"` // 消息中 @ 的用户列表
}

type qqC2CMessage struct {
	ID          string         `json:"id"`
	Content     string         `json:"content"`
	Author      qqUser         `json:"author"`
	Timestamp   string         `json:"timestamp"`
	Attachments []qqAttachment `json:"attachments"`
}

// convertGroupMessage 把群消息转换为 OneBot 11 群消息事件。
//
// forceAt 用于 GROUP_AT_MESSAGE_CREATE（平台只推送 @机器人 的消息），
// 这类事件必须补 at 段；GROUP_MESSAGE_CREATE（群内全量消息）则根据
// mentions/内容判断是否 @ 了机器人，或由 official.all_messages_to_me 强制标记。
func (d *Driver) convertGroupMessage(data gjson.Result, forceAt bool) ([]byte, error) {
	if !data.Exists() {
		return nil, errors.New("群消息事件缺少 d 字段")
	}
	var m qqGroupMessage
	if err := json.Unmarshal([]byte(data.Raw), &m); err != nil {
		return nil, err
	}
	if m.GroupOpenID == "" {
		return nil, errors.New("群消息缺少 group_openid")
	}
	userOpenID := firstNonEmpty(m.Author.MemberOpenID, m.Author.UserOpenID, m.Author.ID)
	if userOpenID == "" {
		return nil, errors.New("群消息缺少 author.member_openid")
	}
	// 全量模式下可能收到机器人自己/其他机器人的消息，直接忽略，避免自我循环。
	if _, selfOpenID := d.mapper.self(); m.Author.Bot ||
		(selfOpenID != "" && userOpenID == selfOpenID) {
		return nil, errIgnoreMessage
	}
	gid, groupMapped := d.mapper.group(m.GroupOpenID)
	uid, userMapped := d.mapper.user(userOpenID)
	d.mapper.addMember(m.GroupOpenID, uid)
	selfID := d.SelfID()
	at := parseTimestamp(m.Timestamp)
	mid := syntheticMessageID(m.ID, m.GroupOpenID, userOpenID, m.Timestamp, m.Content)

	d.rememberInbound(mid, msgRef{
		ID:      m.ID,
		Target:  m.GroupOpenID,
		Content: m.Content,
		GroupID: gid,
		UserID:  uid,
		At:      time.Now(),
	})

	if !groupMapped || !userMapped {
		if !d.conf.DisableOpenIDLog {
			log.Infof("[official] 未绑定 openid: group_openid=%s, member_openid=%s -> group_id=%d, user_id=%d; 可在 config.json 的 official.group_map/user_map 中填写真实号码后重启",
				m.GroupOpenID, userOpenID, gid, uid)
		}
	} else {
		log.Debugf("[official] 群消息 group_id=%d user_id=%d: %s", gid, uid, m.Content)
	}

	// GROUP_AT_MESSAGE_CREATE 一定是 @机器人；GROUP_MESSAGE_CREATE 需要看
	// mentions 或内容里的 <@openid>。只有确认 @ 了机器人才补 at 段，
	// 否则 ZeroBot 的 IsToMe/OnlyToMe 会把群里的普通聊天也当成指令。
	toMe := forceAt || d.conf.AllMessagesToMe || d.mentionedBot(&m)
	segments := make([]map[string]any, 0, 5+len(m.Attachments))
	hasAtSelf := d.contentMentionsSelf(m.Content)
	// 以机器人昵称开头的消息交给 ZeroBot 自己处理：它会剥离昵称并设置 IsToMe。
	// 如果这里再补 at 段，processAt 会提前返回，昵称不会被剥离，
	// 导致只发「亚托莉」时 chat 插件的 OnFullMatch("") 无法触发。
	nicknameWake := d.startsWithNickname(m.Content)
	if toMe && !hasAtSelf && !nicknameWake {
		segments = append(segments, segment("at", map[string]string{"qq": strconv.FormatInt(selfID, 10)}))
	}
	segments = append(segments, d.textSegments(m.Content)...)
	segments = append(segments, attachmentSegments(m.Attachments)...)

	event := map[string]any{
		"time":         at,
		"self_id":      selfID,
		"post_type":    "message",
		"message_type": "group",
		"sub_type":     "normal",
		"message_id":   mid,
		"group_id":     gid,
		"user_id":      uid,
		"raw_message":  m.Content,
		"message":      segments,
		"sender": map[string]any{
			"user_id":  uid,
			"nickname": d.mapper.userName(uid),
			"card":     "",
			"sex":      "unknown",
			"age":      0,
			"role":     groupRole(m.Author.MemberRole),
		},
	}
	return json.Marshal(event)
}

// convertC2CMessage 把 C2C_MESSAGE_CREATE 转换为 OneBot 11 私聊消息事件。
func (d *Driver) convertC2CMessage(data gjson.Result) ([]byte, error) {
	if !data.Exists() {
		return nil, errors.New("私聊事件缺少 d 字段")
	}
	var m qqC2CMessage
	if err := json.Unmarshal([]byte(data.Raw), &m); err != nil {
		return nil, err
	}
	userOpenID := firstNonEmpty(m.Author.UserOpenID, m.Author.ID, m.Author.MemberOpenID)
	if userOpenID == "" {
		return nil, errors.New("私聊消息缺少 author.user_openid")
	}
	uid, userMapped := d.mapper.user(userOpenID)
	selfID := d.SelfID()
	at := parseTimestamp(m.Timestamp)
	mid := syntheticMessageID(m.ID, "", userOpenID, m.Timestamp, m.Content)

	d.rememberInbound(mid, msgRef{
		ID:      m.ID,
		Target:  userOpenID,
		Private: true,
		Content: m.Content,
		UserID:  uid,
		At:      time.Now(),
	})

	if !userMapped && !d.conf.DisableOpenIDLog {
		log.Infof("[official] 未绑定 openid: user_openid=%s -> user_id=%d; 可在 config.json 的 official.user_map 中填写真实 QQ 后重启",
			userOpenID, uid)
	}

	segments := make([]map[string]any, 0, 4+len(m.Attachments))
	segments = append(segments, d.textSegments(m.Content)...)
	segments = append(segments, attachmentSegments(m.Attachments)...)

	event := map[string]any{
		"time":         at,
		"self_id":      selfID,
		"post_type":    "message",
		"message_type": "private",
		"sub_type":     "friend",
		"message_id":   mid,
		"user_id":      uid,
		"raw_message":  m.Content,
		"message":      segments,
		"sender": map[string]any{
			"user_id":  uid,
			"nickname": d.mapper.userName(uid),
			"sex":      "unknown",
			"age":      0,
		},
	}
	return json.Marshal(event)
}

func segment(typ string, data map[string]string) map[string]any {
	return map[string]any{"type": typ, "data": data}
}

// textSegments 把官方纯文本内容转换为 text/at 段。
func (d *Driver) textSegments(content string) []map[string]any {
	// 官方快捷发送会在命令后自动追加空格（如「/抽塔罗牌 」），
	// 这里统一去掉文本段首尾空白，避免同一命令带空格后无法匹配。
	content = strings.TrimSpace(content)
	if content == "" {
		return nil
	}
	segs := make([]map[string]any, 0, 3)
	last := 0
	for _, loc := range mentionPattern.FindAllStringSubmatchIndex(content, -1) {
		if loc[0] > last {
			segs = append(segs, segment("text", map[string]string{"text": content[last:loc[0]]}))
		}
		target := content[loc[2]:loc[3]]
		if strings.EqualFold(target, "all") {
			segs = append(segs, segment("at", map[string]string{"qq": "all"}))
		} else if d.isSelfOpenID(target) {
			// 机器人自身的 openid 必须映射为 self_id，
			// 否则配置了 official.self_id 时会得到合成 ID，IsToMe 失效。
			segs = append(segs, segment("at", map[string]string{"qq": strconv.FormatInt(d.SelfID(), 10)}))
		} else {
			uid, _ := d.mapper.user(target)
			segs = append(segs, segment("at", map[string]string{"qq": strconv.FormatInt(uid, 10)}))
		}
		last = loc[1]
	}
	if last < len(content) {
		segs = append(segs, segment("text", map[string]string{"text": content[last:]}))
	}
	return segs
}

// isSelfOpenID 判断 openid 是否为机器人自身。
func (d *Driver) isSelfOpenID(openid string) bool {
	_, selfOpenID := d.mapper.self()
	return selfOpenID != "" && openid == selfOpenID
}

// mentionedBot 判断群消息是否 @ 了机器人。
//
// 官方文档中 mentions 是 User 数组，GROUP_AT_MESSAGE_CREATE 明确不含机器人自身；
// GROUP_MESSAGE_CREATE 是否把机器人放进 mentions 并无保证，因此同时检查
// 内容中的 <@openid>（全量模式的 content 不会去掉 @机器人 前缀）。
func (d *Driver) mentionedBot(m *qqGroupMessage) bool {
	_, selfOpenID := d.mapper.self()
	if selfOpenID != "" {
		for _, mention := range m.Mentions {
			if mention.ID == selfOpenID ||
				mention.MemberOpenID == selfOpenID ||
				mention.UserOpenID == selfOpenID {
				return true
			}
		}
	}
	return d.contentMentionsSelf(m.Content)
}

// startsWithNickname 判断内容是否以机器人昵称开头（模拟 ZeroBot 的昵称唤醒规则）。
func (d *Driver) startsWithNickname(content string) bool {
	text := strings.TrimLeft(content, " ")
	for _, nickname := range zero.BotConfig.NickName {
		if nickname != "" && strings.HasPrefix(text, nickname) {
			return true
		}
	}
	return false
}

// contentMentionsSelf 检查原始内容中是否直接 @ 了机器人（<@!openid> / <@openid>）。
func (d *Driver) contentMentionsSelf(content string) bool {
	_, selfOpenID := d.mapper.self()
	if selfOpenID == "" {
		return false
	}
	return strings.Contains(content, "<@!"+selfOpenID+">") ||
		strings.Contains(content, "<@"+selfOpenID+">")
}

// attachmentSegments 把附件转换为 image/record/video/file 段。
func attachmentSegments(atts []qqAttachment) []map[string]any {
	segs := make([]map[string]any, 0, len(atts))
	for _, att := range atts {
		if att.URL == "" {
			continue
		}
		switch {
		case strings.HasPrefix(att.ContentType, "image"):
			segs = append(segs, segment("image", map[string]string{"file": att.URL, "url": att.URL}))
		case strings.HasPrefix(att.ContentType, "video"):
			segs = append(segs, segment("video", map[string]string{"file": att.URL, "url": att.URL}))
		case strings.HasPrefix(att.ContentType, "voice"), strings.HasPrefix(att.ContentType, "audio"),
			strings.Contains(att.ContentType, "silk"):
			segs = append(segs, segment("record", map[string]string{"file": att.URL, "url": att.URL}))
		default:
			name := att.Filename
			if name == "" {
				name = "文件"
			}
			segs = append(segs, segment("file", map[string]string{"file": att.URL, "url": att.URL, "name": name}))
		}
	}
	return segs
}

// rememberInbound 记录收到的消息，供被动回复与撤回使用。
func (d *Driver) rememberInbound(mid int64, ref msgRef) {
	d.msgMu.Lock()
	defer d.msgMu.Unlock()
	d.msgRefs[mid] = ref
	if ref.ID != "" {
		d.lastInbound[ref.Target] = lastMessage{ID: ref.ID, At: ref.At}
	}
	d.pruneLocked()
}

// rememberOutbound 记录机器人发出的消息，供撤回/get_msg 使用。
func (d *Driver) rememberOutbound(mid int64, ref msgRef) {
	d.msgMu.Lock()
	d.msgRefs[mid] = ref
	d.pruneLocked()
	d.msgMu.Unlock()
	if ref.GroupID != 0 {
		noteLastOutbound(ref.GroupID, mid, ref.At)
	}
}

func (d *Driver) msgRefByID(mid int64) (msgRef, bool) {
	d.msgMu.Lock()
	defer d.msgMu.Unlock()
	ref, ok := d.msgRefs[mid]
	return ref, ok
}

// passiveMessageID 返回可用于被动回复的消息 id（5 分钟内有效）。
func (d *Driver) passiveMessageID(target string) string {
	d.msgMu.Lock()
	defer d.msgMu.Unlock()
	last, ok := d.lastInbound[target]
	if !ok || last.ID == "" || time.Since(last.At) > 5*time.Minute {
		return ""
	}
	return last.ID
}

func (d *Driver) pruneLocked() {
	if len(d.msgRefs) <= 4096 {
		return
	}
	cut := time.Now().Add(-10 * time.Minute)
	for id, ref := range d.msgRefs {
		if ref.At.Before(cut) {
			delete(d.msgRefs, id)
		}
	}
	if len(d.msgRefs) > 8192 {
		// 极端情况直接清空，避免内存无限增长。
		d.msgRefs = make(map[int64]msgRef, 64)
		d.lastInbound = make(map[string]lastMessage, 16)
	}
}

func syntheticMessageID(rawID, groupOpenID, userOpenID, timestamp, content string) int64 {
	key := rawID
	if key == "" {
		key = fmt.Sprintf("%s|%s|%s|%s", groupOpenID, userOpenID, timestamp, content)
	}
	return SyntheticID(key)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// groupRole 把官方 author.member_role 转为 OneBot 的 sender.role。
// 官方值：member=普通成员, admin=管理员, owner=群主。
func groupRole(role string) string {
	switch role {
	case "owner", "admin":
		return role
	default:
		return "member"
	}
}

func parseTimestamp(s string) int64 {
	if s == "" {
		return time.Now().Unix()
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.Unix()
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.Unix()
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		if n > 1_000_000_000_000 { // 毫秒
			return n / 1000
		}
		return n
	}
	return time.Now().Unix()
}
