package wordcloud

import (
	"math/rand"
	"os"
	"testing"

	"github.com/FloatTech/ZeroBot-Plugin/gpuaccel"
	"github.com/FloatTech/gg"
	"github.com/disintegration/imaging"
)

// TestMain go test 的工作目录设为项目根，data/Font 相对路径才能加载
func TestMain(m *testing.M) {
	_ = os.Chdir("../..")
	os.Exit(m.Run())
}

func sampleWords() []freqPair {
	return []freqPair{
		{"今天", 312}, {"明日方舟", 287}, {"抽卡", 260}, {"攻略", 241}, {"视频", 220},
		{"游戏", 205}, {"版本", 190}, {"活动", 178}, {"复刻", 160}, {"立绘", 150},
		{"主线", 141}, {"剧情", 133}, {"角色", 126}, {"强度", 118}, {"公会", 110},
		{"副本", 103}, {"装备", 96}, {"等级", 90}, {"任务", 85}, {"奖励", 80},
		{"周末", 76}, {"晚上", 72}, {"下午", 68}, {"时间", 64}, {"问题", 60},
		{"更新", 57}, {"维护", 54}, {"官方", 51}, {"公告", 48}, {"主播", 45},
		{"直播", 42}, {"弹幕", 39}, {"全明星", 36}, {"锦标赛", 34}, {"决赛", 31},
		{"冠军", 29}, {"皮肤", 27}, {"特效", 25}, {"手感", 23}, {"优化", 21},
		{"帧率", 19}, {"网络", 17}, {"延迟", 15}, {"队友", 13}, {"匹配", 11},
		{"段位", 9}, {"上分", 7}, {"连败", 5}, {"心态", 3}, {"快乐", 2},
	}
}

func TestLayoutWordsNoOverlap(t *testing.T) {
	glow, _, err := getFonts()
	if err != nil {
		t.Skipf("字体缺失，跳过: %v", err)
	}
	c := gg.NewContext(imgW, imgH)
	rng := rand.New(rand.NewSource(42))
	placed := layoutWords(c, sampleWords(), glow, rng)
	if len(placed) < len(sampleWords())*9/10 {
		t.Fatalf("布局放置词数过少: %d/%d", len(placed), len(sampleWords()))
	}
	for i := range placed {
		ri := rect{placed[i].cx - placed[i].w/2, placed[i].cy - placed[i].h/2, placed[i].w, placed[i].h}
		if ri.x0 < marginX || ri.y0 < usableTop || ri.x0+ri.w > imgW-marginX || ri.y0+ri.h > usableBot {
			t.Errorf("词 %q 越界: %+v", placed[i].Word, ri)
		}
		for j := i + 1; j < len(placed); j++ {
			rj := rect{placed[j].cx - placed[j].w/2, placed[j].cy - placed[j].h/2, placed[j].w, placed[j].h}
			if ri.intersects(rj) {
				t.Errorf("词 %q 与 %q 重叠", placed[i].Word, placed[j].Word)
			}
		}
	}
}

func TestRenderWordCloudAllPalettes(t *testing.T) {
	glow, bold, err := getFonts()
	if err != nil {
		t.Skipf("字体缺失，跳过: %v", err)
	}
	_ = glow
	_ = bold
	for pid := 1; pid <= len(palettes); pid++ {
		data, gpuUsed, _, err := renderWordCloud(sampleWords(), "测试群聊群", 1000, pid, 7, imaging.Blur)
		if err != nil {
			t.Fatalf("配色%d 渲染失败: %v", pid, err)
		}
		if len(data) < 10*1024 {
			t.Errorf("配色%d 输出过小: %d bytes", pid, len(data))
		}
		// 目视检查开关：WORDCLOUD_PREVIEW=1 时输出预览图到缓存目录
		if os.Getenv("WORDCLOUD_PREVIEW") != "" {
			_ = os.MkdirAll(cachePath, 0755)
			p := cachePath + "preview_palette" + string(rune('0'+pid)) + ".jpg"
			if e := os.WriteFile(p, data, 0644); e == nil {
				t.Logf("预览: %s (gpu=%v)", p, gpuUsed)
			}
		}
	}
}

func TestLayoutDeterministic(t *testing.T) {
	glow, _, err := getFonts()
	if err != nil {
		t.Skipf("字体缺失，跳过: %v", err)
	}
	c := gg.NewContext(imgW, imgH)
	p1 := layoutWords(c, sampleWords(), glow, rand.New(rand.NewSource(99)))
	p2 := layoutWords(c, sampleWords(), glow, rand.New(rand.NewSource(99)))
	if len(p1) != len(p2) {
		t.Fatalf("同 seed 布局词数不一致: %d vs %d", len(p1), len(p2))
	}
	for i := range p1 {
		if p1[i] != p2[i] {
			t.Errorf("同 seed 布局第 %d 词不一致: %+v vs %+v", i, p1[i], p2[i])
		}
	}
	p3 := layoutWords(c, sampleWords(), glow, rand.New(rand.NewSource(100)))
	same := len(p3) == len(p1)
	if same {
		for i := range p1 {
			if p1[i] != p3[i] {
				same = false
				break
			}
		}
	}
	if same {
		t.Error("不同 seed 布局完全相同，随机性失效")
	}
}

// BenchmarkRenderCPU 纯 CPU 模糊基线（imaging.Blur）
func BenchmarkRenderCPU(b *testing.B) {
	_, _, err := getFonts()
	if err != nil {
		b.Skipf("字体缺失: %v", err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _, _, err := renderWordCloud(sampleWords(), "性能测试群", 1000, 1, int64(i), imaging.Blur)
		if err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkRenderGPU 生产路径（gpuaccel.Blur，无 GPU 自动回退 CPU）
func BenchmarkRenderGPU(b *testing.B) {
	_, _, err := getFonts()
	if err != nil {
		b.Skipf("字体缺失: %v", err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _, _, err := renderWordCloud(sampleWords(), "性能测试群", 1000, 1, int64(i), gpuaccel.Blur)
		if err != nil {
			b.Fatal(err)
		}
	}
}
