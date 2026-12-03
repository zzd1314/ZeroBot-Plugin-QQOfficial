package socmark

import (
	"os"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	if d, err := os.MkdirTemp("", "socmark-test"); err == nil {
		dataDir = d
		defer os.RemoveAll(d)
	}
	os.Exit(m.Run())
}

func TestParseSocRank(t *testing.T) {
	page := `<ul class="list-unstyled newrank-c"><a><div class="nrank-a" style="width:95.24%"></div><div class="nrank-b"><li class="cfirst_3"><span class="numrank num1 link">1</span><div class="cpu-name-box"><span class="model-name">小米<!-- --> <!-- -->玄戒O3</span><span class="memory">(2x 4.35GHz C1-Ultra &amp; 4x 3.68GHz C1-Premium)</span></div></li><li>1178051</li><li>1832719</li><li class="blast">3010770<!-- --> 分</li></div></a></ul>`
	rows := parseSocRank(page)
	if len(rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(rows))
	}
	r := rows[0]
	if r.Rank != 1 || r.Name != "小米 玄戒O3" {
		t.Fatalf("unexpected row: %+v", r)
	}
	if r.CPU != 1178051 || r.GPU != 1832719 || r.Total != 3010770 {
		t.Fatalf("unexpected scores: %+v", r)
	}
	if !strings.Contains(r.Cores, "4.35GHz") || !strings.Contains(r.Cores, "&") {
		t.Fatalf("unexpected cores: %q", r.Cores)
	}
}

func TestParsePhoneRank(t *testing.T) {
	page := `<ul class="list-unstyled newrank-b"><a href="https://u.jd.com/x"><div class="nrank-a" style="width:95.24%"></div><div class="nrank-b"><li class="bfirst"><span class="numrank num1 link">1</span><div class="xjb-name-box"><span class="model-name">红魔12 Pro+</span><span class="memory">(S-8 Elite Extreme Gen 6 16+1024)</span></div></li><li>1378613</li><li>1814879</li><li>735106</li><li>1028248</li><li class="blast">4956846<!-- --> 分</li></div></a></ul>`
	rows := parsePhoneRank(page)
	if len(rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(rows))
	}
	r := rows[0]
	if r.Name != "红魔12 Pro+" || r.Spec == "" {
		t.Fatalf("unexpected row: %+v", r)
	}
	if r.CPU != 1378613 || r.GPU != 1814879 || r.MEM != 735106 || r.UX != 1028248 || r.Total != 4956846 {
		t.Fatalf("unexpected scores: %+v", r)
	}
}

func TestParseLadder(t *testing.T) {
	page := `<p>更新日期：2026年10月</p><table><tr><td>GeForce 50</td><td>RX 9000</td><td>高性能中性能低性能</td><td></td><td></td><td></td><td></td></tr>
<tr><td><a href="#">RTX 5090</a></td><td><a href="#">RX 9070 XT</a></td><td>&nbsp;</td><td></td><td></td><td></td><td></td></tr>
<tr><td><a href="#">RTX 5080</a></td><td>&nbsp;</td><td>&nbsp;</td><td></td><td></td><td></td><td></td></tr></table>`
	data := parseLadder(page)
	if data.Updated != "2026年10月" {
		t.Fatalf("unexpected updated: %q", data.Updated)
	}
	if len(data.Tiers) != 2 {
		t.Fatalf("expected 2 tiers, got %d: %+v", len(data.Tiers), data.Tiers)
	}
	if data.Tiers[0].Models[0] != "RTX 5090" {
		t.Fatalf("unexpected first model: %+v", data.Tiers[0].Models)
	}
}

func TestExtractJSONArray(t *testing.T) {
	page := `var smartphonesAsJson = [{"name":"A","mobileScore":175,"mobile":{"subscores":{"photo":180},"usecases":{"zoom":158}}}];
var speakersAsJson = [];`
	raw := extractJSONArray(page, "smartphonesAsJson")
	if raw == "" {
		t.Fatal("empty json")
	}
	if !strings.Contains(raw, `"mobileScore":175`) {
		t.Fatalf("unexpected json: %s", raw)
	}
}

func TestCalcPPI(t *testing.T) {
	out, err := calcPPI("6.7", "2712x1220")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "PPI：约 443") {
		t.Fatalf("unexpected ppi output: %s", out)
	}
	if _, err := calcPPI("abc", "2712x1220"); err == nil {
		t.Fatal("expected error for bad size")
	}
	if _, err := calcPPI("6.7", "bad"); err == nil {
		t.Fatal("expected error for bad resolution")
	}
}

func TestNameScore(t *testing.T) {
	names := []string{"骁龙 8 Elite Gen5", "Qualcomm Snapdragon 8 Elite Gen 5"}
	if s := nameScore(normName("骁龙8elite"), names); s <= 0 {
		t.Fatal("expected chip match")
	}
	if s := nameScore(normName("不存在的芯片"), names); s != 0 {
		t.Fatalf("unexpected score %d", s)
	}
}
