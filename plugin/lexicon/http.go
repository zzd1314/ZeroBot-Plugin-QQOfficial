package lexicon

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var httpClient = &http.Client{Timeout: 30 * time.Second}

func ensureHTTPClient() {
	httpClient.Timeout = time.Duration(cfg.HTTPTimeout) * time.Second
}

func sanitizeURL(u string) string {
	u = strings.TrimSpace(u)
	u = strings.NewReplacer(
		" ", "%20",
		"\r", "",
		"\n", "",
		"\t", "%09",
		"\"", "%22",
		"<", "%3C",
		">", "%3E",
	).Replace(u)
	return u
}

func httpRequest(method, url, body string, headers map[string]string) (string, error) {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, sanitizeURL(url), reader)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func httpGetBytes(url string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, sanitizeURL(url), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36")
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(io.LimitReader(resp.Body, 64<<20))
}

func (e *Exec) access(args []string) string {
	if len(args) == 0 {
		return ""
	}
	method := http.MethodGet
	idx := 0
	if strings.EqualFold(args[0], "POST") || strings.EqualFold(args[0], "GET") {
		method = strings.ToUpper(args[0])
		idx = 1
	}
	if idx >= len(args) {
		return ""
	}
	url := strings.TrimSpace(args[idx])
	idx++
	body := ""
	headers := map[string]string{}
	mode := ""
	if method == http.MethodPost && idx < len(args) {
		body = args[idx]
		idx++
	}
	for ; idx < len(args); idx++ {
		a := strings.TrimSpace(args[idx])
		if a == "" {
			continue
		}
		if strings.HasPrefix(a, "{") {
			var m map[string]string
			if err := json.Unmarshal([]byte(a), &m); err == nil {
				for k, v := range m {
					headers[k] = v
				}
				continue
			}
		}
		if strings.EqualFold(a, "ydt") || strings.EqualFold(a, "wxzd") || strings.EqualFold(a, "R") ||
			strings.EqualFold(a, "r") || strings.EqualFold(a, "json") {
			mode = a
			continue
		}
		if method == http.MethodPost && body == "" {
			body = a
			continue
		}
	}
	if method == http.MethodPost && body != "" {
		if _, ok := headers["Content-Type"]; !ok {
			if strings.HasPrefix(strings.TrimSpace(body), "{") || strings.HasPrefix(strings.TrimSpace(body), "[") || strings.EqualFold(mode, "ydt") {
				headers["Content-Type"] = "application/json"
			}
		}
	}
	resp, err := httpRequest(method, url, body, headers)
	if err != nil {
		e.logf("red", "访问失败 %s（%s）", url, shortErr(err))
		return ""
	}
	return resp
}

// shortErr 把网络错误压缩成简短描述，避免刷屏
func shortErr(err error) string {
	if err == nil {
		return ""
	}
	s := err.Error()
	switch {
	case os.IsNotExist(err):
		return "文件不存在"
	case strings.Contains(s, "actively refused"), strings.Contains(s, "connection refused"),
		strings.Contains(s, "No connection could be made"):
		return "连接被拒绝"
	case strings.Contains(s, "timeout"), strings.Contains(s, "deadline exceeded"):
		return "请求超时"
	case strings.Contains(s, "no such host"):
		return "域名解析失败"
	}
	r := []rune(s)
	if len(r) > 60 {
		return string(r[:60]) + "…"
	}
	return s
}

func (e *Exec) download(pathArg, url string) bool {
	if url == "" {
		return false
	}
	path := mapEnginePath(pathArg)
	if !filepath.IsAbs(path) {
		path = filepath.Join(processDir, path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false
	}
	data, err := httpGetBytes(url)
	if err != nil {
		e.logf("red", "下载失败 %s（%s）", url, shortErr(err))
		return false
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		e.logf("red", "保存下载文件失败 %s（%s）", path, shortErr(err))
		return false
	}
	return true
}
