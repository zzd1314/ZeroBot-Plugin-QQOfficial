// Package adminapi 机器人管理 API
// 内置 HTTP 服务(默认 :8787), 供安卓管理客户端调用:
//
//	GET  /api/status                     运行状态(连接/CPU/内存/运行时长)
//	GET  /api/groups                     bot 所在群列表
//	GET  /api/services?gid=群号          插件列表(该群的启用状态; 缺省为全局档)
//	POST /api/services/{name}/enable?gid=群号    启用(按群; 缺省为全局档)
//	POST /api/services/{name}/disable?gid=群号   禁用(按群; 缺省为全局档)
//	GET  /api/logs                      日志快照(最近512条)
//	GET  /api/logs/stream               日志实时流(SSE, 先快照后增量)
//	GET  /api/config/aicover             读取 AI翻唱配置
//	POST /api/config/aicover             应用 AI翻唱配置(即时生效)
//	GET  /api/config/linkparse           读取聚合解析按群配置
//	POST /api/config/linkparse           修改/删除某群的解析配置
//
// 鉴权: 请求头 X-Token (首次启动自动生成, 见控制台日志与 data/adminapi/config.json)
package adminapi

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/mem"
	"github.com/sirupsen/logrus"
	zero "github.com/wdvxdr1123/ZeroBot"

	ctrl "github.com/FloatTech/zbpctrl"
	"github.com/FloatTech/zbputils/control"

	"github.com/FloatTech/ZeroBot-Plugin/plugin/aicover"
)

var (
	engine = control.AutoRegister(&ctrl.Options[*zero.Ctx]{
		DisableOnDefault:  false,
		Brief:             "管理API",
		Help:              "安卓管理客户端专用后台: 监听 :8787, 首次启动在控制台打印访问令牌",
		PrivateDataFolder: "adminapi",
	})
	dataFolder = engine.DataFolder()

	startTime = time.Now()

	botCount  atomic.Int64
	botSelfID atomic.Int64

	cpuMu       sync.Mutex
	lastCPUPerc float64

	memUsedMB    atomic.Uint64
	memTotalMB   atomic.Uint64
	memPercX100  atomic.Uint32
	pluginsCount atomic.Int64
)

// adminConfig 管理端自身配置 (token 持久化于 data/adminapi/config.json)
type adminConfig struct {
	Token string `json:"token"`
	Port  int    `json:"port"`
}

func init() {
	cfg := loadOrCreateConfig()

	go monitor()

	mux := http.NewServeMux()
	registerRoutes(mux)

	port := cfg.Port
	if port == 0 {
		port = 8787
	}
	addr := ":" + strconv.Itoa(port)
	go func() {
		logrus.Infof("[adminapi] 管理API已监听 %s (鉴权请求头 X-Token)", addr)
		if err := http.ListenAndServe(addr, withMiddleware(mux, cfg.Token)); err != nil {
			logrus.Errorln("[adminapi] HTTP服务退出: ", err)
		}
	}()
}

// loadOrCreateConfig 读取或生成管理端配置; 首次生成时打印令牌
func loadOrCreateConfig() adminConfig {
	path := filepath.Join(dataFolder, "config.json")
	cfg := adminConfig{Port: 8787}
	if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &cfg) == nil && cfg.Token != "" {
		return cfg
	}
	// 生成 32 位十六进制随机令牌
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		cfg.Token = strconv.FormatInt(time.Now().UnixNano(), 36)
	} else {
		cfg.Token = hex.EncodeToString(b)
	}
	cfg.Port = 8787
	if err := os.MkdirAll(dataFolder, 0o755); err == nil {
		if data, err := json.MarshalIndent(cfg, "", "  "); err == nil {
			_ = os.WriteFile(path, data, 0o644)
		}
	}
	logrus.Infof("[adminapi] 已生成访问令牌(仅打印一次): %s", cfg.Token)
	return cfg
}

