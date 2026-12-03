package official

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"  // 注册 gif 解码器，供拼图使用
	_ "image/jpeg" // 注册 jpeg 解码器，供拼图使用
	_ "image/png"  // 注册 png 解码器，供拼图使用
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/disintegration/imaging"
	log "github.com/sirupsen/logrus"
	"github.com/tidwall/gjson"

	zero "github.com/wdvxdr1123/ZeroBot"
	"github.com/wdvxdr1123/ZeroBot/message"

	"github.com/FloatTech/ZeroBot-Plugin/driver/official/qmsg"
	"github.com/FloatTech/ZeroBot-Plugin/plugin/aifalse"
)

const (
	msgTypeText     = 0
	msgTypeMarkdown = 2
	msgTypeMedia    = 7

	// maxMarkdownRunes 是单条 markdown 消息的保守上限，超出部分会被截断。
	maxMarkdownRunes = 4000
	// 官方键盘限制：最多 5 行、每行最多 5 个按钮。
	maxKeyboardRows    = 5
	maxKeyboardButtons = 5
)

// CallAPI 实现 zero.APICaller，把 OneBot 11 动作转换为 QQ 官方机器人 OpenAPI 调用。
func (d *Driver) CallAPI(ctx context.Context, req zero.APIRequest) (zero.APIResponse, error) {
	p := req.Params
	if p == nil {
		p = zero.Params{}
	}
	switch req.Action {
	case "send_group_msg":
		return d.sendMessage(ctx, p, "group")
	case "send_private_msg":
		return d.sendMessage(ctx, p, "private")
	case "send_msg":
		return d.sendMessage(ctx, p, "")
	case "send_group_forward_msg":
		return d.sendForward(ctx, p, "group")
	case "send_private_forward_msg":
		return d.sendForward(ctx, p, "private")
	case "delete_msg":
		return d.deleteMessage(ctx, p)
	case "get_msg":
		return d.getMessage(p)
	case "get_login_info":
		return success(map[string]any{
			"user_id":  d.selfID.Load(),
			"nickname": d.nickname(),
		}), nil
	case "get_status":
		received, sent := d.received.Load(), d.sent.Load()
		return success(map[string]any{
			"online":          d.currentConn() != nil,
			"good":            true,
			"app_initialized": true,
			"app_enabled":     true,
			"app_good":        true,
			"plugins_good":    true,
			"online_status":   11,
			// stat 字段与 OneBot 11 一致，自检图会读取 message_received / message_sent。
			"stat": map[string]any{
				"packet_received":   received,
				"packet_sent":       sent,
				"packet_lost":       0,
				"message_received":  received,
				"message_sent":      sent,
				"disconnect_times":  0,
				"lost_packet_times": 0,
			},
		}), nil
	case "get_version_info":
		return success(map[string]any{
			"app_name":         "ZeroBot-Plugin-QQOfficial",
			"app_version":      "1.0.0",
			"protocol_version": "v11",
		}), nil
	case "get_group_info":
		gid := paramInt64(p, "group_id")
		return success(map[string]any{
			"group_id":         gid,
			"group_name":       d.mapper.groupName(gid),
			"member_count":     0,
			"max_member_count": 0,
		}), nil
	case "get_group_list":
		groups := d.mapper.knownGroups()
		list := make([]map[string]any, 0, len(groups))
		for _, gid := range groups {
			list = append(list, map[string]any{
				"group_id":         gid,
				"group_name":       d.mapper.groupName(gid),
				"member_count":     0,
				"max_member_count": 0,
			})
		}
		return success(list), nil
	case "get_group_member_info":
		gid := paramInt64(p, "group_id")
		uid := paramInt64(p, "user_id")
		return success(d.memberInfo(gid, uid, "member")), nil
	case "get_group_member_list":
		gid := paramInt64(p, "group_id")
		openid, ok := d.mapper.groupOpenID(gid)
		if !ok {
			return success([]map[string]any{}), nil
		}
		members := d.mapper.membersOf(openid)
		list := make([]map[string]any, 0, len(members))
		for _, uid := range members {
			list = append(list, d.memberInfo(gid, uid, "member"))
		}
		return success(list), nil
	case "get_friend_list":
		users := d.mapper.knownUsers()
		list := make([]map[string]any, 0, len(users))
		for _, uid := range users {
			list = append(list, map[string]any{
				"user_id":  uid,
				"nickname": d.mapper.userName(uid),
				"remark":   "",
			})
		}
		return success(list), nil
	case "get_stranger_info":
		uid := paramInt64(p, "user_id")
		return success(map[string]any{
			"user_id":  uid,
			"nickname": d.mapper.userName(uid),
			"sex":      "unknown",
			"age":      0,
		}), nil
	case "get_image":
		file := paramString(p, "file")
		if file == "" {
			return failure(1400, "get_image 缺少 file 参数"), errors.New("get_image 缺少 file 参数")
		}
		return success(map[string]any{"file": file, "url": file}), nil
	case "can_send_image":
		return success(map[string]any{"yes": true}), nil
	case "can_send_record":
		return success(map[string]any{"yes": false}), nil
	case "get_group_at_all_remain":
		return success(map[string]any{
			"can_at_all":                    false,
			"remain_at_all_count_for_group": 0,
			"remain_at_all_count_for_uin":   0,
		}), nil
	case "get_online_clients":
		return success([]any{}), nil
	case "mark_msg_as_read":
		return success(map[string]any{}), nil
	case "upload_group_file":
		return d.uploadFile(ctx, p, "group")
	case "upload_private_file":
		return d.uploadFile(ctx, p, "private")
	case "get_cookies":
		return success(map[string]any{"cookies": ""}), nil
	case "get_csrf_token":
		return success(map[string]any{"token": 0}), nil
	case "get_credentials":
		return success(map[string]any{"cookies": "", "csrf_token": 0}), nil
	default:
		msg := fmt.Sprintf("QQ 官方机器人不支持 API: %s", req.Action)
		return failure(1404, msg), errors.New(msg)
	}
}

type outbound struct {
	text     string
	markdown string
	keyboard map[string]any // 官方 keyboard 字段：{"id": "模板id"} 或 {"content": {"rows": [...]}}
	media    []outMedia
	// autoMarkdown 表示 markdown 是由纯文本自动升级而来（插件本身没发 md 段），
	// 发送失败时会关闭自动升级，避免每条消息都白试一次。
	autoMarkdown bool
	// autoKeyboard 表示按钮是由帮助文本自动提取的（插件本身没发按钮）。
	autoKeyboard bool
}

