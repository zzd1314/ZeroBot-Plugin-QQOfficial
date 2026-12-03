// Package official 为 ZeroBot 提供 QQ 官方机器人（QQBot）驱动。
//
// 官方机器人使用 WebSocket 接收事件、HTTP 调用 OpenAPI，只提供 openid，
// 不提供真实 QQ 号，也不支持 OneBot 的全部动作。本驱动把官方事件转换为
// OneBot 11 兼容的 JSON 事件后再交给 ZeroBot，因此绝大多数现有插件无需
// 修改即可运行；发送消息时再转换回官方 API 调用。
//
// 同一个 ZeroBot-Plugin 通过 config.json 的 mode 字段在
// qq（个人 QQ / OneBot 实现）与 qbot（QQ 官方机器人）之间切换。
package official

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/RomiChan/websocket"
	log "github.com/sirupsen/logrus"
	"github.com/tidwall/gjson"

	zero "github.com/wdvxdr1123/ZeroBot"
)

const (
	defaultTokenURL   = "https://bots.qq.com/app/getAppAccessToken"
	defaultAPIBase    = "https://api.sgroup.qq.com"
	sandboxAPIBase    = "https://sandbox.api.sgroup.qq.com"
	defaultIntents    = uint64(1)<<24 | uint64(1)<<25 | uint64(1)<<26 // GROUP_MEMBER_EVENT | GROUP_AND_C2C_EVENT | INTERACTION
	defaultHBInterval = 41250 * time.Millisecond
)

// Config 是 QQ 官方机器人驱动的配置，对应 config.json 的 official 段。
type Config struct {
	AppID        string `json:"app_id"`        // 机器人 AppID
	ClientSecret string `json:"client_secret"` // 机器人 ClientSecret
	AppToken     string `json:"app_token"`     // 可选: 预生成的 access_token（一般留空）

	Sandbox bool   `json:"sandbox"` // 是否使用沙箱环境
	Intents uint64 `json:"intents"` // 事件订阅 intents，默认 1<<24 | 1<<25 | 1<<26
	SelfID  int64  `json:"self_id"` // 可选: 覆盖机器人 self_id（默认由 bot openid 生成）

	Nickname         []string         `json:"nickname"`          // 追加到 ZeroBot 的昵称列表
	SuperUserOpenIDs []string         `json:"superuser_openids"` // 拥有超级用户权限的 openid
	UserMap          map[string]int64 `json:"user_map"`          // openid -> 真实 QQ 号
	GroupMap         map[string]int64 `json:"group_map"`         // group_openid -> 真实群号

	// 以下字段主要用于本地 mock 测试/私有网关，正常使用留空即可。
	TokenURL   string `json:"token_url"`
	APIBase    string `json:"api_base"`
	GatewayURL string `json:"gateway_url"`

	// Proxy 是可选出口代理，支持 http/https/socks5，例如：
	//   http://1.2.3.4:3128
	//   socks5://127.0.0.1:1080
	// 留空时沿用 HTTP_PROXY / HTTPS_PROXY 环境变量。
	Proxy string `json:"proxy"`

	DisableOpenIDLog bool `json:"disable_openid_log"` // 关闭未绑定 openid 的提示日志
	ReconnectMS      int  `json:"reconnect_ms"`       // 断线重连间隔（毫秒），默认 3000

	// AllMessagesToMe 为 true 时，把开启「允许获取群内全部消息」后收到的
	// 所有群消息都当作 @机器人 处理（ZeroBot 的 IsToMe=true）。
	// 默认 false：只有 mentions 或内容中真正 @ 机器人的消息才标记为 IsToMe，
	// 普通聊天不会触发 OnlyToMe 类指令。
	AllMessagesToMe bool `json:"all_messages_to_me"`

	// PlainText 为 true 时关闭「纯文本自动升级为 markdown」。
	// 默认 false：插件只发纯文本时也会以 msg_type=2 的 markdown 卡片发送，
	// 让所有插件无需改动即可获得 md 格式；发送失败会自动回退纯文本。
	PlainText bool `json:"plain_text"`

	// DisableAutoButtons 为 true 时关闭「从帮助文本自动提取指令生成按钮」。
	// 默认 false：纯文本回复里出现「指令」或 [指令 | 指令] 时，
	// 驱动会自动附加一行快捷按钮，插件无需改动。
	DisableAutoButtons bool `json:"disable_auto_buttons"`
}

