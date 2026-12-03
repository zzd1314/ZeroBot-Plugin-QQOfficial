// Package tts GPT-SoVITS 语音合成 - gradio HTTP 客户端。
//
// 对接 GPT-SoVITS 推理 WebUI（gradio 4.44，默认 http://127.0.0.1:9872），
// 契约要点均为实测结论：
//  1. 参考音频必须先 multipart POST /upload 进入 gradio 缓存，
//     直接传服务器本地绝对路径会被拒（event: error）；
//  2. 语种与切分传中文标签值（「中文」「按标点符号切」等），
//     服务端 get_tts_wav 内部按标签查 dict_language 表；
//  3. POST /call/get_tts_wav 得到 event_id，再 GET 同路径 /<event_id>
//     读 SSE 流，event: complete 的 data 为 [FileData]（含 path 与 url）；
//  4. 同机部署时结果音频可直接按 path 本地读取，免二次下载。
package tts

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// httpClient 合成全程复用；长文本切分多段推理可能耗时数分钟
var httpClient = &http.Client{Timeout: 300 * time.Second}

// gradioFileData 构造 gradio FileData 引用（path 必须指向 gradio 缓存内文件）
func gradioFileData(path string) map[string]any {
	return map[string]any{
		"path": path,
		"meta": map[string]string{"_type": "gradio.FileData"},
	}
}

// gradioUpload 上传本地文件到 gradio 缓存，返回缓存内绝对路径
func gradioUpload(server, filePath string) (string, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return "", fmt.Errorf("打开参考音频失败: %w", err)
	}
	defer f.Close()
	body := &bytes.Buffer{}
	w := multipart.NewWriter(body)
	part, err := w.CreateFormFile("files", "ref.wav")
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(part, f); err != nil {
		return "", err
	}
	if err := w.Close(); err != nil {
		return "", err
	}
	resp, err := httpClient.Post(strings.TrimSuffix(server, "/")+"/upload", w.FormDataContentType(), body)
	if err != nil {
		return "", fmt.Errorf("上传参考音频失败: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("上传参考音频 HTTP %d: %s", resp.StatusCode, truncate(string(data), 200))
	}
	var arr []string
	if err := json.Unmarshal(data, &arr); err != nil || len(arr) == 0 {
		return "", fmt.Errorf("上传响应异常: %s", truncate(string(data), 200))
	}
	return arr[0], nil
}

// gradioSynthesize 调用 /call/get_tts_wav 并等待 SSE complete，返回结果音频的缓存路径与下载 URL
func gradioSynthesize(server string, c *config, uploadedRef, text string) (audioPath, audioURL string, err error) {
	payload, err := json.Marshal(map[string]any{"data": buildCallData(c, uploadedRef, text)})
	if err != nil {
		return "", "", err
	}
	base := strings.TrimSuffix(server, "/")
	resp, err := httpClient.Post(base+"/call/get_tts_wav", "application/json", bytes.NewReader(payload))
	if err != nil {
		return "", "", fmt.Errorf("TTS服务器不可达: %w", err)
	}
	data, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return "", "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("调用合成接口 HTTP %d: %s", resp.StatusCode, truncate(string(data), 200))
	}
	var started struct {
		EventID string `json:"event_id"`
	}
	if err := json.Unmarshal(data, &started); err != nil || started.EventID == "" {
		return "", "", fmt.Errorf("合成任务创建失败: %s", truncate(string(data), 200))
	}
	sseResp, err := httpClient.Get(base + "/call/get_tts_wav/" + started.EventID)
	if err != nil {
		return "", "", fmt.Errorf("等待合成结果失败: %w", err)
	}
	defer sseResp.Body.Close()
	body, err := io.ReadAll(sseResp.Body)
	if err != nil {
		return "", "", err
	}
	return parseSSEComplete(string(body))
}

