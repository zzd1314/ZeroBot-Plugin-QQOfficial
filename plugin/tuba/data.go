// Package tuba 图吧助手：电脑配件详细信息、多平台价格、涨跌幅与装机清单
package tuba

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/antchfx/htmlquery"
	"github.com/lithammer/fuzzysearch/fuzzy"
	"github.com/sirupsen/logrus"
	stdhtml "golang.org/x/net/html"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/simplifiedchinese"
)

const (
	zolUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36"

	catalogTTL = 12 * time.Hour
	detailTTL  = 6 * time.Hour
	// ZOL 列表页每次请求过密会跳人机校验，且公开列表最多到第 4 页
	warmPages = 4
)

// catDef 配件大类
type catDef struct {
	Key   string
	Label string
	Slug  string
}

var catDefs = []catDef{
	{"cpu", "CPU", "cpu"},
	{"cooling", "散热器", "cooling_product"},
	{"motherboard", "主板", "motherboard"},
	{"vga", "显卡", "vga"},
	{"memory", "内存条", "memory"},
	{"disk", "硬盘", "hard_drives"},
	{"case", "机箱", "case"},
	{"power", "电源", "power"},
	{"phone", "手机", "cell_phone"},
}

var catAliases = map[string]string{
	"cpu": "cpu", "处理器": "cpu", "中央处理器": "cpu",
	"散热器": "cooling", "散热": "cooling", "水冷": "cooling", "风冷": "cooling",
	"主板": "motherboard", "motherboards": "motherboard", "mobo": "motherboard",
	"显卡": "vga", "gpu": "vga", "显示卡": "vga",
	"内存": "memory", "内存条": "memory",
	"硬盘": "disk", "固态": "disk", "ssd": "disk", "机械硬盘": "disk", "hdd": "disk",
	"机箱": "case",
	"电源": "power", "psu": "power",
	"手机": "phone", "智能机": "phone", "移动电话": "phone", "电话": "phone",
	"phone": "phone", "cellphone": "phone", "mobile": "phone",
}

func catInfo(key string) (catDef, bool) {
	for _, c := range catDefs {
		if c.Key == key {
			return c, true
		}
	}
	return catDef{}, false
}

func catLabel(key string) string {
	if c, ok := catInfo(key); ok {
		return c.Label
	}
	return key
}

func catSlug(key string) string {
	if c, ok := catInfo(key); ok {
		return c.Slug
	}
	return key
}

// catAlias 把用户输入的类别词转成内部 key
func catAlias(s string) (string, bool) {
	k, ok := catAliases[strings.ToLower(strings.TrimSpace(s))]
	return k, ok
}

// Item 一件配件的基础信息
type Item struct {
	ID     string `json:"id"`
	Cat    string `json:"cat"`
	Name   string `json:"name"`
	Sub    string `json:"sub,omitempty"`
	Vendor string `json:"vendor,omitempty"`
	Price  int    `json:"price,omitempty"`
	Image  string `json:"image,omitempty"`
	URL    string `json:"url,omitempty"`
}

// Platform 电商平台报价
type Platform struct {
	Name  string `json:"name"`
	Price int    `json:"price"`
	URL   string `json:"url,omitempty"`
}

// Param 一条参数
type Param struct {
	Group string `json:"group,omitempty"`
	Key   string `json:"key"`
	Value string `json:"value"`
}

// Detail 配件详情
type Detail struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Cat         string     `json:"cat"`
	Vendor      string     `json:"vendor,omitempty"`
	RefPrice    int        `json:"ref_price,omitempty"`
	Platforms   []Platform `json:"platforms,omitempty"`
	DealerLow   int        `json:"dealer_low,omitempty"`
	DealerHigh  int        `json:"dealer_high,omitempty"`
	DealerCount int        `json:"dealer_count,omitempty"`
	Params      []Param    `json:"params,omitempty"`
	Image       string     `json:"image,omitempty"`
	Updated     int64      `json:"updated"`
}

// ---------------- ZOL HTTP ----------------

var (
	httpClient = newHTTPClient()

	reqMu   sync.Mutex
	lastReq time.Time

	cookieMu   sync.RWMutex
	cookieVal  string
	cookieMod  time.Time
	cookieRead bool
)

func newHTTPClient() *http.Client {
	// 不带 cookie jar：一旦被 ZOL 标记，复用 cookie 会一直返回人机校验页
	return &http.Client{Timeout: 16 * time.Second}
}

// zolCookie 读取 data/Tuba/cookie.txt 里的登录 Cookie（文件更新后自动重载）
func zolCookie() string {
	path := filepath.Join(dataDir, "cookie.txt")
	fi, err := os.Stat(path)
	if err != nil {
		return ""
	}
	cookieMu.RLock()
	val, mod, read := cookieVal, cookieMod, cookieRead
	cookieMu.RUnlock()
	if read && !fi.ModTime().After(mod) {
		return val
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return val
	}
	val = strings.TrimSpace(string(b))
	val = strings.TrimSpace(strings.TrimPrefix(val, "Cookie:"))
	cookieMu.Lock()
	cookieVal, cookieMod, cookieRead = val, fi.ModTime(), true
	cookieMu.Unlock()
	return val
}

