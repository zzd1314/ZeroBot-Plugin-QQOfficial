package tts

import (
	"os"
	"strings"
	"testing"
	"time"
)

// TestMain 将测试工作目录切换到项目根目录（与项目其他插件测试一致）
func TestMain(m *testing.M) {
	_ = os.Chdir("../..")
	os.Exit(m.Run())
}

// TestDefaults 覆盖需求中的默认值
func TestDefaults(t *testing.T) {
	c := defaults()
	if c.Server != "http://127.0.0.1:9872" {
		t.Errorf("服务器默认值错误: %s", c.Server)
	}
	if !strings.HasPrefix(c.RefAudio, `C:\Users\Administrator\Downloads\纳西妲_ZH\reference_audios\中文\emotions\`) {
		t.Errorf("参考音频默认值错误: %s", c.RefAudio)
	}
	if !strings.HasSuffix(c.RefAudio, ".wav") {
		t.Errorf("参考音频应为 wav: %s", c.RefAudio)
	}
	if c.PromptText != "我们所做的事情，不过是重复前人所做的事情罢了" {
		t.Errorf("参考文本默认值错误: %s", c.PromptText)
	}
	if c.TextLang != "中文" || c.PromptLang != "中文" || c.Cut != "按标点符号切" {
		t.Errorf("语种/切分默认值错误: %s %s %s", c.TextLang, c.PromptLang, c.Cut)
	}
}

// TestSetConfigKey 覆盖合法与非法参数
func TestSetConfigKey(t *testing.T) {
	c := defaults()
	cases := []struct {
		key, val string
		wantErr  bool
	}{
		{"服务器", "http://127.0.0.1:9872", false},
		{"服务器", "127.0.0.1:9872", true},
		{"语种", "中文", false},
		{"语种", "中英混合", false},
		{"语种", "日文", false},
		{"语种", "韩文", false},
		{"语种", "zh", true},
		{"语种", "日语", false},
		{"切分", "按标点符号切", false},
		{"切分", "标点", false},
		{"切分", "中文句号", false},
		{"切分", "随便切", true},
		{"语速", "1.2", false},
		{"语速", "2.0", true},
		{"停顿", "0.4", false},
		{"停顿", "0.05", true},
		{"top_k", "30", false},
		{"top_k", "0", true},
		{"top_p", "0.8", false},
		{"温度", "0.9", false},
		{"采样步数", "16", false},
		{"采样步数", "7", true},
		{"无参考文本", "开", false},
		{"无参考文本", "关", false},
		{"无参考文本", "也许", true},
		{"上限", "300", false},
		{"上限", "5", true},
		{"未知键", "x", true},
	}
	for _, tc := range cases {
		err := setConfigKey(&c, tc.key, tc.val)
		if (err != nil) != tc.wantErr {
			t.Errorf("setConfigKey(%s, %s) err=%v, wantErr=%v", tc.key, tc.val, err, tc.wantErr)
		}
	}
	if c.Cut != "按中文句号。切" {
		t.Errorf("切分别名归一化失败: %s", c.Cut)
	}
}

// TestSanitizeConfig 越界值回退
func TestSanitizeConfig(t *testing.T) {
	c := defaults()
	c.TextLang = "zh"
	c.Cut = "不存在"
	c.Steps = 7
	c.Speed = 5
	c.MaxChars = 99999
	sanitizeConfig(&c)
	if c.TextLang != "中文" || c.Cut != "按标点符号切" || c.Steps != 8 || c.Speed != 1.65 || c.MaxChars != 200 {
		t.Errorf("sanitizeConfig 修正失败: %+v", c)
	}
}

// TestBuildCallData 16 项入参的顺序与形状必须与服务端契约一致
func TestBuildCallData(t *testing.T) {
	c := defaults()
	data := buildCallData(&c, "C:\\cache\\ref.wav", "测试文本")
	if len(data) != 16 {
		t.Fatalf("入参数量错误: %d (应为16)", len(data))
	}
	ref, ok := data[0].(map[string]any)
	if !ok || ref["path"] != "C:\\cache\\ref.wav" {
		t.Errorf("参考音频 FileData 错误: %v", data[0])
	}
	meta, ok := ref["meta"].(map[string]string)
	if !ok || meta["_type"] != "gradio.FileData" {
		t.Errorf("FileData meta 错误: %v", ref["meta"])
	}
	if data[1] != c.PromptText || data[2] != "中文" {
		t.Errorf("参考文本/参考语种顺序错误: %v %v", data[1], data[2])
	}
	if data[3] != "测试文本" || data[4] != "中文" {
		t.Errorf("合成文本/语种顺序错误: %v %v", data[3], data[4])
	}
	if data[5] != "按标点符号切" {
		t.Errorf("切分顺序错误: %v", data[5])
	}
	if data[6] != 15 || data[7] != 1.0 || data[8] != 1.0 {
		t.Errorf("top_k/top_p/temperature 错误: %v %v %v", data[6], data[7], data[8])
	}
	// 日语参考语种应翻译为服务端标签「日文」
	c2 := c
	c2.PromptLang = "日语"
	c2.TextLang = "日语"
	d2 := buildCallData(&c2, "ref", "テスト")
	if d2[2] != "日文" || d2[4] != "日文" {
		t.Errorf("语种标签映射错误: %v %v (应为 日文)", d2[2], d2[4])
	}
	if data[9] != false || data[10] != 1.0 || data[11] != false {
		t.Errorf("ref_free/speed/if_freeze 错误: %v %v %v", data[9], data[10], data[11])
	}
	if refs, ok := data[12].([]any); !ok || len(refs) != 0 {
		t.Errorf("补充参考音频应为空列表: %v", data[12])
	}
	if data[13] != 8 || data[14] != false || data[15] != 0.3 {
		t.Errorf("采样步数/超分/停顿错误: %v %v %v", data[13], data[14], data[15])
	}
}

// TestParseSSEComplete SSE 解析: complete / error / 中断
func TestParseSSEComplete(t *testing.T) {
	complete := "event: heartbeat\ndata: null\n\n" +
		"event: generating\ndata: null\n\n" +
		"event: complete\ndata: [{\"path\": \"C:\\\\tmp\\\\audio.wav\", \"url\": \"http://127.0.0.1:9872/call/file=C:\\\\tmp\\\\audio.wav\", \"orig_name\": \"audio.wav\"}]\n\n"
	path, rawurl, err := parseSSEComplete(complete)
	if err != nil {
		t.Fatalf("complete 解析失败: %v", err)
	}
	if path != `C:\tmp\audio.wav` || rawurl != "http://127.0.0.1:9872/call/file=C:\\tmp\\audio.wav" {
		t.Errorf("解析结果错误: %s %s", path, rawurl)
	}

	errSSE := "event: error\ndata: null\n"
	if _, _, err := parseSSEComplete(errSSE); err == nil {
		t.Error("error 事件应返回错误")
	}

	if _, _, err := parseSSEComplete("event: heartbeat\ndata: null\n"); err == nil {
		t.Error("流中断应返回错误")
	}
}

// TestCacheKey 稳定性: 同配置同文本同签名, 文本变化签名变化
func TestCacheKey(t *testing.T) {
	c := defaults()
	k1 := cacheKey(&c, "你好")
	k2 := cacheKey(&c, "你好")
	k3 := cacheKey(&c, "再见")
	if k1 != k2 || k1 == k3 {
		t.Errorf("cacheKey 不稳定: %s %s %s", k1, k2, k3)
	}
	c2 := defaults()
	c2.Speed = 1.2
	if cacheKey(&c2, "你好") == k1 {
		t.Error("参数变化后签名应变化")
	}
}

// TestSanitizeName 方案名清洗
func TestSanitizeName(t *testing.T) {
	if got := sanitizeName(`a/b\c:d*e?f"g<h>i|j`); got != "abcdefghij" {
		t.Errorf("sanitizeName 结果错误: %q", got)
	}
	if got := sanitizeName("  默认方案 "); got != "默认方案" {
		t.Errorf("空格清洗失败: %q", got)
	}
}

