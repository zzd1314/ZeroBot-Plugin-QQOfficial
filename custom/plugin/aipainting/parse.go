package aipainting

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// drawJob 是一次绘图的最终参数（已经合并了用户默认值）。
type drawJob struct {
	Prompt      string
	Negative    string
	Width       int
	Height      int
	Orientation string
	Steps       int
	CFG         float64
	Sampler     string
	Seed        int64
	Count       int
	Denoise     float64
	HiresScale  float64
	ImageB64    string
	Mode        string // txt2img / img2img
}

// parsedParams 是用户输入里显式写出的参数。
type parsedParams struct {
	Prompt      string
	Negative    string
	Width       int
	Height      int
	Orientation string
	Steps       int
	CFG         float64
	Sampler     string
	Seed        int64
	Count       int
	Denoise     float64
	HiresScale  float64

	HasSize        bool
	HasSteps       bool
	HasCFG         bool
	HasSampler     bool
	HasSeed        bool
	HasCount       bool
	HasNegative    bool
	HasDenoise     bool
	HasHires       bool
	HasOrientation bool
}

var (
	reSize    = regexp.MustCompile(`(\d{2,4})\s*[xX×*]\s*(\d{2,4})`)
	reSteps   = regexp.MustCompile(`步数\s*(\d{1,3})`)
	reSeed    = regexp.MustCompile(`种子\s*(\d{1,12})`)
	reCount   = regexp.MustCompile(`(\d{1,2})\s*张`)
	reDenoise = regexp.MustCompile(`(重绘幅度|重绘强度|重绘)\s*(0\.\d+|1(\.0+)?)`)
	reCFG     = regexp.MustCompile(`(提示词相关性|CFG|cfg)\s*(\d+(\.\d+)?)`)
	reHires   = regexp.MustCompile(`(?i)(hires倍数|高清倍数)\s*(\d+(\.\d+)?)`)
)

// 采样器按长度倒序匹配，避免 "DPM++ 2M" 抢先匹配掉 "DPM++ 2M Karras"。
var samplerNames = []string{
	"DPM++ 3M SDE Karras", "DPM++ 2M SDE Karras", "DPM++ 2M Karras",
	"DPM++ 2S a Karras", "DPM++ SDE Karras", "DPM2 a Karras", "DPM2 Karras",
	"LMS Karras", "DPM++ 3M SDE", "DPM++ 2M SDE", "DPM++ 2S a", "DPM++ 2M",
	"DPM++ SDE", "DPM2 a", "DPM2", "Euler a", "Euler", "Heun", "LMS",
	"DPM fast", "DPM adaptive", "DDIM", "UniPC", "Restart",
}

var samplerAliases = map[string]string{
	"欧拉a":           "Euler a",
	"欧拉":            "Euler",
	"ddim":          "DDIM",
	"unipc":         "UniPC",
	"dpm++2m":       "DPM++ 2M",
	"dpm++2mkarras": "DPM++ 2M Karras",
	"dpm++sde":      "DPM++ SDE",
}

var orientationAliases = map[string]string{
	"横图":  "landscape",
	"横屏":  "landscape",
	"竖图":  "portrait",
	"竖屏":  "portrait",
	"方图":  "square",
	"正方形": "square",
}

func init() {
	// 长名字优先
	sort.SliceStable(samplerNames, func(i, j int) bool {
		return len(samplerNames[i]) > len(samplerNames[j])
	})
}

// parseParams 从提示词文本里抽取参数，剩下的部分作为提示词。
func parseParams(text string) parsedParams {
	p := parsedParams{Seed: -1, Count: 1, Denoise: 0.6}
	text = strings.TrimSpace(text)

	// 负面提示词：从标记开始到结尾全部作为负面提示词
	for _, marker := range []string{"负面提示词=", "负面提示词:", "负面=", "negative=", "Negative="} {
		if idx := strings.Index(text, marker); idx >= 0 {
			p.Negative = strings.TrimSpace(text[idx+len(marker):])
			p.HasNegative = true
			text = strings.TrimSpace(text[:idx])
			break
		}
	}

	if m := reSize.FindStringSubmatch(text); m != nil {
		w, _ := strconv.Atoi(m[1])
		h, _ := strconv.Atoi(m[2])
		if w >= 64 && h >= 64 {
			p.Width, p.Height = w, h
			p.HasSize = true
		}
		text = removeAll(text, m[0])
	}
	if m := reSteps.FindStringSubmatch(text); m != nil {
		p.Steps, _ = strconv.Atoi(m[1])
		p.HasSteps = p.Steps > 0
		text = removeAll(text, m[0])
	}
	if m := reSeed.FindStringSubmatch(text); m != nil {
		p.Seed, _ = strconv.ParseInt(m[1], 10, 64)
		p.HasSeed = true
		text = removeAll(text, m[0])
	}
	if m := reCount.FindStringSubmatch(text); m != nil {
		p.Count, _ = strconv.Atoi(m[1])
		p.HasCount = p.Count > 0
		text = removeAll(text, m[0])
	}
	if m := reDenoise.FindStringSubmatch(text); m != nil {
		p.Denoise, _ = strconv.ParseFloat(m[2], 64)
		p.HasDenoise = true
		text = removeAll(text, m[0])
	}
	if m := reCFG.FindStringSubmatch(text); m != nil {
		p.CFG, _ = strconv.ParseFloat(m[2], 64)
		p.HasCFG = true
		text = removeAll(text, m[0])
	}
	if m := reHires.FindStringSubmatch(text); m != nil {
		p.HiresScale, _ = strconv.ParseFloat(m[2], 64)
		p.HasHires = p.HiresScale > 1
		text = removeAll(text, m[0])
	}

	for word, orientation := range orientationAliases {
		if strings.Contains(text, word) {
			p.Orientation = orientation
			p.HasOrientation = true
			text = strings.ReplaceAll(text, word, " ")
		}
	}

	// 采样器：先看中文别名，再看英文名
	lower := strings.ToLower(text)
	for alias, name := range samplerAliases {
		if idx := strings.Index(lower, alias); idx >= 0 {
			p.Sampler = name
			p.HasSampler = true
			text = text[:idx] + " " + text[idx+len(alias):]
			lower = strings.ToLower(text)
			break
		}
	}
	if !p.HasSampler {
		for _, name := range samplerNames {
			if idx := strings.Index(lower, strings.ToLower(name)); idx >= 0 {
				p.Sampler = name
				p.HasSampler = true
				text = text[:idx] + " " + text[idx+len(name):]
				break
			}
		}
	}

	p.Prompt = cleanPrompt(text)
	return p
}

