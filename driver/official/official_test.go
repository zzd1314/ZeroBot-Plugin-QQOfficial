package official

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RomiChan/websocket"
	"github.com/tidwall/gjson"

	zero "github.com/wdvxdr1123/ZeroBot"
	"github.com/wdvxdr1123/ZeroBot/message"

	"github.com/FloatTech/ZeroBot-Plugin/driver/official/qmsg"
)

func TestConfigCheckAndSuperUsers(t *testing.T) {
	conf := &Config{AppID: "app", ClientSecret: "secret"}
	if err := conf.Check(); err != nil {
		t.Fatalf("Check() = %v", err)
	}
	if err := (&Config{}).Check(); err == nil {
		t.Fatal("空配置应当返回错误")
	}
	conf.SuperUserOpenIDs = []string{"openid-a", "openid-b"}
	conf.UserMap = map[string]int64{"openid-a": 123456}
	ids := conf.SuperUserIDs()
	if len(ids) != 2 {
		t.Fatalf("SuperUserIDs() = %v", ids)
	}
	if ids[0] != 123456 {
		t.Fatalf("已映射超管应返回真实 QQ, got %d", ids[0])
	}
	if ids[1] != SyntheticID("openid-b") {
		t.Fatalf("未映射超管应返回合成 ID, got %d", ids[1])
	}
}

func TestSyntheticID(t *testing.T) {
	a := SyntheticID("group-openid")
	b := SyntheticID("group-openid")
	c := SyntheticID("user-openid")
	if a != b {
		t.Fatal("同一 openid 的合成 ID 必须稳定")
	}
	if a == c {
		t.Fatal("不同 openid 不应得到相同合成 ID")
	}
	if a <= 0xffff_ffff || c <= 0xffff_ffff {
		t.Fatalf("合成 ID 必须大于 0xffffffff, got %d / %d", a, c)
	}
}

func TestConvertGroupMessage(t *testing.T) {
	d := New(&Config{
		AppID:        "app",
		ClientSecret: "secret",
		SelfID:       888,
		UserMap:      map[string]int64{"member-openid": 10001},
		GroupMap:     map[string]int64{"group-openid": 20002},
	})
	raw := `{
		"id": "official-msg-1",
		"content": "hello <@!other-openid>",
		"group_openid": "group-openid",
		"author": {"id": "member-openid", "member_openid": "member-openid"},
		"timestamp": "2026-10-28T12:00:00+08:00",
		"attachments": [{"content_type": "image/png", "url": "https://example.com/a.png", "filename": "a.png"}]
	}`
	b, err := d.convertGroupMessage(gjson.Parse(raw), true)
	if err != nil {
		t.Fatalf("convertGroupMessage: %v", err)
	}
	var evt struct {
		SelfID      int64  `json:"self_id"`
		GroupID     int64  `json:"group_id"`
		UserID      int64  `json:"user_id"`
		MessageID   int64  `json:"message_id"`
		MessageType string `json:"message_type"`
		Message     []struct {
			Type string            `json:"type"`
			Data map[string]string `json:"data"`
		} `json:"message"`
		Sender struct {
			Nickname string `json:"nickname"`
		} `json:"sender"`
	}
	if err := json.Unmarshal(b, &evt); err != nil {
		t.Fatalf("unmarshal event: %v", err)
	}
	if evt.SelfID != 888 || evt.GroupID != 20002 || evt.UserID != 10001 {
		t.Fatalf("unexpected ids: self=%d group=%d user=%d", evt.SelfID, evt.GroupID, evt.UserID)
	}
	if evt.MessageID <= 0 {
		t.Fatalf("message_id 必须为正数: %d", evt.MessageID)
	}
	if evt.MessageType != "group" {
		t.Fatalf("message_type = %q", evt.MessageType)
	}
	if len(evt.Message) < 4 {
		t.Fatalf("消息段不足: %+v", evt.Message)
	}
	if evt.Message[0].Type != "at" || evt.Message[0].Data["qq"] != "888" {
		t.Fatalf("首个消息段应为 at 机器人: %+v", evt.Message[0])
	}
	if evt.Message[1].Type != "text" || evt.Message[1].Data["text"] != "hello " {
		t.Fatalf("文本段错误: %+v", evt.Message[1])
	}
	if evt.Message[2].Type != "at" || evt.Message[2].Data["qq"] != formatID(SyntheticID("other-openid")) {
		t.Fatalf("提及转换错误: %+v", evt.Message[2])
	}
	if evt.Message[3].Type != "image" || evt.Message[3].Data["file"] != "https://example.com/a.png" {
		t.Fatalf("图片附件转换错误: %+v", evt.Message[3])
	}
}

func formatID(id int64) string {
	b, _ := json.Marshal(id)
	return string(b)
}

// atSelf 判断转换后的消息段中是否存在指向机器人自身的 at 段。
func atSelf(raw []byte, selfID int64) bool {
	for _, seg := range gjson.ParseBytes(raw).Get("message").Array() {
		if seg.Get("type").String() == "at" &&
			seg.Get("data.qq").String() == formatID(selfID) {
			return true
		}
	}
	return false
}

