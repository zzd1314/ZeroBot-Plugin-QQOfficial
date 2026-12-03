package official

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	log "github.com/sirupsen/logrus"
	"github.com/tidwall/gjson"
)

// joinReviewButtonPrefix 是进群审核卡片按钮 data 的前缀，用于区分普通互动事件。
const joinReviewButtonPrefix = "joinreview:"

// currentAppID 记录最近创建的官方驱动 AppID，供 AvatarURL 拼接头像地址。
var currentAppID atomic.Value

// AvatarURL 返回 QQ 官方用户/群成员头像地址（100×100）。
// 官方只下发 openid，头像由 qlogo 按 appid + openid 生成；
// AppID 未初始化或 openid 为空时返回空串，调用方可降级为不显示头像。
func AvatarURL(openID string) string {
	openID = strings.TrimSpace(openID)
	if openID == "" {
		return ""
	}
	appID, _ := currentAppID.Load().(string)
	if strings.TrimSpace(appID) == "" {
		return ""
	}
	return "https://q.qlogo.cn/qqapp/" + url.PathEscape(appID) + "/" + url.PathEscape(openID) + "/100"
}

// JoinReviewVoteEvent 是投票模式下一次审批按钮点击。
type JoinReviewVoteEvent struct {
	GroupOpenID    string // 群 openid
	GroupID        int64  // 映射后的真实群号（未绑定时为 0）
	MemberOpenID   string // 申请人 openid
	RequestID      string // 入群申请 id
	Op             string // approve / decline
	OperatorOpenID string // 点击按钮的群成员 openid
	Mode           string // 按钮所属模式：admin / vote
}

// JoinReviewVoteResult 是插件对一次投票点击的处理结果。
type JoinReviewVoteResult struct {
	Handled bool   // false 时驱动按默认管理员审批逻辑处理
	Reply   string // 被动回复到群里的文本（可空）
	Final   string // "" 继续投票；approve/decline 表示达到阈值，由驱动执行审批
}

var joinReviewVoteHandler func(JoinReviewVoteEvent) JoinReviewVoteResult

// SetJoinReviewVoteHandler 注册投票处理器。handler 返回 Handled=false 时，
// 驱动按默认逻辑直接审批（管理员点击按钮的场景）。
func SetJoinReviewVoteHandler(h func(JoinReviewVoteEvent) JoinReviewVoteResult) {
	joinReviewVoteHandler = h
}

// joinReviewButtonData 是按钮 data 中携带的审批信息。
type joinReviewButtonData struct {
	Op           string `json:"op"`             // approve / decline
	MemberOpenID string `json:"member"`         // 申请人 openid
	JoinRequest  string `json:"request"`        // 入群申请 id，审批接口需回传
	Mode         string `json:"mode,omitempty"` // admin / vote，决定点击后的处理方式
}

// convertGroupJoinRequest 把 GROUP_JOIN_REQUEST 转换为 OneBot 11 的加群请求事件。
// flag 为 "member_openid|join_request_id"，comment 为验证消息/问答内容。
func (d *Driver) convertGroupJoinRequest(data gjson.Result) ([]byte, error) {
	groupOpenID := data.Get("group_openid").String()
	memberOpenID := data.Get("member_openid").String()
	requestID := data.Get("join_request_id").String()
	if groupOpenID == "" || memberOpenID == "" || requestID == "" {
		return nil, errors.New("入群申请事件缺少 group_openid/member_openid/join_request_id")
	}
	// 已自动审批通过的申请无需再人工审核。
	if data.Get("auto_approved").Exists() {
		return nil, errIgnoreMessage
	}
	gid, groupMapped := d.mapper.group(groupOpenID)
	uid, userMapped := d.mapper.user(memberOpenID)
	if !groupMapped || !userMapped {
		if !d.conf.DisableOpenIDLog {
			log.Infof("[official] 未绑定 openid: group_openid=%s, member_openid=%s -> group_id=%d, user_id=%d; 可在 config.json 的 official.group_map/user_map 中填写真实号码后重启",
				groupOpenID, memberOpenID, gid, uid)
		}
	}
	username := strings.TrimSpace(data.Get("username").String())
	if username == "" {
		username = d.mapper.userName(uid)
	}
	event := map[string]any{
		"time":         time.Now().Unix(),
		"self_id":      d.SelfID(),
		"post_type":    "request",
		"request_type": "group",
		"sub_type":     "add",
		"group_id":     gid,
		"user_id":      uid,
		"comment":      buildJoinRequestComment(data),
		"flag":         memberOpenID + "|" + requestID,
		"sender": map[string]any{
			"user_id":  uid,
			"nickname": username,
			"card":     "",
			"sex":      "unknown",
			"age":      0,
		},
	}
	return json.Marshal(event)
}

