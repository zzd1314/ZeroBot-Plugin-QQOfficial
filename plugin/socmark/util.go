package socmark

import (
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
)

const userAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36"

var httpClient = &http.Client{Timeout: 25 * time.Second}

func httpGet(url string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/json;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return body, nil
}

// cacheBox 带内存与磁盘缓存的通用数据容器
type cacheBox[T any] struct {
	mu     sync.Mutex
	data   T
	at     time.Time
	loaded bool
}

// get 优先返回未过期缓存；抓取失败时回退到磁盘上的旧数据
func (c *cacheBox[T]) get(name string, ttl time.Duration, load func() (T, error)) (T, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.loaded && time.Since(c.at) < ttl {
		return c.data, nil
	}
	path := filepath.Join(dataDir, name)
	if fi, err := os.Stat(path); err == nil && time.Since(fi.ModTime()) < ttl {
		var v T
		if b, e := os.ReadFile(path); e == nil && json.Unmarshal(b, &v) == nil {
			c.data, c.at, c.loaded = v, fi.ModTime(), true
			return v, nil
		}
	}
	v, err := load()
	if err != nil {
		var stale T
		if b, e := os.ReadFile(path); e == nil && json.Unmarshal(b, &stale) == nil {
			c.data, c.at, c.loaded = stale, time.Now(), true
			return stale, nil
		}
		var zero T
		return zero, err
	}
	if b, e := json.Marshal(v); e == nil {
		_ = os.WriteFile(path, b, 0o644)
	}
	c.data, c.at, c.loaded = v, time.Now(), true
	return v, nil
}

var (
	reTag     = regexp.MustCompile(`<[^>]+>`)
	reComment = regexp.MustCompile(`<!--.*?-->`)
	reSpace   = regexp.MustCompile(`\s+`)
	reAnchor  = regexp.MustCompile(`(?s)<a[^>]*>(.*?)</a>`)
	reBR      = regexp.MustCompile(`(?i)<br\s*/?>`)
	reTD      = regexp.MustCompile(`(?s)<t[dh][^>]*>(.*?)</t[dh]>`)
	reTR      = regexp.MustCompile(`(?s)<tr[^>]*>(.*?)</tr>`)
)

func cleanHTML(s string) string {
	s = reComment.ReplaceAllString(s, "")
	s = reTag.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	s = strings.ReplaceAll(s, "\u00a0", " ")
	s = reSpace.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

// normName 归一化名称用于模糊匹配
func normName(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// splitNames 按空格/逗号/斜杠拆分多个名称
func splitNames(s string) []string {
	fields := strings.FieldsFunc(s, func(r rune) bool {
		return r == ' ' || r == '，' || r == ',' || r == '/' || r == '|'
	})
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		f = strings.TrimSpace(f)
		if f != "" {
			out = append(out, f)
		}
	}
	return out
}

func monthOf(date string) string {
	if len(date) >= 7 {
		return date[:7]
	}
	return date
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// tierKey 把用户输入的定位词映射到极客湾芯片定位
func tierKey(s string) (string, bool) {
	switch s {
	case "旗舰", "旗舰级":
		return "flagship", true
	case "高端", "次旗舰":
		return "high", true
	case "中端", "中高端":
		return "mid", true
	case "入门", "低端":
		return "low", true
	}
	return "", false
}