type outMedia struct {
	fileType int // 1 图片 2 视频 3 语音 4 文件
	file     string
	name     string
}

func (d *Driver) sendMessage(ctx context.Context, p zero.Params, kind string) (zero.APIResponse, error) {
	if kind == "" {
		switch paramString(p, "message_type") {
		case "group":
			kind = "group"
		case "private":
			kind = "private"
		default:
			if paramInt64(p, "group_id") != 0 {
				kind = "group"
			} else {
				kind = "private"
			}
		}
	}
	var targetID int64
	var targetOpenID string
	var ok bool
	if kind == "group" {
		targetID = paramInt64(p, "group_id")
		targetOpenID, ok = d.mapper.groupOpenID(targetID)
		if !ok {
			msg := fmt.Sprintf("未知群 %d：官方机器人只能向已收到过消息或 official.group_map 中配置的群发送", targetID)
			return failure(1404, msg), errors.New(msg)
		}
	} else {
		kind = "private"
		targetID = paramInt64(p, "user_id")
		targetOpenID, ok = d.mapper.userOpenID(targetID)
		if !ok {
			msg := fmt.Sprintf("未知用户 %d：官方机器人只能向已收到过私聊或 official.user_map 中配置的用户发送", targetID)
			return failure(1404, msg), errors.New(msg)
		}
	}

	segs, err := parseSegments(p["message"])
	if err != nil {
		return failure(1400, err.Error()), err
	}
	out, err := d.buildOutbound(segs)
	if err != nil {
		return failure(1400, err.Error()), err
	}

	// 出站图片审核：违规图片不上传、不发送。
	mediaTotal := len(out.media)
	out.media = d.auditOutboundImages(kind, targetOpenID, out.media)
	if mediaTotal > 0 && len(out.media) == 0 && out.text == "" && out.markdown == "" {
		// 整条消息只有被拦截的图片：静默丢弃，避免向群里发送空内容。
		log.Warnf("[official] 消息中的图片全部未通过内容审核，已拦截发送: target=%s", targetOpenID)
		return success(map[string]any{}), nil
	}

	passiveID := d.passiveMessageID(targetOpenID)
	var firstID string
	now := time.Now()

	// 优先发送 markdown（消息按钮只能挂在 markdown 消息上）。
	deliveredMarkdown := false
	if out.markdown != "" {
		id, err := d.postMarkdown(ctx, kind, targetOpenID, out.markdown, out.keyboard, passiveID)
		if err != nil {
			log.Warnf("[official] 发送 markdown 消息失败: %v", err)
			if out.autoMarkdown && !isNetworkError(err) {
				// 自动升级的 md 被平台拒绝，说明当前账号/场景不支持 markdown，
				// 本进程后续纯文本直接按 msg_type=0 发送。
				// 注意：DNS/连接/超时等网络错误不代表账号能力问题，不能触发降级。
				d.mdDisabled.Store(true)
				log.Warnf("[official] 当前账号不支持 markdown，后续纯文本将直接按纯文本发送")
			}
			if out.keyboard != nil {
				// 键盘模板 / 内联按钮无权限、格式错误时，去掉按钮重试一次。
				id, retryErr := d.postMarkdown(ctx, kind, targetOpenID, out.markdown, nil, passiveID)
				if retryErr == nil {
					deliveredMarkdown = true
					firstID = id
					if out.autoKeyboard {
						// md 能发但按钮不行：关掉自动按钮，避免每条消息都重试一次。
						d.kbDisabled.Store(true)
						log.Warnf("[official] 当前账号不支持消息按钮，后续不再自动附加按钮")
					}
				} else {
					log.Warnf("[official] 去掉消息按钮后重发 markdown 仍失败: %v", retryErr)
				}
			}
		} else {
			deliveredMarkdown = true
			firstID = id
		}
	}
	if !deliveredMarkdown {
		// markdown 不可用时退回纯文本，保证插件内容依然能发出去。
		fallback := out.text
		if fallback == "" && out.markdown != "" {
			fallback = markdownToPlainText(out.markdown)
		}
		for _, chunk := range splitText(fallback, 1500) {
			id, err := d.postText(ctx, kind, targetOpenID, chunk, passiveID)
			if err != nil {
				return failure(1200, err.Error()), err
			}
			if firstID == "" {
				firstID = id
			}
		}
	}
	for _, media := range out.media {
		id, err := d.postMedia(ctx, kind, targetOpenID, media, passiveID)
		if err != nil {
			if firstID == "" {
				return failure(1200, err.Error()), err
			}
			log.Warnf("[official] 发送媒体失败: %v", err)
			continue
		}
		if firstID == "" {
			firstID = id
		}
	}
	if firstID == "" {
		id, err := d.postText(ctx, kind, targetOpenID, " ", passiveID)
		if err != nil {
			return failure(1200, err.Error()), err
		}
		firstID = id
	}

	mid := SyntheticID(firstID)
	content := out.text
	if content == "" && out.markdown != "" {
		content = markdownToPlainText(out.markdown)
	}
	ref := msgRef{
		ID:      firstID,
		Target:  targetOpenID,
		Private: kind == "private",
		Content: content,
		At:      now,
	}
	if kind == "group" {
		ref.GroupID = targetID
	} else {
		ref.UserID = targetID
	}
	d.rememberOutbound(mid, ref)
	// 官方机器人收不到自己的消息事件，主动上报给统计插件（数据收发的发送数）
	aifalse.RecordBotSent()
	return success(map[string]any{"message_id": mid}), nil
}

