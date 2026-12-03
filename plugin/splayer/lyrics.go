// 歌词 markdown 卡片：QQ 官方机器人的 markdown 消息在客户端会渲染成一张卡片，
// 比合并转发/长文本更适合整首歌。
//
// 支持三种样式（由「音乐歌词」后面的可选参数决定）：
//   - 默认：标题写在代码块开头的 ``` 后面，歌词逐行跟在下面（QQ 客户端对代码块会限制高度）
//   - 普通：纯 markdown 逐行歌词
//   - 简短：只显示当前播放行前后各 8 行
package splayer

import (
	"errors"
	"strings"
	"unicode/utf8"
)

// maxLyricMarkdownRunes 单条 markdown 歌词的保守长度上限。
// 官方接口对 markdown 内容有长度限制（驱动侧另有 4000 字截断），这里提前截断，
// 避免刚好被切成半行歌词。
const maxLyricMarkdownRunes = 3800

// lyricWindow 简短样式：当前行前后各显示多少行。
const lyricWindow = 8

// lyricMarkdownStyle 获取当前曲目歌词并按样式渲染。
// style 为空走默认（代码块），"普通" 全量 markdown，"简短" 只显示当前行附近。
func lyricMarkdownStyle(style string) (string, error) {
	np, ld, err := fetchLyric()
	if err != nil {
		return "", err
	}
	switch style {
	case "普通":
		return buildLyricMarkdown(np, ld), nil
	case "简短":
		return buildLyricBrief(np, ld), nil
	default:
		return buildLyricCode(np, ld), nil
	}
}

// fetchLyric 拉取「当前曲目 + 对应歌词」，校验曲目一致性。
func fetchLyric() (*nowPlaying, *lyricData, error) {
	np, err := getNowPlaying()
	if err != nil {
		return nil, nil, err
	}
	if np.Track == nil {
		return nil, nil, errors.New("当前没有播放中的曲目")
	}
	if !np.LyricAvailable {
		return nil, nil, errors.New("当前曲目没有可用歌词")
	}
	ld, err := getLyric()
	if err != nil {
		return nil, nil, err
	}
	if ld.TrackID != np.Track.ID {
		return nil, nil, errors.New("歌词与当前曲目不匹配，请稍后重试")
	}
	return np, ld, nil
}

// lyricHeader 卡片头部：曲目 / 专辑 / 进度（标题加粗）。
func lyricHeader(np *nowPlaying) string {
	var b strings.Builder
	b.WriteString("**♪ ")
	b.WriteString(trackText(np.Track))
	b.WriteString("**\n")
	if np.Track.Album.Name != "" {
		b.WriteString("专辑: ")
		b.WriteString(np.Track.Album.Name)
		b.WriteString("\n")
	}
	b.WriteString("进度: ")
	b.WriteString(fmtMs(np.Position))
	b.WriteString(" / ")
	b.WriteString(fmtMs(np.Track.Duration))
	b.WriteString("\n")
	return b.String()
}

// lyricBody 逐行歌词正文。
//   - curLine 为当前播放行下标（-1 表示前奏/间奏）：该行前缀 ▶，boldCurrent 为真时再加粗
//   - window > 0 时只输出当前行前后 window 行，并把省略号写在正文里
func lyricBody(ld *lyricData, curLine, window int, boldCurrent bool) string {
	start, end := 0, len(ld.Lyric)
	if window > 0 && curLine >= 0 {
		start = curLine - window
		if start < 0 {
			start = 0
		}
		end = curLine + window + 1
		if end > len(ld.Lyric) {
			end = len(ld.Lyric)
		}
	}

	var b strings.Builder
	if window > 0 && start > 0 {
		b.WriteString("……\n")
	}
	for i := start; i < end; i++ {
		parts := strings.Split(strings.TrimSpace(ld.Lyric[i].lineText()), "\n")
		first := true
		for _, part := range parts {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			if i == curLine && first {
				if boldCurrent {
					// 当前播放行加粗标出，方便一眼定位
					b.WriteString("**▶ ")
					b.WriteString(part)
					b.WriteString("**\n")
				} else {
					b.WriteString("▶ ")
					b.WriteString(part)
					b.WriteString("\n")
				}
			} else {
				b.WriteString(part)
				b.WriteString("\n")
			}
			first = false
		}
	}
	if window > 0 && end < len(ld.Lyric) {
		b.WriteString("……\n")
	}
	return b.String()
}

// buildLyricCode 默认样式：标题直接写在代码块开头的三个反引号后面，歌词逐行跟在下面。
//
//	```♪ 晴天 - 周杰伦 [04:29]
//	故事的小黄花
//	▶ 从出生那年就飘着
//	童年的荡秋千
//	```
//
// 代码块在 QQ 客户端里高度受限，歌词再长也不会把整条消息撑满屏幕。
func buildLyricCode(np *nowPlaying, ld *lyricData) string {
	opening := "```♪ " + strings.TrimSpace(trackText(np.Track))
	body := strings.TrimRight(lyricBody(ld, ld.currentLine(np.Position), 0, false), "\n")

	limit := maxLyricMarkdownRunes - utf8.RuneCountInString(opening) - len("\n```")
	if utf8.RuneCountInString(body) > limit {
		// 留出收尾提示的位置，避免把代码块的结尾截掉
		const tail = "\n…（歌词过长，已截断）"
		body = truncateRunes(body, limit-utf8.RuneCountInString(tail)) + tail
	}
	return opening + "\n" + body + "\n```"
}

// buildLyricMarkdown 普通样式：纯 markdown 逐行歌词，当前行加粗。
//
//	**♪ 歌名 - 歌手 [时长]**
//	专辑: xxx
//	进度: 01:23 / 04:05
//	---
//	逐行歌词（当前行 ▶ 加粗，翻译另起一行）
func buildLyricMarkdown(np *nowPlaying, ld *lyricData) string {
	var b strings.Builder
	b.WriteString(lyricHeader(np))
	b.WriteString("---\n")
	b.WriteString(lyricBody(ld, ld.currentLine(np.Position), 0, true))

	out := strings.TrimRight(b.String(), "\n")
	if utf8.RuneCountInString(out) > maxLyricMarkdownRunes {
		out = truncateRunes(out, maxLyricMarkdownRunes) + "\n…（歌词过长，已截断）"
	}
	return out
}

// buildLyricBrief 简短样式：只显示当前播放行前后各 lyricWindow 行，
// 卡片高度有限，适合只想看当下唱到哪里的场景。
func buildLyricBrief(np *nowPlaying, ld *lyricData) string {
	var b strings.Builder
	b.WriteString(lyricHeader(np))
	b.WriteString("---\n")
	b.WriteString(lyricBody(ld, ld.currentLine(np.Position), lyricWindow, true))
	b.WriteString("\n完整歌词请发「音乐歌词 普通」")
	return strings.TrimRight(b.String(), "\n")
}

// truncateRunes 按字符（而非字节）截断字符串。
func truncateRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
