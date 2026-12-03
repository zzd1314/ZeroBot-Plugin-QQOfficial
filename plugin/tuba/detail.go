package tuba

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/antchfx/htmlquery"
	"github.com/sirupsen/logrus"
	stdhtml "golang.org/x/net/html"
)

func detailPath(id string) string {
	return filepath.Join(dataDir, "details", id+".json")
}

func loadCachedDetail(id string) *Detail {
	b, err := os.ReadFile(detailPath(id))
	if err != nil {
		return nil
	}
	var d Detail
	if json.Unmarshal(b, &d) != nil {
		return nil
	}
	return &d
}

func saveDetail(d *Detail) {
	b, err := json.Marshal(d)
	if err != nil {
		return
	}
	if err = atomicWrite(detailPath(d.ID), b); err != nil {
		logrus.Warnf("[tuba] 写入详情缓存失败: %v", err)
	}
}

func idPrefix(id string) string {
	if len(id) >= 4 {
		return id[:4]
	}
	return id
}

// getDetail 获取配件详情（带缓存）
func getDetail(it Item) (*Detail, error) {
	if d := loadCachedDetail(it.ID); d != nil && time.Since(time.Unix(d.Updated, 0)) < detailTTL {
		return d, nil
	}
	url := it.URL
	if url == "" {
		url = fmt.Sprintf("https://detail.zol.com.cn/%s/index%s.shtml", catSlug(it.Cat), it.ID)
	}
	body, err := fetchZOL(url)
	if err != nil {
		if d := loadCachedDetail(it.ID); d != nil {
			logrus.Warnf("[tuba] 更新详情失败，使用缓存: %v", err)
			return d, nil
		}
		return nil, err
	}
	text := zolText(body)
	doc, perr := htmlquery.Parse(strings.NewReader(text))
	if perr != nil {
		return nil, perr
	}
	d := parseDetailDoc(doc, it)
	d.Params = parseShortParams(text)
	if pb, e := fetchZOL(fmt.Sprintf("https://detail.zol.com.cn/%s/%s/param.shtml", idPrefix(it.ID), it.ID)); e == nil {
		if ps := parseParams(zolText(pb)); len(ps) > 0 {
			d.Params = ps
		}
	}
	if prices := zolPriceHistory(it.ID); len(prices) > 0 {
		mergeZOLHistory(it.ID, prices)
	}
	d.Updated = time.Now().Unix()
	saveDetail(d)
	if d.RefPrice > 0 {
		recordSnapshot(it.ID, d.RefPrice)
	}
	return d, nil
}

func parseDetailDoc(doc *stdhtml.Node, it Item) *Detail {
	d := &Detail{
		ID:       it.ID,
		Name:     it.Name,
		Cat:      it.Cat,
		Vendor:   it.Vendor,
		RefPrice: it.Price,
		Image:    it.Image,
	}
	// 参考价
	for _, expr := range []string{
		"//span[contains(@class,'price-normal')]//b[@class='price-type']",
		"//b[@class='price-type']",
		"//span[contains(@class,'price')]//em[@class='price-type']",
	} {
		if n := htmlquery.FindOne(doc, expr); n != nil {
			if v := atoiPrice(htmlquery.InnerText(n)); v > 0 {
				d.RefPrice = v
				break
			}
		}
	}
	// 电商平台报价
	for _, li := range htmlquery.Find(doc, "//li[contains(@class,'item-commerce')]") {
		nameNode := htmlquery.FindOne(li, ".//span[@class='m-name']/text()")
		priceNode := htmlquery.FindOne(li, ".//span[contains(@class,'m-price')]")
		if nameNode == nil || priceNode == nil {
			continue
		}
		name := cleanText(htmlquery.InnerText(nameNode))
		if name == "" {
			continue
		}
		price := atoiPrice(htmlquery.InnerText(priceNode))
		if price <= 0 {
			continue
		}
		u := ""
		if a := htmlquery.FindOne(li, ".//a"); a != nil {
			u = htmlquery.SelectAttr(a, "href")
			if strings.HasPrefix(u, "//") {
				u = "https:" + u
			}
		}
		d.Platforms = append(d.Platforms, Platform{Name: name, Price: price, URL: u})
	}
	// 经销商报价区间
	if dd := htmlquery.FindOne(doc, "//dd[@id='_j_local_price']"); dd != nil {
		txt := cleanText(htmlquery.InnerText(dd))
		if m := dealerRangeRe.FindStringSubmatch(txt); m != nil {
			d.DealerLow = atoiPrice(m[1])
			d.DealerHigh = atoiPrice(m[2])
		}
		if m := dealerCountRe.FindStringSubmatch(txt); m != nil {
			fmt.Sscanf(m[1], "%d", &d.DealerCount)
		}
	}
	return d
}