// sendForward 把 OneBot 合并转发降级为官方机器人可发送的消息。
// 官方机器人不支持合并转发，媒体也只能一条一条发；直接把图片节点拍平成
// 文本会产生大量空的「发送者:」行（如 ymgal 的 90 张 CG）。
//
// 策略：
//   - 文本节点合并为一条文本，同一发送者不重复写昵称；
//   - 少量媒体（<= maxForwardMedia）直接逐条发送；
//   - 多张图片时在本地拼成一张长图，一条消息发完，避免刷屏；
//   - 拼图失败则退回「前 maxForwardMedia 个媒体 + 提示」。
func (d *Driver) sendForward(ctx context.Context, p zero.Params, kind string) (zero.APIResponse, error) {
	nodes, err := parseSegments(p["messages"])
	if err != nil {
		return failure(1400, err.Error()), err
	}
	text, media, err := flattenForward(nodes)
	if err != nil {
		msg := err.Error()
		return failure(1404, msg), err
	}

	var chain message.Message
	if text != "" {
		chain = append(chain, message.Text(truncateRunes(text, 1500)))
	}

	totalMedia := len(media)
	if totalMedia > maxForwardMedia && allImages(media) {
		path, used, failed, err := buildForwardCollage(ctx, media)
		if err == nil {
			defer func() {
				if rmErr := os.Remove(path); rmErr != nil {
					log.Warnf("[official] 删除合并转发拼图失败: %v", rmErr)
				}
			}()
			hint := collageNotice(text, totalMedia, used, failed)
			chain = chain[:0]
			if hint != "" {
				chain = append(chain, message.Text(hint))
			}
			chain = append(chain, message.Image(path))
			return d.sendForwardChain(ctx, p, kind, chain)
		}
		log.Warnf("[official] 合并转发拼图失败，降级为逐条发送: %v", err)
	}

	if totalMedia > maxForwardMedia {
		media = media[:maxForwardMedia]
		if text != "" {
			text += "\n"
		}
		text += fmt.Sprintf("（共 %d 个媒体，已发送前 %d 个）", totalMedia, len(media))
		chain = chain[:0]
		if text != "" {
			chain = append(chain, message.Text(truncateRunes(text, 1500)))
		}
	}
	chain = append(chain, media...)
	return d.sendForwardChain(ctx, p, kind, chain)
}

func (d *Driver) sendForwardChain(ctx context.Context, p zero.Params, kind string, chain message.Message) (zero.APIResponse, error) {
	params := zero.Params{"message": chain}
	if kind == "group" {
		params["group_id"] = p["group_id"]
	} else {
		params["user_id"] = p["user_id"]
	}
	return d.sendMessage(ctx, params, kind)
}

const (
	// maxForwardMedia 是逐条发送时的媒体上限。
	maxForwardMedia = 3
	// 拼图参数：3 列，单格 360x270，1080 宽便于手机查看。
	collageColumns = 3
	collageCellW   = 360
	collageCellH   = 270
	// maxForwardCollageImages 限制单次拼图的最大图片数。
	maxForwardCollageImages = 120
)

// flattenForward 把合并转发的 node 段转换为文本和媒体：
//   - 文本节点合并成一条文本，同一发送者时不重复写昵称；
//   - 图片/视频/语音/文件节点按原顺序保留（不截断，是否截断由调用方决定）。
func flattenForward(nodes message.Message) (string, []message.Segment, error) {
	type textBlock struct {
		name string
		text string
	}
	var blocks []textBlock
	var names []string
	var media []message.Segment

	for _, node := range nodes {
		if node.Type != "node" {
			continue
		}
		content := node.Data["content"]
		if content == "" {
			continue
		}
		name := strings.TrimSpace(node.Data["name"])
		if name != "" && !containsString(names, name) {
			names = append(names, name)
		}
		var text strings.Builder
		for _, seg := range parseNodeContent(content) {
			switch seg.Type {
			case "text":
				text.WriteString(seg.Data["text"])
			case "image", "video", "record", "file":
				if seg.Data["file"] != "" {
					media = append(media, seg)
				}
			}
		}
		if t := strings.TrimSpace(text.String()); t != "" {
			blocks = append(blocks, textBlock{name: name, text: t})
		}
	}

	var sb strings.Builder
	// 只有来自多个不同发送者的转发才需要「昵称: 」前缀，
	// 否则（例如 ymgal 的标题/简介/图片都来自同一个人）会变成刷屏。
	showName := len(names) > 1
	for _, b := range blocks {
		if sb.Len() > 0 {
			sb.WriteString("\n")
		}
		if showName && b.name != "" {
			sb.WriteString(b.name)
			sb.WriteString(": ")
		}
		sb.WriteString(b.text)
	}

	if sb.Len() == 0 && len(media) == 0 {
		return "", nil, errors.New("合并转发内容为空，官方机器人不支持合并转发")
	}
	return strings.TrimSpace(sb.String()), media, nil
}

// parseNodeContent 解析合并转发节点的 content。
// 文本节点是纯文本（不是 CQ 码），图片节点是 CQ 码，部分实现会塞 JSON 数组；
// 直接用 message.ParseMessage 会把纯文本解析成空内容。
func parseNodeContent(content string) message.Message {
	trimmed := strings.TrimSpace(content)
	if gjson.Valid(trimmed) {
		if x := gjson.Parse(trimmed); x.IsArray() {
			return message.ParseMessageFromArray(x)
		}
	}
	return message.ParseMessageFromString(content)
}

// allImages 判断媒体是否全部为图片。
func allImages(media []message.Segment) bool {
	if len(media) == 0 {
		return false
	}
	for _, seg := range media {
		if seg.Type != "image" {
			return false
		}
	}
	return true
}

// collageNotice 生成拼图消息的说明文字。
func collageNotice(text string, total, used, failed int) string {
	var sb strings.Builder
	sb.WriteString(text)
	if sb.Len() > 0 {
		sb.WriteString("\n")
	}
	attempt := used + failed
	fmt.Fprintf(&sb, "（共 %d 张图片，已合成为一张长图", total)
	if total > attempt {
		fmt.Fprintf(&sb, "，仅合成前 %d 张", attempt)
	}
	if failed > 0 {
		fmt.Fprintf(&sb, "，其中 %d 张加载失败", failed)
	}
	sb.WriteString("）")
	return truncateRunes(sb.String(), 1500)
}

