package tuba

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/antchfx/htmlquery"
)

func TestParseCatalogPage(t *testing.T) {
	const page = `<html><body><ul>
<li data-follow-id="p1805095">
  <a class="pic" href="/cpu/index1805095.shtml"><img width="220" height="165" .src="//img.zol.com.cn/a.jpg"></a>
  <h3><a href="/cpu/index1805095.shtml" title="Intel 酷睿 i9 14900K酷睿14代">Intel 酷睿 i9 14900K<span>酷睿14代，24核32线程</span></a></h3>
  <div class="price-row"><span class="price price-normal"><b class="price-sign">￥</b><b class="price-type">4999</b></span></div>
</li>
<li data-follow-id="p2126096">
  <h3><a href="/vga/index2126096.shtml">七彩虹 iGame RTX 4070 SUPER</a></h3>
  <span class="price">暂无报价</span>
</li>
</ul></body></html>`
	items := parseCatalogPage("cpu", page)
	if len(items) != 2 {
		t.Fatalf("期望 2 件，实际 %d", len(items))
	}
	it := items[0]
	if it.ID != "1805095" || it.Name != "Intel 酷睿 i9 14900K" || it.Price != 4999 {
		t.Fatalf("解析结果不符: %+v", it)
	}
	if it.Vendor != "Intel" {
		t.Fatalf("厂商识别失败: %q", it.Vendor)
	}
	if it.URL != "https://detail.zol.com.cn/cpu/index1805095.shtml" {
		t.Fatalf("URL 解析失败: %q", it.URL)
	}
	if it.Image != "https://img.zol.com.cn/a.jpg" {
		t.Fatalf("图片解析失败: %q", it.Image)
	}
	if items[1].Price != 0 {
		t.Fatalf("暂无报价应为 0，实际 %d", items[1].Price)
	}
}

func TestParseDetailDoc(t *testing.T) {
	const page = `<html><body>
<span class="price price-normal"><b class="price-sign">￥</b><b class="price-type">4999</b></span>
<ul>
<li class="item-commerce"><div><a href="//item.jd.com/1.html"><span class="m-name">京东<span class="m-price _j_price_num">￥3569</span></span></a></div></li>
<li class="item-commerce"><div><a href="//detail.tmall.com/2"><span class="m-name">天猫<span class="m-price">￥3998</span></span></a></div></li>
</ul>
<dd id="_j_local_price"><a class="price">￥2309-4499</a>（共17家经销商）</dd>
</body></html>`
	doc, err := htmlquery.Parse(strings.NewReader(page))
	if err != nil {
		t.Fatal(err)
	}
	d := parseDetailDoc(doc, Item{ID: "1805095", Name: "Intel 酷睿 i9 14900K", Cat: "cpu", Price: 1})
	if d.RefPrice != 4999 {
		t.Fatalf("参考价解析失败: %d", d.RefPrice)
	}
	if len(d.Platforms) != 2 {
		t.Fatalf("平台数量不符: %+v", d.Platforms)
	}
	if d.Platforms[0].Name != "京东" || d.Platforms[0].Price != 3569 {
		t.Fatalf("京东解析失败: %+v", d.Platforms[0])
	}
	if d.Platforms[1].Name != "天猫" || d.Platforms[1].Price != 3998 {
		t.Fatalf("天猫解析失败: %+v", d.Platforms[1])
	}
	if d.Platforms[0].URL != "https://item.jd.com/1.html" {
		t.Fatalf("平台链接解析失败: %q", d.Platforms[0].URL)
	}
	if d.DealerLow != 2309 || d.DealerHigh != 4499 || d.DealerCount != 17 {
		t.Fatalf("经销商区间解析失败: %d-%d (%d)", d.DealerLow, d.DealerHigh, d.DealerCount)
	}
}

