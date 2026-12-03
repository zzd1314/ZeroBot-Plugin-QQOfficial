package tts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDetectLanguage 语种识别准确性
func TestDetectLanguage(t *testing.T) {
	cases := []struct {
		text         string
		wantPrimary  string
		wantTextLang string
	}{
		{"很抱歉地告诉大家，根据我们的调查，在梦境的背后隐藏着某种阴谋。", "中文", "中文"},
		{"大家好，今天天气不错", "中文", "中文"},
		{"Hello world, this is a test.", "英文", "英文"},
		{"私はまだ調べたいことがあるわ。", "日语", "日语"},
		{"こんにちは、元気ですか", "日语", "日语"},
		{"안녕하세요, 반갑습니다", "韩语", "韩语"},
		{"今天来点english怎么样", "中文", "中英混合"},
		{"この音声はtestです", "日语", "日英混合"},
		{"12345！！！？？？", "", ""},
		{"", "", ""},
	}
	for _, tc := range cases {
		lr := detectLanguage(tc.text)
		if lr.Primary != tc.wantPrimary || lr.TextLang != tc.wantTextLang {
			t.Errorf("detectLanguage(%q) = (%q, %q), want (%q, %q)", tc.text, lr.Primary, lr.TextLang, tc.wantPrimary, tc.wantTextLang)
		}
	}
}

