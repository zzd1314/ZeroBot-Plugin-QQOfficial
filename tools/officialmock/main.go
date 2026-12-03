// Command officialmock 是 QQ 官方机器人本地联调用的最小 mock 服务。
// 仅用于验证 driver/official 的 token/网关/事件/发送链路，不连接真实腾讯服务器。
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/RomiChan/websocket"
)

const addr = "127.0.0.1:18080"

var (
	mu      sync.Mutex
	gotHelp bool
	calls   []map[string]any
)

func main() {
	mux := http.NewServeMux()
	mux.HandleFunc("/app/getAppAccessToken", func(w http.ResponseWriter, r *http.Request) {
		logf("token request from %s", r.RemoteAddr)
		_, _ = w.Write([]byte(`{"access_token":"mock-token","expires_in":7200}`))
	})
	mux.HandleFunc("/gateway", func(w http.ResponseWriter, r *http.Request) {
		logf("gateway request from %s", r.RemoteAddr)
		_, _ = w.Write([]byte(`{"url":"ws://` + addr + `/ws"}`))
	})
	mux.HandleFunc("/ws", handleWS)
	mux.HandleFunc("/", handleAPI)
	logf("official mock listening on http://%s", addr)
	if err := http.ListenAndServe(addr, mux); err != nil {
		logf("server exit: %v", err)
		os.Exit(1)
	}
}

func handleWS(w http.ResponseWriter, r *http.Request) {
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		logf("upgrade: %v", err)
		return
	}
	defer conn.Close()
	logf("websocket connected")
	writeJSON := func(v any) {
		b, _ := json.Marshal(v)
		_ = conn.WriteMessage(websocket.TextMessage, b)
	}
	writeJSON(map[string]any{"op": 10, "d": map[string]any{"heartbeat_interval": 30000}})
	_, payload, err := conn.ReadMessage()
	if err != nil {
		logf("read identify: %v", err)
		return
	}
	logf("identify: %s", string(payload))
	writeJSON(map[string]any{
		"op": 0, "s": 1, "t": "READY",
		"d": map[string]any{"user": map[string]string{"id": "mock-bot-openid", "username": "mock-bot"}},
	})
	time.Sleep(500 * time.Millisecond)
	writeJSON(map[string]any{
		"op": 0, "s": 2, "t": "GROUP_AT_MESSAGE_CREATE",
		"d": map[string]any{
			"id":           "mock-msg-1",
			"content":      "/help",
			"group_openid": "mock-group",
			"author":       map[string]string{"member_openid": "mock-member"},
			"timestamp":    "2026-10-28T12:00:00+08:00",
		},
	})
	logf("sent GROUP_AT_MESSAGE_CREATE /help")
	for {
		_, payload, err := conn.ReadMessage()
		if err != nil {
			logf("websocket closed: %v", err)
			return
		}
		logf("recv: %s", string(payload))
		var msg struct {
			Op int `json:"op"`
		}
		_ = json.Unmarshal(payload, &msg)
		if msg.Op == 1 {
			writeJSON(map[string]any{"op": 11, "d": nil})
		}
	}
}

func handleAPI(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	logf("%s %s body=%s", r.Method, r.URL.Path, string(body))
	var parsed map[string]any
	_ = json.Unmarshal(body, &parsed)
	mu.Lock()
	calls = append(calls, map[string]any{"path": r.URL.Path, "body": parsed})
	isReply := strings.HasSuffix(r.URL.Path, "/messages")
	content, _ := parsed["content"].(string)
	if isReply && strings.Contains(content, "管理发送") {
		gotHelp = true
	}
	ok := gotHelp
	mu.Unlock()
	if isReply {
		_, _ = w.Write([]byte(`{"id":"mock-reply-1","timestamp":"2026-10-28T12:00:01+08:00"}`))
	} else if strings.HasSuffix(r.URL.Path, "/files") {
		_, _ = w.Write([]byte(`{"file_info":"mock-file-info"}`))
	} else {
		_, _ = w.Write([]byte(`{}`))
	}
	if ok {
		writeResult()
	}
}

func writeResult() {
	mu.Lock()
	defer mu.Unlock()
	if len(calls) == 0 {
		return
	}
	b, _ := json.MarshalIndent(map[string]any{
		"ok":    true,
		"calls": calls,
	}, "", "  ")
	_ = os.WriteFile("mock_result.json", b, 0644)
}

func logf(format string, args ...any) {
	fmt.Printf("[mock] "+format+"\n", args...)
}
