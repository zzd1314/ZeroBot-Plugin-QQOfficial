package aipainting

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	pathHealth      = "/zerobot/v1/health"
	pathStatus      = "/zerobot/v1/status"
	pathTranslate   = "/zerobot/v1/translate"
	pathDraw        = "/zerobot/v1/draw"
	pathModels      = "/zerobot/v1/models"
	pathVAEs        = "/zerobot/v1/vaes"
	pathLoras       = "/zerobot/v1/loras"
	pathSamplers    = "/zerobot/v1/samplers"
	pathSwitchModel = "/zerobot/v1/model/switch"
	pathSwitchVAE   = "/zerobot/v1/vae/switch"
	pathInterrogate = "/zerobot/v1/interrogate"
	pathNSFWCheck   = "/zerobot/v1/nsfw-check"
	pathUpscale     = "/zerobot/v1/upscale"
	pathInterrupt   = "/zerobot/v1/interrupt"
	pathProgress    = "/zerobot/v1/progress"
)

// ---------- 请求 / 响应数据结构 ----------

type gpuInfo struct {
	Available         bool   `json:"available"`
	Name              string `json:"name"`
	TotalVRAM         int64  `json:"total_vram"`
	FreeVRAM          int64  `json:"free_vram"`
	ComputeCapability string `json:"compute_capability"`
}

type hiresPayload struct {
	Enabled           bool    `json:"enabled"`
	Scale             float64 `json:"scale,omitempty"`
	Steps             int     `json:"steps,omitempty"`
	Upscaler          string  `json:"upscaler,omitempty"`
	DenoisingStrength float64 `json:"denoising_strength,omitempty"`
}

type drawPayload struct {
	Prompt            string        `json:"prompt"`
	NegativePrompt    string        `json:"negative_prompt,omitempty"`
	Image             string        `json:"image,omitempty"`
	Mask              string        `json:"mask,omitempty"`
	Width             int           `json:"width,omitempty"`
	Height            int           `json:"height,omitempty"`
	Orientation       string        `json:"orientation,omitempty"`
	Steps             int           `json:"steps,omitempty"`
	CFGScale          float64       `json:"cfg_scale,omitempty"`
	Seed              int64         `json:"seed"`
	Sampler           string        `json:"sampler,omitempty"`
	DenoisingStrength float64       `json:"denoising_strength,omitempty"`
	Hires             *hiresPayload `json:"hires,omitempty"`
	Loras             []string      `json:"loras,omitempty"`
	UpscaleAfter      float64       `json:"upscale_after,omitempty"`
	UpscaleModel      string        `json:"upscale_model,omitempty"`
	Translate         bool          `json:"translate"`
	UserID            int64         `json:"user_id,omitempty"`
	GroupID           int64         `json:"group_id,omitempty"`
}

type drawResponse struct {
	OK             bool     `json:"ok"`
	Mode           string   `json:"mode"`
	Images         []string `json:"images"`
	Seeds          []int64  `json:"seeds"`
	Seed           int64    `json:"seed"`
	Model          string   `json:"model"`
	Prompt         string   `json:"prompt"`
	NegativePrompt string   `json:"negative_prompt"`
	Width          int      `json:"width"`
	Height         int      `json:"height"`
	BaseWidth      int      `json:"base_width"`
	BaseHeight     int      `json:"base_height"`
	UpscaleAfter   float64  `json:"upscale_after"`
	Steps          int      `json:"steps"`
	CFGScale       float64  `json:"cfg_scale"`
	Sampler        string   `json:"sampler"`
	Elapsed        float64  `json:"elapsed"`
	APIElapsed     float64  `json:"api_elapsed"`
	Translate      string   `json:"translate"`
	Warnings       []string `json:"warnings"`
	// info 是 sdapi 的原始参数回显（对象，不是字符串），保留原始 JSON 即可
	Info json.RawMessage `json:"info"`
	GPU  gpuInfo         `json:"gpu"`
}

