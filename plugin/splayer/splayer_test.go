package splayer

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestAPIConnectivity 实测外部 API 连通性与各端点（播放器未开时 Skip）
func TestAPIConnectivity(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = ctx

	np, err := getNowPlaying()
	if err != nil {
		t.Skipf("SPlayer-Next API 不可达: %v", err)
	}
	t.Logf("state=%s playing=%v", np.State, np.Playing)
	if np.Track != nil {
		t.Logf("now: %s", trackText(np.Track))
		t.Logf("codec=%s bitrate=%d cover=%s", np.Track.Codec, np.Track.BitRate, np.Track.Cover)
	}

	ld, err := getLyric()
	if err != nil {
		t.Skipf("歌词接口不可用: %v", err)
	}
	t.Logf("lyric lines=%d trackId=%s", len(ld.Lyric), ld.TrackID)
	if len(ld.Lyric) > 0 {
		t.Logf("line0: %s", strings.ReplaceAll(ld.Lyric[0].lineText(), "\n", " / "))
	}

	statusText, err := statusText()
	if err != nil {
		t.Skipf("statusText 失败: %v", err)
	}
	t.Logf("statusText:\n%s", statusText)
}

// TestBuildLyricCode 验证默认的代码块样式：标题在 ``` 后面，歌词不缩进
func TestBuildLyricCode(t *testing.T) {
	np, ld := sampleLyric()
	md := buildLyricCode(np, ld)
	if !strings.HasPrefix(md, "```♪ 晴天 - 周杰伦 [04:29]\n") {
		t.Errorf("标题没有写在代码块开头:\n%s", md)
	}
	if !strings.HasSuffix(md, "\n```") {
		t.Errorf("代码块没有正确闭合:\n%s", md)
	}
	if !strings.Contains(md, "\n故事的小黄花\n") || !strings.Contains(md, "\n▶ 从出生那年就飘着\n") {
		t.Errorf("歌词行不应缩进，当前行应带 ▶:\n%s", md)
	}
	// 代码块里不应再出现 markdown 加粗标记，也不带专辑/进度行
	if strings.Contains(md, "**") || strings.Contains(md, "专辑:") {
		t.Errorf("代码块里不应有 markdown 标记/专辑行:\n%s", md)
	}
}

// TestBuildLyricBrief 验证简短视频：只保留当前行前后各 8 行
func TestBuildLyricBrief(t *testing.T) {
	np, ld := sampleLyric()
	// 造 30 行歌词，播放位置落在第 15 行
	lines := make([]lyricLine, 30)
	for i := range lines {
		lines[i] = lyricLine{StartTime: int64(i) * 5000, Words: []lyricWord{{Word: "第" + strconv.Itoa(i) + "行"}}}
	}
	ld.Lyric = lines
	np.Position = 15 * 5000
	md := buildLyricBrief(np, ld)
	if !strings.Contains(md, "**▶ 第15行**") {
		t.Errorf("缺少当前行标记:\n%s", md)
	}
	if strings.Contains(md, "第0行") || strings.Contains(md, "第29行") {
		t.Errorf("窗口外的歌词不应出现:\n%s", md)
	}
	if strings.Count(md, "……") != 2 {
		t.Errorf("前后省略号应有 2 个:\n%s", md)
	}
	if !strings.Contains(md, "音乐歌词 普通") {
		t.Errorf("缺少完整歌词提示:\n%s", md)
	}
}

// sampleLyric 固定的测试数据
func sampleLyric() (*nowPlaying, *lyricData) {
	np := &nowPlaying{
		Track:    &track{ID: "t1", Title: "晴天", Artists: []artist{{Name: "周杰伦"}}, Album: album{Name: "叶惠美"}, Duration: 269000},
		Position: 60000,
	}
	ld := &lyricData{TrackID: "t1", Lyric: []lyricLine{
		{StartTime: 0, Words: []lyricWord{{Word: "故事的小黄花"}}},
		{StartTime: 50000, Words: []lyricWord{{Word: "从出生那年就飘着"}}, TranslatedLyric: "It drifted since the year I was born"},
		{StartTime: 90000, Words: []lyricWord{{Word: "童年的荡秋千"}}},
	}}
	return np, ld
}

// TestBuildLyricMarkdown 验证歌词 markdown 卡片拼装（标题/专辑/进度/当前行标记）
func TestBuildLyricMarkdown(t *testing.T) {
	np, ld := sampleLyric()
	md := buildLyricMarkdown(np, ld)
	for _, want := range []string{
		"**♪ 晴天 - 周杰伦 [04:29]**",
		"专辑: 叶惠美",
		"进度: 01:00 / 04:29",
		"---",
		"故事的小黄花",
		"**▶ 从出生那年就飘着**",
		"It drifted since the year I was born",
		"童年的荡秋千",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("歌词 markdown 缺少 %q:\n%s", want, md)
		}
	}
	if strings.Count(md, "**▶") != 1 {
		t.Errorf("当前行标记应当只有一个: %s", md)
	}
}

func TestLyricCurrentLine(t *testing.T) {
	ld := &lyricData{Lyric: []lyricLine{
		{StartTime: 0, EndTime: 5000, Words: []lyricWord{{Word: "a"}}},
		{StartTime: 5000, EndTime: 10000, Words: []lyricWord{{Word: "b"}}},
		{StartTime: 10000, EndTime: 15000, Words: []lyricWord{{Word: "c"}}},
	}}
	cases := []struct {
		pos  int64
		want int
	}{
		{0, 0},
		{4999, 0},
		{5000, 1},
		{9999, 1},
		{12000, 2},
		{99999, 2}, // 超出末尾落在最后一行
	}
	for _, c := range cases {
		if got := ld.currentLine(c.pos); got != c.want {
			t.Errorf("currentLine(%d) = %d, want %d", c.pos, got, c.want)
		}
	}
}

// TestProgressBar 验证进度条渲染
func TestProgressBar(t *testing.T) {
	if got := progressBar(0, 100, 10); got != "●─────────" {
		t.Errorf("progressBar(0) = %q", got)
	}
	if got := progressBar(100, 100, 10); got != "━━━━━━━━━●" {
		t.Errorf("progressBar(100) = %q", got)
	}
	if got := progressBar(50, 100, 10); got != "━━━━━●────" {
		t.Errorf("progressBar(50) = %q", got)
	}
	if got := progressBar(1, 0, 5); got != "─────" {
		t.Errorf("progressBar(total=0) = %q", got)
	}
}