// buildJob 把用户输入 + 用户默认参数 + 全局默认参数合成一次绘图任务。
func buildJob(text string, cfg Config, us UserSettings) (drawJob, parsedParams) {
	p := parseParams(text)
	job := drawJob{
		Prompt:   p.Prompt,
		Negative: cfg.DefaultNegative,
		Sampler:  cfg.DefaultSampler,
		Steps:    cfg.DefaultSteps,
		CFG:      cfg.DefaultCFG,
		Seed:     -1,
		Count:    1,
		Denoise:  0.6,
		Mode:     "txt2img",
	}

	if us.Negative != "" {
		job.Negative = us.Negative
	}
	if p.HasNegative {
		job.Negative = p.Negative
	}

	// 尺寸优先级：输入里写死 > 用户默认 > 全局默认 > 方向
	if p.HasSize {
		job.Width, job.Height = p.Width, p.Height
	} else if us.Width > 0 && us.Height > 0 {
		job.Width, job.Height = us.Width, us.Height
	} else if cfg.DefaultWidth > 0 && cfg.DefaultHeight > 0 {
		job.Width, job.Height = cfg.DefaultWidth, cfg.DefaultHeight
	} else if p.HasOrientation {
		job.Orientation = p.Orientation
	} else if us.Orientation != "" {
		job.Orientation = us.Orientation
	}

	if p.HasSteps {
		job.Steps = p.Steps
	} else if us.Steps > 0 {
		job.Steps = us.Steps
	}
	if cfg.MaxSteps > 0 && job.Steps > cfg.MaxSteps {
		job.Steps = cfg.MaxSteps
	}
	if job.Steps < 1 {
		job.Steps = 1
	}

	if p.HasCFG {
		job.CFG = p.CFG
	} else if us.CFG > 0 {
		job.CFG = us.CFG
	}
	if job.CFG < 1 {
		job.CFG = 1
	}

	if p.HasSampler {
		job.Sampler = p.Sampler
	} else if us.Sampler != "" {
		job.Sampler = us.Sampler
	}

	if p.HasSeed {
		job.Seed = p.Seed
	}
	if p.HasCount {
		job.Count = p.Count
	}
	if cfg.MaxN > 0 && job.Count > cfg.MaxN {
		job.Count = cfg.MaxN
	}
	if job.Count < 1 {
		job.Count = 1
	}

	if p.HasDenoise {
		job.Denoise = p.Denoise
	}
	if job.Denoise < 0.05 {
		job.Denoise = 0.05
	}
	if job.Denoise > 1 {
		job.Denoise = 1
	}

	if p.HasHires {
		job.HiresScale = p.HiresScale
	}
	return job, p
}

func removeAll(text, sub string) string {
	if sub == "" {
		return text
	}
	return strings.ReplaceAll(text, sub, " ")
}

func cleanPrompt(text string) string {
	text = strings.ReplaceAll(text, "，", ", ")
	text = strings.ReplaceAll(text, "、", ", ")
	text = strings.ReplaceAll(text, "\n", " ")
	text = strings.Join(strings.Fields(text), " ")
	for strings.Contains(text, ", ,") {
		text = strings.ReplaceAll(text, ", ,", ",")
	}
	text = strings.Trim(text, " ,")
	return text
}

// formatSize 返回 "宽x高" 或者方向描述，用于回复文案。
func formatSize(job drawJob, resp drawResponse) string {
	if resp.Width > 0 && resp.Height > 0 {
		return strconv.Itoa(resp.Width) + "x" + strconv.Itoa(resp.Height)
	}
	if job.Width > 0 && job.Height > 0 {
		return strconv.Itoa(job.Width) + "x" + strconv.Itoa(job.Height)
	}
	switch job.Orientation {
	case "landscape":
		return "横图"
	case "square":
		return "方图"
	default:
		return "竖图"
	}
}