// Check 校验必填配置。
func (c *Config) Check() error {
	if c == nil {
		return errors.New("缺少 official 配置")
	}
	if strings.TrimSpace(c.AppID) == "" {
		return errors.New("official.app_id 不能为空")
	}
	if strings.TrimSpace(c.ClientSecret) == "" && strings.TrimSpace(c.AppToken) == "" {
		return errors.New("official.client_secret 不能为空")
	}
	for openid, qq := range c.UserMap {
		if strings.TrimSpace(openid) == "" {
			return errors.New("official.user_map 存在空的 openid")
		}
		if qq <= 0 {
			return fmt.Errorf("official.user_map[%s] 必须为正整数 QQ 号", openid)
		}
	}
	for openid, gid := range c.GroupMap {
		if strings.TrimSpace(openid) == "" {
			return errors.New("official.group_map 存在空的 group_openid")
		}
		if gid <= 0 {
			return fmt.Errorf("official.group_map[%s] 必须为正整数群号", openid)
		}
	}
	if _, err := newProxyPlan(c.Proxy); err != nil {
		return fmt.Errorf("official.proxy 配置无效: %w", err)
	}
	return nil
}

// SuperUserIDs 返回 official.superuser_openids 对应的 int64 ID。
// 配置了 user_map 的返回真实 QQ 号，否则返回合成 ID。
func (c *Config) SuperUserIDs() []int64 {
	ids := make([]int64, 0, len(c.SuperUserOpenIDs)*2)
	for _, openid := range c.SuperUserOpenIDs {
		openid = strings.TrimSpace(openid)
		if openid == "" {
			continue
		}
		if qq, ok := c.UserMap[openid]; ok && qq > 0 {
			ids = append(ids, qq)
		} else {
			ids = append(ids, SyntheticID(openid))
		}
	}
	return ids
}

// Driver 实现 zero.Driver 与 zero.APICaller。
type Driver struct {
	conf   *Config
	mapper *idMapper
	http   *http.Client
	proxy  *proxyPlan

	tokenMu     sync.Mutex
	token       string
	tokenExpire time.Time

	connMu sync.Mutex
	conn   *websocket.Conn
	hbDone chan struct{}
	write  sync.Mutex

	selfID   atomic.Int64
	lastSeq  atomic.Int64
	msgSeq   atomic.Uint64
	hbMillis atomic.Int64
	closed   atomic.Bool

	// 收发消息计数，供 get_status 的 stat.message_received / message_sent 使用
	// （自检图里的「收 N | 发 N」）。
	received atomic.Int64
	sent     atomic.Int64

	// mdDisabled 在 markdown 消息连续发送失败（账号无 md 权限等）后置位，
	// 之后纯文本直接按 msg_type=0 发送，避免每条消息都先失败一次。
	mdDisabled atomic.Bool
	// kbDisabled 在自动生成的按钮被平台拒绝后置位，之后不再自动附加按钮。
	kbDisabled atomic.Bool

	msgMu       sync.Mutex
	msgRefs     map[int64]msgRef
	lastInbound map[string]lastMessage
}

type msgRef struct {
	ID      string // 官方消息 id（字符串）
	Target  string // group_openid / user_openid
	Private bool
	Content string
	GroupID int64
	UserID  int64
	At      time.Time
}

type lastMessage struct {
	ID string
	At time.Time
}