type healthResponse struct {
	OK      bool    `json:"ok"`
	Service string  `json:"service"`
	Version string  `json:"version"`
	Model   string  `json:"model"`
	GPU     gpuInfo `json:"gpu"`
}

type statusResponse struct {
	Model       string  `json:"model"`
	ModelFamily string  `json:"model_family"`
	GPU         gpuInfo `json:"gpu"`
	QueueBusy   bool    `json:"queue_busy"`
	WebUIURL    string  `json:"webui_url"`
	StateJob    string  `json:"state_job"`
	StateJobNum int     `json:"state_job_count"`
	Limits      struct {
		MaxPixels int  `json:"max_pixels"`
		MaxSide   int  `json:"max_side"`
		MaxSteps  int  `json:"max_steps"`
		LowVRAM   bool `json:"low_vram"`
	} `json:"limits"`
	Recommended struct {
		Portrait  []int `json:"portrait"`
		Landscape []int `json:"landscape"`
		Square    []int `json:"square"`
		Steps     int   `json:"steps"`
	} `json:"recommended"`
}

type modelItem struct {
	Title     string `json:"title"`
	ModelName string `json:"model_name"`
	Filename  string `json:"filename"`
	Hash      string `json:"hash"`
}

type modelsResponse struct {
	OK      bool        `json:"ok"`
	Current string      `json:"current"`
	Models  []modelItem `json:"models"`
}

type vaeItem struct {
	ModelName string `json:"model_name"`
	Filename  string `json:"filename"`
}

type vaesResponse struct {
	OK      bool      `json:"ok"`
	Current string    `json:"current"`
	VAEs    []vaeItem `json:"vaes"`
}

type loraItem struct {
	Name  string `json:"name"`
	Alias string `json:"alias"`
	Path  string `json:"path"`
}

type lorasResponse struct {
	OK    bool       `json:"ok"`
	Loras []loraItem `json:"loras"`
}

type samplerItem struct {
	Name    string   `json:"name"`
	Aliases []string `json:"aliases"`
}

type samplersResponse struct {
	OK       bool          `json:"ok"`
	Samplers []samplerItem `json:"samplers"`
}

type switchResponse struct {
	OK      bool   `json:"ok"`
	Model   string `json:"model"`
	Changed bool   `json:"changed"`
	VAE     string `json:"vae"`
}

type interrogateResponse struct {
	OK      bool     `json:"ok"`
	Model   string   `json:"model"`
	Tags    []string `json:"tags"`
	Rating  string   `json:"rating"`
	NSFW    bool     `json:"nsfw"`
	Warning string   `json:"warning"`
}

type upscaleResponse struct {
	OK       bool    `json:"ok"`
	Image    string  `json:"image"`
	Upscaler string  `json:"upscaler"`
	Scale    float64 `json:"scale"`
}

// nsfwResponse 对应 /zerobot/v1/nsfw-check，rating 取 WD14 的
// general / sensitive / questionable / explicit。
type nsfwResponse struct {
	OK           bool               `json:"ok"`
	Disabled     bool               `json:"disabled"`
	NSFW         bool               `json:"nsfw"`
	Blocked      bool               `json:"blocked"`
	Rating       string             `json:"rating"`
	Scores       map[string]float64 `json:"scores"`
	Model        string             `json:"model"`
	BlockRatings []string           `json:"block_ratings"`
	Warning      string             `json:"warning"`
	Error        string             `json:"error"`
}

type translateResponse struct {
	OK     bool   `json:"ok"`
	Text   string `json:"text"`
	Method string `json:"method"`
}

type progressResponse struct {
	OK       bool    `json:"ok"`
	Progress float64 `json:"progress"`
	ETA      float64 `json:"eta_relative"`
	TextInfo string  `json:"textinfo"`
}

// ---------- HTTP ----------

type apiError struct {
	Status int
	Detail string
}

func (e *apiError) Error() string {
	if e.Detail == "" {
		return fmt.Sprintf("API 返回 %d", e.Status)
	}
	return fmt.Sprintf("API 返回 %d: %s", e.Status, e.Detail)
}

