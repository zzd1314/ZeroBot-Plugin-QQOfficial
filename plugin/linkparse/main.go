// Package linkparse 聚合链接解析: 群内发送抖音/快手/网易云音乐链接自动解析,
// 视频直发视频消息, 网易云以语音发送音乐文件。
// 哔哩哔哩链接由「b站链接解析」(bilibiliparse) 插件处理。
// 本插件默认禁用, 由群管理员「/启用 linkparse」按群开启。
package linkparse

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pkg/errors"
	"github.com/tidwall/gjson"

	ctrl "github.com/FloatTech/zbpctrl"
	"github.com/FloatTech/zbputils/control"
	"github.com/FloatTech/zbputils/ctxext"
	zero "github.com/wdvxdr1123/ZeroBot"
	"github.com/wdvxdr1123/ZeroBot/message"
)

const (
	// neteaseAPI 自建网易云音乐 API (NeteaseCloudMusicApi)
	neteaseAPI = "http://192.168.1.244:3000"
	pcUA       = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"
	phoneUA    = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Mobile/15E148 Safari/604.1"
	// awemeUA 抖音 App 客户端 UA (feed/play 接口要求)
	awemeUA  = "com.ss.android.ugc.aweme/110101 (Linux; U; Android 12; zh_CN; Pixel 6; Build/SQ3A.220705.004; Cronet/TTNetVersion:7b5e7b1c-2024-01-23-quic-aa8e2685-2024-02-23)"
	ksCookie = "did=web_7f8a9b0c1d2e3f4a5b6c7d8e9f0a1b2c"
)

var (
	limit = ctxext.NewLimiterManager(time.Second*10, 1)

	// 网易云: 完整链接 music.163.com/song?id=xxx (含 /#/ 旧格式) 与短链 163cn.tv/xxxx
	reNeteaseSong  = regexp.MustCompile(`(?:y\\?.)?music\.163\.com(?:/#)?\\?/song\\?\?id=(\d+)`)
	reNeteaseShort = regexp.MustCompile(`163cn\.tv\\?/[0-9A-Za-z]+`)
	// 抖音: 页面链接 www.douyin.com/video/{id} (含 iesdouyin/share) 与短链 v.douyin.com/xxx
	reDouyinPage  = regexp.MustCompile(`(?:www\.douyin\.com|www\.iesdouyin\.com)\\?/(?:share/)?(?:video|note)\\?/(\d+)`)
	reDouyinShort = regexp.MustCompile(`v\.douyin\.com\\?/[0-9A-Za-z]+`)
	// 快手: 页面链接 www.kuaishou.com/short-video/{id} 与短链 v.kuaishou.com/xxx
	reKuaishouPage  = regexp.MustCompile(`www\.kuaishou\.com\\?/(?:short-video|f)\\?/([0-9A-Za-z]+)`)
	reKuaishouShort = regexp.MustCompile(`v\.kuaishou\.com\\?/[0-9A-Za-z]+`)
	// reMode 解析模式 [文件|语音]: 查看/切换网易云音乐发送方式
	reMode = regexp.MustCompile(`^[/!!！]?解析模式(?:\s*(文件|语音))?$`)
	// reQuality 解析音质 [标准|较高|极高|无损|hires]: 查看/切换音乐下载音质
	reQuality = regexp.MustCompile(`^[/!!！]?解析音质(?:\s*(标准|较高|极高|无损|hires))?$`)

	// cookiePath 网易云登录凭证 (与 aicover 共享, 任一侧登录两侧生效)
	cookiePath = "data/netease_cookie.json"

	musicModePath string
)

