package shindan

import (
	"math/rand"
	"strings"
	"testing"
)

func TestGenerators(t *testing.T) {
	for _, d := range divinations {
		out := d.gen(rand.New(rand.NewSource(1)), "测试")
		if !strings.Contains(out, "测试") {
			t.Errorf("%s 结果缺少名字: %s", d.title, out)
		}
		if len([]rune(out)) < 10 {
			t.Errorf("%s 结果过短: %s", d.title, out)
		}
	}
}

func TestSeedDeterministic(t *testing.T) {
	a := seedOf("girl", "小明")
	b := seedOf("girl", "小明")
	if a != b {
		t.Fatalf("同名同日种子不一致: %d != %d", a, b)
	}
	if a == seedOf("girl", "小红") {
		t.Fatal("不同名字不应得到相同种子")
	}
	if a == seedOf("waifu", "小明") {
		t.Fatal("不同玩法不应得到相同种子")
	}
}

func TestTitlesUnique(t *testing.T) {
	seen := map[string]bool{}
	for _, d := range divinations {
		names := append([]string{d.title}, d.aliases...)
		for _, n := range names {
			if seen[n] {
				t.Fatalf("命令重复: %s", n)
			}
			seen[n] = true
		}
	}
}