// TestServerLabel 规范名到服务端标签的映射与模糊校准
func TestServerLabel(t *testing.T) {
	if serverLabel("日语") != "日文" || serverLabel("韩语") != "韩文" {
		t.Errorf("内置映射错误: 日语→%q 韩语→%q", serverLabel("日语"), serverLabel("韩语"))
	}
	if serverLabel("中文") != "中文" || serverLabel("英文") != "英文" {
		t.Errorf("中文/英文映射错误")
	}
	// 模糊校准: choices 用「日文/韩文」命名时, 规范名「日语/韩语」仍应命中
	choices := []string{"中文", "英文", "日文", "粤语", "韩文", "中英混合", "日英混合", "粤英混合", "韩英混合", "多语种混合", "多语种混合(粤语)"}
	for spec, want := range map[string]string{
		"日语": "日文", "韩语": "韩文", "中文": "中文", "英文": "英文", "粤语": "粤语",
		"中英混合": "中英混合", "日英混合": "日英混合", "韩英混合": "韩英混合", "多语种混合(粤语)": "多语种混合(粤语)",
	} {
		if got := matchLangChoice(spec, choices); got != want {
			t.Errorf("matchLangChoice(%q) = %q, want %q", spec, got, want)
		}
	}
	// 缺失语种回退「多语种混合」
	if got := matchLangChoice("韩语", []string{"中文", "英文", "日文", "多语种混合"}); got != "多语种混合" {
		t.Errorf("缺失语种应回退多语种混合: %q", got)
	}
}

