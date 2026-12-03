package tuba

import (
	"os"
	"path/filepath"
	"testing"
)

// TestLiveZOL 需要联网，默认跳过；执行 TUBA_LIVE=1 go test ./plugin/tuba -run TestLiveZOL -v 可做真实数据校验
func TestLiveZOL(t *testing.T) {
	if os.Getenv("TUBA_LIVE") == "" {
		t.Skip("设置 TUBA_LIVE=1 才执行联网校验")
	}
	dataDir = t.TempDir()
	histFile = filepath.Join(t.TempDir(), "history.json")
	for _, cd := range catDefs {
		body, err := fetchZOL(catalogPageURL(cd, 1))
		if err != nil {
			t.Errorf("%s 列表抓取失败: %v", cd.Label, err)
			continue
		}
		items := parseCatalogPage(cd.Key, zolText(body))
		if len(items) == 0 {
			t.Errorf("%s 列表解析为空", cd.Label)
			continue
		}
		t.Logf("%s: %d 件，示例: [%s] ¥%d %s", cd.Label, len(items), items[0].Name, items[0].Price, items[0].Vendor)
	}

	const id = "1805095"
	it := Item{ID: id, Cat: "cpu", Name: "Intel 酷睿 i9 14900K", URL: "https://detail.zol.com.cn/cpu/index1805095.shtml"}
	d, err := getDetail(it)
	if err != nil {
		t.Fatalf("详情抓取失败: %v", err)
	}
	t.Logf("详情: %s 参考价 ¥%d 平台 %+v 经销商 ¥%d-%d 参数 %d 条",
		d.Name, d.RefPrice, d.Platforms, d.DealerLow, d.DealerHigh, len(d.Params))
	if d.RefPrice <= 0 && len(d.Platforms) == 0 {
		t.Fatal("详情未解析到任何价格")
	}
	png, rerr := renderDetailCard(d, it)
	if rerr != nil {
		t.Fatalf("详情卡片渲染失败: %v", rerr)
	}
	t.Logf("详情卡片渲染成功，%d 字节", len(png))

	// 停产/长尾型号依赖站内搜索兜底
	if res := liveSearch("i3-4170"); len(res) == 0 {
		t.Error("实时搜索 i3-4170 无结果")
	} else {
		t.Logf("实时搜索 i3-4170 命中 %d 条，首条: [%s] ¥%d %s", len(res), res[0].Name, res[0].Price, res[0].Vendor)
	}
	if res := liveSearch("iPhone 15"); len(res) == 0 {
		t.Error("实时搜索 iPhone 15 无结果")
	} else {
		t.Logf("实时搜索 iPhone 15 命中 %d 条，首条: [%s] ¥%d %s", len(res), res[0].Name, res[0].Price, res[0].Vendor)
		if res[0].Cat != "phone" {
			t.Errorf("iPhone 15 应归类为手机，实际 %q", res[0].Cat)
		}
	}
	if res := bingSearch("i3-4170"); len(res) == 0 {
		t.Log("Bing 兜底不可用（不影响主流程）")
	} else {
		t.Logf("Bing 兜底命中 %d 条，首条: [%s] %s", len(res), res[0].Name, res[0].URL)
	}
}