var (
	dealerRangeRe = regexp.MustCompile(`([0-9,]+)\s*[-~—至]\s*([0-9,]+)`)
	dealerCountRe = regexp.MustCompile(`共?\s*(\d+)\s*家`)
	shortParamRe  = regexp.MustCompile(`<span>([^<：]{1,16})：</span>([^<]{1,48})</p>`)
)

// parseParams 解析完整参数页
func parseParams(pageHTML string) []Param {
	doc, err := htmlquery.Parse(strings.NewReader(pageHTML))
	if err != nil {
		return nil
	}
	var params []Param
	for _, tbl := range htmlquery.Find(doc, "//table") {
		group := ""
		if hd := htmlquery.FindOne(tbl, ".//td[@class='hd']"); hd != nil {
			group = cleanText(htmlquery.InnerText(hd))
		}
		for _, tr := range htmlquery.Find(tbl, ".//tr") {
			th := htmlquery.FindOne(tr, "./th")
			td := htmlquery.FindOne(tr, "./td")
			if th == nil || td == nil {
				continue
			}
			k := cleanText(htmlquery.InnerText(th))
			v := cleanText(htmlquery.InnerText(td))
			if k == "" || v == "" || strings.Contains(v, "暂无数据") {
				continue
			}
			if len([]rune(v)) > 60 {
				v = string([]rune(v)[:60]) + "…"
			}
			params = append(params, Param{Group: group, Key: k, Value: v})
		}
	}
	return params
}

// parseShortParams 从详情页正文提取少量参数（参数页失败时兜底）
func parseShortParams(pageHTML string) []Param {
	var params []Param
	for _, m := range shortParamRe.FindAllStringSubmatch(pageHTML, 20) {
		k := cleanText(m[1])
		v := cleanText(m[2])
		if k == "" || v == "" {
			continue
		}
		params = append(params, Param{Key: k, Value: v})
	}
	return params
}

// zolPriceHistory 解析 ZOL 报价页里 chartArr 内嵌的历史价格（有则用，没有则为空）
func zolPriceHistory(id string) map[string]int {
	body, err := fetchZOL(fmt.Sprintf("https://detail.zol.com.cn/%s/%s/price.shtml", idPrefix(id), id))
	if err != nil {
		return nil
	}
	text := zolText(body)
	i := strings.Index(text, "var chartArr")
	if i < 0 {
		return nil
	}
	seg := text[i:]
	l := strings.Index(seg, "{")
	if l < 0 {
		return nil
	}
	r := strings.Index(seg[l:], "};")
	if r < 0 {
		return nil
	}
	seg = seg[l : l+r+1]
	var arr map[string]map[string]float64
	if json.Unmarshal([]byte(seg), &arr) != nil {
		return nil
	}
	out := map[string]int{}
	for _, key := range []string{"prices", "jdprice", "tmallprice"} {
		for d, v := range arr[key] {
			if v > 0 {
				out[d] = int(v)
			}
		}
	}
	return out
}