func throttle() {
	reqMu.Lock()
	if d := 2*time.Second - time.Since(lastReq); d > 0 {
		time.Sleep(d)
	}
	lastReq = time.Now()
	reqMu.Unlock()
}

// fetchZOL 抓取并做简单重试；返回原始字节（可能是 GBK）
func fetchZOL(url string) ([]byte, error) {
	var lastErr error
	ck := zolCookie()
	for attempt := 0; attempt < 2; attempt++ {
		throttle()
		req, err := http.NewRequest(http.MethodGet, url, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", zolUA)
		if strings.Contains(url, "zol.com.cn") {
			req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
			req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
			req.Header.Set("Referer", "https://detail.zol.com.cn/")
			if ck != "" {
				req.Header.Set("Cookie", ck)
			}
		}
		resp, err := httpClient.Do(req)
		if err != nil {
			lastErr = err
			time.Sleep(time.Duration(attempt+1) * 800 * time.Millisecond)
			continue
		}
		body, rerr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		if rerr != nil {
			lastErr = rerr
			continue
		}
		if resp.StatusCode != http.StatusOK {
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			time.Sleep(time.Duration(attempt+1) * 800 * time.Millisecond)
			continue
		}
		// 机箱等页面偶尔会跳人机校验，放慢节奏后重试
		if bytes.Contains(body, []byte("service.zol.com.cn/checking")) {
			lastErr = fmt.Errorf("触发人机校验")
			time.Sleep(time.Duration(attempt+1) * 4 * time.Second)
			continue
		}
		// 站内搜索被风控时可能返回 200 空页面
		if len(body) < 200 {
			lastErr = fmt.Errorf("返回内容为空")
			time.Sleep(time.Duration(attempt+1) * 800 * time.Millisecond)
			continue
		}
		return body, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("请求失败")
	}
	return nil, lastErr
}

// zolText 按页面编码解码成 UTF-8 文本
func zolText(b []byte) string {
	head := b
	if i := bytes.Index(b, []byte("</head>")); i > 0 && i < 8192 {
		head = b[:i]
	}
	if isGBKPage(bytes.ToLower(head)) {
		// GB18030 是 GBK/GB2312 的超集，能容忍更多特殊字符
		decoders := []*encoding.Decoder{
			simplifiedchinese.GB18030.NewDecoder(),
			simplifiedchinese.GBK.NewDecoder(),
		}
		for _, dec := range decoders {
			if s, err := dec.Bytes(b); err == nil {
				return string(s)
			}
		}
	}
	return string(b)
}

func isGBKPage(lowHead []byte) bool {
	return bytes.Contains(lowHead, []byte("charset=gb")) ||
		bytes.Contains(lowHead, []byte(`charset="gb`)) ||
		bytes.Contains(lowHead, []byte(`charset='gb`)) ||
		bytes.Contains(lowHead, []byte("charset = gb"))
}

var priceNumRe = regexp.MustCompile(`\d[\d,]*`)

func atoiPrice(s string) int {
	m := priceNumRe.FindString(strings.ReplaceAll(s, ",", ""))
	if m == "" {
		return 0
	}
	v, err := strconv.Atoi(m)
	if err != nil || v <= 0 || v > 10000000 {
		return 0
	}
	return v
}

// cleanText 清理 HTML 文本
func cleanText(s string) string {
	s = html.UnescapeString(s)
	s = strings.ReplaceAll(s, "\u00a0", " ")
	s = strings.ReplaceAll(s, "纠错", "")
	return strings.Join(strings.Fields(s), " ")
}

// ---------------- 列表页解析 ----------------

func catalogPageURL(cd catDef, page int) string {
	if page <= 1 {
		return "https://detail.zol.com.cn/" + cd.Slug + "/"
	}
	return fmt.Sprintf("https://detail.zol.com.cn/%s/%d.html", cd.Slug, page)
}

func imageSrc(n *stdhtml.Node) string {
	img := htmlquery.FindOne(n, ".//img")
	if img == nil {
		return ""
	}
	if v := htmlquery.SelectAttr(img, "src"); v != "" {
		return v
	}
	for _, a := range img.Attr {
		if strings.HasSuffix(a.Key, "src") {
			return a.Val
		}
	}
	return ""
}

func refPriceOf(n *stdhtml.Node) int {
	if b := htmlquery.FindOne(n, ".//b[@class='price-type']"); b != nil {
		return atoiPrice(htmlquery.InnerText(b))
	}
	if s := htmlquery.FindOne(n, ".//span[contains(@class,'price')]"); s != nil {
		return atoiPrice(htmlquery.InnerText(s))
	}
	return 0
}

// parseCatalogPage 解析 ZOL 品类列表页
func parseCatalogPage(catKey, pageHTML string) []Item {
	doc, err := htmlquery.Parse(strings.NewReader(pageHTML))
	if err != nil {
		return nil
	}
	nodes := htmlquery.Find(doc, "//li[@data-follow-id]")
	items := make([]Item, 0, len(nodes))
	for _, n := range nodes {
		id := strings.TrimPrefix(strings.TrimSpace(htmlquery.SelectAttr(n, "data-follow-id")), "p")
		if id == "" {
			continue
		}
		anchor := htmlquery.FindOne(n, "./h3/a")
		if anchor == nil {
			continue
		}
		name := ""
		if tn := htmlquery.FindOne(anchor, "./text()"); tn != nil {
			name = strings.TrimSpace(htmlquery.InnerText(tn))
		}
		sub := ""
		if sn := htmlquery.FindOne(anchor, "./span"); sn != nil {
			sub = cleanText(htmlquery.InnerText(sn))
		}
		if name == "" {
			name = cleanText(htmlquery.InnerText(anchor))
			name = strings.TrimSpace(strings.TrimSuffix(name, sub))
		}
		if name == "" {
			continue
		}
		href := htmlquery.SelectAttr(anchor, "href")
		if href == "" {
			href = fmt.Sprintf("/%s/index%s.shtml", catSlug(catKey), id)
		}
		url := href
		switch {
		case strings.HasPrefix(url, "//"):
			url = "https:" + url
		case strings.HasPrefix(url, "/"):
			url = "https://detail.zol.com.cn" + url
		}
		img := imageSrc(n)
		if strings.HasPrefix(img, "//") {
			img = "https:" + img
		}
		items = append(items, Item{
			ID:     id,
			Cat:    catKey,
			Name:   name,
			Sub:    sub,
			Vendor: vendorOf(name),
			Price:  refPriceOf(n),
			Image:  img,
			URL:    url,
		})
	}
	return items
}

// ---------------- 配件索引 ----------------

type catalogData struct {
	Updated    int64           `json:"updated"`
	Pages      map[string]int  `json:"pages"`
	Sources    map[string]bool `json:"sources,omitempty"`
	SourceDone bool            `json:"source_done,omitempty"`
	SourceAt   int64           `json:"source_at,omitempty"`
	Items      []Item          `json:"items"`
}

var (
	catOnce  sync.Once
	catFile  string
	catMu    sync.RWMutex
	saveMu   sync.Mutex
	catCache = &catalogData{Pages: map[string]int{}, Sources: map[string]bool{}}
	indexMu  sync.Mutex
	brandMu  sync.Mutex
)

func initCatalog() {
	catOnce.Do(func() {
		catFile = filepath.Join(dataDir, "catalog.json")
		b, err := os.ReadFile(catFile)
		if err == nil && json.Unmarshal(b, catCache) == nil {
			if catCache.Pages == nil {
				catCache.Pages = map[string]int{}
			}
			if catCache.Sources == nil {
				catCache.Sources = map[string]bool{}
			}
		}
	})
}

func saveCatalog() {
	saveMu.Lock()
	defer saveMu.Unlock()
	catMu.Lock()
	catCache.Updated = time.Now().Unix()
	b, err := json.Marshal(catCache)
	catMu.Unlock()
	if err != nil {
		logrus.Warnf("[tuba] 序列化配件索引失败: %v", err)
		return
	}
	if err = atomicWrite(catFile, b); err != nil {
		logrus.Warnf("[tuba] 写入配件索引失败: %v", err)
	}
}

func atomicWrite(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	_ = os.Remove(path)
	return os.Rename(tmp, path)
}

func mergeCatalog(cat string, page int, items []Item) {
	if len(items) == 0 {
		return
	}
	catMu.Lock()
	defer catMu.Unlock()
	idx := make(map[string]int, len(catCache.Items))
	for i := range catCache.Items {
		idx[catCache.Items[i].ID] = i
	}
	for _, it := range items {
		it.Cat = cat
		if i, ok := idx[it.ID]; ok {
			if it.Price > 0 {
				catCache.Items[i].Price = it.Price
			}
			if it.Image != "" {
				catCache.Items[i].Image = it.Image
			}
			if it.URL != "" {
				catCache.Items[i].URL = it.URL
			}
			if it.Sub != "" {
				catCache.Items[i].Sub = it.Sub
			}
			continue
		}
		idx[it.ID] = len(catCache.Items)
		catCache.Items = append(catCache.Items, it)
	}
	if page > catCache.Pages[cat] {
		catCache.Pages[cat] = page
	}
}

// catalogPages 复制各品类已抓取的页数
func catalogPages() map[string]int {
	catMu.RLock()
	defer catMu.RUnlock()
	pages := make(map[string]int, len(catCache.Pages))
	for k, v := range catCache.Pages {
		pages[k] = v
	}
	return pages
}

// markCatalogPage 记录某品类已抓到第 page 页（用于标记抓完/空页）
func markCatalogPage(cat string, page int) {
	catMu.Lock()
	if page > catCache.Pages[cat] {
		catCache.Pages[cat] = page
	}
	catMu.Unlock()
	saveCatalog()
}

// warmCatalog 建立/刷新配件索引；已抓过的页会跳过，失败只影响当页
func warmCatalog() {
	initCatalog()
	indexMu.Lock()
	defer indexMu.Unlock()
	catMu.RLock()
	fresh := len(catCache.Items) > 0 && time.Since(time.Unix(catCache.Updated, 0)) < catalogTTL
	complete := true
	for _, cd := range catDefs {
		if catCache.Pages[cd.Key] < warmPages {
			complete = false
			break
		}
	}
	catMu.RUnlock()
	if fresh && complete {
		return
	}
	if !fresh {
		// 过期后从头重抓以刷新价格
		catMu.Lock()
		catCache.Pages = make(map[string]int, len(catDefs))
		catMu.Unlock()
	}
	logrus.Infoln("[tuba] 开始建立配件索引...")
	pages := catalogPages()
	for _, cd := range catDefs {
		from := pages[cd.Key] + 1
		if from < 1 {
			from = 1
		}
		if from > warmPages {
			continue
		}
		for page := from; page <= warmPages; page++ {
			body, err := fetchZOL(catalogPageURL(cd, page))
			if err != nil {
				logrus.Warnf("[tuba] 抓取 %s 第%d页失败: %v", cd.Label, page, err)
				time.Sleep(2 * time.Second)
				continue
			}
			items := parseCatalogPage(cd.Key, zolText(body))
			if len(items) == 0 {
				markCatalogPage(cd.Key, warmPages)
				break
			}
			mergeCatalog(cd.Key, page, items)
			saveCatalog()
		}
	}
	recordCatalogSnapshots()
	catMu.RLock()
	n := len(catCache.Items)
	catMu.RUnlock()
	logrus.Infof("[tuba] 配件索引完成，共 %d 件", n)
}

func recordCatalogSnapshots() {
	catMu.RLock()
	items := make([]Item, 0, len(catCache.Items))
	for _, it := range catCache.Items {
		if it.Price > 0 {
			items = append(items, it)
		}
	}
	catMu.RUnlock()
	for _, it := range items {
		recordSnapshotQuiet(it.ID, it.Price)
	}
	saveHistory()
}

// ---------------- 厂商页扩展 ----------------

// 品类页里的地方经销商入口，不是厂商
var citySlugs = map[string]bool{
	"beijing": true, "shanghai": true, "tianjin": true, "chongqing": true,
	"guangzhou": true, "shenzhen": true, "hangzhou": true, "nanjing": true,
	"wuhan": true, "chengdu": true, "xian": true, "shenyang": true,
	"changsha": true, "zhengzhou": true, "jinan": true, "qingdao": true,
	"hefei": true, "fuzhou": true, "nanchang": true, "kunming": true,
	"nanning": true, "guiyang": true, "taiyuan": true, "shijiazhuang": true,
	"haerbin": true, "changchun": true, "huhehaote": true, "lanzhou": true,
	"xining": true, "yinchuan": true, "wulumuqi": true, "lasa": true,
	"dalian": true, "suzhou": true, "ningbo": true, "wuxi": true,
	"dongguan": true, "foshan": true, "zhuhai": true, "haikou": true,
}

// parseSources 从品类页提取所有可抓取的筛选入口：排序页、价格区间、系列、厂商
func parseSources(catKey, pageHTML string) []string {
	slug := regexp.QuoteMeta(catSlug(catKey))
	dirRe := regexp.MustCompile(`href="[^"]*?/` + slug + `/([a-z0-9]+)/"`)
	sortRe := regexp.MustCompile(`href="[^"]*?/` + slug + `/(cheap|new|good)\.html"`)
	seen := make(map[string]bool, 128)
	sorts := make([]string, 0, 8)
	dirs := make([]string, 0, 128)
	for _, m := range sortRe.FindAllStringSubmatch(pageHTML, -1) {
		s := m[1] + ".html"
		if !seen[s] {
			seen[s] = true
			sorts = append(sorts, s)
		}
	}
	for _, m := range dirRe.FindAllStringSubmatch(pageHTML, -1) {
		s := m[1] + "/"
		if seen[s] || citySlugs[m[1]] || m[1] == "0" {
			continue
		}
		seen[s] = true
		dirs = append(dirs, s)
	}
	return append(sorts, dirs...)
}

const (
	sourceRefresh   = 24 * time.Hour
	sourceSleep     = 15 * time.Second
	sourceFailSleep = 45 * time.Second
	sourceBatch     = 60 // 单次运行最多抓取多少个筛选页，避免长时间占用
)

// expandSources 通过排序页/价格区间/系列/厂商首页补充长尾配件
// ZOL 分页第 5 页起会拦人机校验，但这些筛选入口的首屏仍可抓
func expandSources() {
	initCatalog()
	brandMu.Lock()
	defer brandMu.Unlock()
	catMu.RLock()
	done := catCache.SourceDone
	last := catCache.SourceAt
	n := len(catCache.Items)
	catMu.RUnlock()
	if n == 0 {
		return
	}
	if done {
		complete := true
		catMu.RLock()
		for _, cd := range catDefs {
			prefix := cd.Key + "/"
			has := false
			for k := range catCache.Sources {
				if strings.HasPrefix(k, prefix) {
					has = true
					break
				}
			}
			if !has {
				complete = false
				break
			}
		}
		catMu.RUnlock()
		switch {
		case !complete:
			// 新增了品类（如手机），只补抓缺失品类的筛选页
			catMu.Lock()
			catCache.SourceDone = false
			catMu.Unlock()
			saveCatalog()
		case time.Since(time.Unix(last, 0)) < sourceRefresh:
			return
		default:
			catMu.Lock()
			catCache.Sources = make(map[string]bool, 512)
			catCache.SourceDone = false
			catMu.Unlock()
			saveCatalog()
		}
	}
	logrus.Infoln("[tuba] 开始扩展配件索引（排序/筛选/厂商页）...")
	fails, requests := 0, 0
	for _, cd := range catDefs {
		body, err := fetchZOL(catalogPageURL(cd, 1))
		if err != nil {
			logrus.Warnf("[tuba] 获取 %s 筛选入口失败: %v", cd.Label, err)
			fails++
			if fails >= 8 {
				logrus.Warnln("[tuba] 连续失败过多，暂停本次扩展（下轮继续）")
				return
			}
			time.Sleep(sourceFailSleep)
			continue
		}
		for _, src := range parseSources(cd.Key, zolText(body)) {
			if requests >= sourceBatch {
				logrus.Infof("[tuba] 本次已抓 %d 个筛选页，剩余下轮继续", requests)
				return
			}
			key := cd.Key + "/" + src
			catMu.RLock()
			ok := catCache.Sources[key]
			catMu.RUnlock()
			if ok {
				continue
			}
			bbody, err := fetchZOL(fmt.Sprintf("https://detail.zol.com.cn/%s/%s", cd.Slug, src))
			requests++
			if err != nil {
				fails++
				logrus.Debugf("[tuba] 筛选页 %s 抓取失败: %v", key, err)
				if fails >= 8 {
					logrus.Warnln("[tuba] 连续失败过多，暂停本次扩展（下轮继续）")
					return
				}
				time.Sleep(sourceFailSleep)
				continue
			}
			fails = 0
			mergeCatalog(cd.Key, 0, parseCatalogPage(cd.Key, zolText(bbody)))
			catMu.Lock()
			catCache.Sources[key] = true
			catMu.Unlock()
			saveCatalog()
			time.Sleep(sourceSleep)
		}
		logrus.Infof("[tuba] %s 筛选页扩展完成", cd.Label)
	}
	catMu.Lock()
	catCache.SourceDone = true
	catCache.SourceAt = time.Now().Unix()
	total := len(catCache.Items)
	catMu.Unlock()
	saveCatalog()
	recordCatalogSnapshots()
	logrus.Infof("[tuba] 配件索引扩展完成，共 %d 件", total)
}

// ---------------- 搜索 ----------------

var normReplacer = strings.NewReplacer(" ", "", "\t", "", "-", "", "－", "", "_", "", "/", "")

func norm(s string) string {
	return strings.ToLower(normReplacer.Replace(s))
}

type scored struct {
	item  Item
	score int
}

// normTokens 把关键词拆成词元，便于「华硕 4070」这类多词搜索
func normTokens(keyword string) []string {
	out := make([]string, 0, 6)
	for _, f := range strings.Fields(strings.ToLower(keyword)) {
		if tk := norm(f); tk != "" {
			out = append(out, tk)
		}
	}
	return out
}

// rankItem 逐个词元匹配，所有词元都命中才计入结果
func rankItem(it Item, tokens []string) int {
	name := norm(it.Name)
	sub := norm(it.Sub)
	vendor := norm(it.Vendor)
	total := 0
	for _, tk := range tokens {
		switch {
		case strings.Contains(name, tk):
			s := 900 - strings.Index(name, tk)/3
			if strings.HasPrefix(name, tk) {
				s += 40
			}
			total += s
		case strings.Contains(sub, tk):
			total += 520
		case strings.Contains(vendor, tk):
			total += 320
		case fuzzy.MatchFold(tk, name):
			total += 150
		default:
			return 0
		}
	}
	return total / len(tokens)
}

// strongScore 命中名称或副标题的分数下限；低于它的通常只是模糊匹配
const strongScore = 500

func searchScored(tokens []string, cat string) []scored {
	catMu.RLock()
	out := make([]scored, 0, 32)
	for _, it := range catCache.Items {
		if cat != "" && it.Cat != cat {
			continue
		}
		if s := rankItem(it, tokens); s > 0 {
			out = append(out, scored{it, s})
		}
	}
	catMu.RUnlock()
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].score != out[j].score {
			return out[i].score > out[j].score
		}
		if out[i].item.Price != out[j].item.Price {
			return out[i].item.Price > out[j].item.Price
		}
		return out[i].item.Name < out[j].item.Name
	})
	return out
}