// TestPromptFromFilename 参考文本提取与容错
func TestPromptFromFilename(t *testing.T) {
	cases := []struct {
		name string
		want string
	}{
		{"【默认】很抱歉地告诉大家，根据我们的调查，在梦境的背后隐藏着某种阴谋。.wav", "很抱歉地告诉大家，根据我们的调查，在梦境的背后隐藏着某种阴谋。"},
		{"【默认】私はまだ調べたいことがあるわ。あなたたちは気分転換に行っててちょうだい。.wav", "私はまだ調べたいことがあるわ。あなたたちは気分転換に行っててちょうだい。"},
		{"【默认】喂.wav", "喂"},
		{"abc def.wav", "abc def"},
		{"【生气】喂.wav", "喂"},
		{".wav", ""},
	}
	for _, tc := range cases {
		if got := promptFromFilename(tc.name); got != tc.want {
			t.Errorf("promptFromFilename(%q) = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestResolveRef 自动匹配与回退链（临时目录模拟参考库）
func TestResolveRef(t *testing.T) {
	root := t.TempDir()
	zh := filepath.Join(root, "中文", "emotions")
	jp := filepath.Join(root, "日语", "emotions")
	if err := os.MkdirAll(zh, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(jp, 0755); err != nil {
		t.Fatal(err)
	}
	zhWav := filepath.Join(zh, "【默认】很抱歉地告诉大家。.wav")
	jpWav := filepath.Join(jp, "【默认】私はまだ調べたいことがあるわ。.wav")
	for _, p := range []string{zhWav, jpWav} {
		if err := os.WriteFile(p, []byte("RIFF"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	c := defaults()
	c.AutoMatch = true
	c.RefDir = root
	c.RefAudio = `C:\manual\ref.wav`
	c.PromptText = "手动参考文本"
	c.PromptLang = "中文"

	// 中文文本 → 中文目录
	eff, primary, matched, note := resolveRef(&c, "大家好呀")
	if !matched || primary != "中文" || eff.RefAudio != zhWav {
		t.Errorf("中文匹配错误: %v %q %q", matched, primary, eff.RefAudio)
	}
	if eff.PromptText != "很抱歉地告诉大家。" || eff.PromptLang != "中文" || eff.TextLang != "中文" {
		t.Errorf("中文生效配置错误: prompt=%q lang=%q/%q", eff.PromptText, eff.TextLang, eff.PromptLang)
	}
	if note != "" {
		t.Errorf("不应有回退提示: %q", note)
	}

	// 日语文本 → 日语目录, 参考语种跟随日语
	eff, primary, matched, note = resolveRef(&c, "私はまだ調べたいことがあるわ。")
	if !matched || primary != "日语" || eff.RefAudio != jpWav {
		t.Errorf("日语匹配错误: %v %q %q", matched, primary, eff.RefAudio)
	}
	if eff.PromptText != "私はまだ調べたいことがあるわ。" || eff.PromptLang != "日语" || eff.TextLang != "日语" {
		t.Errorf("日语生效配置错误: prompt=%q lang=%q/%q", eff.PromptText, eff.TextLang, eff.PromptLang)
	}

	// 英文文本 → 无英文目录 → 回退中文目录并提示
	eff, primary, matched, note = resolveRef(&c, "Hello world")
	if primary != "英文" || !matched || eff.RefAudio != zhWav {
		t.Errorf("英文回退错误: %v %q %q", matched, primary, eff.RefAudio)
	}
	if note == "" || !strings.Contains(note, "英文") {
		t.Errorf("缺少回退提示: %q", note)
	}
	if eff.PromptLang != "中文" {
		t.Errorf("回退后参考语种应为中文: %q", eff.PromptLang)
	}

	// 纯数字 → 无法判断 → 手动配置
	eff, primary, matched, note = resolveRef(&c, "12345！")
	if primary != "" || matched || eff.RefAudio != c.RefAudio || note == "" {
		t.Errorf("无法判断语种时应保留手动配置: %v %q %q", matched, primary, eff.RefAudio)
	}
}

// TestResolveRefDisabled 自动匹配关闭时不改动配置
func TestResolveRefDisabled(t *testing.T) {
	c := defaults()
	c.AutoMatch = false
	eff, primary, matched, note := resolveRef(&c, "私はまだ調べたいことがあるわ。")
	if matched || primary != "" || note != "" || eff.RefAudio != c.RefAudio || eff.PromptText != c.PromptText || eff.TextLang != c.TextLang {
		t.Errorf("自动匹配关闭时不应生效: %v %q %q", matched, primary, note)
	}
}

// TestFindDefaultWav 无【默认】时回退任意 wav
func TestFindDefaultWav(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "emotions"), 0755); err != nil {
		t.Fatal(err)
	}
	plain := filepath.Join(root, "普通文件.wav")
	def := filepath.Join(root, "emotions", "【默认】这是一段参考文本.wav")
	if err := os.WriteFile(plain, []byte("RIFF"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(def, []byte("RIFF"), 0644); err != nil {
		t.Fatal(err)
	}
	wav, prompt, err := findDefaultWav(root)
	if err != nil || wav != def || prompt != "这是一段参考文本" {
		t.Errorf("优先【默认】失败: %q %q %v", wav, prompt, err)
	}
	// 仅普通 wav
	if err := os.Remove(def); err != nil {
		t.Fatal(err)
	}
	wav, prompt, err = findDefaultWav(root)
	if err != nil || wav != plain || prompt != "普通文件" {
		t.Errorf("无【默认】回退失败: %q %q %v", wav, prompt, err)
	}
	// 空目录
	empty := filepath.Join(root, "不存在")
	if _, _, err := findDefaultWav(empty); err == nil {
		t.Error("空目录应返回错误")
	}
}

// TestResolveRefRealDir 真实参考库联调（目录存在时）
func TestResolveRefRealDir(t *testing.T) {
	c := defaults()
	if _, err := os.Stat(c.RefDir); err != nil {
		t.Skip("真实参考音频目录不存在, 跳过")
	}
	eff, primary, matched, _ := resolveRef(&c, "大家好，今天天气不错")
	if !matched || primary != "中文" {
		t.Fatalf("中文匹配失败: %v %q", matched, primary)
	}
	if !strings.Contains(eff.RefAudio, "中文") || !strings.Contains(eff.RefAudio, "【默认】") {
		t.Errorf("中文参考音频路径异常: %q", eff.RefAudio)
	}
	if eff.PromptText == "" {
		t.Error("参考文本不应为空")
	}
	t.Logf("中文匹配: %s\n参考文本: %s", eff.RefAudio, eff.PromptText)

	eff, primary, matched, _ = resolveRef(&c, "私はまだ調べたいことがあるわ。")
	if !matched || primary != "日语" || !strings.Contains(eff.RefAudio, "日语") {
		t.Errorf("日语匹配失败: %v %q %q", matched, primary, eff.RefAudio)
	}
	t.Logf("日语匹配: %s\n参考文本: %s", eff.RefAudio, eff.PromptText)
}
