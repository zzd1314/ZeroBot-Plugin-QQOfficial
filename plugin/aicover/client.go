// SVC Fusion AI 翻唱服务 API 客户端。
// 接口文档见 SVC Fusion 安装目录 project/docs/AICOVER_API.md。
package aicover

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"time"
)

// apiCli 统一 HTTP 客户端（模型加载/大文件下载耗时较长，放宽到 5 分钟）
var apiCli = &http.Client{Timeout: 5 * time.Minute}

// apiEnvelope 统一响应格式 {"code":0,"msg":"ok","data":{...}}，业务失败 code=1（HTTP 仍为 200）
type apiEnvelope struct {
	Code int             `json:"code"`
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
}

// apiDo 发起带鉴权的 API 请求并解析统一响应，out 非 nil 时把 data 解到 out。
func apiDo(method, path string, body []byte, out any) error {
	cfg := getConfig()
	if cfg.Token == "" {
		return fmt.Errorf("未配置 API 令牌, 请管理员用「翻唱设置 令牌 <token>」配置")
	}
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, cfg.Server+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("X-API-Token", cfg.Token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := apiCli.Do(req)
	if err != nil {
		return fmt.Errorf("无法连接翻唱服务(%s): %w", cfg.Server, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return fmt.Errorf("API 令牌无效, 请检查 SVC Fusion 的 api_token")
	}
	var env apiEnvelope
	if err = json.NewDecoder(resp.Body).Decode(&env); err != nil {
		return err
	}
	if env.Code != 0 {
		return fmt.Errorf("%s", env.Msg)
	}
	if out != nil && len(env.Data) > 0 {
		return json.Unmarshal(env.Data, out)
	}
	return nil
}

// song 搜索结果条目
type song struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Artists    string `json:"artists"`
	Album      string `json:"album"`
	DurationMs int64  `json:"duration_ms"`
	FeeText    string `json:"fee_text"` // "VIP" / "" 等
}

// searchSongs 按关键词搜索歌曲
func searchSongs(keyword string, limit int) ([]song, error) {
	q := url.Values{"keyword": {keyword}, "limit": {strconv.Itoa(limit)}}
	var out struct {
		Songs []song `json:"songs"`
	}
	if err := apiDo(http.MethodGet, "/api/v1/songs/search?"+q.Encode(), nil, &out); err != nil {
		return nil, err
	}
	return out.Songs, nil
}

// runningTask 正在执行的翻唱任务 (status 接口的 current_task 字段)
type runningTask struct {
	TaskID   string  `json:"task_id"`
	Kind     string  `json:"kind"`
	State    string  `json:"state"`
	Stage    string  `json:"stage"`
	Progress float64 `json:"progress"`
	Message  string  `json:"message"`
	Detail   struct {
		Name    string `json:"name"`
		Artists string `json:"artists"`
	} `json:"detail"`
}

// serviceStatus 服务状态（模型/队列/显存）
type serviceStatus struct {
	ModelLoaded  bool         `json:"model_loaded"`
	CurrentModel string       `json:"current_model"`
	Spks         []string     `json:"spks"`
	QueueSize    int          `json:"queue_size"`
	CurrentTask  *runningTask `json:"current_task"`
	Vram         struct {
		TotalMB int `json:"total_mb"`
		UsedMB  int `json:"used_mb"`
		FreeMB  int `json:"free_mb"`
	} `json:"vram"`
}

func getStatus() (*serviceStatus, error) {
	var st serviceStatus
	if err := apiDo(http.MethodGet, "/api/v1/status", nil, &st); err != nil {
		return nil, err
	}
	return &st, nil
}

// modelInfo 声线模型
type modelInfo struct {
	Name   string   `json:"name"`
	Spks   []string `json:"spks"`
	F0     string   `json:"f0"`
	Loaded bool     `json:"loaded"`
}

func getModels() ([]modelInfo, error) {
	var out struct {
		Models []modelInfo `json:"models"`
	}
	if err := apiDo(http.MethodGet, "/api/v1/models", nil, &out); err != nil {
		return nil, err
	}
	return out.Models, nil
}

// loadModel 加载/切换模型（已加载则复用），首次加载约 30~60s
func loadModel(name string) error {
	return apiDo(http.MethodPost, "/api/v1/models/"+url.PathEscape(name)+"/load", nil, nil)
}

// submitCover 提交 AI 翻唱任务（网易云歌曲 ID 精确指定，fast_mode 快速生成）
func submitCover(songID int64, keychange int) (string, error) {
	body, _ := json.Marshal(map[string]any{
		"song":      map[string]any{"type": "netease", "value": songID},
		"keychange": keychange,
		"fast_mode": true,
	})
	var out struct {
		TaskID string `json:"task_id"`
		State  string `json:"state"`
	}
	if err := apiDo(http.MethodPost, "/api/v1/cover", body, &out); err != nil {
		return "", err
	}
	return out.TaskID, nil
}

// taskInfo 任务状态
type taskInfo struct {
	TaskID   string  `json:"task_id"`
	Kind     string  `json:"kind"`
	State    string  `json:"state"` // pending/running/success/failed
	Stage    string  `json:"stage"`
	Progress float64 `json:"progress"`
	Message  string  `json:"message"`
	Error    string  `json:"error"`
	Detail   struct {
		Name    string `json:"name"`
		Artists string `json:"artists"`
	} `json:"detail"`
}

func getTask(id string) (taskInfo, error) {
	var t taskInfo
	err := apiDo(http.MethodGet, "/api/v1/task/"+url.PathEscape(id), nil, &t)
	return t, err
}

// downloadAudio 下载任务结果音频（track: final/cover/vocal/inst）
func downloadAudio(taskID, track, dest string) error {
	cfg := getConfig()
	req, err := http.NewRequest(http.MethodGet,
		cfg.Server+"/api/v1/task/"+url.PathEscape(taskID)+"/audio?track="+url.QueryEscape(track), nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-API-Token", cfg.Token)
	resp, err := apiCli.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(f, resp.Body)
	return err
}

// qrLoginStart 发起网易云扫码登录，返回 unikey 与二维码 PNG base64
func qrLoginStart() (unikey, pngB64 string, err error) {
	var out struct {
		Unikey      string `json:"unikey"`
		QrURL       string `json:"qr_url"`
		QrPngBase64 string `json:"qr_png_base64"`
	}
	err = apiDo(http.MethodPost, "/api/v1/netease/login/qr", nil, &out)
	return out.Unikey, out.QrPngBase64, err
}

// qrLoginState 查询扫码状态: waiting/scanned/success/expired
func qrLoginState(unikey string) (state, msg string, err error) {
	var out struct {
		State   string `json:"state"`
		Message string `json:"message"`
	}
	err = apiDo(http.MethodGet, "/api/v1/netease/login/qr/status?unikey="+url.QueryEscape(unikey), nil, &out)
	return out.State, out.Message, err
}

// neteaseAccount 网易云登录账号信息
type neteaseAccount struct {
	Nickname string `json:"nickname"`
	VipType  int    `json:"vip_type"`
	IsVIP    bool   `json:"is_vip"`
}

// getNeteaseStatus 查询已登录账号，未登录返回 (nil, nil)
func getNeteaseStatus() (*neteaseAccount, error) {
	var acc neteaseAccount // data 为 null 时 Unmarshal 零值且不出错
	if err := apiDo(http.MethodGet, "/api/v1/netease/login/status", nil, &acc); err != nil {
		return nil, err
	}
	if acc.Nickname == "" {
		return nil, nil
	}
	return &acc, nil
}

func neteaseLogout() error {
	return apiDo(http.MethodPost, "/api/v1/netease/logout", nil, nil)
}