// TestNormalizeLang 别名归一化
func TestNormalizeLang(t *testing.T) {
	for in, want := range map[string]string{"日文": "日语", "日语": "日语", "韩文": "韩语", "英语": "英文", "中文": "中文", "粤语": "粤语"} {
		if got := normalizeLang(in); got != want {
			t.Errorf("normalizeLang(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestCacheKeyMatchesFile 确认缓存键可安全作为文件名（16进制32位）
func TestCacheKeyMatchesFile(t *testing.T) {
	c := defaults()
	k := cacheKey(&c, "x")
	if len(k) != 32 {
		t.Errorf("md5 hex 长度错误: %d", len(k))
	}
	for _, r := range k {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f')) {
			t.Errorf("非法hex字符: %c", r)
		}
	}
}

// TestLiveSynthesize 真实联调: 服务器在线时合成一小段语音
func TestLiveSynthesize(t *testing.T) {
	c := defaults()
	if ok, _ := serverReachable(c.Server); !ok {
		t.Skip("GPT-SoVITS 推理WebUI 未运行, 跳过联调测试")
	}
	start := time.Now()
	audio, elapsed, err := synthesizeText(&c, "你好，语音合成插件联调测试。")
	if err != nil {
		t.Fatalf("合成失败: %v", err)
	}
	if len(audio) < 1000 || string(audio[:4]) != "RIFF" {
		t.Fatalf("音频内容异常: %d bytes", len(audio))
	}
	t.Logf("合成耗时 %s (总耗时 %s), 音频 %d bytes", elapsed, time.Since(start), len(audio))
}

// TestLiveSynthesizeJapanese 真实联调: 日语文本自动匹配日语参考音频（复现 KeyError 修复）
func TestLiveSynthesizeJapanese(t *testing.T) {
	c := defaults()
	if ok, _ := serverReachable(c.Server); !ok {
		t.Skip("GPT-SoVITS 推理WebUI 未运行, 跳过联调测试")
	}
	if _, err := os.Stat(c.RefDir); err != nil {
		t.Skip("参考音频目录不存在, 跳过")
	}
	eff, primary, matched, _ := resolveRef(&c, "こんにちは、これはテストです。")
	if !matched || primary != "日语" {
		t.Skip("日语参考音频不可用, 跳过")
	}
	t.Logf("匹配日语参考: %s (服务端标签: %s)", eff.RefAudio, serverLabel(eff.PromptLang))
	audio, elapsed, err := synthesizeText(&eff, "こんにちは、これはテストです。")
	if err != nil {
		t.Fatalf("日语合成失败: %v", err)
	}
	if len(audio) < 1000 || string(audio[:4]) != "RIFF" {
		t.Fatalf("音频内容异常: %d bytes", len(audio))
	}
	t.Logf("日语合成耗时 %s, 音频 %d bytes", elapsed, len(audio))
}