func TestConvertFullGroupMessage(t *testing.T) {
	newDriver := func(allToMe bool) *Driver {
		d := New(&Config{
			AppID:           "app",
			ClientSecret:    "secret",
			SelfID:          888,
			UserMap:         map[string]int64{"member-openid": 10001},
			GroupMap:        map[string]int64{"group-openid": 20002},
			AllMessagesToMe: allToMe,
		})
		// 模拟 READY：记录机器人 openid，用于识别 mentions 与 <@openid>。
		d.mapper.setSelf(888, "bot-openid")
		return d
	}
	build := func(content string, mentions []map[string]any) gjson.Result {
		b, _ := json.Marshal(map[string]any{
			"id":           "full-msg-1",
			"content":      content,
			"group_openid": "group-openid",
			"author":       map[string]string{"member_openid": "member-openid"},
			"timestamp":    "2026-10-28T12:00:00+08:00",
			"mentions":     mentions,
		})
		return gjson.ParseBytes(b)
	}
	// 官方文档中 mentions 是 User 数组，没有 is_you 字段。
	selfMention := []map[string]any{{"id": "bot-openid", "member_openid": "bot-openid", "bot": true}}
	otherMention := []map[string]any{{"id": "other-openid", "member_openid": "other-openid"}}

	tests := []struct {
		name     string
		content  string
		mentions []map[string]any
		allToMe  bool
		wantAt   bool
	}{
		{"mentions bot", "你好", selfMention, false, true},
		{"content mentions bot", "你好 <@bot-openid>", nil, false, true},
		{"content mentions bot with bang", "你好 <@!bot-openid>", nil, false, true},
		{"mentions other", "你好 <@other-openid>", otherMention, false, false},
		{"plain message", "你好", nil, false, false},
		{"all_messages_to_me", "你好", nil, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, err := newDriver(tt.allToMe).convertGroupMessage(build(tt.content, tt.mentions), false)
			if err != nil {
				t.Fatalf("convertGroupMessage: %v", err)
			}
			if got := atSelf(b, 888); got != tt.wantAt {
				t.Fatalf("atSelf = %v, want %v: %s", got, tt.wantAt, b)
			}
			if tt.name == "plain message" &&
				gjson.ParseBytes(b).Get("message.0.type").String() == "at" {
				t.Fatalf("普通群消息不应补 at 段: %s", b)
			}
		})
	}
}

func TestConvertNicknameWake(t *testing.T) {
	old := zero.BotConfig.NickName
	zero.BotConfig.NickName = []string{"亚托莉", "ATRI"}
	defer func() { zero.BotConfig.NickName = old }()

	d := New(&Config{
		AppID:           "app",
		ClientSecret:    "secret",
		SelfID:          888,
		GroupMap:        map[string]int64{"group-openid": 20002},
		AllMessagesToMe: true,
	})
	d.mapper.setSelf(888, "bot-openid")
	build := func(content string) gjson.Result {
		b, _ := json.Marshal(map[string]any{
			"id":           "nickname-msg-1",
			"content":      content,
			"group_openid": "group-openid",
			"author":       map[string]string{"member_openid": "member-openid"},
			"timestamp":    "2026-10-28T12:00:00+08:00",
		})
		return gjson.ParseBytes(b)
	}

	// 以昵称开头时不能补 at 段，否则 ZeroBot 不会剥离昵称。
	for _, content := range []string{"亚托莉", "亚托莉 /服务列表", "  ATRI"} {
		b, err := d.convertGroupMessage(build(content), false)
		if err != nil {
			t.Fatalf("convertGroupMessage(%q): %v", content, err)
		}
		if atSelf(b, 888) {
			t.Fatalf("昵称唤醒消息不应补 at 段: %s", b)
		}
		if gjson.ParseBytes(b).Get("message.0.type").String() != "text" {
			t.Fatalf("昵称唤醒消息首段应为 text: %s", b)
		}
	}

	// 不以昵称开头的全量消息仍补 at 段。
	b, err := d.convertGroupMessage(build("/服务列表"), false)
	if err != nil {
		t.Fatalf("convertGroupMessage: %v", err)
	}
	if !atSelf(b, 888) {
		t.Fatalf("普通全量消息应补 at 段: %s", b)
	}
}

func TestHandlePayloadFullGroupMessage(t *testing.T) {
	d := New(&Config{
		AppID:        "app",
		ClientSecret: "secret",
		SelfID:       888,
		UserMap:      map[string]int64{"member-openid": 10001},
		GroupMap:     map[string]int64{"group-openid": 20002},
	})
	d.mapper.setSelf(888, "bot-openid")

	payload, _ := json.Marshal(map[string]any{
		"op": 0, "s": 2, "t": "GROUP_MESSAGE_CREATE",
		"d": map[string]any{
			"id":           "full-msg-1",
			"content":      "你好",
			"group_openid": "group-openid",
			"author":       map[string]string{"member_openid": "member-openid", "member_role": "admin"},
			"timestamp":    "2026-10-28T12:00:00+08:00",
			"mentions":     []map[string]any{{"id": "bot-openid", "member_openid": "bot-openid"}},
		},
	})

	var got []byte
	d.handlePayload(payload, func(evt []byte, _ zero.APICaller) { got = evt })
	if got == nil {
		t.Fatal("GROUP_MESSAGE_CREATE 未被分发")
	}
	evt := gjson.ParseBytes(got)
	if evt.Get("group_id").Int() != 20002 || evt.Get("user_id").Int() != 10001 {
		t.Fatalf("事件 ID 映射错误: %s", got)
	}
	if evt.Get("message.0.type").String() != "at" || evt.Get("message.0.data.qq").String() != "888" {
		t.Fatalf("GROUP_MESSAGE_CREATE @机器人 应补 at 段: %s", got)
	}
	if evt.Get("sender.role").String() != "admin" {
		t.Fatalf("author.member_role 应映射为 sender.role=admin: %s", got)
	}
}

