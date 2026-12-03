package aipainting

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// 参数解析：中文后缀写法必须能从提示词里剥干净，并正确合并优先级。
func TestBuildJob(t *testing.T) {
	cfg := defaultConfig()
	job, parsed := buildJob("1girl, 白裙, 樱花, 长发 横图 步数25 Euler a 2张 种子123 负面提示词=lowres",
		cfg, UserSettings{})

	for _, unwanted := range []string{"横图", "步数", "Euler", "2张", "种子", "负面提示词"} {
		if strings.Contains(job.Prompt, unwanted) {
			t.Errorf("提示词里残留了参数 %q: %q", unwanted, job.Prompt)
		}
	}
	if !strings.Contains(job.Prompt, "1girl") {
		t.Errorf("提示词丢失: %q", job.Prompt)
	}
	if job.Orientation != "landscape" {
		t.Errorf("画幅 = %q, 期望 landscape", job.Orientation)
	}
	if job.Steps != 25 {
		t.Errorf("步数 = %d, 期望 25", job.Steps)
	}
	if job.Sampler != "Euler a" {
		t.Errorf("采样器 = %q, 期望 Euler a", job.Sampler)
	}
	if job.Count != 2 {
		t.Errorf("张数 = %d, 期望 2", job.Count)
	}
	if job.Seed != 123 {
		t.Errorf("种子 = %d, 期望 123", job.Seed)
	}
	if job.Negative != "lowres" {
		t.Errorf("负面提示词 = %q, 期望 lowres", job.Negative)
	}
	if !parsed.HasOrientation || !parsed.HasSteps || !parsed.HasSampler {
		t.Errorf("显式参数标记丢失: %+v", parsed)
	}
}

// 显式宽高优先于方向；超出上限的步数/张数要被夹住。
func TestBuildJobClamp(t *testing.T) {
	cfg := defaultConfig()
	cfg.MaxSteps = 40
	cfg.MaxN = 2
	job, _ := buildJob("test 512x768 步数99 5张 横图", cfg, UserSettings{})
	if job.Width != 512 || job.Height != 768 {
		t.Errorf("尺寸 = %dx%d, 期望 512x768", job.Width, job.Height)
	}
	if job.Steps != 40 {
		t.Errorf("步数 = %d, 期望被夹到 40", job.Steps)
	}
	if job.Count != 2 {
		t.Errorf("张数 = %d, 期望被夹到 2", job.Count)
	}
}

// 用户默认参数应生效，但用户输入里的显式值优先级更高。
func TestUserSettings(t *testing.T) {
	cfg := defaultConfig()
	us := UserSettings{Orientation: "square", Steps: 30, Sampler: "DPM++ 2M", Negative: "user-neg"}
	job, _ := buildJob("test", cfg, us)
	if job.Orientation != "square" || job.Steps != 30 || job.Sampler != "DPM++ 2M" || job.Negative != "user-neg" {
		t.Errorf("用户默认未生效: %+v", job)
	}
	job2, _ := buildJob("test 竖图 步数10", cfg, us)
	if job2.Orientation != "portrait" || job2.Steps != 10 {
		t.Errorf("显式参数未覆盖用户默认: %+v", job2)
	}
}

// 违规检测判定：命中拦截等级要拦，安全图要放行，检测器故障时按 strict 策略处理。
func TestCheckImageSafety(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]string
		_ = json.NewDecoder(r.Body).Decode(&payload)
		rating := payload["image"]
		blocked := rating == "questionable" || rating == "explicit"
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(nsfwResponse{
			OK: true, Rating: rating, Blocked: blocked,
			BlockRatings: []string{"questionable", "explicit"},
		})
	}))

	// 用临时 store，别写坏机器人真实运行的 data/config.json
	oldStore := st
	st = newStore(t.TempDir())
	defer func() { st = oldStore }()

	st.UpdateConfig(func(c *Config) {
		c.APIBase = server.URL
		c.APIToken = "test-token"
		c.NSFWCheck = true
		c.NSFWCheckInput = true
		c.NSFWBlockRatings = []string{"questionable", "explicit"}
		c.NSFWStrict = false
	})

	cases := []struct {
		rating string
		safe   bool
	}{
		{"general", true},
		{"sensitive", true},
		{"questionable", false},
		{"explicit", false},
	}
	for _, item := range cases {
		_, safe := checkImageSafety(item.rating, st.Config())
		if safe != item.safe {
			t.Errorf("rating=%s safe=%v, 期望 safe=%v", item.rating, safe, item.safe)
		}
	}

	// 检测器连不上：默认放行，strict 模式拦截
	server.Close()
	if _, safe := checkImageSafety("general", st.Config()); !safe {
		t.Errorf("检测器故障时默认策略应放行")
	}
	st.UpdateConfig(func(c *Config) { c.NSFWStrict = true })
	if _, safe := checkImageSafety("general", st.Config()); safe {
		t.Errorf("nsfw_strict=true 时检测器故障应拦截")
	}
}

// 只在设置了 ZEROBOT_API_TEST=1 时才打真实服务，避免 CI 里无脑失败。
func TestAPIIntegration(t *testing.T) {
	if os.Getenv("ZEROBOT_API_TEST") != "1" {
		t.Skip("设置 ZEROBOT_API_TEST=1 才运行真实 API 测试")
	}
	// 临时 store：真实 API 地址沿用默认值，不写坏机器人运行中的配置
	oldStore := st
	st = newStore(t.TempDir())
	defer func() { st = oldStore }()
	st.UpdateConfig(func(c *Config) {
		c.TimeoutSeconds = 600
	})

	health, err := apiHealth()
	if err != nil {
		t.Fatalf("health 失败: %v", err)
	}
	if !health.OK || health.Model == "" {
		t.Fatalf("health 返回异常: %+v", health)
	}
	t.Logf("health OK model=%s gpu=%s vram_free=%d", health.Model, health.GPU.Name, health.GPU.FreeVRAM)

	status, err := apiStatus()
	if err != nil {
		t.Fatalf("status 失败: %v", err)
	}
	t.Logf("status model=%s family=%s recommended=%v", status.Model, status.ModelFamily, status.Recommended)

	if models, err := apiModels(); err != nil {
		t.Errorf("models 失败: %v", err)
	} else {
		t.Logf("models=%d current=%s", len(models.Models), models.Current)
	}

	resp, err := apiDraw(drawPayload{
		Prompt:         "1girl, solo, cherry blossoms, outdoors",
		NegativePrompt: "lowres, worst quality",
		Width:          512,
		Height:         512,
		Steps:          6,
		CFGScale:       7,
		Seed:           1,
		Sampler:        "Euler a",
		Translate:      false,
	})
	if err != nil {
		t.Fatalf("draw 失败: %v", err)
	}
	if len(resp.Images) == 0 {
		t.Fatalf("draw 没有返回图片: %+v", resp)
	}
	t.Logf("draw OK images=%d seed=%d size=%dx%d elapsed=%.2fs warnings=%v",
		len(resp.Images), resp.Seed, resp.Width, resp.Height, resp.Elapsed, resp.Warnings)

	check, err := apiNSFWCheck(resp.Images[0], []string{"questionable", "explicit"})
	if err != nil {
		t.Errorf("nsfw-check 失败: %v", err)
	} else if check.Rating == "" {
		t.Errorf("nsfw-check 没有返回 rating: %+v", check)
	} else {
		t.Logf("nsfw-check rating=%s blocked=%v scores=%v", check.Rating, check.Blocked, check.Scores)
	}
}