// buildForwardCollage 把多张公网图片拼成一张长图（3 列）。
// 返回临时文件路径、成功合成的张数、下载失败的张数。
// 任何图片地址不是公网 http(s) 时直接失败，由调用方降级处理。
func buildForwardCollage(ctx context.Context, media []message.Segment) (string, int, int, error) {
	urls := make([]string, 0, len(media))
	for _, seg := range media {
		file := seg.Data["file"]
		if !collageURLAllowed(file) {
			return "", 0, 0, fmt.Errorf("图片地址不是公网 http(s): %s", file)
		}
		urls = append(urls, file)
	}
	if len(urls) > maxForwardCollageImages {
		urls = urls[:maxForwardCollageImages]
	}

	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	imgs := make([]image.Image, len(urls))
	var wg sync.WaitGroup
	var mu sync.Mutex
	failed := 0
	sem := make(chan struct{}, 6)
	for i, u := range urls {
		wg.Add(1)
		go func(i int, u string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			img, err := fetchCollageImage(ctx, u)
			if err != nil {
				mu.Lock()
				failed++
				mu.Unlock()
				return
			}
			imgs[i] = img
		}(i, u)
	}
	wg.Wait()

	used := len(urls) - failed
	if used == 0 {
		return "", 0, failed, errors.New("所有图片都下载失败")
	}

	rows := (used + collageColumns - 1) / collageColumns
	canvas := image.NewNRGBA(image.Rect(0, 0, collageColumns*collageCellW, rows*collageCellH))
	draw.Draw(canvas, canvas.Bounds(), &image.Uniform{C: color.White}, image.Point{}, draw.Src)
	idx := 0
	for _, img := range imgs {
		if img == nil {
			continue
		}
		thumb := imaging.Thumbnail(img, collageCellW-12, collageCellH-12, imaging.Lanczos)
		x := (idx%collageColumns)*collageCellW + (collageCellW-thumb.Bounds().Dx())/2
		y := (idx/collageColumns)*collageCellH + (collageCellH-thumb.Bounds().Dy())/2
		draw.Draw(canvas, image.Rect(x, y, x+thumb.Bounds().Dx(), y+thumb.Bounds().Dy()), thumb, image.Point{}, draw.Over)
		idx++
	}

	f, err := os.CreateTemp("", "zbp-forward-collage-*.jpg")
	if err != nil {
		return "", 0, failed, err
	}
	path := f.Name()
	if err = imaging.Encode(f, canvas, imaging.JPEG, imaging.JPEGQuality(82)); err != nil {
		f.Close()
		_ = os.Remove(path)
		return "", 0, failed, err
	}
	if err = f.Close(); err != nil {
		_ = os.Remove(path)
		return "", 0, failed, err
	}
	// 官方直传（file_data）上限 5MB，超限时降质量重编码一次。
	if info, statErr := os.Stat(path); statErr == nil && info.Size() > 4<<20 {
		if out, err := os.Create(path); err == nil {
			_ = imaging.Encode(out, canvas, imaging.JPEG, imaging.JPEGQuality(60))
			_ = out.Close()
		}
	}
	return path, used, failed, nil
}

var collageHTTPClient = &http.Client{
	Timeout: 20 * time.Second,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 {
			return errors.New("重定向次数过多")
		}
		if !collageURLAllowed(req.URL.String()) {
			return errors.New("重定向到非公网地址")
		}
		return nil
	},
}

func fetchCollageImage(ctx context.Context, raw string) (image.Image, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	rsp, err := collageHTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer rsp.Body.Close()
	if rsp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", rsp.StatusCode)
	}
	img, _, err := image.Decode(io.LimitReader(rsp.Body, 16<<20))
	return img, err
}

// collageURLAllowed 判断拼图图片地址是否允许下载，测试中可替换。
var collageURLAllowed = isSafeRemoteURL

// isSafeRemoteURL 只允许公网 http(s) 地址，避免拼图时访问内网资源。
func isSafeRemoteURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		return !(ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified())
	}
	return true
}

func containsString(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}

func (d *Driver) deleteMessage(ctx context.Context, p zero.Params) (zero.APIResponse, error) {
	mid := paramInt64(p, "message_id")
	ref, ok := d.msgRefByID(mid)
	if !ok {
		return failure(1404, "消息不存在或已过期，无法撤回"), errors.New("未知消息 id")
	}
	kind := "group"
	if ref.Private {
		kind = "private"
	}
	path := messagePath(kind, ref.Target) + "/" + url.PathEscape(ref.ID)
	_, _, err := d.apiRequest(ctx, http.MethodDelete, path, nil)
	if err != nil {
		return failure(1200, err.Error()), err
	}
	return success(map[string]any{}), nil
}

func (d *Driver) getMessage(p zero.Params) (zero.APIResponse, error) {
	mid := paramInt64(p, "message_id")
	ref, ok := d.msgRefByID(mid)
	if !ok {
		msg := "消息不存在或已过期"
		return failure(1404, msg), errors.New(msg)
	}
	event := map[string]any{
		"message_id":  mid,
		"real_id":     ref.ID,
		"raw_message": ref.Content,
		"time":        ref.At.Unix(),
		"message": []map[string]any{
			segment("text", map[string]string{"text": ref.Content}),
		},
		"sender": map[string]any{
			"user_id":  ref.UserID,
			"nickname": d.mapper.userName(ref.UserID),
		},
	}
	if ref.Private {
		event["message_type"] = "private"
		event["user_id"] = ref.UserID
	} else {
		event["message_type"] = "group"
		event["group_id"] = ref.GroupID
		event["user_id"] = ref.UserID
	}
	return success(event), nil
}

func (d *Driver) memberInfo(gid, uid int64, role string) map[string]any {
	return map[string]any{
		"group_id":       gid,
		"user_id":        uid,
		"nickname":       d.mapper.userName(uid),
		"card":           "",
		"sex":            "unknown",
		"age":            0,
		"area":           "",
		"join_time":      0,
		"last_sent_time": 0,
		"level":          "",
		"role":           role,
		"unfriendly":     false,
		"title":          "",
	}
}

func (d *Driver) uploadFile(ctx context.Context, p zero.Params, kind string) (zero.APIResponse, error) {
	file := paramString(p, "file")
	if file == "" {
		return failure(1400, "缺少 file 参数"), errors.New("缺少 file 参数")
	}
	name := paramString(p, "name")
	var openid string
	var ok bool
	if kind == "group" {
		openid, ok = d.mapper.groupOpenID(paramInt64(p, "group_id"))
	} else {
		openid, ok = d.mapper.userOpenID(paramInt64(p, "user_id"))
	}
	if !ok {
		msg := "未知发送目标，无法上传文件"
		return failure(1404, msg), errors.New(msg)
	}
	media := outMedia{fileType: 4, file: file, name: name}
	if _, err := d.postMedia(ctx, kind, openid, media, d.passiveMessageID(openid)); err != nil {
		return failure(1200, err.Error()), err
	}
	return success(map[string]any{}), nil
}