func callAPI(method, path string, payload any, out any) error {
	cfg := st.Config()
	base := strings.TrimRight(cfg.APIBase, "/")
	if base == "" {
		return fmt.Errorf("未配置 api_base")
	}
	url := base + path

	var body io.Reader
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, url, body)
	if err != nil {
		return err
	}
	req.Header.Set("X-Zerobot-Token", cfg.APIToken)
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	timeout := time.Duration(cfg.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 15 * time.Minute
	}
	client := &http.Client{Timeout: timeout}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("连接 %s 失败: %w", base, err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		detail := strings.TrimSpace(string(data))
		var eb struct {
			Detail json.RawMessage `json:"detail"`
		}
		if json.Unmarshal(data, &eb) == nil && len(eb.Detail) > 0 {
			var s string
			if json.Unmarshal(eb.Detail, &s) == nil {
				detail = s
			} else {
				detail = string(eb.Detail)
			}
		}
		if len(detail) > 300 {
			detail = detail[:300] + "..."
		}
		return &apiError{Status: resp.StatusCode, Detail: detail}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("解析返回失败: %w", err)
	}
	return nil
}

func apiHealth() (healthResponse, error) {
	var out healthResponse
	err := callAPI(http.MethodGet, pathHealth, nil, &out)
	return out, err
}

func apiStatus() (statusResponse, error) {
	var out statusResponse
	err := callAPI(http.MethodGet, pathStatus, nil, &out)
	return out, err
}

func apiDraw(payload drawPayload) (drawResponse, error) {
	var out drawResponse
	err := callAPI(http.MethodPost, pathDraw, payload, &out)
	return out, err
}

func apiModels() (modelsResponse, error) {
	var out modelsResponse
	err := callAPI(http.MethodGet, pathModels, nil, &out)
	return out, err
}

func apiVAEs() (vaesResponse, error) {
	var out vaesResponse
	err := callAPI(http.MethodGet, pathVAEs, nil, &out)
	return out, err
}

func apiLoras() (lorasResponse, error) {
	var out lorasResponse
	err := callAPI(http.MethodGet, pathLoras, nil, &out)
	return out, err
}

func apiSamplers() (samplersResponse, error) {
	var out samplersResponse
	err := callAPI(http.MethodGet, pathSamplers, nil, &out)
	return out, err
}

func apiSwitchModel(model string) (switchResponse, error) {
	var out switchResponse
	err := callAPI(http.MethodPost, pathSwitchModel, map[string]string{"model": model}, &out)
	return out, err
}

func apiSwitchVAE(vae string) (switchResponse, error) {
	var out switchResponse
	err := callAPI(http.MethodPost, pathSwitchVAE, map[string]string{"vae": vae}, &out)
	return out, err
}

func apiInterrogate(imageB64 string, threshold float64) (interrogateResponse, error) {
	var out interrogateResponse
	payload := map[string]any{"image": imageB64}
	if threshold > 0 {
		payload["threshold"] = threshold
	}
	err := callAPI(http.MethodPost, pathInterrogate, payload, &out)
	return out, err
}

func apiNSFWCheck(imageB64 string, blockRatings []string) (nsfwResponse, error) {
	var out nsfwResponse
	payload := map[string]any{"image": imageB64}
	if len(blockRatings) > 0 {
		payload["block_ratings"] = blockRatings
	}
	err := callAPI(http.MethodPost, pathNSFWCheck, payload, &out)
	return out, err
}

func apiUpscale(imageB64 string, scale float64, upscaler string) (upscaleResponse, error) {
	var out upscaleResponse
	payload := map[string]any{"image": imageB64, "scale": scale}
	if upscaler != "" {
		payload["upscaler"] = upscaler
	}
	err := callAPI(http.MethodPost, pathUpscale, payload, &out)
	return out, err
}

func apiTranslate(text string) (translateResponse, error) {
	var out translateResponse
	err := callAPI(http.MethodPost, pathTranslate, map[string]string{"text": text}, &out)
	return out, err
}