// buildJoinRequestComment 汇总申请来源、验证消息与风险提示，供插件展示。
func buildJoinRequestComment(data gjson.Result) string {
	var parts []string
	switch data.Get("apply_source").String() {
	case "invited":
		parts = append(parts, "申请方式：受邀入群")
	default:
		parts = append(parts, "申请方式：主动申请")
	}
	verify := data.Get("verify_info")
	switch verify.Get("method").String() {
	case "verify_message":
		if msg := strings.TrimSpace(verify.Get("verify_message").String()); msg != "" {
			parts = append(parts, "验证消息："+msg)
		}
	case "admin_review_qa":
		for _, qa := range verify.Get("review_qa_list").Array() {
			parts = append(parts,
				"问题："+qa.Get("question").String(),
				"答案："+qa.Get("answer").String())
		}
	}
	if tips := strings.TrimSpace(data.Get("risk_tips").String()); tips != "" {
		parts = append(parts, "风险提示："+tips)
	}
	return strings.Join(parts, "\n")
}

// isJoinReviewInteraction 判断互动事件是否来自进群审核卡片的按钮。
func isJoinReviewInteraction(data gjson.Result) bool {
	return data.Get("type").Int() == 11 &&
		data.Get("scene").String() == "group" &&
		strings.HasPrefix(data.Get("data.resolved.button_data").String(), joinReviewButtonPrefix)
}

// handleJoinReviewInteraction 处理「同意/拒绝」按钮点击：
// 先回应互动事件；投票模式下交给注册的处理器记账，达到阈值后再执行审批；
// 未注册处理器或非投票群时按管理员点击直接审批。
func (d *Driver) handleJoinReviewInteraction(data gjson.Result, envelopeID string) {
	d.ackInteraction(data)

	groupOpenID := data.Get("group_openid").String()
	interactionID := data.Get("id").String()
	raw := strings.TrimPrefix(data.Get("data.resolved.button_data").String(), joinReviewButtonPrefix)
	var btn joinReviewButtonData
	if err := json.Unmarshal([]byte(raw), &btn); err != nil {
		log.Warnf("[official] 解析进群审核按钮数据失败: %v", err)
		return
	}
	if groupOpenID == "" || btn.MemberOpenID == "" || (btn.Op != "approve" && btn.Op != "decline") {
		log.Warnf("[official] 进群审核按钮数据不完整: %+v", btn)
		return
	}
	operator := data.Get("group_member_openid").String()
	log.Infof("[official] 群 %s 的成员 %s 点击进群审核按钮 op=%s member=%s",
		groupOpenID, operator, btn.Op, btn.MemberOpenID)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// 投票模式：由插件计票并决定是否审批
	if joinReviewVoteHandler != nil {
		gid, _ := d.mapper.group(groupOpenID)
		res := joinReviewVoteHandler(JoinReviewVoteEvent{
			GroupOpenID:    groupOpenID,
			GroupID:        gid,
			MemberOpenID:   btn.MemberOpenID,
			RequestID:      btn.JoinRequest,
			Op:             btn.Op,
			OperatorOpenID: operator,
			Mode:           btn.Mode,
		})
		if res.Handled {
			if strings.TrimSpace(res.Reply) != "" {
				d.postEventText(ctx, groupOpenID, res.Reply, interactionID, envelopeID)
			}
			if res.Final == "approve" || res.Final == "decline" {
				if err := d.applyJoinRequest(ctx, groupOpenID, btn.MemberOpenID, btn.JoinRequest, res.Final); err != nil {
					d.postEventText(ctx, groupOpenID, "⚠️ 审批失败："+err.Error(), interactionID, envelopeID)
				}
			}
			return
		}
	}

	// 投票卡片的按钮对所有人开放，若所在群已切回管理员模式则不能直接审批，
	// 否则普通成员点击旧卡片即可放人入群。
	if btn.Mode == "vote" {
		d.postEventText(ctx, groupOpenID, "该入群申请为投票卡片，当前设置下无法直接审批，请让申请人重新申请", interactionID, envelopeID)
		return
	}

	if err := d.applyJoinRequest(ctx, groupOpenID, btn.MemberOpenID, btn.JoinRequest, btn.Op); err != nil {
		d.postEventText(ctx, groupOpenID, "⚠️ 审批失败："+err.Error(), interactionID, envelopeID)
		return
	}
	result := "✅ 已同意该入群申请"
	if btn.Op == "decline" {
		result = "❌ 已拒绝该入群申请"
	}
	d.postEventText(ctx, groupOpenID, result, interactionID, envelopeID)
}