func init() {
	en := control.AutoRegister(&ctrl.Options[*zero.Ctx]{
		DisableOnDefault:  true,
		Brief:             "聚合解析",
		Help:              "群内发送链接自动解析:\n- 抖音(v.douyin.com 或 douyin.com/video/..) → 标题+无水印视频, 图文发图\n- 快手(v.kuaishou.com 或 kuaishou.com/short-video/..) → 标题+视频\n- 网易云(music.163.com/song?id=.. 或 163cn.tv/..) → 歌曲信息+语音/文件\n- 解析模式: 查看; 解析模式 文件|语音: 切换音乐发送方式(群管/超管)\n- 解析音质: 查看; 解析音质 标准|较高|极高|无损|hires: 切换下载音质(群管/超管)\n- 哔哩哔哩由「b站链接解析」插件处理\n默认禁用, 群管理员发送「/启用 linkparse」开启, 「/禁用 linkparse」关闭\n超管发送「网易云登录」扫码解锁 VIP 歌曲 (与「AI翻唱」共享登录态)",
		PrivateDataFolder: "linkparse",
	})
	musicModePath = en.DataFolder() + "mode.json"
	// 网易云
	en.OnRegex(reNeteaseSong.String()).SetBlock(true).Limit(limit.LimitByGroup).
		Handle(func(ctx *zero.Ctx) { handleNetease(ctx, ctx.State["regex_matched"].([]string)[1]) })
	en.OnRegex(reNeteaseShort.String()).SetBlock(true).Limit(limit.LimitByGroup).
		Handle(func(ctx *zero.Ctx) {
			u := ctx.State["regex_matched"].([]string)[0]
			final, err := resolveShortURL("https://"+u, phoneUA)
			m := reNeteaseSong.FindStringSubmatch(final)
			if err != nil && m == nil { // 重定向失败且拿不到歌曲 id 才报错
				ctx.SendChain(message.Text("解析失败: 短链打开出错, ", err))
				return
			}
			if m == nil {
				ctx.SendChain(message.Text("解析失败: 短链不是歌曲链接, ", final))
				return
			}
			handleNetease(ctx, m[1])
		})
	// 抖音
	en.OnRegex(reDouyinPage.String()).SetBlock(true).Limit(limit.LimitByGroup).
		Handle(func(ctx *zero.Ctx) { handleDouyin(ctx, ctx.State["regex_matched"].([]string)[1]) })
	en.OnRegex(reDouyinShort.String()).SetBlock(true).Limit(limit.LimitByGroup).
		Handle(func(ctx *zero.Ctx) {
			u := ctx.State["regex_matched"].([]string)[0]
			final, err := resolveShortURL("https://"+u, phoneUA)
			m := reDouyinPage.FindStringSubmatch(final)
			if err != nil && m == nil { // 末跳 DNS 偶发失败时 Location 链已含作品 id, 仍可继续
				ctx.SendChain(message.Text("解析失败: 短链打开出错, ", err))
				return
			}
			if m == nil {
				ctx.SendChain(message.Text("解析失败: 短链不是抖音作品链接, ", final))
				return
			}
			handleDouyin(ctx, m[1])
		})
	// 快手
	en.OnRegex(reKuaishouPage.String()).SetBlock(true).Limit(limit.LimitByGroup).
		Handle(func(ctx *zero.Ctx) { handleKuaishou(ctx, ctx.State["regex_matched"].([]string)[1]) })
	en.OnRegex(reKuaishouShort.String()).SetBlock(true).Limit(limit.LimitByGroup).
		Handle(func(ctx *zero.Ctx) {
			u := ctx.State["regex_matched"].([]string)[0]
			final, err := resolveShortURL("https://"+u, phoneUA)
			m := reKuaishouPage.FindStringSubmatch(final)
			if err != nil && m == nil {
				ctx.SendChain(message.Text("解析失败: 短链打开出错, ", err))
				return
			}
			if m == nil {
				ctx.SendChain(message.Text("解析失败: 短链不是快手作品链接, ", final))
				return
			}
			handleKuaishou(ctx, m[1])
		})
	// 解析模式: 查看/切换音乐发送方式 (语音/文件)
	en.OnRegex(reMode.String()).SetBlock(true).
		Handle(func(ctx *zero.Ctx) { handleMode(ctx) })
	// 解析音质: 查看/切换音乐下载音质
	en.OnRegex(reQuality.String()).SetBlock(true).
		Handle(func(ctx *zero.Ctx) { handleQuality(ctx) })
	// 网易云登录/登出 (仅超管): 裸注册绕过引擎群级禁用门控,
	// 保证插件未启用的群也能先登录解锁 VIP
	zero.OnRegex(`^[/!!！]?网易云登录$`, zero.SuperUserPermission).SetBlock(true).
		Handle(func(ctx *zero.Ctx) { handleNeteaseLogin(ctx) })
	zero.OnRegex(`^[/!!！]?网易云登出$`, zero.SuperUserPermission).SetBlock(true).
		Handle(func(ctx *zero.Ctx) { handleNeteaseLogout(ctx) })
}

