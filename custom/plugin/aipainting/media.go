package aipainting

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	zero "github.com/wdvxdr1123/ZeroBot"
	"github.com/wdvxdr1123/ZeroBot/message"
)

var errNoImage = errors.New("没有找到图片，请在发送命令时附带图片，或回复一张图片")

const maxImageBytes = 32 << 20

// downloadImage 下载 QQ 图片，限制大小避免把内存打爆。
func downloadImage(url string) ([]byte, error) {
	if url == "" {
		return nil, errNoImage
	}
	client := &http.Client{Timeout: 30 * time.Second}
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/120 Safari/537.36")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("下载图片失败: HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxImageBytes))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, errors.New("图片内容为空")
	}
	return data, nil
}

func imageURLsOf(m message.Message) []string {
	var urls []string
	for _, seg := range m {
		if seg.Type != "image" {
			continue
		}
		if u := seg.Data["url"]; u != "" {
			urls = append(urls, u)
			continue
		}
		if u := seg.Data["file"]; strings.HasPrefix(u, "http") {
			urls = append(urls, u)
			continue
		}
		if u := seg.Data["path"]; strings.HasPrefix(u, "http") {
			urls = append(urls, u)
		}
	}
	return urls
}

// inputImage 依次尝试：本条消息里的图片 → 回复消息里的图片。
func inputImage(ctx *zero.Ctx) ([]byte, error) {
	urls := imageURLsOf(ctx.Event.Message)
	if len(urls) == 0 {
		for _, seg := range ctx.Event.Message {
			if seg.Type != "reply" {
				continue
			}
			id := seg.Data["id"]
			if id == "" {
				continue
			}
			reply := ctx.GetMessage(id, true)
			urls = append(urls, imageURLsOf(reply.Elements)...)
		}
	}
	if len(urls) == 0 {
		return nil, errNoImage
	}
	var lastErr error
	for _, u := range urls {
		data, err := downloadImage(u)
		if err == nil {
			return data, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errNoImage
	}
	return nil, lastErr
}

// avatarImage 用 QQ 头像做「二次元的我」，头像接口对老版 QQ 号依然有效。
func avatarImage(ctx *zero.Ctx) ([]byte, error) {
	uid := ctx.Event.UserID
	url := fmt.Sprintf("https://q1.qlogo.cn/g?b=qq&nk=%d&s=640", uid)
	return downloadImage(url)
}

func encodeImage(data []byte) string {
	return base64.StdEncoding.EncodeToString(data)
}

// sendImages 把 API 返回的 base64 图片发出去，每批最多 3 张，避免消息过大。
func sendImages(ctx *zero.Ctx, images []string, caption string) {
	const batch = 3
	var segs []message.Segment
	if caption != "" {
		segs = append(segs, message.Text(caption))
	}
	sent := 0
	for _, item := range images {
		data, err := base64.StdEncoding.DecodeString(item)
		if err != nil || len(data) == 0 {
			continue
		}
		segs = append(segs, message.ImageBytes(data))
		sent++
		if sent%batch == 0 {
			ctx.SendChain(segs...)
			segs = nil
		}
	}
	if len(segs) > 0 {
		ctx.SendChain(segs...)
	}
}

// saveImages 按配置把图片存到本地，返回保存路径。
func saveImages(images []string, seed int64) []string {
	cfg := st.Config()
	if !cfg.SaveLocal {
		return nil
	}
	dir := cfg.LocalDir
	if dir == "" {
		dir = filepath.Join(st.dir, "images")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil
	}
	var paths []string
	now := time.Now()
	for i, item := range images {
		data, err := base64.StdEncoding.DecodeString(item)
		if err != nil || len(data) == 0 {
			continue
		}
		name := fmt.Sprintf("%s-%d-%d.jpg", now.Format("20060102-150405"), seed, i+1)
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0o644); err != nil {
			continue
		}
		paths = append(paths, path)
	}
	return paths
}
