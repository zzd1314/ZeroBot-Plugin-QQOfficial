// Package music 整合多平台音乐点播能力
package music

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	ctrl "github.com/FloatTech/zbpctrl"
	"github.com/FloatTech/zbputils/control"
	"github.com/FloatTech/zbputils/ctxext"
	"github.com/guohuiyuan/music-lib/kugou"
	"github.com/guohuiyuan/music-lib/kuwo"
	"github.com/guohuiyuan/music-lib/migu"
	"github.com/guohuiyuan/music-lib/model"
	"github.com/guohuiyuan/music-lib/netease"
	"github.com/guohuiyuan/music-lib/qq"
	"github.com/pkg/errors"
	zero "github.com/wdvxdr1123/ZeroBot"
	"github.com/wdvxdr1123/ZeroBot/message"

	"github.com/FloatTech/ZeroBot-Plugin/driver/official/qmsg"
	"github.com/FloatTech/ZeroBot-Plugin/driver/selector"
)

const (
	// maxPickSongs 是一次点歌最多给出的候选数量（官方键盘一行最多 5 个按钮）。
	maxPickSongs = 5
	// pickTTL 是候选列表的有效期，过期后需要重新点歌。
	pickTTL = 3 * time.Minute
)

// platform 描述一个音乐平台的搜索与播放链接构造方式。
type platform struct {
	search func(keyword string) ([]model.Song, error)
	detail func(song *model.Song) (message.Segment, error)
}

var platformMap = map[string]platform{
	"咪咕": {search: migu.Search, detail: detailMigu},
	"酷我": {search: kuwo.Search, detail: detailKuwo},
	"酷狗": {search: kugou.Search, detail: detailKugou},
	"网易": {search: netease.Search, detail: detailNetease},
	"qq": {search: qq.Search, detail: detailQQ},
	"":   {search: kuwo.Search, detail: detailKuwo}, // 默认点歌指向酷我
}

// pick 保存某个用户最近一次点歌的候选结果，等待「选歌N」。
type pick struct {
	pf    platform
	songs []model.Song
	at    time.Time
}

// picks 以「群号:用户号」为键缓存候选列表，避免不同人的点歌互相覆盖。
var picks sync.Map

func init() {
	en := control.AutoRegister(&ctrl.Options[*zero.Ctx]{
		DisableOnDefault: false,
		Brief:            "点歌",
		Help: "- 点歌[xxx] (默认酷我, 直接播第一首)\n" +
			"- 多选点歌[xxx] (列出前5首, 再回复「选歌<数字>」)\n" +
			"- 网易点歌[xxx]\n" +
			"- 酷我点歌[xxx]\n" +
			"- 酷狗点歌[xxx]\n" +
			"- 咪咕点歌[xxx]\n" +
			"- qq点歌[xxx]\n" +
			"- 选歌<数字> (从最近一次「多选点歌」的候选里挑一首)\n",
	})
	// 多选点歌要注册在「点歌」之前：两者的正则都能匹配以「多选点歌」开头的文本，
	// 先出现的匹配器先执行并 SetBlock，避免被「点歌」分支当成未知平台。
	en.OnRegex(`^(.{0,2})多选点歌\s?(.{1,25})$`).SetBlock(true).Limit(ctxext.LimitByUser).
		Handle(func(ctx *zero.Ctx) {
			matches := ctx.State["regex_matched"].([]string)
			pointSong(ctx, matches[1], matches[2], true)
		})
	en.OnRegex(`^(.{0,2})点歌\s?(.{1,25})$`).SetBlock(true).Limit(ctxext.LimitByUser).
		Handle(func(ctx *zero.Ctx) {
			matches := ctx.State["regex_matched"].([]string)
			// 「多选」两个字会被 .{0,2} 当成平台前缀，这里再兜一次底。
			if matches[1] == "多选" {
				pointSong(ctx, "", matches[2], true)
				return
			}
			pointSong(ctx, matches[1], matches[2], false)
		})
	en.OnRegex(`^选歌\s?(\d{1,2})$`).SetBlock(true).Limit(ctxext.LimitByUser).
		Handle(chooseSong)
}