// ---------- DNS 兜底 ----------
// 本机若仅有虚拟网卡 DNS (如 114.114.114.114) 对部分 CDN 域名会间歇性返回
// NXDOMAIN (Go resolver 收到 NXDOMAIN 即报 no such host, 不再尝试备用 DNS)。
// 这里统一为插件的出站请求提供兜底: 系统解析失败时改用公共 DNS 重查再拨号。

// linkDialer 底层拨号器
var linkDialer = &net.Dialer{Timeout: time.Second * 5}

// fallbackLookup 用公共 DNS (阿里 223.5.5.5, 腾讯 119.29.29.29) 依次重查
func fallbackLookup(ctx context.Context, host string) ([]net.IPAddr, error) {
	for _, server := range []string{"223.5.5.5:53", "119.29.29.29:53"} {
		r := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			d := net.Dialer{Timeout: time.Second * 3}
			return d.DialContext(ctx, network, server)
		}}
		if ips, err := r.LookupIPAddr(ctx, host); err == nil && len(ips) > 0 {
			return ips, nil
		}
	}
	return nil, errors.New("DNS 兜底解析失败")
}

// linkTransport 带 DNS 兜底的共享传输层
var linkTransport = &http.Transport{
	Proxy: http.ProxyFromEnvironment,
	DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return linkDialer.DialContext(ctx, network, addr)
		}
		if net.ParseIP(host) != nil { // 已是 IP, 直接拨号
			return linkDialer.DialContext(ctx, network, addr)
		}
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil || len(ips) == 0 { // 系统 DNS 失败 → 公共 DNS 兜底
			ips, err = fallbackLookup(ctx, host)
			if err != nil {
				return nil, err
			}
		}
		var lastErr error
		for _, ip := range ips {
			conn, e := linkDialer.DialContext(ctx, network, net.JoinHostPort(ip.IP.String(), port))
			if e == nil {
				return conn, nil
			}
			lastErr = e
		}
		return nil, lastErr
	},
}