func itemsOf(out []scored, limit int) []Item {
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	items := make([]Item, len(out))
	for i := range out {
		items[i] = out[i].item
	}
	return items
}

func searchCatalog(keyword, cat string, limit int) []Item {
	initCatalog()
	tokens := normTokens(keyword)
	if len(tokens) == 0 {
		return nil
	}
	return itemsOf(searchScored(tokens, cat), limit)
}

// searchAll 先查本地索引；若只匹配到模糊结果或没有结果，再用 ZOL 站内搜索兜底
func searchAll(keyword, cat string, limit int) []Item {
	initCatalog()
	tokens := normTokens(keyword)
	if len(tokens) == 0 {
		return nil
	}
	out := searchScored(tokens, cat)
	if len(out) > 0 && out[0].score >= strongScore {
		return itemsOf(out, limit)
	}
	if liveSearch(keyword) != nil {
		out = searchScored(tokens, cat)
	}
	return itemsOf(out, limit)
}

var searchHrefRe = regexp.MustCompile(`/([a-z_]+)/index(\d+)\.shtml`)

func catKeyOfSlug(slug string) string {
	for _, c := range catDefs {
		if c.Slug == slug {
			return c.Key
		}
	}
	return ""
}

// parseSearchPage 解析 ZOL 站内搜索结果中的配件条目
func parseSearchPage(pageHTML string) []Item {
	doc, err := htmlquery.Parse(strings.NewReader(pageHTML))
	if err != nil {
		return nil
	}
	nodes := htmlquery.Find(doc, "//ul[contains(@class,'article-list')]/li")
	items := make([]Item, 0, len(nodes))
	seen := make(map[string]bool, len(nodes))
	for _, n := range nodes {
		a := htmlquery.FindOne(n, "./a")
		if a == nil {
			continue
		}
		href := strings.TrimSpace(htmlquery.SelectAttr(a, "href"))
		m := searchHrefRe.FindStringSubmatch(href)
		if m == nil {
			continue
		}
		catKey := catKeyOfSlug(m[1])
		id := m[2]
		if catKey == "" || seen[id] {
			continue
		}
		name := cleanText(htmlquery.InnerText(a))
		if name == "" {
			continue
		}
		u := href
		if strings.HasPrefix(u, "//") {
			u = "https:" + u
		} else if strings.HasPrefix(u, "/") {
			u = "https://detail.zol.com.cn" + u
		}
		price := 0
		if sp := htmlquery.FindOne(n, "./span[contains(@class,'price')]"); sp != nil {
			price = atoiPrice(htmlquery.InnerText(sp))
		}
		seen[id] = true
		items = append(items, Item{
			ID:     id,
			Cat:    catKey,
			Name:   name,
			Vendor: vendorOf(name),
			Price:  price,
			URL:    u,
		})
	}
	return items
}