func (d *Driver) buildOutbound(segs message.Message) (outbound, error) {
	var out outbound
	var text, markdown strings.Builder
	for _, seg := range segs {
		switch seg.Type {
		case "text":
			text.WriteString(seg.Data["text"])
		case "at":
			qq := seg.Data["qq"]
			if qq == "" || qq == "all" {
				continue
			}
			if uid, err := strconv.ParseInt(qq, 10, 64); err == nil {
				if openid, ok := d.mapper.userOpenID(uid); ok {
					text.WriteString("<@!")
					text.WriteString(openid)
					text.WriteString(">")
				}
			}
		case "markdown":
			content := strings.TrimSpace(seg.Data["content"])
			if content == "" {
				content = strings.TrimSpace(seg.Data["data"])
			}
			if content != "" {
				writeMarkdownBlock(&markdown, content)
			}
		case "keyboard":
			kb, err := parseKeyboard(seg)
			if err != nil {
				// 单个插件构造错误不应导致整条消息发送失败。
				log.Warnf("[official] 忽略无效的 keyboard 消息段: %v", err)
				continue
			}
			out.keyboard = mergeKeyboard(out.keyboard, kb)
		case "music":
			// 官方机器人不支持 OneBot 的音乐卡片，转换为 markdown + 跳转按钮。
			md, kb := musicCard(seg)
			if md != "" {
				writeMarkdownBlock(&markdown, md)
			}
			out.keyboard = mergeKeyboard(out.keyboard, kb)
		case "image":
			if f := seg.Data["file"]; f != "" {
				out.media = append(out.media, outMedia{fileType: 1, file: f})
			}
		case "video":
			if f := seg.Data["file"]; f != "" {
				out.media = append(out.media, outMedia{fileType: 2, file: f})
			}
		case "record":
			if f := seg.Data["file"]; f != "" {
				out.media = append(out.media, outMedia{fileType: 3, file: f})
			}
		case "file":
			if f := seg.Data["file"]; f != "" {
				out.media = append(out.media, outMedia{fileType: 4, file: f, name: seg.Data["name"]})
			}
		case "node":
			return out, errors.New("QQ 官方机器人不支持合并转发")
		default:
			// face/reply/share/json/xml/forward 等段官方接口不支持，忽略。
		}
	}

	out.text = strings.TrimSpace(text.String())
	out.markdown = strings.TrimSpace(markdown.String())
	if out.markdown != "" {
		// 文本与 markdown 混合发送时，把文本作为 markdown 的前置段落，
		// 官方接口要求 markdown 消息不能再带 content 字段。
		if out.text != "" {
			out.markdown = out.text + "\n\n" + out.markdown
		}
		out.markdown = truncateRunes(out.markdown, maxMarkdownRunes)
	} else if out.keyboard != nil {
		// 官方接口只有 markdown 消息支持消息按钮；插件只给了键盘时，
		// 把文本升级为 markdown，文本为空则给一个占位内容。
		if out.text != "" {
			out.markdown = out.text
		} else {
			out.markdown = "请选择下方按钮"
		}
	} else if !d.conf.PlainText && !d.mdDisabled.Load() && len(out.media) == 0 &&
		out.text != "" && len([]rune(out.text)) <= maxMarkdownRunes {
		// 纯文本自动升级为 markdown：所有插件不用改代码也能在官机里显示为 md 卡片。
		// 带图片/文件的消息、以及超长文本保持纯文本，避免截断或附件丢失。
		out.markdown = out.text
		out.text = ""
		out.autoMarkdown = true
		if !d.conf.DisableAutoButtons && !d.kbDisabled.Load() {
			// 从帮助文本里提取指令，自动附加一行按钮（按钮只能挂在 markdown 上）
			if kb := autoKeyboard(out.markdown); kb != nil {
				out.keyboard = kb
				out.autoKeyboard = true
			}
		}
	}
	return out, nil
}

// writeMarkdownBlock 追加一个 markdown 段落，保证段落之间有空行。
func writeMarkdownBlock(sb *strings.Builder, content string) {
	content = strings.TrimSpace(content)
	if content == "" {
		return
	}
	if sb.Len() > 0 {
		sb.WriteString("\n\n")
	}
	sb.WriteString(content)
}

// maxAutoButtons 是自动生成按钮的数量上限（官方单行最多 5 个）。
const maxAutoButtons = 5

var (
	// 「指令」写法，零号机器人插件的帮助文本里最常见
	autoQuoteRe = regexp.MustCompile(`「([^」\n]{1,16})」`)
	// [指令 | 指令] 写法，如 aifalse 的 [检查身体 | 自检 | 系统状态]
	autoBracketRe = regexp.MustCompile(`[\[【]([^\]】\n]{1,80})[\]】]`)
)

// autoKeyboard 从帮助/提示文本里提取指令，生成一行快捷按钮。
// 只认「指令」和 [指令 | 指令] 两种写法，并过滤疑似正文的片段，
// 避免给普通回复挂上无意义按钮；没有可用指令时返回 nil。
func autoKeyboard(text string) map[string]any {
	var cmds []string
	seen := make(map[string]bool)
	add := func(raw string) {
		cmd := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(raw), "/"))
		if cmd == "" || len([]rune(cmd)) > 12 || strings.Contains(cmd, " ") {
			return
		}
		if strings.ContainsAny(cmd, "，。！？；：、（）()【】[]|｜<>《》\"'`~@#$%^&*+=,.;:!?/\\") {
			return
		}
		if strings.Contains(cmd, "http") || strings.Contains(cmd, "://") || seen[cmd] {
			return
		}
		seen[cmd] = true
		cmds = append(cmds, cmd)
	}
	for _, m := range autoQuoteRe.FindAllStringSubmatch(text, -1) {
		add(m[1])
	}
	for _, m := range autoBracketRe.FindAllStringSubmatch(text, -1) {
		parts := strings.FieldsFunc(m[1], func(r rune) bool { return r == '|' || r == '｜' })
		if len(parts) < 2 {
			continue
		}
		for _, p := range parts {
			add(p)
		}
	}
	if len(cmds) == 0 {
		return nil
	}
	if len(cmds) > maxAutoButtons {
		cmds = cmds[:maxAutoButtons]
	}
	buttons := make([]qmsg.Button, 0, len(cmds))
	for _, cmd := range cmds {
		buttons = append(buttons, qmsg.Command(cmd, cmd))
	}
	kb, err := parseKeyboard(qmsg.Keyboard(qmsg.Row(buttons...)))
	if err != nil {
		return nil
	}
	return kb
}