// New 创建 QQ 官方机器人驱动。
func New(c *Config) *Driver {
	conf := *c
	if conf.Intents == 0 {
		conf.Intents = defaultIntents
	}
	if conf.TokenURL == "" {
		conf.TokenURL = defaultTokenURL
	}
	if conf.APIBase == "" {
		if conf.Sandbox {
			conf.APIBase = sandboxAPIBase
		} else {
			conf.APIBase = defaultAPIBase
		}
	}
	plan, err := newProxyPlan(conf.Proxy)
	if err != nil {
		log.Warnf("[official] official.proxy 配置无效(%v)，将不使用代理", err)
		plan, _ = newProxyPlan("")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if plan.useDialForHTTP {
		transport.Proxy = nil
		transport.DialContext = plan.wsDial
	} else {
		transport.Proxy = plan.httpProxy
	}
	d := &Driver{
		conf:        &conf,
		mapper:      newIDMapper(&conf),
		http:        &http.Client{Transport: transport, Timeout: 30 * time.Second},
		proxy:       plan,
		msgRefs:     make(map[int64]msgRef, 64),
		lastInbound: make(map[string]lastMessage, 16),
	}
	if conf.SelfID > 0 {
		d.selfID.Store(conf.SelfID)
		d.mapper.setSelf(conf.SelfID, "")
	}
	// 持久化动态群映射：官方机器人重启后内存映射会丢失，
	// 恢复后仍能向历史群主动推送消息（如公告）。
	d.mapper.cachePath = filepath.Join("data", "official", "group_cache.json")
	d.mapper.loadGroupCache()
	// 供 AvatarURL 等包级辅助函数拼接官方头像地址
	currentAppID.Store(conf.AppID)
	return d
}

// Conf 返回驱动配置（只读）。
func (d *Driver) Conf() *Config { return d.conf }

// SelfID 返回机器人自身的 int64 ID。
func (d *Driver) SelfID() int64 { return d.selfID.Load() }

// fetchSelfProfile 拉取机器人自身资料（/users/@me），把真实头像 URL 与 openid
// 写入 data/official/，供自检图、数据总览等插件使用。
func (d *Driver) fetchSelfProfile() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	rsp, _, err := d.apiRequest(ctx, http.MethodGet, "/users/@me", nil)
	if err != nil {
		log.Warnf("[official] 获取机器人资料失败: %v", err)
		return
	}
	id := rsp.Get("id").String()
	avatar := rsp.Get("avatar").String()
	_ = os.MkdirAll(filepath.Join("data", "official"), 0o755)
	if id != "" {
		_ = os.WriteFile(filepath.Join("data", "official", "self_openid.txt"), []byte(id), 0o644)
	}
	if avatar != "" {
		_ = os.WriteFile(filepath.Join("data", "official", "self_avatar_url.txt"), []byte(avatar), 0o644)
	}
	log.Infof("[official] 机器人资料已更新: openid=%s", id)
}

// Connect 获取 access_token、连接网关并完成 Identify/READY 握手。
func (d *Driver) Connect() {
	for attempt := 0; attempt < 5; attempt++ {
		if d.closed.Load() {
			return
		}
		err := d.connect()
		if err == nil {
			return
		}
		log.Warnf("[official] 连接 QQ 官方机器人失败(%d/5): %v", attempt+1, err)
		d.closeConn()
		time.Sleep(d.reconnectInterval())
	}
	log.Error("[official] 连接 QQ 官方机器人失败，请检查 official.app_id / client_secret / 网络")
}

