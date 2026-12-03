package adminapi

// logstream.go: bot 日志实时流
// - logrus hook 把每条日志写入 512 条环形缓冲
// - GET  /api/logs        返回缓冲快照(JSON 数组)
// - GET  /api/logs/stream SSE 长连接, 先推快照再持续推增量
// 日志对象: {"ts":"09-27 21:05:23","level":"INFO","plugin":"llmchat","msg":"..."}

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	log "github.com/sirupsen/logrus"
)

const (
	logBufSize = 512 // 环形缓冲条数
	subChanBuf = 64  // 每个订阅者通道缓冲, 满则丢(绝不阻塞日志)
)

// logLine 单条日志
type logLine struct {
	TS     string `json:"ts"`
	Level  string `json:"level"`
	Plugin string `json:"plugin,omitempty"`
	Msg    string `json:"msg"`
}

var (
	logMu     sync.RWMutex
	logRing   []logLine
	logSubMu  sync.Mutex
	logSubs   = map[int]chan logLine{}
	logSubSeq int
)

// logStreamHook 实现 logrus Hook
type logStreamHook struct{}

func (logStreamHook) Levels() []log.Level { return log.AllLevels }

func (logStreamHook) Fire(entry *log.Entry) error {
	l := logLine{
		TS:    entry.Time.Format("01-02 15:04:05"),
		Level: strings.ToUpper(entry.Level.String()),
		Msg:   entry.Message,
	}
	if p, ok := entry.Data["plugin"].(string); ok && p != "" {
		l.Plugin = p
	}
	logMu.Lock()
	if len(logRing) >= logBufSize {
		logRing = logRing[1:]
	}
	logRing = append(logRing, l)
	logMu.Unlock()

	// 非阻塞广播给所有订阅者, 缓冲满则丢弃该订阅者的这条(保护日志路径不阻塞)
	logSubMu.Lock()
	for _, ch := range logSubs {
		select {
		case ch <- l:
		default:
		}
	}
	logSubMu.Unlock()
	return nil
}

func init() {
	log.AddHook(logStreamHook{})
}

// snapshot 返回缓冲快照副本
func snapshot() []logLine {
	logMu.RLock()
	defer logMu.RUnlock()
	out := make([]logLine, len(logRing))
	copy(out, logRing)
	return out
}

// handleLogs GET /api/logs 快照
func handleLogs(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "logs": snapshot()})
}

// handleLogStream GET /api/logs/stream SSE
func handleLogStream(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "streaming unsupported"})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	logSubMu.Lock()
	logSubSeq++
	id := logSubSeq
	ch := make(chan logLine, subChanBuf)
	logSubs[id] = ch
	logSubMu.Unlock()
	defer func() {
		logSubMu.Lock()
		delete(logSubs, id)
		logSubMu.Unlock()
	}()

	// 先推快照
	for _, l := range snapshot() {
		if !writeSSE(w, l) {
			return
		}
	}
	fl.Flush()

	// 持续推增量
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case l := <-ch:
			if !writeSSE(w, l) {
				return
			}
			fl.Flush()
		case <-heartbeat.C:
			// 注释心跳, 防中间层空闲断连
			if _, err := w.Write([]byte(": ping\n\n")); err != nil {
				return
			}
			fl.Flush()
		}
	}
}

// writeSSE 写一条 data 帧, 失败(客户端断开)返回 false
func writeSSE(w http.ResponseWriter, l logLine) bool {
	b, err := json.Marshal(l)
	if err != nil {
		return true // 单条序列化失败跳过, 不杀连接
	}
	_, err = w.Write(append(append([]byte("data: "), b...), '\n', '\n'))
	return err == nil
}