// resolveShortURL 跟随短链重定向, 返回最终 URL (最多 5 跳)。
// 中途请求失败时同样返回已重定向到的 URL, 供调用方尝试提取作品 id。
func resolveShortURL(u string, ua string) (final string, err error) {
	client := &http.Client{Timeout: time.Second * 15, Transport: linkTransport, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	final = u
	for i := 0; i < 5; i++ {
		var req *http.Request
		req, err = http.NewRequest(http.MethodGet, final, nil)
		if err != nil {
			return final, err
		}
		req.Header.Set("User-Agent", ua)
		var resp *http.Response
		resp, err = client.Do(req)
		if err != nil {
			return final, err
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		if resp.StatusCode < 300 || resp.StatusCode >= 400 {
			return final, nil
		}
		loc := resp.Header.Get("Location")
		if loc == "" {
			return final, nil
		}
		ref, perr := req.URL.Parse(loc)
		if perr != nil {
			return final, nil
		}
		final = ref.String()
	}
	return final, nil
}

// followRedirects GET 跟随全部重定向, 返回最终请求 URL
func followRedirects(u string, ua string) (final string, err error) {
	client := &http.Client{Timeout: time.Second * 20, Transport: linkTransport}
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", ua)
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	final = resp.Request.URL.String()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	return final, nil
}

// handleDouyin 解析抖音作品: id 为作品号。
// 走移动端 feed 接口 (免签名); 网页分享接口已改前端渲染拿不到数据,
// iteminfo 接口返回 encrypt_data_miss 需加密签名, 均不可用。
func handleDouyin(ctx *zero.Ctx, id string) {
	data, err := webGet("https://aweme.snssdk.com/aweme/v1/feed/?aweme_id="+id, awemeUA)
	if err != nil {
		ctx.SendChain(message.Text("解析失败: 打开抖音接口出错, ", err))
		return
	}
	item := gjson.GetBytes(data, "aweme_list.0")
	if !item.Exists() {
		ctx.SendChain(message.Text("解析失败: 作品不存在或已被删除"))
		return
	}
	desc := item.Get("desc").String()
	author := item.Get("author.nickname").String()
	info := "抖音"
	if desc != "" {
		info += "\n标题: " + desc
	}
	if author != "" {
		info += "\n作者: " + author
	}
	// 图文作品
	imgs := item.Get("images")
	if imgs.IsArray() {
		msg := []message.Segment{message.Text(info, " (图文)")}
		n := 0
		imgs.ForEach(func(_, img gjson.Result) bool {
			u := img.Get("url_list.0").String()
			if u != "" && n < 9 {
				msg = append(msg, message.Image(u))
				n++
			}
			return n < 9
		})
		ctx.SendChain(msg...)
		return
	}
	// 视频作品: uri 拼 play 接口无水印直链 (302 到 CDN), 备用 url_list[0]
	uri := item.Get("video.play_addr.uri").String()
	play := ""
	if uri != "" {
		play = "https://aweme.snssdk.com/aweme/v1/play/?video_id=" + uri + "&ratio=1080p&line=0"
	} else {
		play = item.Get("video.play_addr.url_list.0").String()
	}
	if play == "" {
		ctx.SendChain(message.Text(info, "\n未能获取视频地址, 作品可能已下架"))
		return
	}
	final, err := followRedirects(play, awemeUA)
	if err != nil {
		ctx.SendChain(message.Text(info, "\n获取视频直链失败: ", err))
		return
	}
	ctx.SendChain(message.Text(info), message.Video(final))
}

// handleKuaishou 解析快手作品 (GraphQL 接口)
func handleKuaishou(ctx *zero.Ctx, id string) {
	body := `{"operationName":"visionVideoDetail","variables":{"photoId":"` + id +
		`","page":"shortVideo","webPageArea":"shortVideo"},"query":"query visionVideoDetail($photoId: String, $page: String, $webPageArea: String) { visionVideoDetail(photoId: $photoId, page: $page, webPageArea: $webPageArea) { status type photo { id caption photoUrl realUrl } author { name } } }"}`
	data, err := webPostJSON("https://www.kuaishou.com/graphql", body)
	if err != nil {
		ctx.SendChain(message.Text("解析失败: 打开快手接口出错, ", err))
		return
	}
	p := gjson.GetBytes(data, "data.visionVideoDetail.photo")
	if !p.Exists() {
		ctx.SendChain(message.Text("解析失败: 作品不存在或接口已变更"))
		return
	}
	caption := p.Get("caption").String()
	author := p.Get("author.name").String()
	info := "快手"
	if caption != "" {
		info += "\n标题: " + caption
	}
	if author != "" {
		info += "\n作者: " + author
	}
	videoURL := p.Get("realUrl").String()
	if videoURL == "" {
		videoURL = p.Get("photoUrl").String()
	}
	if videoURL == "" {
		ctx.SendChain(message.Text(info, "\n未能获取视频地址, 作品可能已下架"))
		return
	}
	ctx.SendChain(message.Text(info), message.Video(videoURL))
}

// handleNetease 解析网易云音乐: 歌曲信息 + 语音发送
func handleNetease(ctx *zero.Ctx, songID string) {
	detail, err := webGet(neteaseAPI+"/song/detail?ids="+songID, pcUA)
	if err != nil {
		ctx.SendChain(message.Text("解析失败: 连接网易云 API 出错, ", err))
		return
	}
	song := gjson.GetBytes(detail, "songs.0")
	if !song.Exists() {
		ctx.SendChain(message.Text("解析失败: 未找到歌曲 ", songID))
		return
	}
	name := song.Get("name").String()
	artist := ""
	song.Get("ar").ForEach(func(_, a gjson.Result) bool {
		if artist != "" {
			artist += "/"
		}
		artist += a.Get("name").String()
		return true
	})
	album := song.Get("al.name").String()
	info := "网易云音乐\n歌曲: " + name
	if artist != "" {
		info += "\n歌手: " + artist
	}
	if album != "" {
		info += "\n专辑: " + album
	}
	level := getMusicQuality(ctx)
	urlReq := neteaseAPI + "/song/url/v1?id=" + songID + "&level=" + level
	if c := loadNeteaseCookie(); c != nil && c.Cookie != "" {
		urlReq += "&cookie=" + url.QueryEscape(c.Cookie)
	}
	urlData, err := webGet(urlReq, pcUA)
	if err != nil {
		ctx.SendChain(message.Text(info, "\n获取播放地址出错: ", err))
		return
	}
	murl := gjson.GetBytes(urlData, "data.0.url").String()
	if murl == "" {
		ctx.SendChain(message.Text(info, "\n未获取到播放地址 (歌曲可能为 VIP 或无版权)\n超级用户可发送「网易云登录」扫码解锁 VIP"))
		return
	}
	// 实际音质可能与请求不同 (账号权限/歌曲版权), 提示用户
	if real := gjson.GetBytes(urlData, "data.0.level").String(); real != "" && real != level {
		if rn := qualityNames[real]; rn != "" {
			info += "\n实际音质: " + rn + " (账号权限或歌曲不支持更高音质)"
		}
	}
	if getMusicMode(ctx) == "file" {
		fname := name
		if artist != "" {
			fname = artist + " - " + name
		}
		ext := gjson.GetBytes(urlData, "data.0.type").String()
		if ext == "" {
			ext = "mp3"
		}
		ctx.SendChain(message.Text(info), message.File(murl, fname+"."+ext))
		return
	}
	ctx.SendChain(message.Text(info), message.Record(murl))
}

// ---------- 会话级解析配置 (发送方式/音质, 按群持久化于 mode.json) ----------

var sessionMu sync.Mutex

// sessionCfg 单个会话的解析配置
type sessionCfg struct {
	Mode    string `json:"mode,omitempty"`    // record | file
	Quality string `json:"quality,omitempty"` // standard|higher|exhigh|lossless|hires
}

// qualityNames 音质参数与中文名
var qualityNames = map[string]string{
	"standard": "标准",
	"higher":   "较高",
	"exhigh":   "极高",
	"lossless": "无损",
	"hires":    "Hi-Res",
}

// modeText 发送方式的中文显示名
func modeText(mode string) string {
	if mode == "file" {
		return "文件"
	}
	return "语音"
}

// loadSessions 读取全部会话配置 (兼容旧版 map[string]string 格式)
func loadSessions() map[string]sessionCfg {
	m := map[string]sessionCfg{}
	data, err := os.ReadFile(musicModePath)
	if err != nil {
		return m
	}
	if json.Unmarshal(data, &m) == nil {
		return m
	}
	old := map[string]string{}
	if json.Unmarshal(data, &old) == nil {
		for k, v := range old {
			m[k] = sessionCfg{Mode: v}
		}
	}
	return m
}

// saveSessions 持久化全部会话配置
func saveSessions(m map[string]sessionCfg) error {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(musicModePath, data, 0o644)
}

// getMusicMode 读取会话的音乐发送模式: "record"(默认) 或 "file"
func getMusicMode(ctx *zero.Ctx) string {
	key := strconv.FormatInt(ctx.Event.GroupID, 10)
	sessionMu.Lock()
	defer sessionMu.Unlock()
	return loadSessions()[key].Mode
}

// setMusicMode 设置并持久化会话的音乐发送模式
func setMusicMode(ctx *zero.Ctx, mode string) error {
	key := strconv.FormatInt(ctx.Event.GroupID, 10)
	sessionMu.Lock()
	defer sessionMu.Unlock()
	m := loadSessions()
	c := m[key]
	c.Mode = mode
	m[key] = c
	return saveSessions(m)
}

// getMusicQuality 读取会话的音乐音质, 默认 standard
func getMusicQuality(ctx *zero.Ctx) string {
	key := strconv.FormatInt(ctx.Event.GroupID, 10)
	sessionMu.Lock()
	defer sessionMu.Unlock()
	if q := loadSessions()[key].Quality; q != "" {
		return q
	}
	return "standard"
}

// setMusicQuality 设置并持久化会话的音乐音质
func setMusicQuality(ctx *zero.Ctx, q string) error {
	key := strconv.FormatInt(ctx.Event.GroupID, 10)
	sessionMu.Lock()
	defer sessionMu.Unlock()
	m := loadSessions()
	c := m[key]
	c.Quality = q
	m[key] = c
	return saveSessions(m)
}

// handleMode 解析模式: 查看当前模式; 带参数时切换 (群聊限群管/超管, 私聊不限)
func handleMode(ctx *zero.Ctx) {
	m := ctx.State["regex_matched"].([]string)
	cur := getMusicMode(ctx)
	if len(m) < 2 || m[1] == "" {
		ctx.SendChain(message.Text("当前音乐发送模式: ", modeText(cur),
			"\n发送「解析模式 文件」或「解析模式 语音」切换"))
		return
	}
	// 群聊写操作限管理员/超管; 私聊直接放行
	if ctx.Event.GroupID != 0 && !zero.AdminPermission(ctx) {
		ctx.SendChain(message.Text("切换音乐发送模式需要群管理员或超级用户"))
		return
	}
	newMode := "record"
	if m[1] == "文件" {
		newMode = "file"
	}
	if newMode == cur {
		ctx.SendChain(message.Text("当前已是", modeText(newMode), "模式, 无需切换"))
		return
	}
	if err := setMusicMode(ctx, newMode); err != nil {
		ctx.SendChain(message.Text("切换失败: ", err))
		return
	}
	ctx.SendChain(message.Text("已切换为", modeText(newMode), "模式"))
}

// handleQuality 解析音质: 查看当前音质; 带参数时切换 (群聊限群管/超管, 私聊不限)
func handleQuality(ctx *zero.Ctx) {
	m := ctx.State["regex_matched"].([]string)
	cur := getMusicQuality(ctx)
	if len(m) < 2 || m[1] == "" {
		ctx.SendChain(message.Text("当前音乐音质: ", qualityNames[cur],
			"\n发送「解析音质 标准|较高|极高|无损|hires」切换"))
		return
	}
	// 群聊写操作限管理员/超管; 私聊直接放行
	if ctx.Event.GroupID != 0 && !zero.AdminPermission(ctx) {
		ctx.SendChain(message.Text("切换音乐音质需要群管理员或超级用户"))
		return
	}
	newQ := ""
	for k, name := range qualityNames {
		if name == m[1] || strings.EqualFold(k, m[1]) {
			newQ = k
			break
		}
	}
	if newQ == "" {
		newQ = "standard"
	}
	if newQ == cur {
		ctx.SendChain(message.Text("当前已是", qualityNames[newQ], "音质, 无需切换"))
		return
	}
	if err := setMusicQuality(ctx, newQ); err != nil {
		ctx.SendChain(message.Text("切换失败: ", err))
		return
	}
	ctx.SendChain(message.Text("已切换为", qualityNames[newQ], "音质"))
}

// ---------- 网易云扫码登录 ----------

// svcConfigPaths SVC Fusion 配置文件候选路径 (aicover 翻唱服务共用登录态)
var svcConfigPaths = []string{
	`D:\Program Files\SVC Fusion\project\aicover_config.json`,
	`C:\Program Files\SVC Fusion\project\aicover_config.json`,
	filepath.Join("project", "aicover_config.json"),
}

// extractMUSICU 从完整 cookie 串提取 MUSIC_U=xxx 片段
func extractMUSICU(cookie string) string {
	i := strings.Index(cookie, "MUSIC_U=")
	if i < 0 {
		return ""
	}
	s := cookie[i:]
	if j := strings.IndexByte(s, ';'); j >= 0 {
		s = s[:j]
	}
	return s
}

// syncSvcCookie 把 MUSIC_U cookie 写入 SVC Fusion 配置的 netease.cookie 字段。
// 翻唱服务的登录状态查询实时读盘 (即时生效), 歌曲下载走内存缓存 (重启翻唱服务后生效)。
func syncSvcCookie(musicU string) {
	for _, p := range svcConfigPaths {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var cfg map[string]interface{}
		if json.Unmarshal(data, &cfg) != nil || cfg == nil {
			continue
		}
		net, ok := cfg["netease"].(map[string]interface{})
		if !ok {
			net = map[string]interface{}{}
		}
		if old, _ := net["cookie"].(string); old == musicU {
			return
		}
		net["cookie"] = musicU
		cfg["netease"] = net
		buf := &bytes.Buffer{}
		enc := json.NewEncoder(buf)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", "    ")
		if enc.Encode(cfg) != nil {
			continue
		}
		if err := os.WriteFile(p, buf.Bytes(), 0o644); err == nil {
			return
		}
	}
}

// neteaseCookie 存储扫码登录后的网易云凭证
type neteaseCookie struct {
	Cookie    string `json:"cookie"` // 完整 cookie 串 (含 MUSIC_U)
	Nickname  string `json:"nickname"`
	LoginTime int64  `json:"login_time"`
}

func loadNeteaseCookie() *neteaseCookie {
	c := &neteaseCookie{}
	if data, err := os.ReadFile(cookiePath); err == nil {
		_ = json.Unmarshal(data, c)
	}
	return c
}

func saveNeteaseCookie(c *neteaseCookie) error {
	if err := os.MkdirAll(filepath.Dir(cookiePath), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(cookiePath, data, 0o644)
}

// neteaseTS 当前毫秒时间戳 (网易云 API 防缓存参数)
func neteaseTS() string {
	return strconv.FormatInt(time.Now().UnixMilli(), 10)
}

// neteaseQRKey 获取登录二维码 unikey
func neteaseQRKey() (string, error) {
	data, err := webGet(neteaseAPI+"/login/qr/key?timestamp="+neteaseTS(), pcUA)
	if err != nil {
		return "", err
	}
	if code := gjson.GetBytes(data, "code").Int(); code != 200 {
		return "", errors.Errorf("获取key失败 code=%d", code)
	}
	key := gjson.GetBytes(data, "data.unikey").String()
	if key == "" {
		return "", errors.New("API 未返回二维码 key")
	}
	return key, nil
}

// neteaseQRCreate 生成二维码, 返回 PNG base64
func neteaseQRCreate(key string) (string, error) {
	data, err := webGet(neteaseAPI+"/login/qr/create?key="+url.QueryEscape(key)+"&qrimg=true&timestamp="+neteaseTS(), pcUA)
	if err != nil {
		return "", err
	}
	qrimg := gjson.GetBytes(data, "data.qrimg").String()
	// qrimg 为 data:image/png;base64,xxx 形式
	if i := strings.Index(qrimg, "base64,"); i >= 0 {
		qrimg = qrimg[i+7:]
	}
	if qrimg == "" {
		return "", errors.New("API 未返回二维码图片")
	}
	return qrimg, nil
}

// neteaseQRCheck 轮询扫码状态: 800 过期 / 801 待扫码 / 802 已扫码待确认 / 803 已登录
// 轮询请求携带 PC 客户端身份 cookie, 规避风控码 8821
func neteaseQRCheck(key string) (code int64, cookie string, err error) {
	data, err := webGetHeaders(neteaseAPI+"/login/qr/check?key="+url.QueryEscape(key)+"&timestamp="+neteaseTS(),
		map[string]string{"Cookie": "os=pc; appver=8.9.75"}, pcUA)
	if err != nil {
		return 0, "", err
	}
	code = gjson.GetBytes(data, "code").Int()
	cookie = gjson.GetBytes(data, "cookie").String()
	return code, cookie, nil
}

// handleNeteaseLogin 扫码登录网易云 (仅超管): 发二维码 → 轮询状态 → 保存凭证
func handleNeteaseLogin(ctx *zero.Ctx) {
	key, err := neteaseQRKey()
	if err != nil {
		ctx.SendChain(message.Text("生成登录二维码失败: ", err))
		return
	}
	qrB64, err := neteaseQRCreate(key)
	if err != nil {
		ctx.SendChain(message.Text("生成登录二维码失败: ", err))
		return
	}
	// base64 直传: NapCat 对 file:// 本机路径解析不稳定 (ENOENT)
	ctx.SendChain(message.Text("请使用网易云音乐 APP 扫码登录 (5 分钟内有效):"),
		message.Image("base64://"+qrB64))
	scanned, hinted := false, false
	var scannedAt time.Time
	deadline := time.Now().Add(5 * time.Minute)
	for time.Now().Before(deadline) {
		time.Sleep(2 * time.Second)
		code, cookie, err := neteaseQRCheck(key)
		if err != nil {
			continue
		}
		switch code {
		case 802:
			if !scanned {
				scanned = true
				scannedAt = time.Now()
				ctx.SendChain(message.Text("已扫码, 请在手机上确认登录"))
			} else if !hinted && time.Since(scannedAt) > 90*time.Second {
				// 网易云偶发确认不生效 (状态一直停在已扫码), 提示重试
				hinted = true
				ctx.SendChain(message.Text("仍未收到确认结果, 请在手机上重新确认; 若多次无反应请重发「网易云登录」换一张二维码"))
			}
		case 803:
			if cookie == "" || !strings.Contains(cookie, "MUSIC_U=") {
				ctx.SendChain(message.Text("登录完成但未获取到登录凭证, 请重新发送「网易云登录」重试"))
				return
			}
			nick := ""
			if st, e := webGetHeaders(neteaseAPI+"/login/status?timestamp="+neteaseTS(), map[string]string{"Cookie": cookie}, pcUA); e == nil {
				nick = gjson.GetBytes(st, "data.profile.nickname").String()
			}
			c := &neteaseCookie{Cookie: cookie, Nickname: nick, LoginTime: time.Now().Unix()}
			if err := saveNeteaseCookie(c); err != nil {
				ctx.SendChain(message.Text("登录成功但保存凭证失败: ", err))
				return
			}
			// 同步给 aicover 翻唱服务, 免去二次扫码
			if mu := extractMUSICU(cookie); mu != "" {
				syncSvcCookie(mu)
			}
			if nick != "" {
				ctx.SendChain(message.Text("网易云登录成功: ", nick, ", VIP 歌曲已解锁"))
			} else {
				ctx.SendChain(message.Text("网易云登录成功, VIP 歌曲已解锁"))
			}
			return
		case 800:
			ctx.SendChain(message.Text("二维码已过期, 请重新发送「网易云登录」"))
			return
		}
	}
	ctx.SendChain(message.Text("等待超时, 未收到登录成功结果, 请重发「网易云登录」重试"))
}

// handleNeteaseLogout 退出网易云登录 (仅超管)
func handleNeteaseLogout(ctx *zero.Ctx) {
	c := loadNeteaseCookie()
	if c == nil || c.Cookie == "" {
		ctx.SendChain(message.Text("当前未登录网易云"))
		return
	}
	// 尽力而为调注销接口
	_, _ = webGetHeaders(neteaseAPI+"/logout?timestamp="+neteaseTS(), map[string]string{"Cookie": c.Cookie}, pcUA)
	if err := os.Remove(cookiePath); err != nil && !os.IsNotExist(err) {
		ctx.SendChain(message.Text("清除本地凭证失败: ", err))
		return
	}
	// 同步清除 aicover 翻唱服务的登录态
	syncSvcCookie("")
	ctx.SendChain(message.Text("已退出网易云登录"))
}

// webGet GET 请求并返回响应体
func webGet(u string, ua string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", ua)
	client := &http.Client{Timeout: time.Second * 20, Transport: linkTransport}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}

// webGetHeaders GET 请求 (带自定义 headers, 如登录 cookie) 并返回响应体
func webGetHeaders(u string, headers map[string]string, ua string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", ua)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	client := &http.Client{Timeout: time.Second * 20, Transport: linkTransport}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}

// webPostJSON POST JSON 请求 (带快手所需 Referer/Cookie), 返回响应体
func webPostJSON(u string, body string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodPost, u, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", pcUA)
	req.Header.Set("Referer", "https://www.kuaishou.com/")
	req.Header.Set("Cookie", ksCookie)
	client := &http.Client{Timeout: time.Second * 20, Transport: linkTransport}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}