// pointSong 搜索关键词并发送歌曲卡片。
//
// multi 为 false 时保持老行为，直接播第一首；为 true 时（「多选点歌」）
// 把前 maxPickSongs 首列出来缓存，等待用户回复「选歌N」。
func pointSong(ctx *zero.Ctx, platformPrefix, keyword string, multi bool) {
	platformPrefix = strings.TrimSpace(platformPrefix)
	keyword = strings.TrimSpace(keyword)

	pf, ok := platformMap[platformPrefix]
	if !ok {
		ctx.SendChain(message.Text("不支持的点播平台：", platformPrefix))
		return
	}

	songs, err := pf.search(keyword)
	if err != nil {
		ctx.SendChain(message.Text("点歌失败：", err))
		return
	}
	if len(songs) == 0 {
		ctx.SendChain(message.Text("没找到相关歌曲：", keyword))
		return
	}

	if !multi || len(songs) == 1 {
		seg, err := pf.detail(&songs[0])
		if err != nil {
			ctx.SendChain(message.Text("点歌失败：", err))
			return
		}
		ctx.SendChain(seg)
		return
	}

	if len(songs) > maxPickSongs {
		songs = songs[:maxPickSongs]
	}
	prunePicks()
	picks.Store(pickKey(ctx), pick{pf: pf, songs: songs, at: time.Now()})
	ctx.SendChain(pickMessage(keyword, songs)...)
}

// chooseSong 从最近一次点歌的候选里按序号挑一首。
func chooseSong(ctx *zero.Ctx) {
	matches := ctx.State["regex_matched"].([]string)
	n, err := strconv.Atoi(matches[1])
	if err != nil {
		ctx.SendChain(message.Text("序号不对，请发送「选歌1」这样的格式"))
		return
	}
	key := pickKey(ctx)
	v, ok := picks.Load(key)
	if !ok {
		ctx.SendChain(message.Text("没有待选的歌曲，请先发送「多选点歌<歌名>」"))
		return
	}
	p := v.(pick)
	if time.Since(p.at) > pickTTL {
		picks.Delete(key)
		ctx.SendChain(message.Text("候选列表已过期，请重新发送「点歌<歌名>」"))
		return
	}
	if n < 1 || n > len(p.songs) {
		ctx.SendChain(message.Text(fmt.Sprintf("序号需要在 1~%d 之间", len(p.songs))))
		return
	}
	seg, err := p.pf.detail(&p.songs[n-1])
	if err != nil {
		ctx.SendChain(message.Text("点歌失败：", err))
		return
	}
	ctx.SendChain(seg)
}

// pickMessage 生成候选列表：文本 + （官方机器人时）序号按钮。
//
// QQ 官方机器人的消息按钮只能挂在 markdown 消息上，驱动会把这里的文本
// 升级成 markdown；个人 QQ（OneBot）模式不发送 keyboard 段，避免不支持的
// 消息段导致整条消息发送失败。
func pickMessage(keyword string, songs []model.Song) message.Message {
	var sb strings.Builder
	fmt.Fprintf(&sb, "「%s」找到 %d 首，回复「选歌+序号」或点下面的按钮：\n", keyword, len(songs))
	for i, s := range songs {
		fmt.Fprintf(&sb, "%d. %s", i+1, s.Name)
		if s.Artist != "" {
			sb.WriteString(" - ")
			sb.WriteString(s.Artist)
		}
		if i < len(songs)-1 {
			sb.WriteByte('\n')
		}
	}
	msg := message.Message{message.Text(sb.String())}
	if selector.Mode() == "qbot" {
		btns := make([]qmsg.Button, 0, len(songs))
		for i := range songs {
			n := strconv.Itoa(i + 1)
			btns = append(btns, qmsg.Command(n, "选歌"+n))
		}
		msg = append(msg, qmsg.Keyboard(qmsg.Row(btns...)))
	}
	return msg
}

// pickKey 用群号与用户号区分不同人的候选列表（私聊时群号为 0）。
func pickKey(ctx *zero.Ctx) string {
	return strconv.FormatInt(ctx.Event.GroupID, 10) + ":" + strconv.FormatInt(ctx.Event.UserID, 10)
}

// prunePicks 清掉过期的候选，避免 map 一直增长。
func prunePicks() {
	now := time.Now()
	picks.Range(func(k, v any) bool {
		if now.Sub(v.(pick).at) > pickTTL {
			picks.Delete(k)
		}
		return true
	})
}

