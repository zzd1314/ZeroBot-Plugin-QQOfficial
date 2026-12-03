package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseIPResponse(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		want    string
		wantErr bool
	}{
		{name: "纯文本", body: "1.1.1.1\n", want: "1.1.1.1"},
		{name: "空白与 BOM", body: "\ufeff 8.8.8.8 \r\n", want: "8.8.8.8"},
		{name: "带引号", body: `"223.5.5.5"`, want: "223.5.5.5"},
		{name: "额外说明", body: "9.9.9.9 (China)\n", want: "9.9.9.9"},
		{name: "JSON ip", body: `{"ip":"1.1.1.1"}`, want: "1.1.1.1"},
		{name: "JSON query", body: `{"query":"8.8.8.8"}`, want: "8.8.8.8"},
		{name: "JSON origin", body: `{"origin":"9.9.9.9, 149.112.112.112"}`, want: "9.9.9.9"},
		{name: "IPv6 拒绝", body: "2606:4700:4700::1111", wantErr: true},
		{name: "内网拒绝", body: "192.168.1.1", wantErr: true},
		{name: "非法文本", body: "<html>error</html>", wantErr: true},
		{name: "空响应", body: " \n\t", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseIPResponse([]byte(tt.body))
			if tt.wantErr {
				if err == nil {
					t.Fatalf("parseIPResponse(%q) = %q, 期望报错", tt.body, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseIPResponse(%q): %v", tt.body, err)
			}
			if got != tt.want {
				t.Fatalf("parseIPResponse(%q) = %q, 期望 %q", tt.body, got, tt.want)
			}
		})
	}
}

func TestIsPublicIPv4(t *testing.T) {
	tests := []struct {
		ip   string
		want bool
	}{
		{"1.1.1.1", true},
		{"8.8.8.8", true},
		{"223.5.5.5", true},
		{"10.0.0.1", false},
		{"100.64.0.1", false},
		{"127.0.0.1", false},
		{"169.254.1.1", false},
		{"172.16.0.1", false},
		{"192.168.1.1", false},
		{"198.18.0.1", false},
		{"203.0.113.1", false},
		{"224.0.0.1", false},
		{"255.255.255.255", false},
	}
	for _, tt := range tests {
		if got := isPublicIPv4(netip.MustParseAddr(tt.ip)); got != tt.want {
			t.Fatalf("isPublicIPv4(%s) = %v, 期望 %v", tt.ip, got, tt.want)
		}
	}
	if isPublicIPv4(netip.MustParseAddr("2001:db8::1")) {
		t.Fatal("IPv6 不应算作公网 IPv4")
	}
}

func TestStateRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")

	got, err := loadState(path)
	if err != nil {
		t.Fatalf("读取不存在的状态文件: %v", err)
	}
	if got.IP != "" {
		t.Fatalf("不存在的状态文件应返回空记录: %+v", got)
	}

	now := time.Now()
	want := state{IP: "1.1.1.1", ChangedAt: now}
	if err := saveState(path, want); err != nil {
		t.Fatalf("保存状态: %v", err)
	}
	got, err = loadState(path)
	if err != nil {
		t.Fatalf("读取状态: %v", err)
	}
	if got.IP != want.IP || !got.ChangedAt.Equal(want.ChangedAt) {
		t.Fatalf("状态往返 = %+v, 期望 %+v", got, want)
	}

	if err := os.WriteFile(path, []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadState(path); err == nil {
		t.Fatal("损坏的状态文件应报错")
	}
}