// parseKeyboard 解析 keyboard 消息段。
// 支持 {"id": "模板id"}、{"template_id": "..."}，
// 以及 {"content": "{\"rows\":[...]}"} / {"rows": "[...]"} 两种内联写法。
func parseKeyboard(seg message.Segment) (map[string]any, error) {
	for _, key := range []string{"id", "template_id"} {
		if id := strings.TrimSpace(seg.Data[key]); id != "" {
			return map[string]any{"id": id}, nil
		}
	}
	raw := strings.TrimSpace(seg.Data["content"])
	if raw == "" {
		raw = strings.TrimSpace(seg.Data["rows"])
	}
	if raw == "" {
		return nil, errors.New("keyboard 段缺少 id 或 content")
	}

	// 兼容直接传 rows 数组的写法。
	var rows []map[string]any
	if err := json.Unmarshal([]byte(raw), &rows); err == nil {
		return normalizeKeyboardRows(rows)
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		return nil, fmt.Errorf("解析 keyboard.content 失败: %w", err)
	}
	switch r := obj["rows"].(type) {
	case []any:
		for _, item := range r {
			switch row := item.(type) {
			case map[string]any:
				rows = append(rows, row)
			case []any:
				// 兼容 {"rows":[[按钮, 按钮]]} 的简写形式。
				rows = append(rows, map[string]any{"buttons": row})
			}
		}
	case nil:
		return nil, errors.New("keyboard.content 缺少 rows")
	default:
		return nil, fmt.Errorf("keyboard.content.rows 格式错误: %T", r)
	}
	return normalizeKeyboardRows(rows)
}

// normalizeKeyboardRows 校验并裁剪官方键盘限制：最多 5 行、每行最多 5 个按钮，
// 同时给缺失 id 的按钮按行列位置补一个同键盘内唯一的 id。
func normalizeKeyboardRows(rows []map[string]any) (map[string]any, error) {
	if len(rows) > maxKeyboardRows {
		rows = rows[:maxKeyboardRows]
	}
	outRows := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		rawButtons, ok := row["buttons"].([]any)
		if !ok {
			continue
		}
		if len(rawButtons) > maxKeyboardButtons {
			rawButtons = rawButtons[:maxKeyboardButtons]
		}
		buttons := make([]any, 0, len(rawButtons))
		for _, item := range rawButtons {
			if button, ok := item.(map[string]any); ok {
				buttons = append(buttons, button)
			}
		}
		if len(buttons) == 0 {
			continue
		}
		outRows = append(outRows, map[string]any{"buttons": buttons})
	}
	if len(outRows) == 0 {
		return nil, errors.New("keyboard 中没有有效的按钮")
	}
	ensureUniqueButtonIDs(outRows)
	return map[string]any{"content": map[string]any{"rows": outRows}}, nil
}

// ensureUniqueButtonIDs 给缺失 id 或重复 id 的按钮按行列位置重新编号，
// 官方要求同一键盘内按钮 id 唯一。
func ensureUniqueButtonIDs(rows []map[string]any) {
	seen := make(map[string]struct{})
	for i, row := range rows {
		rawButtons, _ := row["buttons"].([]any)
		for j, item := range rawButtons {
			button, ok := item.(map[string]any)
			if !ok {
				continue
			}
			id, _ := button["id"].(string)
			id = strings.TrimSpace(id)
			_, dup := seen[id]
			if id == "" || dup {
				id = fmt.Sprintf("btn-%d-%d", i, j)
				for {
					if _, dup = seen[id]; !dup {
						break
					}
					id += "_"
				}
			}
			seen[id] = struct{}{}
			button["id"] = id
		}
	}
}

// mergeKeyboard 合并多个键盘消息段。模板键盘优先保留第一个，
// 内联键盘则把按钮行拼在一起（仍受 5 行上限约束）。
func mergeKeyboard(prev, next map[string]any) map[string]any {
	if prev == nil {
		return next
	}
	if next == nil {
		return prev
	}
	prevContent, _ := prev["content"].(map[string]any)
	nextContent, _ := next["content"].(map[string]any)
	if prevContent == nil || nextContent == nil {
		// 任一是模板键盘时无法合并，保留先到的那个。
		return prev
	}
	prevRows, _ := prevContent["rows"].([]map[string]any)
	nextRows, _ := nextContent["rows"].([]map[string]any)
	rows := append(append([]map[string]any{}, prevRows...), nextRows...)
	if len(rows) > maxKeyboardRows {
		rows = rows[:maxKeyboardRows]
	}
	ensureUniqueButtonIDs(rows)
	return map[string]any{"content": map[string]any{"rows": rows}}
}

// musicCard 把 OneBot 的 music 段（message.CustomMusic）转换成
// 官方机器人可发送的 markdown 卡片与跳转按钮。
//
// 官方接口没有音乐卡片，无法复刻 QQ 音乐分享的悬浮播放窗；mp3 直链在
// QQ 里点击只会触发文件下载。因此优先使用插件提供的 qqmusic 字段
// （i.y.qq.com 播放页），点击即开始播放，不会下载文件。
//
// 封面以 markdown 图片形式写在卡片里：电脑端 QQ 会渲染，手机端不渲染
// （客户端限制）。不额外发图片消息，保持一次点歌只发一条消息。
func musicCard(seg message.Segment) (string, map[string]any) {
	title := strings.TrimSpace(seg.Data["title"])
	artist := strings.TrimSpace(seg.Data["content"])
	if artist == "" {
		artist = strings.TrimSpace(seg.Data["desc"])
	}
	page := strings.TrimSpace(seg.Data["url"])
	audio := strings.TrimSpace(seg.Data["audio"])
	cover := strings.TrimSpace(seg.Data["image"])
	// qqmusic 是 QQ 音乐 H5 播放页（形如 i.y.qq.com/v8/playsong.html?songmid=xxx）。
	play := strings.TrimSpace(seg.Data["qqmusic"])
	if !isHTTPURL(play) {
		play = ""
	}
	inQQMusic := play != ""
	if !inQQMusic && isHTTPURL(audio) {
		// 没有 QQ 音乐播放页时只能退回直链，此时点击会下载 mp3。
		play = audio
	}

	if title == "" {
		title = "音乐分享"
	}
	var sb strings.Builder
	sb.WriteString("## 🎵 ")
	sb.WriteString(sanitizeMarkdownText(title))
	if artist != "" {
		sb.WriteString("\n**歌手**：")
		sb.WriteString(sanitizeMarkdownText(artist))
	}
	// 封面写在 markdown 里：电脑端 QQ 会渲染，手机端不渲染（客户端限制）。
	// 这里不额外发图片消息，避免点歌变成两条消息。
	if strings.HasPrefix(cover, "https://") {
		sb.WriteString("\n\n![封面](")
		sb.WriteString(escapeMarkdownURL(cover))
		sb.WriteString(")")
	}

	var links []string
	if play != "" {
		links = append(links, "[▶ 点击播放]("+escapeMarkdownURL(play)+")")
	}
	if isHTTPURL(page) {
		links = append(links, "[歌曲页面]("+escapeMarkdownURL(page)+")")
	}
	if inQQMusic && isHTTPURL(audio) {
		// 有播放页时直链只作为显式的「下载」入口，避免误点。
		links = append(links, "[下载 MP3]("+escapeMarkdownURL(audio)+")")
	}
	if len(links) > 0 {
		sb.WriteString("\n\n")
		sb.WriteString(strings.Join(links, " · "))
	}

	// 按钮：优先 QQ 音乐播放页，其次歌曲页面，最后直链。
	target := play
	if target == "" {
		target = page
	}
	if target == "" {
		target = audio
	}
	var kb map[string]any
	if isHTTPURL(target) {
		row := qmsg.Row(qmsg.Link("▶ 点击播放", target))
		if isHTTPURL(page) && page != target {
			row = qmsg.Row(qmsg.Link("▶ 点击播放", target), qmsg.Link("歌曲页面", page))
		}
		if parsed, err := parseKeyboard(qmsg.Keyboard(row)); err == nil {
			kb = parsed
		}
	}
	return strings.TrimSpace(sb.String()), kb
}