func TestParseParams(t *testing.T) {
	const page = `<html><body><table>
<tr><td class="hd" colspan="2">基本参数</td></tr>
<tr><th><span>适用类型</span></th><td><span>台式机</span><em>纠错</em></td></tr>
<tr><th>核心数量</th><td>24核心</td></tr>
<tr><th>空值</th><td>暂无数据</td></tr>
</table></body></html>`
	params := parseParams(page)
	if len(params) != 2 {
		t.Fatalf("期望 2 条参数，实际 %d: %+v", len(params), params)
	}
	if params[0].Group != "基本参数" || params[0].Key != "适用类型" || params[0].Value != "台式机" {
		t.Fatalf("参数解析失败: %+v", params[0])
	}
	if params[1].Key != "核心数量" || params[1].Value != "24核心" {
		t.Fatalf("参数解析失败: %+v", params[1])
	}
}

func TestPctChange(t *testing.T) {
	now := time.Date(2026, 11, 5, 12, 0, 0, 0, time.Local)
	pts := []histPoint{
		{"2026-10-06", 4000},
		{"2026-10-29", 4800},
		{"2026-11-04", 5000},
		{"2026-11-05", 5200},
	}
	if pct, base, ok := pctChange(pts, 1, now); !ok || pct != 4 || base != 5000 {
		t.Fatalf("1 日涨跌计算错误: pct=%v base=%d ok=%v", pct, base, ok)
	}
	if pct, base, ok := pctChange(pts, 7, now); !ok || math.Abs(pct-8.333333333333333) > 1e-9 || base != 4800 {
		t.Fatalf("7 日涨跌计算错误: pct=%v base=%d ok=%v", pct, base, ok)
	}
	if pct, base, ok := pctChange(pts, 30, now); !ok || base != 4000 {
		t.Fatalf("30 日涨跌计算错误: pct=%v base=%d ok=%v", pct, base, ok)
	}
	// 缺少对应历史点时不可用
	if _, _, ok := pctChange(pts[:1], 7, now); ok {
		t.Fatal("不足历史数据时不应返回结果")
	}
}

func TestPlanSum(t *testing.T) {
	entries := []planEntry{
		{Name: "CPU", Price: 1449, Qty: 1},
		{Name: "显卡", Price: 4299, Qty: 2},
	}
	if got := planTotal(entries); got != 1449+4299*2 {
		t.Fatalf("总价计算错误: %d", got)
	}
	if got := planItemCount(entries); got != 3 {
		t.Fatalf("件数计算错误: %d", got)
	}
}

func TestParseKeyword(t *testing.T) {
	cases := []struct {
		raw string
		kw  string
		cat string
	}{
		{"14600K", "14600K", ""},
		{"14600K cpu", "14600K", "cpu"},
		{"显卡", "", "vga"},
		{"RTX 4070 显卡", "RTX 4070", "vga"},
		{"b760 主板", "b760", "motherboard"},
	}
	for _, c := range cases {
		kw, cat := parseKeyword(c.raw)
		if kw != c.kw || cat != c.cat {
			t.Fatalf("parseKeyword(%q) = (%q,%q)，期望 (%q,%q)", c.raw, kw, cat, c.kw, c.cat)
		}
	}
}

func TestSearchTokens(t *testing.T) {
	it := Item{Name: "华硕 TUF-RTX4070-12G-GAMING", Cat: "vga", Vendor: "华硕"}
	for _, kw := range []string{"华硕 4070", "RTX 4070", "tuf 4070"} {
		if s := rankItem(it, normTokens(kw)); s <= 0 {
			t.Fatalf("%q 应命中，实际分数 %d", kw, s)
		}
	}
	if s := rankItem(it, normTokens("华硕 4080")); s != 0 {
		t.Fatalf("不存在的词元不应命中，实际分数 %d", s)
	}
}

func TestParseSources(t *testing.T) {
	const page = `<a href="//detail.zol.com.cn/vga/msi/">微星</a>
<a href="//detail.zol.com.cn/vga/beijing/">北京</a>
<a href="//detail.zol.com.cn/vga/s1234/">系列</a>
<a href="//detail.zol.com.cn/vga/msi/2.html">第二页</a>
<a href="//detail.zol.com.cn/vga/sapphire/">蓝宝石</a>
<a href="//detail.zol.com.cn/vga/cheap.html">价格</a>`
	got := parseSources("vga", page)
	want := []string{"cheap.html", "msi/", "s1234/", "sapphire/"}
	if len(got) != len(want) {
		t.Fatalf("筛选入口数量错误: %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("筛选入口解析错误: %+v", got)
		}
	}
}