// fetchLangChoices 从 /config 抓取语种下拉的候选标签（中文+英文同时出现视为语种下拉）
func fetchLangChoices(server string) ([]string, bool) {
	resp, err := httpClient.Get(strings.TrimSuffix(server, "/") + "/config")
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	var cfg struct {
		Components []struct {
			Type  string `json:"type"`
			Props struct {
				Choices []struct {
					Value string `json:"value"`
					Label string `json:"label"`
				} `json:"choices"`
			} `json:"props"`
		} `json:"components"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&cfg); err != nil {
		return nil, false
	}
	for _, c := range cfg.Components {
		if c.Type != "dropdown" || len(c.Props.Choices) < 2 {
			continue
		}
		var labels []string
		hasZh, hasEn := false, false
		for _, ch := range c.Props.Choices {
			label := ch.Label
			if label == "" {
				label = ch.Value
			}
			if label == "中文" {
				hasZh = true
			}
			if label == "英文" {
				hasEn = true
			}
			labels = append(labels, label)
		}
		if hasZh && hasEn {
			return labels, true
		}
	}
	return nil, false
}

// buildCallData 组装 /call/get_tts_wav 的 16 项入参，顺序必须与
// inference_webui.py 中 inference_button.click(inputs=[...]) 完全一致。
// 语种经 serverLabel 翻译为服务端 dict_language 的实际键。
func buildCallData(c *config, uploadedRef, text string) []any {
	return []any{
		gradioFileData(uploadedRef), // inp_ref 参考音频
		c.PromptText,                // prompt_text 参考文本
		serverLabel(c.PromptLang),   // prompt_language 参考音频的语种
		text,                        // text 需要合成的文本
		serverLabel(c.TextLang),     // text_language 需要合成的语种
		c.Cut,                       // how_to_cut 怎么切
		c.TopK,                      // top_k
		c.TopP,                      // top_p
		c.Temperature,               // temperature
		c.RefFree,                   // ref_text_free 开启无参考文本模式
		c.Speed,                     // speed 语速
		c.Freeze,                    // if_freeze 直接对上次合成结果调整语速和音色
		[]any{},                     // inp_refs 补充参考音频（暂不开放）
		c.Steps,                     // sample_steps 采样步数（v3/v4）
		c.SuperRes,                  // if_sr v3输出闷可以试试开启超分
		c.Pause,                     // pause_second 句间停顿秒数
	}
}

// parseSSEComplete 从 SSE 文本中提取 complete 事件的结果
func parseSSEComplete(sse string) (path, rawurl string, err error) {
	lastEvent := ""
	for _, line := range strings.Split(sse, "\n") {
		line = strings.TrimRight(line, "\r")
		switch {
		case strings.HasPrefix(line, "event:"):
			lastEvent = strings.TrimSpace(line[len("event:"):])
		case strings.HasPrefix(line, "data:"):
			payload := strings.TrimSpace(line[len("data:"):])
			if lastEvent == "error" {
				return "", "", errors.New("服务器返回错误（常见原因见 tts帮助 故障排除）")
			}
			if lastEvent != "complete" {
				continue
			}
			var arr []struct {
				Path string `json:"path"`
				URL  string `json:"url"`
			}
			if e := json.Unmarshal([]byte(payload), &arr); e != nil || len(arr) == 0 {
				return "", "", fmt.Errorf("合成结果解析失败: %s", truncate(payload, 200))
			}
			return arr[0].Path, arr[0].URL, nil
		}
	}
	return "", "", errors.New("连接在合成完成前中断")
}

// fetchAudio 优先本地读取（同机部署），失败再走 HTTP 下载
func fetchAudio(localPath, rawurl string) ([]byte, error) {
	if localPath != "" {
		if data, err := os.ReadFile(localPath); err == nil {
			return data, nil
		}
	}
	if rawurl == "" {
		return nil, errors.New("无可用音频来源")
	}
	resp, err := httpClient.Get(rawurl)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("下载音频 HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}

// serverReachable TCP 探测服务器端口
func serverReachable(server string) (bool, string) {
	u, err := url.Parse(server)
	if err != nil || u.Host == "" {
		return false, "地址无效: " + server
	}
	conn, err := net.DialTimeout("tcp", u.Host, 3*time.Second)
	if err != nil {
		return false, err.Error()
	}
	_ = conn.Close()
	return true, u.Host
}

// queryModels 从 /config 读取当前加载的 GPT / SoVITS 模型名
func queryModels(server string) (gpt, sovits string) {
	resp, err := httpClient.Get(strings.TrimSuffix(server, "/") + "/config")
	if err != nil {
		return
	}
	defer resp.Body.Close()
	var cfg struct {
		Components []struct {
			Type  string `json:"type"`
			Props struct {
				Label string          `json:"label"`
				Value json.RawMessage `json:"value"`
			} `json:"props"`
		} `json:"components"`
	}
	if err = json.NewDecoder(resp.Body).Decode(&cfg); err != nil {
		return
	}
	for _, c := range cfg.Components {
		if c.Type != "dropdown" {
			continue
		}
		switch {
		case strings.HasPrefix(c.Props.Label, "GPT"):
			gpt = unquote(c.Props.Value)
		case strings.HasPrefix(c.Props.Label, "SoVITS"):
			sovits = unquote(c.Props.Value)
		}
	}
	return
}

func unquote(raw json.RawMessage) string {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return ""
	}
	return s
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