func TestHandlePayloadIgnoresBotMessage(t *testing.T) {
	d := New(&Config{
		AppID:        "app",
		ClientSecret: "secret",
		SelfID:       888,
		GroupMap:     map[string]int64{"group-openid": 20002},
	})
	d.mapper.setSelf(888, "bot-openid")

	tests := []struct {
		name   string
		author map[string]any
	}{
		{"other bot", map[string]any{"id": "other-bot-openid", "member_openid": "other-bot-openid", "bot": true}},
		{"self message", map[string]any{"id": "bot-openid", "member_openid": "bot-openid", "bot": false}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			payload, _ := json.Marshal(map[string]any{
				"op": 0, "s": 2, "t": "GROUP_MESSAGE_CREATE",
				"d": map[string]any{
					"id":           "bot-msg-1",
					"content":      "你好",
					"group_openid": "group-openid",
					"author":       tt.author,
					"timestamp":    "2026-10-28T12:00:00+08:00",
				},
			})
			called := false
			d.handlePayload(payload, func([]byte, zero.APICaller) { called = true })
			if called {
				t.Fatal("机器人自己/其他机器人的消息不应分发给插件")
			}
		})
	}
}

func TestTokenCacheOnIPWhitelist401(t *testing.T) {
	if isTokenAuthError("接口访问源IP不在白名单") {
		t.Fatal("IP 白名单 401 不应被当作 token 失效")
	}
	if !isTokenAuthError("token无效") || !isTokenAuthError("") {
		t.Fatal("token 鉴权错误应触发刷新")
	}

	var mu sync.Mutex
	var tokenCalls, gatewayCalls int
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		tokenCalls++
		mu.Unlock()
		_, _ = w.Write([]byte(`{"access_token":"cached-token","expires_in":7200}`))
	})
	mux.HandleFunc("/gateway", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		gatewayCalls++
		mu.Unlock()
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"message":"接口访问源IP不在白名单"}`))
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	d := New(&Config{
		AppID:        "app",
		ClientSecret: "secret",
		TokenURL:     server.URL + "/token",
		APIBase:      server.URL,
	})
	for i := 0; i < 2; i++ {
		if _, _, err := d.apiRequest(context.Background(), http.MethodGet, "/gateway", nil); err == nil {
			t.Fatal("网关 401 应返回错误")
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if tokenCalls != 1 {
		t.Fatalf("IP 白名单 401 不应刷新 token, token 请求次数 = %d", tokenCalls)
	}
	if gatewayCalls != 2 {
		t.Fatalf("401 不应自动重试, 网关请求次数 = %d", gatewayCalls)
	}
}

func TestOfficialDriverEndToEnd(t *testing.T) {
	type apiCall struct {
		Path string
		Body map[string]any
	}
	var (
		mu    sync.Mutex
		calls []apiCall
		wsURL string
	)
	mux := http.NewServeMux()
	mux.HandleFunc("/app/getAppAccessToken", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"access_token":"test-token","expires_in":7200}`))
	})
	mux.HandleFunc("/gateway", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"url":"` + wsURL + `"}`))
	})
	mux.HandleFunc("/v2/groups/group-openid/files", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		calls = append(calls, apiCall{Path: r.URL.Path, Body: body})
		mu.Unlock()
		_, _ = w.Write([]byte(`{"file_info":"file-info-1"}`))
	})
	mux.HandleFunc("/v2/groups/group-openid/messages", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		calls = append(calls, apiCall{Path: r.URL.Path, Body: body})
		mu.Unlock()
		if body["msg_type"] == float64(7) {
			_, _ = w.Write([]byte(`{"id":"media-reply-1"}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"reply-id-1"}`))
	})

	server := httptest.NewServer(mux)
	defer server.Close()
	wsURL = "ws" + strings.TrimPrefix(server.URL, "http") + "/ws"

	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		writeJSON := func(v any) {
			b, _ := json.Marshal(v)
			_ = conn.WriteMessage(websocket.TextMessage, b)
		}
		writeJSON(map[string]any{"op": 10, "d": map[string]any{"heartbeat_interval": 30000}})
		_, payload, err := conn.ReadMessage()
		if err != nil {
			return
		}
		identify := gjson.ParseBytes(payload)
		if identify.Get("op").Int() != 2 ||
			identify.Get("d.token").String() != "QQBot test-token" ||
			identify.Get("d.intents").Uint() != defaultIntents {
			return
		}
		writeJSON(map[string]any{
			"op": 0, "s": 1, "t": "READY",
			"d": map[string]any{"user": map[string]string{"id": "bot-openid", "username": "test-bot"}},
		})
		writeJSON(map[string]any{
			"op": 0, "s": 2, "t": "GROUP_AT_MESSAGE_CREATE",
			"d": map[string]any{
				"id":           "official-msg-1",
				"content":      "/ping",
				"group_openid": "group-openid",
				"author":       map[string]string{"member_openid": "member-openid"},
				"timestamp":    "2026-10-28T12:00:00+08:00",
			},
		})
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	})

	d := New(&Config{
		AppID:        "app",
		ClientSecret: "secret",
		SelfID:       888,
		UserMap:      map[string]int64{"member-openid": 10001},
		GroupMap:     map[string]int64{"group-openid": 20002},
		TokenURL:     server.URL + "/app/getAppAccessToken",
		APIBase:      server.URL,
		ReconnectMS:  20,
		PlainText:    true, // 该用例验证纯文本发送链路
	})
	d.Connect()
	if got := d.SelfID(); got != 888 {
		t.Fatalf("SelfID = %d", got)
	}

	events := make(chan []byte, 4)
	go d.Listen(func(payload []byte, _ zero.APICaller) {
		select {
		case events <- payload:
		default:
		}
	})
	defer d.Close()

	var event []byte
	select {
	case event = <-events:
	case <-time.After(3 * time.Second):
		t.Fatal("等待官方群消息事件超时")
	}
	evt := gjson.ParseBytes(event)
	if evt.Get("group_id").Int() != 20002 || evt.Get("user_id").Int() != 10001 {
		t.Fatalf("事件 ID 映射错误: %s", event)
	}
	if evt.Get("message.0.type").String() != "at" {
		t.Fatalf("群消息应补 at 段: %s", event)
	}

	// 文本发送：应带上被动回复 msg_id/msg_seq。
	rsp, err := d.CallAPI(context.Background(), zero.APIRequest{
		Action: "send_group_msg",
		Params: zero.Params{
			"group_id": int64(20002),
			"message":  message.Message{message.Text("hello")},
		},
	})
	if err != nil || rsp.RetCode != 0 {
		t.Fatalf("send_group_msg: err=%v retcode=%d msg=%s", err, rsp.RetCode, rsp.Message)
	}
	if rsp.Data.Get("message_id").Int() <= 0 {
		t.Fatalf("send_group_msg 未返回 message_id: %s", rsp.Data.Raw)
	}

	// 图片发送：应先上传文件，再以 msg_type=7 发送。
	rsp, err = d.CallAPI(context.Background(), zero.APIRequest{
		Action: "send_group_msg",
		Params: zero.Params{
			"group_id": int64(20002),
			"message":  message.Message{message.Image("https://example.com/a.png")},
		},
	})
	if err != nil || rsp.RetCode != 0 {
		t.Fatalf("send image: err=%v retcode=%d msg=%s", err, rsp.RetCode, rsp.Message)
	}

	mu.Lock()
	got := append([]apiCall(nil), calls...)
	mu.Unlock()
	if len(got) < 3 {
		t.Fatalf("API 调用次数不足: %+v", got)
	}
	if got[0].Body["content"] != "hello" || got[0].Body["msg_id"] != "official-msg-1" {
		t.Fatalf("文本消息体错误: %+v", got[0].Body)
	}
	if got[0].Body["msg_seq"] != float64(1) {
		t.Fatalf("msg_seq 错误: %+v", got[0].Body)
	}
	if got[1].Path != "/v2/groups/group-openid/files" || got[1].Body["url"] != "https://example.com/a.png" {
		t.Fatalf("媒体上传错误: %+v", got[1])
	}
	if got[2].Body["msg_type"] != float64(7) {
		t.Fatalf("媒体消息类型错误: %+v", got[2].Body)
	}
	media, _ := got[2].Body["media"].(map[string]any)
	if media["file_info"] != "file-info-1" {
		t.Fatalf("media.file_info 错误: %+v", got[2].Body)
	}

	login, err := d.CallAPI(context.Background(), zero.APIRequest{Action: "get_login_info"})
	if err != nil || login.RetCode != 0 || login.Data.Get("user_id").Int() != 888 {
		t.Fatalf("get_login_info 错误: err=%v rsp=%+v", err, login)
	}
}

func TestBuildOutboundMarkdownKeyboard(t *testing.T) {
	d := New(&Config{AppID: "app", ClientSecret: "secret"})
	out, err := d.buildOutbound(message.Message{
		message.Text("点歌结果："),
		qmsg.Markdown("## 晴天\n**歌手**：周杰伦"),
		qmsg.Keyboard(qmsg.Row(
			qmsg.Link("打开歌曲页面", "https://example.com/song"),
			qmsg.Command("再来一首", "点歌晴天"),
		)),
		qmsg.Keyboard(qmsg.Row(qmsg.Link("更多", "https://example.com/more"))),
	})
	if err != nil {
		t.Fatalf("buildOutbound: %v", err)
	}
	if !strings.HasPrefix(out.markdown, "点歌结果：") || !strings.Contains(out.markdown, "## 晴天") {
		t.Fatalf("文本与 markdown 应合并: %q", out.markdown)
	}
	if out.keyboard == nil {
		t.Fatal("keyboard 未解析")
	}
	content, _ := out.keyboard["content"].(map[string]any)
	rows, _ := content["rows"].([]map[string]any)
	if len(rows) != 2 {
		t.Fatalf("两个内联键盘应合并为 2 行, got %+v", rows)
	}
	buttons, _ := rows[0]["buttons"].([]any)
	if len(buttons) != 2 {
		t.Fatalf("第一行应有 2 个按钮: %+v", buttons)
	}
	link, _ := buttons[0].(map[string]any)
	if id, _ := link["id"].(string); id != "btn-0-0" {
		t.Fatalf("按钮 id 应自动补齐, got %q", id)
	}
	action, _ := link["action"].(map[string]any)
	if action["type"] != float64(0) || action["data"] != "https://example.com/song" {
		t.Fatalf("跳转按钮内容错误: %+v", action)
	}
	cmd, _ := buttons[1].(map[string]any)
	cmdAction, _ := cmd["action"].(map[string]any)
	if cmdAction["type"] != float64(2) || cmdAction["enter"] != true {
		t.Fatalf("指令按钮内容错误: %+v", cmdAction)
	}
}

func TestBuildOutboundAutoMarkdown(t *testing.T) {
	d := New(&Config{AppID: "app", ClientSecret: "secret"})
	out, err := d.buildOutbound(message.Message{message.Text("hello")})
	if err != nil {
		t.Fatalf("buildOutbound: %v", err)
	}
	if out.markdown != "hello" || out.text != "" || !out.autoMarkdown {
		t.Fatalf("纯文本应自动升级为 markdown: %+v", out)
	}

	plain := New(&Config{AppID: "app", ClientSecret: "secret", PlainText: true})
	out, _ = plain.buildOutbound(message.Message{message.Text("hello")})
	if out.markdown != "" || out.text != "hello" {
		t.Fatalf("plain_text 模式不应升级: %+v", out)
	}

	out, _ = d.buildOutbound(message.Message{message.Text(strings.Repeat("啊", maxMarkdownRunes+1))})
	if out.markdown != "" {
		t.Fatal("超长文本不应升级为 markdown")
	}

	out, _ = d.buildOutbound(message.Message{message.Text("hi"), message.Image("https://example.com/a.png")})
	if out.markdown != "" {
		t.Fatal("带附件的消息不应升级为 markdown")
	}
}

func TestBuildOutboundAutoButtons(t *testing.T) {
	d := New(&Config{AppID: "app", ClientSecret: "secret"})
	out, err := d.buildOutbound(message.Message{
		message.Text("查询计算机当前活跃度: [检查身体 | 自检 | 系统状态]"),
	})
	if err != nil {
		t.Fatalf("buildOutbound: %v", err)
	}
	if out.keyboard == nil {
		t.Fatal("[指令 | 指令] 应自动生成按钮")
	}
	content, _ := out.keyboard["content"].(map[string]any)
	rows, _ := content["rows"].([]map[string]any)
	if len(rows) != 1 {
		t.Fatalf("按钮应合并为 1 行, got %+v", rows)
	}
	buttons, _ := rows[0]["buttons"].([]any)
	if len(buttons) != 3 {
		t.Fatalf("按钮数 = %d, want 3", len(buttons))
	}

	out, _ = d.buildOutbound(message.Message{
		message.Text("没有找到插件: x，可先发送「服务列表」查看全部插件英文名"),
	})
	if out.keyboard == nil {
		t.Fatal("「指令」应自动生成按钮")
	}

	out, _ = d.buildOutbound(message.Message{message.Text("今天天气不错")})
	if out.keyboard != nil {
		t.Fatal("普通文本不应带按钮")
	}

	off := New(&Config{AppID: "app", ClientSecret: "secret", DisableAutoButtons: true})
	out, _ = off.buildOutbound(message.Message{message.Text("[自检 | 系统状态]")})
	if out.keyboard != nil {
		t.Fatal("disable_auto_buttons 应关闭自动按钮")
	}
}

func TestBuildOutboundKeyboardOnly(t *testing.T) {
	d := New(&Config{AppID: "app", ClientSecret: "secret"})
	out, err := d.buildOutbound(message.Message{
		message.Text("请选择操作"),
		qmsg.Keyboard(qmsg.Row(qmsg.Command("帮助", "帮助"))),
	})
	if err != nil {
		t.Fatalf("buildOutbound: %v", err)
	}
	// 官方只有 markdown 消息支持按钮，纯文本应升级为 markdown。
	if out.markdown != "请选择操作" {
		t.Fatalf("markdown = %q", out.markdown)
	}
	if out.keyboard == nil {
		t.Fatal("keyboard 未解析")
	}
}

func TestBuildOutboundTemplateKeyboard(t *testing.T) {
	d := New(&Config{AppID: "app", ClientSecret: "secret"})
	out, err := d.buildOutbound(message.Message{qmsg.Template("template-1")})
	if err != nil {
		t.Fatalf("buildOutbound: %v", err)
	}
	if out.keyboard["id"] != "template-1" {
		t.Fatalf("模板键盘错误: %+v", out.keyboard)
	}
	if out.markdown == "" {
		t.Fatal("只有键盘时也要有 markdown 占位内容")
	}
}

func TestParseKeyboardInvalid(t *testing.T) {
	if _, err := parseKeyboard(message.Segment{Type: "keyboard", Data: map[string]string{}}); err == nil {
		t.Fatal("空 keyboard 段应返回错误")
	}
	if _, err := parseKeyboard(message.Segment{Type: "keyboard", Data: map[string]string{"content": "not-json"}}); err == nil {
		t.Fatal("非法 JSON 应返回错误")
	}
	if _, err := parseKeyboard(message.Segment{Type: "keyboard", Data: map[string]string{"content": `{"rows":[]}`}}); err == nil {
		t.Fatal("空 rows 应返回错误")
	}
}

func TestBuildOutboundMusicMarkdown(t *testing.T) {
	d := New(&Config{AppID: "app", ClientSecret: "secret"})
	seg := message.CustomMusic(
		"https://www.kuwo.cn/play_detail/1",
		"https://cdn.example.com/a.mp3",
		"晴天",
	).Add("content", "周杰伦").Add("image", "https://cdn.example.com/cover.jpg")
	out, err := d.buildOutbound(message.Message{seg})
	if err != nil {
		t.Fatalf("buildOutbound: %v", err)
	}
	for _, want := range []string{"晴天", "周杰伦", "https://cdn.example.com/cover.jpg", "https://www.kuwo.cn/play_detail/1", "https://cdn.example.com/a.mp3"} {
		if !strings.Contains(out.markdown, want) {
			t.Fatalf("音乐 markdown 缺少 %q: %s", want, out.markdown)
		}
	}
	// 封面走 markdown 图片，手机端不渲染，但不应额外多发一条图片消息。
	if len(out.media) != 0 {
		t.Fatalf("音乐卡片不应额外发送图片消息: %+v", out.media)
	}
	if out.keyboard == nil {
		t.Fatal("音乐卡片应附带跳转按钮")
	}
	content, _ := out.keyboard["content"].(map[string]any)
	rows, _ := content["rows"].([]map[string]any)
	buttons, _ := rows[0]["buttons"].([]any)
	action, _ := buttons[0].(map[string]any)["action"].(map[string]any)
	// 没有 qqmusic 播放页时退回直链，点击会下载 mp3。
	if action["data"] != "https://cdn.example.com/a.mp3" {
		t.Fatalf("音乐按钮跳转地址错误: %+v", action)
	}
}

func TestBuildOutboundMusicPrefersQQMusic(t *testing.T) {
	d := New(&Config{AppID: "app", ClientSecret: "secret"})
	const playPage = "https://i.y.qq.com/v8/playsong.html?songmid=003abc"
	seg := message.CustomMusic(
		"https://www.kuwo.cn/play_detail/1",
		"https://cdn.example.com/a.mp3",
		"晴天",
	).Add("content", "周杰伦").
		Add("image", "https://cdn.example.com/cover.jpg").
		Add("qqmusic", playPage)
	out, err := d.buildOutbound(message.Message{seg})
	if err != nil {
		t.Fatalf("buildOutbound: %v", err)
	}
	if !strings.Contains(out.markdown, playPage) {
		t.Fatalf("音乐 markdown 缺少 QQ 音乐播放页: %s", out.markdown)
	}
	// 直链只作为显式下载入口，避免被当成「直接播放」。
	if !strings.Contains(out.markdown, "[下载 MP3](https://cdn.example.com/a.mp3)") {
		t.Fatalf("音乐 markdown 缺少下载入口: %s", out.markdown)
	}
	if strings.Contains(out.markdown, "[直接播放]") {
		t.Fatalf("有播放页时不应再出现直接播放直链: %s", out.markdown)
	}
	if out.keyboard == nil {
		t.Fatal("音乐卡片应附带跳转按钮")
	}
	content, _ := out.keyboard["content"].(map[string]any)
	rows, _ := content["rows"].([]map[string]any)
	buttons, _ := rows[0]["buttons"].([]any)
	if len(buttons) != 2 {
		t.Fatalf("应有播放与歌曲页面两个按钮: %+v", buttons)
	}
	first, _ := buttons[0].(map[string]any)["action"].(map[string]any)
	if first["data"] != playPage {
		t.Fatalf("播放按钮应指向 QQ 音乐播放页: %+v", first)
	}
	second, _ := buttons[1].(map[string]any)["action"].(map[string]any)
	if second["data"] != "https://www.kuwo.cn/play_detail/1" {
		t.Fatalf("歌曲页面按钮地址错误: %+v", second)
	}
}

func TestMarkdownToPlainText(t *testing.T) {
	got := markdownToPlainText("## 🎵 晴天\n**歌手**：周杰伦\n[打开](https://example.com/song)")
	if strings.Contains(got, "##") || strings.Contains(got, "**") || strings.Contains(got, "](http") {
		t.Fatalf("markdown 未降级为纯文本: %q", got)
	}
}

// newSendTestDriver 创建只依赖本地 httptest 的驱动，用 AppToken 跳过 token 获取。
// handler 直接拿到已解析的请求体，避免重复读取 r.Body。
func newSendTestDriver(t *testing.T, handler func(w http.ResponseWriter, body map[string]any)) (*Driver, *[]map[string]any, func()) {
	t.Helper()
	var bodies []map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("/v2/groups/group-openid/messages", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		bodies = append(bodies, body)
		handler(w, body)
	})
	server := httptest.NewServer(mux)
	d := New(&Config{
		AppID:    "app",
		AppToken: "test-token",
		APIBase:  server.URL,
		SelfID:   888,
		GroupMap: map[string]int64{"group-openid": 20002},
	})
	return d, &bodies, server.Close
}

func sendGroupChain(t *testing.T, d *Driver, chain message.Message) {
	t.Helper()
	rsp, err := d.CallAPI(context.Background(), zero.APIRequest{
		Action: "send_group_msg",
		Params: zero.Params{"group_id": int64(20002), "message": chain},
	})
	if err != nil || rsp.RetCode != 0 {
		t.Fatalf("send_group_msg: err=%v retcode=%d msg=%s", err, rsp.RetCode, rsp.Message)
	}
}

func TestSendMarkdownWithKeyboard(t *testing.T) {
	d, bodies, closeFn := newSendTestDriver(t, func(w http.ResponseWriter, _ map[string]any) {
		_, _ = w.Write([]byte(`{"id":"md-1"}`))
	})
	defer closeFn()

	sendGroupChain(t, d, message.Message{
		qmsg.Markdown("## 标题\n内容"),
		qmsg.Keyboard(qmsg.Row(qmsg.Link("打开", "https://example.com"))),
	})

	calls := *bodies
	if len(calls) != 1 {
		t.Fatalf("API 调用次数 = %d", len(calls))
	}
	body := calls[0]
	if body["msg_type"] != float64(2) {
		t.Fatalf("msg_type 应为 2: %+v", body)
	}
	md, _ := body["markdown"].(map[string]any)
	if !strings.Contains(md["content"].(string), "## 标题") {
		t.Fatalf("markdown.content 错误: %+v", body)
	}
	if _, ok := body["content"]; ok {
		t.Fatalf("markdown 消息不能带 content 字段: %+v", body)
	}
	kb, _ := body["keyboard"].(map[string]any)
	if kb == nil {
		t.Fatalf("缺少 keyboard 字段: %+v", body)
	}
}

func TestSendMarkdownFallbackToText(t *testing.T) {
	d, bodies, closeFn := newSendTestDriver(t, func(w http.ResponseWriter, body map[string]any) {
		if body["msg_type"] == float64(2) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"code":40034124,"message":"markdown 消息参数错误"}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"text-1"}`))
	})
	defer closeFn()

	sendGroupChain(t, d, message.Message{qmsg.Markdown("## 标题\n[打开](https://example.com/song)")})

	calls := *bodies
	if len(calls) != 2 {
		t.Fatalf("markdown 失败后应回退纯文本, 调用次数 = %d", len(calls))
	}
	if calls[1]["msg_type"] != float64(0) {
		t.Fatalf("回退消息 msg_type 应为 0: %+v", calls[1])
	}
	content, _ := calls[1]["content"].(string)
	if !strings.Contains(content, "标题") || strings.Contains(content, "##") {
		t.Fatalf("回退文本错误: %q", content)
	}
}

