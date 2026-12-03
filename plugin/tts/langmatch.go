// Package tts 语言检测与参考音频自动匹配。
//
// 流程: 检测待合成文本语种 → 映射到参考音频根目录下的「X文」子目录
// （中文/日语/韩语/英文）→ 递归查找「【默认】xx.wav」→ 从文件名提取参考文本
// （「【默认】」之后的部分）→ 无缝替换本次合成的参考音频/参考文本/语种。
//
// 容错: 语种无法判断或目录缺少对应语言时按 中文目录 → 手动配置 的顺序回退，
// 并通过返回的 note 提示用户; 缓存键包含生效参考音频, 切换语种不会串缓存。
package tts

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/sirupsen/logrus"
)

// langDirMapping 语种 → 参考音频根目录下的「X文」子目录名
var langDirMapping = []string{"中文", "英文", "日语", "韩语"}

// langResult 语种检测结果
type langResult struct {
	Primary  string  // 主语种（映射参考目录用: 中文/英文/日语/韩语）
	TextLang string  // 合成语种标签（可升级为 中英混合/日英混合 等）
	Hanzi    float64 // 汉字占比
	Kana     float64 // 假名占比
	Hangul   float64 // 谚文占比
	Latin    float64 // 拉丁字母占比
}

// detectLanguage 基于文字系统占比检测语种。
// 返回 Primary=="" 表示无法判断（如纯数字/标点），调用方应保留手动配置。
func detectLanguage(text string) langResult {
	var hanzi, kana, hangul, latin, letters int
	for _, r := range text {
		switch {
		case unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r):
			kana++
			letters++
		case unicode.Is(unicode.Hangul, r):
			hangul++
			letters++
		case unicode.Is(unicode.Han, r):
			hanzi++
			letters++
		case unicode.Is(unicode.Latin, r):
			latin++
			letters++
		}
	}
	r := func(n int) float64 {
		if letters == 0 {
			return 0
		}
		return float64(n) / float64(letters)
	}
	res := langResult{Hanzi: r(hanzi), Kana: r(kana), Hangul: r(hangul), Latin: r(latin)}
	switch {
	case kana > 0: // 含假名即日语（汉字是日语常用文字）
		res.Primary = "日语"
		res.TextLang = "日语"
		if res.Latin >= 0.15 {
			res.TextLang = "日英混合"
		}
	case hangul > 0:
		res.Primary = "韩语"
		res.TextLang = "韩语"
		if res.Latin >= 0.15 {
			res.TextLang = "韩英混合"
		}
	case hanzi > 0:
		res.Primary = "中文"
		res.TextLang = "中文"
		if res.Latin >= 0.15 {
			res.TextLang = "中英混合"
		}
	case latin > 0:
		res.Primary = "英文"
		res.TextLang = "英文"
	}
	return res
}

// resolveRef 自动匹配参考音频, 返回生效配置与匹配说明。
// matched=false 且 note!="" 表示发生了回退（仍可用返回的 eff 合成）。
func resolveRef(c *config, text string) (eff config, primary string, matched bool, note string) {
	eff = *c
	if !c.AutoMatch {
		return eff, "", false, ""
	}
	lr := detectLanguage(text)
	if lr.Primary == "" {
		return eff, "", false, "无法判断文本语种, 已按手动配置合成"
	}
	primary = lr.Primary
	// 回退链: 检测语种目录 → 中文目录 → 手动配置
	tryOrder := []string{lr.Primary}
	if lr.Primary != "中文" {
		tryOrder = append(tryOrder, "中文")
	}
	for _, lang := range tryOrder {
		wav, prompt, err := findDefaultWav(filepath.Join(c.RefDir, lang))
		if err != nil {
			continue
		}
		eff.RefAudio = wav
		eff.PromptText = prompt
		eff.TextLang = lr.TextLang
		eff.PromptLang = lang // 参考语种必须与参考音频语言一致
		if lang != lr.Primary {
			note = "缺少「" + lr.Primary + "」参考音频, 已回退「" + lang + "」参考"
		}
		return eff, primary, true, note
	}
	return eff, primary, false, "参考目录中无可用音频, 已按手动配置合成"
}