// cleanSearchTitle 从站内搜索/搜索引擎标题中提取商品名
func cleanSearchTitle(s string) string {
	s = cleanText(s)
	if i := strings.Index(s, "【"); i >= 0 {
		if j := strings.Index(s[i+len("【"):], "】"); j >= 0 {
			return strings.TrimSpace(s[i+len("【") : i+len("【")+j])
		}
	}
	for _, sep := range []string{"报价_", "报价-", "报价 ", "_ZOL", "-ZOL", "参数_", "图片_", "怎么样"} {
		if i := strings.Index(s, sep); i > 0 {
			s = s[:i]
		}
	}
	return strings.TrimSpace(s)
}

func validSearchName(name string) bool {
	n := len([]rune(name))
	if n < 3 || n > 60 {
		return false
	}
	for _, bad := range []string{"更多", "报价", "参数", "图片", "论坛", "点评", "下载", "评测", "经销商", "商城", "排行榜"} {
		if strings.Contains(name, bad) {
			return false
		}
	}
	return true
}

// parseProductLinks 通用解析：从任意搜索页里提取指向 ZOL 详情页的商品链接
func parseProductLinks(pageHTML string) []Item {
	doc, err := htmlquery.Parse(strings.NewReader(pageHTML))
	if err != nil {
		return nil
	}
	items := make([]Item, 0, 16)
	seen := make(map[string]int, 16)
	for _, a := range htmlquery.Find(doc, "//a[@href]") {
		href := strings.TrimSpace(htmlquery.SelectAttr(a, "href"))
		m := searchHrefRe.FindStringSubmatch(href)
		if m == nil {
			continue
		}
		catKey := catKeyOfSlug(m[1])
		if catKey == "" {
			continue
		}
		id := m[2]
		name := cleanSearchTitle(htmlquery.SelectAttr(a, "title"))
		if name == "" {
			name = cleanSearchTitle(htmlquery.InnerText(a))
		}
		if !validSearchName(name) {
			continue
		}
		if i, ok := seen[id]; ok {
			if len([]rune(name)) > len([]rune(items[i].Name)) {
				items[i].Name = name
				items[i].Vendor = vendorOf(name)
			}
			continue
		}
		u := href
		if strings.HasPrefix(u, "//") {
			u = "https:" + u
		} else if strings.HasPrefix(u, "/") {
			u = "https://detail.zol.com.cn" + u
		}
		seen[id] = len(items)
		items = append(items, Item{
			ID:     id,
			Cat:    catKey,
			Name:   name,
			Vendor: vendorOf(name),
			URL:    u,
		})
	}
	return items
}