// sanitizeMarkdownText 去掉标题中的换行，避免破坏 markdown 结构。
func sanitizeMarkdownText(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// escapeMarkdownURL 对 URL 中的括号做转义，避免提前结束 markdown 链接。
func escapeMarkdownURL(s string) string {
	return strings.NewReplacer("(", "%28", ")", "%29", " ", "%20").Replace(s)
}

var (
	mdHeadingRe = regexp.MustCompile(`(?m)^\s{0,3}#{1,6}\s*`)
	mdImageRe   = regexp.MustCompile(`!\[([^\]]*)\]\(([^)]+)\)`)
	mdLinkRe    = regexp.MustCompile(`\[([^\]]*)\]\(([^)]+)\)`)
)

// markdownToPlainText 在 markdown 发送失败时，把内容降级成纯文本。
func markdownToPlainText(s string) string {
	s = mdHeadingRe.ReplaceAllString(s, "")
	s = mdImageRe.ReplaceAllString(s, "$2")
	s = mdLinkRe.ReplaceAllString(s, "$1 $2")
	s = strings.NewReplacer("**", "", "__", "", "~~", "", "`", "").Replace(s)
	return strings.TrimSpace(s)
}

func (d *Driver) postText(ctx context.Context, kind, openid, content, passiveID string) (string, error) {
	body := map[string]any{"content": content, "msg_type": msgTypeText}
	if passiveID != "" {
		body["msg_id"] = passiveID
		body["msg_seq"] = d.nextMsgSeq()
	}
	rsp, _, err := d.apiRequest(ctx, http.MethodPost, messagePath(kind, openid), body)
	if err != nil {
		return "", err
	}
	return d.sentID(rsp)
}

// sentID 解析发送结果并累加「已发送消息数」。
func (d *Driver) sentID(rsp gjson.Result) (string, error) {
	id, err := messageIDOf(rsp)
	if err != nil {
		return "", err
	}
	d.sent.Add(1)
	return id, nil
}

// postMarkdown 以 msg_type=2 发送 markdown 消息，可选附带消息按钮。
// 官方要求 markdown 消息不能再传 content 字段。
// isNetworkError 判断是否为网络层错误（DNS/连接/超时等）。
// 这类错误与账号是否支持 markdown 无关，不应触发永久降级。
func isNetworkError(err error) bool {
	if err == nil {
		return false
	}
	var ne net.Error
	if errors.As(err, &ne) {
		return true
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		return true
	}
	msg := strings.ToLower(err.Error())
	for _, s := range []string{"dial tcp", "no such host", "connection refused", "connection reset", "i/o timeout", "timeout", "eof", "network is unreachable", "tls handshake", "server misbehaving"} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}

func (d *Driver) postMarkdown(ctx context.Context, kind, openid, content string, keyboard map[string]any, passiveID string) (string, error) {
	content = strings.TrimSpace(content)
	if content == "" {
		content = " "
	}
	if runes := []rune(content); len(runes) > maxMarkdownRunes {
		content = string(runes[:maxMarkdownRunes])
	}
	body := map[string]any{
		"msg_type": msgTypeMarkdown,
		"markdown": map[string]any{"content": content},
	}
	if keyboard != nil {
		body["keyboard"] = keyboard
	}
	if passiveID != "" {
		body["msg_id"] = passiveID
		body["msg_seq"] = d.nextMsgSeq()
	}
	rsp, _, err := d.apiRequest(ctx, http.MethodPost, messagePath(kind, openid), body)
	if err != nil {
		return "", err
	}
	return d.sentID(rsp)
}

func (d *Driver) postMedia(ctx context.Context, kind, openid string, media outMedia, passiveID string) (string, error) {
	upload := map[string]any{
		"file_type":    media.fileType,
		"srv_send_msg": false,
	}
	switch {
	case isHTTPURL(media.file):
		upload["url"] = media.file
	case strings.HasPrefix(media.file, "base64://"):
		upload["file_data"] = strings.TrimPrefix(media.file, "base64://")
	default:
		data, err := readLocalFile(media.file)
		if err != nil {
			return "", err
		}
		upload["file_data"] = base64.StdEncoding.EncodeToString(data)
	}
	if media.name != "" {
		upload["file_name"] = media.name
	}
	rsp, _, err := d.apiRequest(ctx, http.MethodPost, filesPath(kind, openid), upload)
	if err != nil {
		return "", err
	}
	fileInfo := rsp.Get("file_info").String()
	if fileInfo == "" {
		return "", fmt.Errorf("上传媒体未返回 file_info: %s", rsp.Raw)
	}
	body := map[string]any{
		"content":  " ",
		"msg_type": msgTypeMedia,
		"media":    map[string]string{"file_info": fileInfo},
	}
	if passiveID != "" {
		body["msg_id"] = passiveID
		body["msg_seq"] = d.nextMsgSeq()
	}
	rsp, _, err = d.apiRequest(ctx, http.MethodPost, messagePath(kind, openid), body)
	if err != nil {
		return "", err
	}
	return d.sentID(rsp)
}

func (d *Driver) nextMsgSeq() int {
	return int(d.msgSeq.Add(1))
}

func (d *Driver) apiRequest(ctx context.Context, method, path string, body any) (gjson.Result, int, error) {
	var payload []byte
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		if err != nil {
			return gjson.Result{}, 0, err
		}
	}
	for attempt := 0; attempt < 2; attempt++ {
		token, err := d.accessToken()
		if err != nil {
			return gjson.Result{}, 0, err
		}
		req, err := http.NewRequestWithContext(ctx, method, d.apiBase()+path, bytes.NewReader(payload))
		if err != nil {
			return gjson.Result{}, 0, err
		}
		req.Header.Set("Authorization", "QQBot "+token)
		req.Header.Set("X-Union-Appid", d.conf.AppID)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := d.http.Do(req)
		if err != nil {
			return gjson.Result{}, 0, err
		}
		b, readErr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if readErr != nil {
			return gjson.Result{}, resp.StatusCode, readErr
		}
		rsp := gjson.ParseBytes(b)
		if resp.StatusCode == http.StatusUnauthorized && attempt == 0 {
			// 401 不一定代表 token 失效，例如“接口访问源IP不在白名单”。
			// 只有 token/鉴权类错误才刷新，否则换 token 重试只会放大请求频率。
			if isTokenAuthError(rsp.Get("message").String()) {
				d.invalidateToken()
				continue
			}
		}
		if resp.StatusCode >= http.StatusMultipleChoices {
			msg := rsp.Get("message").String()
			if msg == "" {
				msg = strings.TrimSpace(string(b))
			}
			if msg == "" {
				msg = http.StatusText(resp.StatusCode)
			}
			return rsp, resp.StatusCode, fmt.Errorf("官方 API %s %s 返回 %d: %s", method, path, resp.StatusCode, msg)
		}
		return rsp, resp.StatusCode, nil
	}
	return gjson.Result{}, 0, errors.New("官方 API 鉴权失败")
}

