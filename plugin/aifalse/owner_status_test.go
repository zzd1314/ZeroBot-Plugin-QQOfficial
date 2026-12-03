// owner_status_test.go 主人状态渲染冒烟测试：伪造米环数据渲染横屏卡，确认不 panic 且产出非空 PNG
package aifalse

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRenderOwnerCard(t *testing.T) {
	now := time.Now()
	sum := &mibandSummary{
		Now:    now.UnixMilli(),
		Online: true,
	}
	sum.LastReport.Ts = now.UnixMilli()
	sum.LastReport.Source = "cloud"
	sum.LastReport.Steps = 747
	sum.LastReport.HR = 77
	batt := 82
	sum.LastReport.BandBattery = &batt
	sum.Today.Steps = 4382
	sum.Today.Distance = 3120.5
	sum.Today.Calories = 176.0
	sum.HR.Latest = 77
	sum.HR.LatestTs = now.UnixMilli()
	sum.HR.Avg24 = 81.2
	sum.HR.Min24 = 46
	sum.HR.Max24 = 132
	sum.HR.Cnt24 = 600
	sum.Sleep.StartTs = now.Add(-9 * time.Hour).UnixMilli()
	sum.Sleep.EndTs = now.Add(-4 * time.Hour).UnixMilli()
	sum.Sleep.Deep = 87
	sum.Sleep.Light = 98
	sum.Sleep.Rem = 62
	sum.Sleep.Awake = 12
	sum.StepGoal = 8000

	d := &ownerRenderData{Sum: sum}
	d.Sleep = &mibandSleep{
		StartTs: sum.Sleep.StartTs, EndTs: sum.Sleep.EndTs,
		Deep: sum.Sleep.Deep, Light: sum.Sleep.Light, Rem: sum.Sleep.Rem, Awake: sum.Sleep.Awake,
		Date: now.Format("2006-01-02"),
	}
	// 近 14 次睡眠（趋势图，API 最新在前）
	for i := 0; i < 14; i++ {
		st := now.AddDate(0, 0, -i).Add(-6 * time.Hour)
		d.SleepList = append(d.SleepList, mibandSleep{
			StartTs: st.UnixMilli(),
			EndTs:   st.Add(time.Duration(230+i*9) * time.Minute).UnixMilli(),
			Deep:    50 + i*4, Light: 130 + i*3, Rem: 35 + i*2, Awake: (i % 3) * 6,
			Date: st.Format("2006-01-02"),
		})
	}
	// 最近上报记录（10 条）
	for i := 0; i < 10; i++ {
		hr := 68 + i
		st := 700 + i*17
		d.History = append(d.History, mibandHistory{
			ID: int64(30 - i), Ts: now.Add(-time.Duration(i*5) * time.Minute).UnixMilli(),
			Source: "cloud", Steps: &st, Distance: 450 + float64(i)*18,
			Calories: 20 + float64(i)*2, HR: &hr,
		})
	}
	for i := 0; i < 7; i++ {
		d.Steps = append(d.Steps, mibandStep{
			Date:     now.AddDate(0, 0, i-6).Format("2006-01-02"),
			Steps:    []int{6543, 8123, 4210, 9987, 3210, 7654, 4382}[i],
			Distance: 4320.0,
			Calories: 286.0,
		})
	}
	for i := 0; i < 24; i++ {
		d.HRPoints = append(d.HRPoints, mibandHRPoint{
			Ts:    now.Add(time.Duration(i-23) * time.Hour).UnixMilli(),
			Value: 60 + i%17*3,
		})
	}

	img, err := renderOwnerCard(d)
	if err != nil {
		t.Fatal(err)
	}
	if img == nil || img.Bounds().Dx() != ovW {
		t.Fatalf("画布宽度异常: %v", img.Bounds())
	}
	// 落盘供人工视觉检查
	out := filepath.Join(t.TempDir(), "owner_card.png")
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err = png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	if st, err := f.Stat(); err != nil || st.Size() < 1024 {
		t.Fatalf("PNG 产出异常: %v %v", st, err)
	}
	// 设置 OWNER_PREVIEW 环境变量时额外落盘，便于人工视觉检查
	if p := os.Getenv("OWNER_PREVIEW"); p != "" {
		var buf bytes.Buffer
		if err = png.Encode(&buf, img); err == nil {
			_ = os.WriteFile(p, buf.Bytes(), 0644)
			t.Log("预览已保存:", p)
		}
	}
	t.Log("渲染成功:", out)
}