func detailMigu(song *model.Song) (message.Segment, error) {
	playURL, err := migu.GetDownloadURL(song)
	if err != nil {
		return message.Segment{}, errors.Wrap(err, "获取咪咕播放链接失败")
	}
	if playURL == "" {
		return message.Segment{}, errors.New("获取咪咕播放链接失败：链接为空")
	}

	return message.CustomMusic(
		fmt.Sprintf("https://music.migu.cn/v3/music/song/%s", song.ID),
		playURL,
		song.Name,
	).Add("content", song.Artist).Add("image", song.Cover).Add("subtype", "migu").
		Add("qqmusic", matchQQMusicPlayPage(song.Name, song.Artist)), nil
}

func detailKuwo(song *model.Song) (message.Segment, error) {
	playURL, err := kuwo.GetDownloadURL(song)
	if err != nil {
		return message.Segment{}, errors.Wrap(err, "获取酷我播放链接失败")
	}
	if playURL == "" {
		return message.Segment{}, errors.New("获取酷我播放链接失败：链接为空")
	}

	return message.CustomMusic(
		fmt.Sprintf("https://www.kuwo.cn/play_detail/%s", song.ID),
		playURL,
		song.Name,
	).Add("content", song.Artist).Add("image", song.Cover).Add("subtype", "kuwo").
		Add("qqmusic", matchQQMusicPlayPage(song.Name, song.Artist)), nil
}

func detailKugou(song *model.Song) (message.Segment, error) {
	playURL, err := kugou.GetDownloadURL(song)
	if err != nil {
		return message.Segment{}, errors.Wrap(err, "获取酷狗播放链接失败")
	}
	if playURL == "" {
		return message.Segment{}, errors.New("获取酷狗播放链接失败：链接为空")
	}

	return message.CustomMusic(
		"https://www.kugou.com/",
		playURL,
		song.Name,
	).Add("content", song.Artist).Add("image", song.Cover).Add("subtype", "kugou").
		Add("qqmusic", matchQQMusicPlayPage(song.Name, song.Artist)), nil
}

func detailNetease(song *model.Song) (message.Segment, error) {
	playURL, err := netease.GetDownloadURL(song)
	if err != nil {
		return message.Segment{}, errors.Wrap(err, "获取网易云播放链接失败")
	}
	if playURL == "" {
		return message.Segment{}, errors.New("获取网易云播放链接失败：链接为空")
	}

	return message.CustomMusic(
		fmt.Sprintf("https://music.163.com/#/song?id=%s", song.ID),
		playURL,
		song.Name,
	).Add("content", song.Artist).Add("image", song.Cover).Add("subtype", "163").
		Add("qqmusic", matchQQMusicPlayPage(song.Name, song.Artist)), nil
}

func detailQQ(song *model.Song) (message.Segment, error) {
	playURL, err := qq.GetDownloadURL(song)
	if err != nil {
		return message.Segment{}, errors.Wrap(err, "获取QQ音乐播放链接失败")
	}
	if playURL == "" {
		return message.Segment{}, errors.New("获取QQ音乐播放链接失败：链接为空")
	}

	return message.CustomMusic(
		fmt.Sprintf("https://y.qq.com/n/ryqq/songDetail/%s", song.ID),
		playURL,
		song.Name,
	).Add("content", song.Artist).Add("image", song.Cover).Add("subtype", "qq").
		Add("qqmusic", qqMusicPlayPage(song.ID)), nil
}

// qqMusicPlayPage 构造 QQ 音乐 H5 播放页地址。
// 在 QQ 内点击会直接开始播放（不会触发文件下载），已安装 QQ 音乐时还会提示跳转 App。
func qqMusicPlayPage(songmid string) string {
	songmid = strings.TrimSpace(songmid)
	if songmid == "" {
		return ""
	}
	return "https://i.y.qq.com/v8/playsong.html?songmid=" + url.QueryEscape(songmid)
}

// matchQQMusicPlayPage 用「歌名 歌手」在 QQ 音乐里匹配歌曲，返回对应的播放页。
// 匹配失败返回空串，调用方退回原平台页面或直链。
func matchQQMusicPlayPage(name, artist string) string {
	keyword := strings.TrimSpace(name)
	if a := strings.TrimSpace(artist); a != "" {
		keyword += " " + a
	}
	if keyword == "" {
		return ""
	}
	songs, err := qq.Search(keyword)
	if err != nil || len(songs) == 0 {
		return ""
	}
	return qqMusicPlayPage(songs[0].ID)
}