func TestParseSearchPage(t *testing.T) {
	const page = `<ul class="article-list">
<li><span class="price">730元起</span><a href="//detail.zol.com.cn/cpu/index392931.shtml">Intel 酷睿i3 4160</a></li>
<li><span class="price">599元起</span><a href="//detail.zol.com.cn/cpu/index403175.shtml">Intel 酷睿i3 4170</a></li>
<li><span class="price">9999元</span><a href="//detail.zol.com.cn/news/1.html">资讯</a></li>
</ul>`
	items := parseSearchPage(page)
	if len(items) != 2 {
		t.Fatalf("期望 2 件，实际 %d: %+v", len(items), items)
	}
	it := items[1]
	if it.ID != "403175" || it.Cat != "cpu" || it.Price != 599 {
		t.Fatalf("解析结果不符: %+v", it)
	}
	if it.URL != "https://detail.zol.com.cn/cpu/index403175.shtml" {
		t.Fatalf("URL 解析失败: %q", it.URL)
	}
	if it.Vendor != "Intel" {
		t.Fatalf("厂商识别失败: %q", it.Vendor)
	}
	for _, kw := range []string{"i3-4170", "i3 4170", "4170"} {
		if s := rankItem(it, normTokens(kw)); s <= 0 {
			t.Fatalf("%q 应命中，实际分数 %d", kw, s)
		}
	}
}

func TestParsePhoneSearch(t *testing.T) {
	const page = `<ul class="article-list">
<li><span class="price">5999元起</span><a href="//detail.zol.com.cn/cell_phone/index1427365.shtml">苹果 iPhone 15（128GB）</a></li>
</ul>`
	items := parseSearchPage(page)
	if len(items) != 1 {
		t.Fatalf("期望 1 件，实际 %d: %+v", len(items), items)
	}
	it := items[0]
	if it.Cat != "phone" || it.Vendor != "苹果" || it.Price != 5999 {
		t.Fatalf("手机解析结果不符: %+v", it)
	}
	for _, kw := range []string{"iPhone 15", "iphone15", "苹果 15"} {
		if s := rankItem(it, normTokens(kw)); s <= 0 {
			t.Fatalf("%q 应命中，实际分数 %d", kw, s)
		}
	}
}

func TestParseBingPage(t *testing.T) {
	const page = `<ol>
<li class="b_algo"><h2><a href="https://detail.zol.com.cn/cpu/index403175.shtml">【Intel 酷睿i3 4170】报价_参数_图片_论坛_Intel 酷睿i3 4170 CPU-ZOL中关村在线</a></h2></li>
<li class="b_algo"><h2><a href="https://detail.zol.com.cn/cell_phone/index1427365.shtml">【苹果iPhone 15（128GB）】报价_参数_图片</a></h2></li>
</ol>`
	items := parseBingPage(page)
	if len(items) != 2 {
		t.Fatalf("期望 2 件，实际 %d: %+v", len(items), items)
	}
	if items[0].ID != "403175" || items[0].Name != "Intel 酷睿i3 4170" {
		t.Fatalf("CPU 解析结果不符: %+v", items[0])
	}
	if items[1].Cat != "phone" || items[1].Vendor != "苹果" {
		t.Fatalf("手机解析结果不符: %+v", items[1])
	}
}

func TestSplitQty(t *testing.T) {
	if kw, q := splitQty("14600K ×2"); kw != "14600K" || q != 2 {
		t.Fatalf("splitQty 失败: %q %d", kw, q)
	}
	if kw, q := splitQty("RTX 4070 x3"); kw != "RTX 4070" || q != 3 {
		t.Fatalf("splitQty 小写 x 失败: %q %d", kw, q)
	}
	if kw, q := splitQty("14600K"); kw != "14600K" || q != 1 {
		t.Fatalf("splitQty 默认数量失败: %q %d", kw, q)
	}
}