// isTokenAuthError 判断 401 是否由 token/鉴权失败引起。
// 空消息按 token 失效处理，其他 401（如 IP 白名单）不应清空已缓存的 token。
func isTokenAuthError(msg string) bool {
	if msg == "" {
		return true
	}
	msg = strings.ToLower(msg)
	return strings.Contains(msg, "token") ||
		strings.Contains(msg, "鉴权") ||
		strings.Contains(msg, "令牌") ||
		strings.Contains(msg, "凭证") ||
		strings.Contains(msg, "认证")
}

func (d *Driver) apiBase() string {
	return strings.TrimRight(d.conf.APIBase, "/")
}

func messagePath(kind, openid string) string {
	if kind == "private" {
		return "/v2/users/" + url.PathEscape(openid) + "/messages"
	}
	return "/v2/groups/" + url.PathEscape(openid) + "/messages"
}

func filesPath(kind, openid string) string {
	if kind == "private" {
		return "/v2/users/" + url.PathEscape(openid) + "/files"
	}
	return "/v2/groups/" + url.PathEscape(openid) + "/files"
}

func messageIDOf(rsp gjson.Result) (string, error) {
	id := rsp.Get("id").String()
	if id == "" {
		id = rsp.Get("message_id").String()
	}
	if id == "" {
		return "", fmt.Errorf("官方 API 未返回消息 id: %s", rsp.Raw)
	}
	return id, nil
}

func success(data any) zero.APIResponse {
	b, err := json.Marshal(data)
	if err != nil {
		return zero.APIResponse{Status: "failed", Message: err.Error(), Wording: err.Error(), RetCode: 1000}
	}
	return zero.APIResponse{Status: "ok", Data: gjson.ParseBytes(b)}
}

func failure(code int64, msg string) zero.APIResponse {
	return zero.APIResponse{Status: "failed", Message: msg, Wording: msg, RetCode: code}
}

func parseSegments(v any) (message.Message, error) {
	switch m := v.(type) {
	case nil:
		return nil, errors.New("message 参数不能为空")
	case message.Message:
		return m, nil
	case *message.Message:
		if m == nil {
			return nil, errors.New("message 参数不能为空")
		}
		return *m, nil
	case message.Segment:
		return message.Message{m}, nil
	case []message.Segment:
		return message.Message(m), nil
	case string:
		return message.ParseMessage([]byte(m)), nil
	case json.RawMessage:
		return message.ParseMessage(m), nil
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Errorf("无法解析 message 参数(%T): %w", v, err)
		}
		segs := message.ParseMessage(b)
		if len(segs) == 0 {
			return nil, fmt.Errorf("无法解析 message 参数(%T)", v)
		}
		return segs, nil
	}
}

func paramInt64(p zero.Params, key string) int64 {
	v, ok := p[key]
	if !ok {
		return 0
	}
	switch n := v.(type) {
	case int64:
		return n
	case int:
		return int64(n)
	case int32:
		return int64(n)
	case uint64:
		return int64(n)
	case uint:
		return int64(n)
	case float64:
		return int64(n)
	case float32:
		return int64(n)
	case json.Number:
		i, _ := n.Int64()
		return i
	case string:
		i, _ := strconv.ParseInt(strings.TrimSpace(n), 10, 64)
		return i
	case fmt.Stringer:
		i, _ := strconv.ParseInt(n.String(), 10, 64)
		return i
	default:
		i, _ := strconv.ParseInt(fmt.Sprint(v), 10, 64)
		return i
	}
}

func paramString(p zero.Params, key string) string {
	v, ok := p[key]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

func isHTTPURL(s string) bool {
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")
}

func readLocalFile(file string) ([]byte, error) {
	path := file
	if strings.HasPrefix(path, "file://") {
		if u, err := url.Parse(path); err == nil && u.Path != "" {
			path = u.Path
			if unescaped, err := url.PathUnescape(path); err == nil {
				path = unescaped
			}
		}
		if runtime.GOOS == "windows" && len(path) >= 3 && path[0] == '/' && path[2] == ':' {
			path = path[1:]
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取本地媒体文件 %s 失败: %w", path, err)
	}
	return data, nil
}

func splitText(s string, max int) []string {
	runes := []rune(s)
	if len(runes) == 0 {
		return nil
	}
	if max <= 0 || len(runes) <= max {
		return []string{s}
	}
	chunks := make([]string, 0, len(runes)/max+1)
	for len(runes) > 0 {
		n := max
		if len(runes) < n {
			n = len(runes)
		}
		chunks = append(chunks, string(runes[:n]))
		runes = runes[n:]
	}
	return chunks
}

func truncateRunes(s string, max int) string {
	runes := []rune(s)
	if max <= 0 || len(runes) <= max {
		return s
	}
	return string(runes[:max]) + "\n…（内容过长，已截断）"
}