// monitor 后台采集 CPU/内存/连接数
func monitor() {
	// 等待所有包 init 完成后再遍历插件表:
	// init 阶段并发调用 ForEachByPrio 会撞上 Register 的注册窗口(managers.M 已插入
	// 而 enmap 尚未写入), 导致排序比较时空指针 panic
	time.Sleep(15 * time.Second)
	// 先预热一次 CPU 采样, 使后续 Percent 有意义
	_, _ = cpu.Percent(0, false)
	var count int64
	for {
		// 连接的 bot 数量与自身 QQ
		count = 0
		var sid int64
		zero.RangeBot(func(id int64, _ *zero.Ctx) bool {
			count++
			if sid == 0 {
				sid = id
			}
			return true
		})
		botCount.Store(count)
		if sid != 0 {
			botSelfID.Store(sid)
		}

		// 插件总数
		var n int64
		control.ForEachByPrio(func(_ int, _ *ctrl.Control[*zero.Ctx]) bool {
			n++
			return true
		})
		pluginsCount.Store(n)

		// 内存
		if vm, err := mem.VirtualMemory(); err == nil {
			memUsedMB.Store(vm.Used / 1024 / 1024)
			memTotalMB.Store(vm.Total / 1024 / 1024)
			memPercX100.Store(uint32(vm.UsedPercent * 100))
		}

		// CPU (3 秒窗口)
		if ps, err := cpu.Percent(3*time.Second, false); err == nil && len(ps) > 0 {
			cpuMu.Lock()
			lastCPUPerc = ps[0]
			cpuMu.Unlock()
		}
	}
}

// withMiddleware 统一加 CORS 与鉴权
func withMiddleware(next http.Handler, token string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-Token")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		t := r.Header.Get("X-Token")
		if t == "" {
			t = r.URL.Query().Get("token")
		}
		if token != "" && t != token {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "令牌无效"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func registerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/status", handleStatus)

	mux.HandleFunc("GET /api/groups", handleGroupList)
	mux.HandleFunc("GET /api/services", handleServiceList)
	mux.HandleFunc("POST /api/services/{name}/enable", makeServiceToggle(true))
	mux.HandleFunc("POST /api/services/{name}/disable", makeServiceToggle(false))

	mux.HandleFunc("GET /api/logs", handleLogs)
	mux.HandleFunc("GET /api/logs/stream", handleLogStream)
	mux.HandleFunc("GET /api/config/aicover", makeConfigGet(aicover.ExportConfigJSON, aicover.ImportConfigJSON))
	mux.HandleFunc("POST /api/config/aicover", makeConfigGet(aicover.ExportConfigJSON, aicover.ImportConfigJSON))
	mux.HandleFunc("GET /api/config/linkparse", handleLinkParseGet)
	mux.HandleFunc("POST /api/config/linkparse", handleLinkParsePost)
}

// ---------- 状态 ----------

func handleStatus(w http.ResponseWriter, _ *http.Request) {
	cpuMu.Lock()
	p := lastCPUPerc
	cpuMu.Unlock()
	ver := "(devel)"
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" {
		ver = bi.Main.Version
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"connected":      botCount.Load() > 0,
		"self_id":        botSelfID.Load(),
		"uptime_seconds": int64(time.Since(startTime).Seconds()),
		"cpu_percent":    math.Round(p*10) / 10,
		"mem_used_mb":    memUsedMB.Load(),
		"mem_total_mb":   memTotalMB.Load(),
		"mem_percent":    float64(memPercX100.Load()) / 100,
		"plugins_count":  pluginsCount.Load(),
		"version":        ver,
		"go_version":     runtime.Version(),
		"now":            time.Now().Format("2006-01-02 15:04:05"),
	})
}

// ---------- 插件启停 ----------

// gidFrom 从 query 取群号; 缺省 0 (全局档)
func gidFrom(r *http.Request) int64 {
	g, _ := strconv.ParseInt(r.URL.Query().Get("gid"), 10, 64)
	return g
}

// handleGroupList 返回 bot 所在群列表 (get_group_list)
func handleGroupList(w http.ResponseWriter, _ *http.Request) {
	type group struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}
	list := []group{}
	got := false
	zero.RangeBot(func(_ int64, ctx *zero.Ctx) bool {
		got = true
		for _, g := range ctx.GetGroupList().Array() {
			list = append(list, group{
				ID:   g.Get("group_id").Int(),
				Name: g.Get("group_name").String(),
			})
		}
		return false // 只取第一个 bot
	})
	if !got {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "bot 未连接"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "groups": list})
}