func (d *Driver) connect() error {
	token, err := d.accessToken()
	if err != nil {
		return err
	}
	gateway, err := d.gateway()
	if err != nil {
		return err
	}
	log.Infof("[official] 正在连接 QQ 官方机器人网关: %s", gateway)
	wsDial, err := d.wsDialFor(gateway)
	if err != nil {
		return err
	}
	dialer := websocket.Dialer{
		HandshakeTimeout: 15 * time.Second,
		NetDialContext:   wsDial,
	}
	conn, resp, err := dialer.Dial(gateway, nil)
	if err != nil {
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		return fmt.Errorf("连接网关失败: %w", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(30 * time.Second))

	gotHello := false
	for {
		_, payload, err := conn.ReadMessage()
		if err != nil {
			_ = conn.Close()
			return fmt.Errorf("网关握手失败: %w", err)
		}
		rsp := gjson.ParseBytes(payload)
		op := rsp.Get("op").Int()
		switch op {
		case 10: // Hello
			interval := rsp.Get("d.heartbeat_interval").Int()
			if interval <= 0 {
				interval = int64(defaultHBInterval / time.Millisecond)
			}
			d.hbMillis.Store(interval)
			if err := d.writeJSON(conn, map[string]any{
				"op": 2, // Identify
				"d": map[string]any{
					"token":   "QQBot " + token,
					"intents": d.conf.Intents,
					"shard":   []int{0, 1},
					"properties": map[string]string{
						"$os":      runtime.GOOS,
						"$browser": "zerobot-plugin",
						"$device":  "zerobot-plugin",
					},
				},
			}); err != nil {
				_ = conn.Close()
				return fmt.Errorf("发送 Identify 失败: %w", err)
			}
			gotHello = true
		case 0: // Dispatch
			if s := rsp.Get("s"); s.Exists() {
				d.lastSeq.Store(s.Int())
			}
			if rsp.Get("t").String() == "READY" {
				if !gotHello {
					log.Warnln("[official] 未收到 Hello 就收到 READY，继续使用当前连接")
				}
				openid := rsp.Get("d.user.id").String()
				selfID := d.conf.SelfID
				if selfID <= 0 {
					if openid != "" {
						selfID = SyntheticID(openid)
					} else {
						selfID = SyntheticID("app:" + d.conf.AppID)
						log.Warnln("[official] READY 事件中没有 bot openid，使用 app_id 生成 self_id")
					}
				}
				d.selfID.Store(selfID)
				d.mapper.setSelf(selfID, openid)
				if openid != "" {
					// 持久化 bot openid：插件用 app_id + openid 拼官方头像接口
					_ = os.MkdirAll(filepath.Join("data", "official"), 0o755)
					_ = os.WriteFile(filepath.Join("data", "official", "self_openid.txt"), []byte(openid), 0o644)
				}
				go d.fetchSelfProfile()
				zero.APICallers.Store(selfID, d)
				_ = conn.SetReadDeadline(time.Time{})
				d.setConn(conn)
				hb := d.hbMillis.Load()
				if hb <= 0 {
					hb = int64(defaultHBInterval / time.Millisecond)
				}
				d.startHeartbeat(conn, time.Duration(hb)*time.Millisecond)
				log.Infof("[official] QQ 官方机器人已连接, bot openid=%s, self_id=%d", openid, selfID)
				return nil
			}
		case 9: // Invalid Session
			_ = conn.Close()
			return errors.New("网关返回 Invalid Session，可能是 token/intents 不正确")
		case 7: // Reconnect
			_ = conn.Close()
			return errors.New("网关要求重新连接")
		}
	}
}

func (d *Driver) gateway() (string, error) {
	if u := strings.TrimSpace(d.conf.GatewayURL); u != "" {
		return u, nil
	}
	rsp, _, err := d.apiRequest(context.Background(), http.MethodGet, "/gateway", nil)
	if err != nil {
		return "", err
	}
	u := rsp.Get("url").String()
	if u == "" {
		return "", fmt.Errorf("获取网关地址失败: %s", rsp.Raw)
	}
	return u, nil
}

// Listen 持续读取官方网关事件，断线后自动重连。
func (d *Driver) Listen(handler func([]byte, zero.APICaller)) {
	for {
		if d.closed.Load() {
			return
		}
		conn := d.currentConn()
		if conn == nil {
			d.Connect()
			conn = d.currentConn()
			if conn == nil {
				if d.closed.Load() {
					return
				}
				time.Sleep(d.reconnectInterval())
				continue
			}
		}
		_, payload, err := conn.ReadMessage()
		if err != nil {
			if d.closed.Load() {
				return
			}
			log.Warnf("[official] 与 QQ 官方网关的连接断开: %v", err)
			if id := d.selfID.Load(); id != 0 {
				zero.APICallers.Delete(id)
			}
			d.closeConn()
			time.Sleep(d.reconnectInterval())
			continue
		}
		d.handlePayload(payload, handler)
	}
}

// Close 停止驱动（关闭连接，Listen 会在下次循环退出）。
func (d *Driver) Close() {
	d.closed.Store(true)
	d.closeConn()
	if id := d.selfID.Load(); id != 0 {
		zero.APICallers.Delete(id)
	}
}

func (d *Driver) handlePayload(payload []byte, handler func([]byte, zero.APICaller)) {
	rsp := gjson.ParseBytes(payload)
	switch rsp.Get("op").Int() {
	case 0:
		if s := rsp.Get("s"); s.Exists() {
			d.lastSeq.Store(s.Int())
		}
		typ := rsp.Get("t").String()
		switch typ {
		case "READY":
			if id := d.selfID.Load(); id != 0 {
				zero.APICallers.Store(id, d)
			}
		case "GROUP_AT_MESSAGE_CREATE", "GROUP_MESSAGE_CREATE":
			// 开启「允许获取群内全部消息」后，平台会改用 GROUP_MESSAGE_CREATE
			// 推送群消息（包括 @机器人 的消息），两个事件都要处理。
			evt, err := d.convertGroupMessage(rsp.Get("d"), typ == "GROUP_AT_MESSAGE_CREATE")
			if err != nil {
				if errors.Is(err, errIgnoreMessage) {
					return
				}
				log.Warnf("[official] 转换群消息失败: %v", err)
				return
			}
			d.received.Add(1)
			handler(evt, d)
		case "C2C_MESSAGE_CREATE":
			evt, err := d.convertC2CMessage(rsp.Get("d"))
			if err != nil {
				log.Warnf("[official] 转换私聊消息失败: %v", err)
				return
			}
			d.received.Add(1)
			handler(evt, d)
		case "GROUP_ADD_ROBOT":
			log.Infof("[official] 机器人被添加到群 group_openid=%s, 操作者 member_openid=%s",
				rsp.Get("d.group_openid").String(), rsp.Get("d.op_member_openid").String())
		case "GROUP_DEL_ROBOT":
			log.Infof("[official] 机器人被移出群 group_openid=%s", rsp.Get("d.group_openid").String())
		case "GROUP_MSG_REJECT":
			log.Warnf("[official] 群消息被拒绝 group_openid=%s: %s",
				rsp.Get("d.group_openid").String(), rsp.Get("d.reason").String())
		case "C2C_MSG_REJECT":
			log.Warnf("[official] 私聊消息被拒绝 user_openid=%s: %s",
				rsp.Get("d.user_openid").String(), rsp.Get("d.reason").String())
		case "GROUP_JOIN_REQUEST":
			evt, err := d.convertGroupJoinRequest(rsp.Get("d"))
			if err != nil {
				if errors.Is(err, errIgnoreMessage) {
					return
				}
				log.Warnf("[official] 转换入群申请事件失败: %v", err)
				return
			}
			handler(evt, d)
		case "INTERACTION_CREATE":
			// 消息按钮点击（type=11）与单聊快捷菜单（type=12）必须在 5 秒内
			// 调用 PUT /interactions/{id}，否则客户端会一直显示 loading。
			// 被动消息的 event_id 取自网关事件最外层的 id，而不是互动事件体里的 id，
			// 两者在部分场景下并不相同。
			if data := rsp.Get("d"); isJoinReviewInteraction(data) {
				go d.handleJoinReviewInteraction(data, rsp.Get("id").String())
			} else {
				go d.ackInteraction(data)
			}
		default:
			log.Debugf("[official] 未处理的官方事件: %s", typ)
		}
	case 11: // 心跳 ACK
	case 7:
		log.Warnln("[official] 官方网关要求重连")
		d.closeConn()
	case 9:
		log.Warnln("[official] 官方网关会话失效，准备重连")
		d.closeConn()
	}
}

// ackInteraction 回应按钮点击等互动事件。
// 官方要求 5 秒内调用 PUT /interactions/{interaction_id}，否则客户端持续 loading。
func (d *Driver) ackInteraction(data gjson.Result) {
	id := strings.TrimSpace(data.Get("id").String())
	if id == "" {
		return
	}
	if _, _, err := d.apiRequest(context.Background(), http.MethodPut,
		"/interactions/"+url.PathEscape(id), map[string]any{"code": 0}); err != nil {
		log.Warnf("[official] 回应按钮互动事件失败: %v", err)
		return
	}
	log.Infof("[official] 已回应按钮互动事件 type=%s button=%s data=%s",
		data.Get("data.type").String(),
		data.Get("data.resolved.button_id").String(),
		data.Get("data.resolved.button_data").String())
}

func (d *Driver) startHeartbeat(conn *websocket.Conn, interval time.Duration) {
	if interval <= 0 {
		interval = defaultHBInterval
	}
	done := make(chan struct{})
	d.connMu.Lock()
	old := d.hbDone
	d.hbDone = done
	d.connMu.Unlock()
	if old != nil {
		close(old)
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				if err := d.writeJSON(conn, map[string]any{"op": 1, "d": d.lastSeq.Load()}); err != nil {
					return
				}
			}
		}
	}()
}