// parseBingPage 解析 Bing 搜索结果中的 ZOL 详情链接（登录态失效时的长尾兜底）
func parseBingPage(pageHTML string) []Item {
	doc, err := htmlquery.Parse(strings.NewReader(pageHTML))
	if err != nil {
		return nil
	}
	items := make([]Item, 0, 12)
	seen := make(map[string]bool, 12)
	for _, n := range htmlquery.Find(doc, "//li[contains(@class,'b_algo')]") {
		a := htmlquery.FindOne(n, ".//h2/a")
		if a == nil {
			continue
		}
		href := strings.TrimSpace(htmlquery.SelectAttr(a, "href"))
		m := searchHrefRe.FindStringSubmatch(href)
		if m == nil {
			continue
		}
		catKey := catKeyOfSlug(m[1])
		if catKey == "" || seen[m[2]] {
			continue
		}
		name := cleanSearchTitle(htmlquery.InnerText(a))
		if !validSearchName(name) {
			continue
		}
		u := href
		if strings.HasPrefix(u, "//") {
			u = "https:" + u
		}
		seen[m[2]] = true
		items = append(items, Item{
			ID:     m[2],
			Cat:    catKey,
			Name:   name,
			Vendor: vendorOf(name),
			URL:    u,
		})
	}
	return items
}