// findDefaultWav 在目录中递归查找「【默认】xx.wav」并从文件名提取参考文本。
// 未找到【默认】时回退到目录内任意 wav。
func findDefaultWav(dir string) (wavPath, promptText string, err error) {
	var fallback string
	e := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil // 目录不存在等错误交由外层判断
		}
		name := info.Name()
		if !strings.EqualFold(filepath.Ext(name), ".wav") {
			return nil
		}
		if strings.Contains(name, "【默认】") {
			wavPath = path
			promptText = promptFromFilename(name)
			return filepath.SkipAll
		}
		if fallback == "" {
			fallback = path
		}
		return nil
	})
	if e != nil {
		return "", "", e
	}
	if wavPath != "" && promptText != "" {
		return wavPath, promptText, nil
	}
	if fallback != "" {
		if promptText == "" {
			promptText = promptFromFilename(filepath.Base(fallback))
		}
		if promptText != "" {
			return fallback, promptText, nil
		}
	}
	if e == nil {
		return "", "", os.ErrNotExist
	}
	return "", "", e
}

// promptFromFilename 从「【默认】xx.wav」格式文件名提取参考文本。
// 无【】前缀时取整个文件名（去扩展名）; 容错处理空结果。
func promptFromFilename(name string) string {
	base := strings.TrimSuffix(name, filepath.Ext(name))
	if i := strings.LastIndex(base, "】"); i >= 0 {
		base = base[i+len("】"):]
	}
	return strings.TrimSpace(base)
}

// ---------- 语种标签映射层 ----------
//
// 插件内部统一使用规范名（日语/韩语，与参考目录名一致），发送给服务端前
// 翻译为该构建 dict_language 的实际键（不同构建可能是「日文」「日语」等）。
// 内置表 + 启动后从 /config 拉取语种下拉 choices 动态校准（模糊匹配 + 兜底）。

var builtinServerLang = map[string]string{
	"中文": "中文", "英文": "英文", "日语": "日文", "粤语": "粤语", "韩语": "韩文",
	"中英混合": "中英混合", "日英混合": "日英混合", "粤英混合": "粤英混合", "韩英混合": "韩英混合",
	"多语种混合": "多语种混合", "多语种混合(粤语)": "多语种混合(粤语)",
}

// langAliases 常见别名归一化到规范名（服务端键名「日文/韩文」等也接受）
var langAliases = map[string]string{
	"日文": "日语", "日语": "日语", "韩文": "韩语", "韩语": "韩语", "英语": "英文", "中文": "中文", "粤语": "粤语",
}

var (
	langMapMu   sync.RWMutex
	serverLangs = builtinServerLang
	langCalibAt time.Time
)

// normalizeLang 语种别名归一化（日语/日文→日语 等）
func normalizeLang(s string) string {
	if v, ok := langAliases[s]; ok {
		return v
	}
	return s
}

// serverLabel 规范语种名 → 服务端 dict_language 键
func serverLabel(spec string) string {
	langMapMu.RLock()
	defer langMapMu.RUnlock()
	if v, ok := serverLangs[spec]; ok {
		return v
	}
	return spec
}

// langNorm 模糊匹配用归一: 去「(粤语)」「混合」与「语/文」后缀（日语→日, 日文→日）
func langNorm(s string) string {
	s = strings.TrimSuffix(s, "(粤语)")
	s = strings.TrimSuffix(s, "混合")
	s = strings.TrimSuffix(s, "(粤语)")
	s = strings.TrimSuffix(s, "语")
	s = strings.TrimSuffix(s, "文")
	return s
}

// matchLangChoice 在服务端 choices 中找规范名对应的键
func matchLangChoice(spec string, choices []string) string {
	for _, c := range choices {
		if c == spec {
			return c
		}
	}
	if n := langNorm(spec); n != "" {
		for _, c := range choices {
			if langNorm(c) == n {
				return c
			}
		}
	}
	for _, c := range choices {
		if c == "多语种混合" {
			return c // auto, 对所有语种最宽容
		}
	}
	return spec
}

// calibrateLangMap 从 /config 拉取语种下拉 choices 校准映射（10 分钟缓存）。
// 拉取失败时保留现有映射（初始为内置表），不影响合成。
func calibrateLangMap(server string) {
	langMapMu.RLock()
	expired := time.Since(langCalibAt) > 10*time.Minute
	langMapMu.RUnlock()
	if !expired {
		return
	}
	choices, ok := fetchLangChoices(server)
	if !ok {
		langMapMu.Lock()
		if langCalibAt.IsZero() {
			langCalibAt = time.Now() // 服务不可达时也限频, 避免每次合成多打一次 /config
		}
		langMapMu.Unlock()
		return
	}
	m := make(map[string]string, len(builtinServerLang))
	for spec := range builtinServerLang {
		m[spec] = matchLangChoice(spec, choices)
	}
	langMapMu.Lock()
	serverLangs = m
	langCalibAt = time.Now()
	langMapMu.Unlock()
	logrus.Debugln("[tts] 语种映射已校准:", m)
}