func (d *Driver) writeJSON(conn *websocket.Conn, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	d.write.Lock()
	defer d.write.Unlock()
	return conn.WriteMessage(websocket.TextMessage, b)
}

func (d *Driver) setConn(conn *websocket.Conn) {
	d.connMu.Lock()
	d.conn = conn
	d.connMu.Unlock()
}

func (d *Driver) currentConn() *websocket.Conn {
	d.connMu.Lock()
	defer d.connMu.Unlock()
	return d.conn
}

func (d *Driver) closeConn() {
	d.connMu.Lock()
	done := d.hbDone
	d.hbDone = nil
	conn := d.conn
	d.conn = nil
	d.connMu.Unlock()
	if done != nil {
		close(done)
	}
	if conn != nil {
		_ = conn.Close()
	}
}

func (d *Driver) reconnectInterval() time.Duration {
	ms := d.conf.ReconnectMS
	if ms <= 0 {
		ms = 3000
	}
	return time.Duration(ms) * time.Millisecond
}

// accessToken 获取并缓存 AppAccessToken（默认 2 小时有效）。
func (d *Driver) accessToken() (string, error) {
	d.tokenMu.Lock()
	defer d.tokenMu.Unlock()
	if d.token != "" && time.Now().Before(d.tokenExpire) {
		return d.token, nil
	}
	if d.conf.AppToken != "" && d.conf.ClientSecret == "" {
		d.token = d.conf.AppToken
		d.tokenExpire = time.Now().Add(24 * time.Hour)
		return d.token, nil
	}
	body, err := json.Marshal(map[string]string{
		"appId":        d.conf.AppID,
		"clientSecret": d.conf.ClientSecret,
	})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequest(http.MethodPost, d.conf.TokenURL, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := d.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("获取 access_token 失败: %w", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("获取 access_token 失败: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	rsp := gjson.ParseBytes(b)
	token := rsp.Get("access_token").String()
	if token == "" {
		return "", fmt.Errorf("获取 access_token 失败: %s", strings.TrimSpace(string(b)))
	}
	expires := rsp.Get("expires_in").Int()
	if expires == 0 {
		expires, _ = strconv.ParseInt(rsp.Get("expires_in").String(), 10, 64)
	}
	if expires <= 0 {
		expires = 7200
	}
	d.token = token
	d.tokenExpire = time.Now().Add(time.Duration(expires)*time.Second - time.Minute)
	log.Infof("[official] 已获取 AppAccessToken, 有效期 %d 秒", expires)
	return token, nil
}

func (d *Driver) invalidateToken() {
	d.tokenMu.Lock()
	d.token = ""
	d.tokenExpire = time.Time{}
	d.tokenMu.Unlock()
}

func (d *Driver) nickname() string {
	for _, n := range d.conf.Nickname {
		if n = strings.TrimSpace(n); n != "" {
			return n
		}
	}
	return "QQ官方机器人"
}