func bingSearch(keyword string) []Item {
	u := "https://www.bing.com/search?q=" + url.QueryEscape("site:detail.zol.com.cn "+keyword)
	body, err := fetchZOL(u)
	if err != nil {
		logrus.Debugf("[tuba] Bing 搜索 %q 失败: %v", keyword, err)
		return nil
	}
	return parseBingPage(string(body))
}

// liveSearch 依次尝试 ZOL 站内搜索、详情站搜索、Bing 兜底，并把结果补充进本地索引
func liveSearch(keyword string) []Item {
	var items []Item
	for _, u := range []string{
		"https://search.zol.com.cn/s/all.php?kword=" + url.QueryEscape(keyword),
		// 详情站搜索接口对部分 IP 直接返回 503，放后面仅在站内搜索无结果时尝试
		"https://detail.zol.com.cn/index.php?c=SearchList&kword=" + url.QueryEscape(keyword),
	} {
		body, err := fetchZOL(u)
		if err != nil {
			logrus.Debugf("[tuba] 搜索 %q 失败: %v", keyword, err)
			continue
		}
		text := zolText(body)
		items = parseSearchPage(text)
		if len(items) == 0 {
			items = parseProductLinks(text)
		}
		if len(items) > 0 {
			break
		}
	}
	if len(items) == 0 {
		items = bingSearch(keyword)
	}
	if len(items) == 0 {
		logrus.Debugf("[tuba] 搜索 %q 无结果", keyword)
		return nil
	}
	byCat := make(map[string][]Item, len(catDefs))
	for _, it := range items {
		byCat[it.Cat] = append(byCat[it.Cat], it)
	}
	for c, list := range byCat {
		mergeCatalog(c, 0, list)
	}
	saveCatalog()
	return items
}