func TestNewHTTPClientProxy(t *testing.T) {
	client, err := newHTTPClient("http://user:pass@127.0.0.1:3128", time.Second)
	if err != nil {
		t.Fatalf("HTTP 代理: %v", err)
	}
	tr, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("Transport 类型 = %T", client.Transport)
	}
	req := httptest.NewRequest(http.MethodGet, "https://api.ipify.org", nil)
	proxyURL, err := tr.Proxy(req)
	if err != nil {
		t.Fatalf("解析代理: %v", err)
	}
	if proxyURL == nil || proxyURL.Host != "127.0.0.1:3128" || proxyURL.User.Username() != "user" {
		t.Fatalf("HTTP 代理地址错误: %v", proxyURL)
	}

	client, err = newHTTPClient("socks5h://127.0.0.1:1080", time.Second)
	if err != nil {
		t.Fatalf("SOCKS5 代理: %v", err)
	}
	tr, ok = client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("Transport 类型 = %T", client.Transport)
	}
	if tr.Proxy != nil || tr.DialContext == nil {
		t.Fatalf("SOCKS5 应使用自定义拨号器: %+v", tr)
	}

	client, err = newHTTPClient("", time.Second)
	if err != nil {
		t.Fatalf("空代理: %v", err)
	}
	if client.Transport.(*http.Transport).Proxy == nil {
		t.Fatal("空代理应读取环境变量")
	}

	for _, raw := range []string{"ftp://127.0.0.1:21", "127.0.0.1:3128", "http://"} {
		if _, err := newHTTPClient(raw, time.Second); err == nil {
			t.Fatalf("非法代理 %q 应报错", raw)
		}
	}
}

func TestResolveEndpoints(t *testing.T) {
	got, err := resolveEndpoints("")
	if err != nil {
		t.Fatalf("默认端点: %v", err)
	}
	if len(got) != len(defaultEndpoints) {
		t.Fatalf("默认端点数量 = %d, 期望 %d", len(got), len(defaultEndpoints))
	}

	got, err = resolveEndpoints(" https://a.example/ip , https://a.example/ip,http://b.example ")
	if err != nil {
		t.Fatalf("自定义端点: %v", err)
	}
	if len(got) != 2 || got[0] != "https://a.example/ip" || got[1] != "http://b.example" {
		t.Fatalf("自定义端点 = %v", got)
	}

	for _, raw := range []string{"example.com/ip", "ftp://example.com/ip", "https://"} {
		if _, err := resolveEndpoints(raw); err == nil {
			t.Fatalf("非法端点 %q 应报错", raw)
		}
	}
}

func TestDetectFallback(t *testing.T) {
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("192.168.1.1"))
	}))
	defer bad.Close()
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("1.1.1.1\n"))
	}))
	defer good.Close()

	client := &http.Client{Timeout: 2 * time.Second}

	d := &detector{client: client, endpoints: []string{bad.URL, good.URL}}
	ip, source, err := d.detect(context.Background())
	if err != nil {
		t.Fatalf("回退检测: %v", err)
	}
	if ip != "1.1.1.1" || source != good.URL {
		t.Fatalf("检测结果 = %s (%s), 期望 1.1.1.1 (%s)", ip, source, good.URL)
	}

	d.endpoints = []string{bad.URL}
	if _, _, err := d.detect(context.Background()); err == nil ||
		!strings.Contains(err.Error(), "所有 IP 检测端点均失败") {
		t.Fatalf("全部失败时应返回汇总错误: %v", err)
	}
}

func TestCheckOnceRecordsAndDetectsChange(t *testing.T) {
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("1.1.1.1"))
	}))
	defer first.Close()
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("8.8.8.8"))
	}))
	defer second.Close()

	statePath := filepath.Join(t.TempDir(), "state.json")
	o := options{statePath: statePath, timeout: 2 * time.Second}
	d := &detector{
		client:    &http.Client{Timeout: 2 * time.Second},
		endpoints: []string{first.URL},
	}

	if err := checkOnce(context.Background(), d, o); err != nil {
		t.Fatalf("首次检测: %v", err)
	}
	st, err := loadState(statePath)
	if err != nil {
		t.Fatalf("读取首次状态: %v", err)
	}
	if st.IP != "1.1.1.1" {
		t.Fatalf("首次状态 IP = %q", st.IP)
	}

	d.endpoints = []string{second.URL}
	if err := checkOnce(context.Background(), d, o); err != nil {
		t.Fatalf("变化检测: %v", err)
	}
	st, err = loadState(statePath)
	if err != nil {
		t.Fatalf("读取变化后状态: %v", err)
	}
	if st.IP != "8.8.8.8" {
		t.Fatalf("变化后状态 IP = %q", st.IP)
	}
}
