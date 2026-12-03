package socmark

import (
	"os"
	"strings"
	"testing"
)

// TestLiveSources 真实网络联调，默认跳过；设置 SOCMARK_LIVE=1 后运行
func TestLiveSources(t *testing.T) {
	if os.Getenv("SOCMARK_LIVE") == "" {
		t.Skip("set SOCMARK_LIVE=1 to run live source tests")
	}
	body, err := httpGet(antutuSocURL)
	if err != nil {
		t.Fatalf("antutu soc: %v", err)
	}
	socRows := parseSocRank(string(body))
	t.Logf("antutu soc rows=%d", len(socRows))
	if len(socRows) < 10 {
		t.Fatalf("too few soc rows: %d", len(socRows))
	}
	t.Logf("top soc: %+v", socRows[0])

	body, err = httpGet(antutuPhoneURL)
	if err != nil {
		t.Fatalf("antutu phone: %v", err)
	}
	phoneRows := parsePhoneRank(string(body))
	t.Logf("antutu phone rows=%d, top=%+v", len(phoneRows), phoneRows[0])
	if len(phoneRows) < 10 {
		t.Fatalf("too few phone rows: %d", len(phoneRows))
	}

	chips, err := chipList()
	if err != nil {
		t.Fatalf("socpk: %v", err)
	}
	t.Logf("socpk chips=%d", len(chips))
	for _, kw := range []string{"天玑9500", "骁龙8Elite", "A19 Pro", "麒麟9020"} {
		if c, ok := findChip(kw); ok {
			t.Logf("findChip(%s) -> %s | %s | %s", kw, c.Name, c.NameEN, c.benchText())
		} else {
			t.Errorf("findChip(%s) failed", kw)
		}
	}
	if c, ok := findChip("天玑9500"); ok {
		txt := socText(c)
		t.Logf("socText:\n%s", txt)
		if !strings.Contains(txt, "安兔兔") {
			t.Error("socText missing antutu")
		}
	}

	dxo, err := dxoList()
	if err != nil {
		t.Fatalf("dxo: %v", err)
	}
	t.Logf("dxo=%d, top=%+v", len(dxo), dxo[0])
	if len(dxo) < 20 {
		t.Fatalf("too few dxo devices: %d", len(dxo))
	}

	gpu, err := ladderOf("gpu")
	if err != nil {
		t.Fatalf("gpu ladder: %v", err)
	}
	t.Logf("gpu ladder updated=%s tiers=%d first=%v", gpu.Updated, len(gpu.Tiers), gpu.Tiers[0].Models)
	if len(gpu.Tiers) < 5 {
		t.Fatalf("too few gpu tiers: %d", len(gpu.Tiers))
	}
	cpu, err := ladderOf("cpu")
	if err != nil {
		t.Fatalf("cpu ladder: %v", err)
	}
	t.Logf("cpu ladder updated=%s tiers=%d first=%v", cpu.Updated, len(cpu.Tiers), cpu.Tiers[0].Models)
	if len(cpu.Tiers) < 5 {
		t.Fatalf("too few cpu tiers: %d", len(cpu.Tiers))
	}
}