func TestSendMarkdownRetryWithoutKeyboard(t *testing.T) {
	d, bodies, closeFn := newSendTestDriver(t, func(w http.ResponseWriter, body map[string]any) {
		if _, ok := body["keyboard"]; ok {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"code":305007,"message":"键盘样式参数错误"}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"md-2"}`))
	})
	defer closeFn()

	sendGroupChain(t, d, message.Message{
		qmsg.Markdown("## 标题"),
		qmsg.Keyboard(qmsg.Row(qmsg.Link("打开", "https://example.com"))),
	})

	calls := *bodies
	if len(calls) != 2 {
		t.Fatalf("键盘失败后应去掉键盘重试, 调用次数 = %d", len(calls))
	}
	if _, ok := calls[1]["keyboard"]; ok {
		t.Fatalf("重试不应再带 keyboard: %+v", calls[1])
	}
	if calls[1]["msg_type"] != float64(2) {
		t.Fatalf("重试仍应发送 markdown: %+v", calls[1])
	}
}

func nodeSegment(name string, segs ...message.Segment) message.Segment {
	return message.Segment{
		Type: "node",
		Data: map[string]string{
			"name":    name,
			"content": message.Message(segs).String(),
		},
	}
}

func TestFlattenForwardMergesSameSender(t *testing.T) {
	nodes := message.Message{
		nodeSegment("用户F79E53", message.Text("[CG]测试作品")),
		nodeSegment("用户F79E53", message.Text("作品简介")),
	}
	for i := 0; i < 6; i++ {
		nodes = append(nodes, nodeSegment("用户F79E53",
			message.Image(fmt.Sprintf("https://example.com/%d.jpg", i))))
	}
	text, media, err := flattenForward(nodes)
	if err != nil {
		t.Fatalf("flattenForward: %v", err)
	}
	if len(media) != 6 {
		t.Fatalf("媒体数量 = %d, want 6", len(media))
	}
	if strings.Contains(text, "用户F79E53:") {
		t.Fatalf("同一发送者不应重复昵称: %q", text)
	}
	for _, want := range []string{"[CG]测试作品", "作品简介"} {
		if !strings.Contains(text, want) {
			t.Fatalf("文本缺少 %q: %q", want, text)
		}
	}
	if !allImages(media) {
		t.Fatalf("媒体应全部为图片: %+v", media)
	}
}

func TestFlattenForwardKeepsMultipleSenders(t *testing.T) {
	text, media, err := flattenForward(message.Message{
		nodeSegment("甲", message.Text("第一句")),
		nodeSegment("乙", message.Text("第二句")),
	})
	if err != nil {
		t.Fatalf("flattenForward: %v", err)
	}
	if len(media) != 0 {
		t.Fatalf("不应有媒体: %+v", media)
	}
	if !strings.Contains(text, "甲: 第一句") || !strings.Contains(text, "乙: 第二句") {
		t.Fatalf("多人转发应保留昵称: %q", text)
	}
}

func TestForwardCollage(t *testing.T) {
	const images = 5
	mux := http.NewServeMux()
	mux.HandleFunc("/img/", func(w http.ResponseWriter, r *http.Request) {
		img := image.NewRGBA(image.Rect(0, 0, 40, 30))
		for y := 0; y < 30; y++ {
			for x := 0; x < 40; x++ {
				img.Set(x, y, color.RGBA{R: uint8(x * 4), G: uint8(y * 4), B: 200, A: 255})
			}
		}
		w.Header().Set("Content-Type", "image/png")
		_ = png.Encode(w, img)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	oldAllowed := collageURLAllowed
	collageURLAllowed = func(string) bool { return true } // 测试服务器在 127.0.0.1
	defer func() { collageURLAllowed = oldAllowed }()

	media := make([]message.Segment, 0, images)
	for i := 0; i < images; i++ {
		media = append(media, message.Image(fmt.Sprintf("%s/img/%d.png", srv.URL, i)))
	}
	path, used, failed, err := buildForwardCollage(context.Background(), media)
	if err != nil {
		t.Fatalf("buildForwardCollage: %v", err)
	}
	defer os.Remove(path)
	if used != images || failed != 0 {
		t.Fatalf("used=%d failed=%d, want %d/0", used, failed, images)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open collage: %v", err)
	}
	defer f.Close()
	img, err := jpeg.Decode(f)
	if err != nil {
		t.Fatalf("decode collage: %v", err)
	}
	wantH := ((images + collageColumns - 1) / collageColumns) * collageCellH
	if img.Bounds().Dx() != collageColumns*collageCellW || img.Bounds().Dy() != wantH {
		t.Fatalf("拼图尺寸 = %dx%d, want %dx%d", img.Bounds().Dx(), img.Bounds().Dy(), collageColumns*collageCellW, wantH)
	}

	notice := collageNotice("标题", images, used, failed)
	if !strings.Contains(notice, "共 5 张图片") || !strings.Contains(notice, "已合成为一张长图") {
		t.Fatalf("说明文字不正确: %q", notice)
	}
}

func TestIsSafeRemoteURL(t *testing.T) {
	cases := map[string]bool{
		"https://store.ymgal.games/a.jpg": true,
		"http://example.com/a.png":        true,
		"http://127.0.0.1/a.png":          false,
		"http://192.168.1.2/a.png":        false,
		"http://localhost/a.png":          false,
		"ftp://example.com/a.png":         false,
		"base64://AAAA":                   false,
	}
	for raw, want := range cases {
		if got := isSafeRemoteURL(raw); got != want {
			t.Fatalf("isSafeRemoteURL(%q) = %v, want %v", raw, got, want)
		}
	}
}

func TestGetStatusMessageCounts(t *testing.T) {
	d, _, closeFn := newSendTestDriver(t, func(w http.ResponseWriter, _ map[string]any) {
		_, _ = w.Write([]byte(`{"id":"reply-1"}`))
	})
	defer closeFn()
	d.mapper.setSelf(888, "bot-openid")

	inbound, _ := json.Marshal(map[string]any{
		"op": 0, "s": 1, "t": "GROUP_AT_MESSAGE_CREATE",
		"d": map[string]any{
			"id":           "msg-1",
			"content":      "<@!bot-openid> 自检",
			"group_openid": "group-openid",
			"author":       map[string]string{"member_openid": "member-openid"},
			"timestamp":    "2026-10-29T12:00:00+08:00",
		},
	})
	d.handlePayload(inbound, func([]byte, zero.APICaller) {})

	sendGroupChain(t, d, message.Message{message.Text("ok")})

	rsp, err := d.CallAPI(context.Background(), zero.APIRequest{Action: "get_status"})
	if err != nil || rsp.RetCode != 0 {
		t.Fatalf("get_status: err=%v rsp=%+v", err, rsp)
	}
	if got := rsp.Data.Get("stat.message_received").Int(); got != 1 {
		t.Fatalf("message_received = %d, want 1", got)
	}
	if got := rsp.Data.Get("stat.message_sent").Int(); got != 1 {
		t.Fatalf("message_sent = %d, want 1", got)
	}
}

func TestInteractionAck(t *testing.T) {
	var gotPath string
	var gotBody map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("/interactions/interaction-1", func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		_, _ = w.Write([]byte(`{}`))
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	d := New(&Config{AppID: "app", AppToken: "test-token", APIBase: server.URL})
	d.ackInteraction(gjson.Parse(`{"id":"interaction-1","data":{"type":11,"resolved":{"button_id":"btn-0-0"}}}`))
	if gotPath != "/interactions/interaction-1" {
		t.Fatalf("互动事件应答路径错误: %q", gotPath)
	}
	if gotBody["code"] != float64(0) {
		t.Fatalf("互动事件应答体错误: %+v", gotBody)
	}
}