// applyJoinRequest 调用官方审批接口，同意或拒绝一条入群申请。
func (d *Driver) applyJoinRequest(ctx context.Context, groupOpenID, memberOpenID, requestID, op string) error {
	body := map[string]any{
		"op":              op,
		"join_request_id": requestID,
	}
	if op == "decline" {
		body["reject_reason"] = "群管理员拒绝"
	}
	path := "/v2/groups/" + url.PathEscape(groupOpenID) +
		"/approval_join_request/" + url.PathEscape(memberOpenID)
	if _, _, err := d.apiRequest(ctx, http.MethodPost, path, body); err != nil {
		log.Warnf("[official] 审批入群申请失败: %v", err)
		return err
	}
	return nil
}

// postEventText 使用互动事件 id 被动回复一条文本消息（群聊）。
// postEventText 被动回复一条群文本消息。
//
// QQ 文档要求 event_id 取「事件最外层的 id」，但不同场景下互动事件体里的 id
// 与网关外层 id 并不总是一致。这里依次尝试传入的候选 event_id；若平台仍判定
// event_id 无效，则退化为不带 event_id 的主动消息，保证审批结果一定可见。
// 非 event_id 类错误（网络超时等）直接返回，避免重复发送。
func (d *Driver) postEventText(ctx context.Context, groupOpenID, text string, eventIDs ...string) {
	if groupOpenID == "" || strings.TrimSpace(text) == "" {
		return
	}
	path := "/v2/groups/" + url.PathEscape(groupOpenID) + "/messages"
	seen := make(map[string]bool, len(eventIDs))
	var lastErr error
	for _, eventID := range eventIDs {
		eventID = strings.TrimSpace(eventID)
		if eventID == "" || seen[eventID] {
			continue
		}
		seen[eventID] = true
		body := map[string]any{
			"msg_type": 0,
			"content":  text,
			"event_id": eventID,
		}
		if _, _, err := d.apiRequest(ctx, http.MethodPost, path, body); err == nil {
			d.sent.Add(1)
			return
		} else {
			lastErr = err
			if !strings.Contains(err.Error(), "event_id") {
				log.Warnf("[official] 发送进群审核结果失败: %v", err)
				return
			}
			log.Warnf("[official] event_id=%s 被动回复失败: %v", eventID, err)
		}
	}
	body := map[string]any{
		"msg_type": 0,
		"content":  text,
	}
	if _, _, err := d.apiRequest(ctx, http.MethodPost, path, body); err != nil {
		log.Warnf("[official] 发送进群审核结果失败: %v (event_id 错误: %v)", err, lastErr)
		return
	}
	d.sent.Add(1)
}

// JoinReviewButtonData 生成进群审核按钮的 data 字段（管理员审批模式），
// 供插件构造卡片时使用。
func JoinReviewButtonData(op, memberOpenID, joinRequestID string) string {
	return JoinReviewButtonDataForMode(op, memberOpenID, joinRequestID, "admin")
}

// JoinReviewButtonDataForMode 生成带模式标记的按钮 data。
// 驱动据此区分：投票按钮在非投票群中点击时不会被当作管理员审批直接放行。
func JoinReviewButtonDataForMode(op, memberOpenID, joinRequestID, mode string) string {
	raw, err := json.Marshal(joinReviewButtonData{
		Op:           op,
		MemberOpenID: memberOpenID,
		JoinRequest:  joinRequestID,
		Mode:         mode,
	})
	if err != nil {
		return ""
	}
	return joinReviewButtonPrefix + string(raw)
}