// handleServiceList 插件列表; ?gid=群号 返回该群的启用状态 (缺省 0 全局档)
func handleServiceList(w http.ResponseWriter, r *http.Request) {
	type svc struct {
		Name      string `json:"name"`
		Brief     string `json:"brief"`
		Enabled   bool   `json:"enabled"`
		OnDefault bool   `json:"on_default"`
	}
	gid := gidFrom(r)
	list := []svc{}
	control.ForEachByPrio(func(_ int, m *ctrl.Control[*zero.Ctx]) bool {
		list = append(list, svc{
			Name:      m.Service,
			Brief:     m.Options.Brief,
			Enabled:   m.IsEnabledIn(gid),
			OnDefault: m.Options.DisableOnDefault,
		})
		return true
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "gid": gid, "services": list})
}

func makeServiceToggle(enable bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		gid := gidFrom(r)
		m, ok := control.Lookup(name)
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "插件不存在: " + name})
			return
		}
		// 作用域自动判定: 若存在 gid=0 的全局档记录(IsEnabledIn(0) 会缓存 0/1/2,
		// 2=未配置), 全局档覆盖一切群状态, 此时必须改全局档才生效; 否则按群操作
		scope := "group"
		_ = m.IsEnabledIn(0) // 确保 Cache[0] 完成初始化
		m.Manager.RLock()
		gv := m.Cache[0]
		m.Manager.RUnlock()
		if gv == 0 || gv == 1 {
			scope = "global"
			gid = 0
		}
		if enable {
			m.Enable(gid)
		} else {
			m.Disable(gid)
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "name": name, "gid": gid, "scope": scope, "enabled": m.IsEnabledIn(gid)})
	}
}

// ---------- 配置: llmchat / aicover (经各插件导出的 JSON 接口读写, 即时生效) ----------

func makeConfigGet(export func() []byte, importFn func([]byte) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "config": json.RawMessage(export())})
			return
		}
		body, err := readBody(r)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		if err := importFn(body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "config": json.RawMessage(export())})
	}
}

// ---------- 配置: linkparse (直接读写 data/linkparse/mode.json, 该插件每次从磁盘现读) ----------

func handleLinkParseGet(w http.ResponseWriter, _ *http.Request) {
	m := map[string]map[string]string{}
	data, err := os.ReadFile(filepath.Join("data", "linkparse", "mode.json"))
	if err == nil {
		// sessionCfg 兼容: 拆出 mode/quality 两个字段
		var raw map[string]map[string]string
		if json.Unmarshal(data, &raw) == nil {
			m = raw
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sessions": m})
}

func handleLinkParsePost(w http.ResponseWriter, r *http.Request) {
	var req struct {
		GID     string `json:"gid"`
		Mode    string `json:"mode"`
		Quality string `json:"quality"`
		Delete  bool   `json:"delete"`
	}
	body, err := readBody(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if err := json.Unmarshal(body, &req); err != nil || req.GID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "需要 gid 字段"})
		return
	}
	path := filepath.Join("data", "linkparse", "mode.json")
	sessions := map[string]map[string]string{}
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &sessions)
	}
	if req.Delete {
		delete(sessions, req.GID)
	} else {
		s := sessions[req.GID]
		if s == nil {
			s = map[string]string{}
		}
		if req.Mode != "" {
			s["mode"] = req.Mode
		}
		if req.Quality != "" {
			s["quality"] = req.Quality
		}
		sessions[req.GID] = s
	}
	data, err := json.MarshalIndent(sessions, "", "  ")
	if err == nil {
		err = os.WriteFile(path, data, 0o644)
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---------- 工具 ----------

func readBody(r *http.Request) ([]byte, error) {
	defer r.Body.Close()
	buf, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if len(buf) == 0 {
		return nil, fmt.Errorf("请求体为空")
	}
	return buf, nil
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	_, _ = w.Write(data)
}