// listCatalog 按类别列出热门配件（索引靠前的通常更热门）
func listCatalog(cat string, limit int) []Item {
	initCatalog()
	catMu.RLock()
	defer catMu.RUnlock()
	out := make([]Item, 0, limit)
	for _, it := range catCache.Items {
		if it.Cat != cat {
			continue
		}
		out = append(out, it)
		if len(out) >= limit {
			break
		}
	}
	return out
}

// ---------------- 厂商识别 ----------------

var vendorAliases = []struct {
	alias  string
	vendor string
}{
	{"intel", "Intel"}, {"英特尔", "Intel"},
	{"amd", "AMD"}, {"锐龙", "AMD"},
	{"nvidia", "NVIDIA"}, {"英伟达", "NVIDIA"},
	{"华硕", "华硕"}, {"asus", "华硕"}, {"rog", "华硕"},
	{"微星", "微星"}, {"msi", "微星"},
	{"技嘉", "技嘉"}, {"gigabyte", "技嘉"}, {"aorus", "技嘉"},
	{"华擎", "华擎"}, {"asrock", "华擎"},
	{"七彩虹", "七彩虹"}, {"colorful", "七彩虹"},
	{"影驰", "影驰"}, {"galax", "影驰"},
	{"索泰", "索泰"}, {"zotac", "索泰"},
	{"耕升", "耕升"}, {"铭瑄", "铭瑄"}, {"maxsun", "铭瑄"},
	{"蓝宝石", "蓝宝石"}, {"sapphire", "蓝宝石"},
	{"迪兰", "迪兰"}, {"讯景", "讯景"}, {"xfx", "讯景"},
	{"盈通", "盈通"}, {"丽台", "丽台"}, {"映众", "映众"}, {"inno3d", "映众"},
	{"翔升", "翔升"}, {"瀚铠", "瀚铠"}, {"撼讯", "撼讯"}, {"艾尔莎", "艾尔莎"},
	{"小影霸", "小影霸"}, {"万丽", "万丽"}, {"昂达", "昂达"}, {"梅捷", "梅捷"},
	{"金士顿", "金士顿"}, {"kingston", "金士顿"},
	{"海盗船", "海盗船"}, {"corsair", "海盗船"},
	{"芝奇", "芝奇"}, {"g.skill", "芝奇"},
	{"威刚", "威刚"}, {"adata", "威刚"},
	{"光威", "光威"}, {"金百达", "金百达"}, {"宇瞻", "宇瞻"}, {"十铨", "十铨"},
	{"英睿达", "英睿达"}, {"crucial", "英睿达"},
	{"三星", "三星"}, {"samsung", "三星"},
	{"海力士", "SK海力士"}, {"sk hynix", "SK海力士"},
	{"美光", "美光"}, {"micron", "美光"},
	{"宏想", "宏想"}, {"玖合", "玖合"}, {"阿斯加特", "阿斯加特"}, {"朗科", "朗科"},
	{"雷克沙", "雷克沙"}, {"浦科特", "浦科特"}, {"建兴", "建兴"}, {"梵想", "梵想"},
	{"幻影", "幻影"}, {"京东京造", "京东京造"}, {"科赋", "科赋"},
	{"西部数据", "西部数据"},
	{"希捷", "希捷"}, {"seagate", "希捷"},
	{"东芝", "东芝"}, {"铠侠", "铠侠"}, {"kioxia", "铠侠"},
	{"致钛", "致钛"}, {"闪迪", "闪迪"}, {"日立", "日立"},
	{"利民", "利民"}, {"thermalright", "利民"},
	{"猫头鹰", "猫头鹰"}, {"noctua", "猫头鹰"},
	{"九州风神", "九州风神"}, {"乔思伯", "乔思伯"}, {"酷冷至尊", "酷冷至尊"},
	{"恩杰", "恩杰"}, {"nzxt", "恩杰"}, {"追风者", "追风者"}, {"分形工艺", "分形工艺"},
	{"联力", "联力"}, {"安钛克", "安钛克"}, {"先马", "先马"}, {"爱国者", "爱国者"},
	{"航嘉", "航嘉"}, {"长城", "长城"}, {"鑫谷", "鑫谷"}, {"振华", "振华"},
	{"海韵", "海韵"}, {"台达", "台达"}, {"全汉", "全汉"},
	{"曜越", "曜越"}, {"thermaltake", "曜越"},
	{"骨伽", "骨伽"}, {"超频三", "超频三"}, {"瓦尔基里", "瓦尔基里"},
	{"阿尔法酷", "阿尔法酷"}, {"冰神", "冰神"}, {"大水牛", "大水牛"}, {"金河田", "金河田"},
	// 手机品牌
	{"苹果", "苹果"}, {"apple", "苹果"}, {"iphone", "苹果"},
	{"华为", "华为"}, {"huawei", "华为"},
	{"荣耀", "荣耀"}, {"honor", "荣耀"},
	{"红米", "红米"}, {"redmi", "红米"},
	{"小米", "小米"}, {"xiaomi", "小米"},
	{"一加", "一加"}, {"oneplus", "一加"},
	{"真我", "真我"}, {"realme", "真我"},
	{"iqoo", "iQOO"}, {"oppo", "OPPO"}, {"vivo", "vivo"},
	{"魅族", "魅族"}, {"meizu", "魅族"},
	{"努比亚", "努比亚"}, {"nubia", "努比亚"}, {"红魔", "红魔"},
	{"摩托罗拉", "摩托罗拉"}, {"moto", "摩托罗拉"},
	{"中兴", "中兴"}, {"zte", "中兴"},
	{"索尼", "索尼"}, {"sony", "索尼"},
	{"诺基亚", "诺基亚"}, {"nokia", "诺基亚"},
	{"黑鲨", "黑鲨"}, {"联想", "联想"}, {"lenovo", "联想"},
	{"谷歌", "谷歌"}, {"google", "谷歌"}, {"pixel", "谷歌"},
}

func vendorOf(name string) string {
	low := strings.ToLower(name)
	for _, v := range vendorAliases {
		if strings.Contains(low, v.alias) {
			return v.vendor
		}
	}
	return "其他"
}
