package official

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestProxyPlan(t *testing.T) {
	// 留空：沿用环境变量，不强制直连。
	plan, err := newProxyPlan("")
	if err != nil {
		t.Fatalf("空代理: %v", err)
	}
	if plan.httpProxy == nil || plan.wsDial != nil || plan.useDialForHTTP {
		t.Fatalf("空代理应使用环境变量: %+v", plan)
	}

	// HTTP 代理：API 请求与 WebSocket 共用同一个 Proxy 函数。
	plan, err = newProxyPlan("http://user:pass@127.0.0.1:3128")
	if err != nil {
		t.Fatalf("HTTP 代理: %v", err)
	}
	req := httptest.NewRequest(http.MethodGet, "https://api.sgroup.qq.com/gateway", nil)
	proxyURL, err := plan.httpProxy(req)
	if err != nil || proxyURL == nil {
		t.Fatalf("解析 HTTP 代理: %v, %v", proxyURL, err)
	}
	if proxyURL.Host != "127.0.0.1:3128" || proxyURL.User.Username() != "user" {
		t.Fatalf("HTTP 代理地址错误: %s", proxyURL)
	}
	if plan.wsDial == nil || plan.useDialForHTTP {
		t.Fatalf("HTTP 代理应提供 WebSocket CONNECT 拨号器: %+v", plan)
	}

	// SOCKS5：HTTP 与 WebSocket 都使用自定义拨号。
	plan, err = newProxyPlan("socks5://user:pass@127.0.0.1:1080")
	if err != nil {
		t.Fatalf("SOCKS5 代理: %v", err)
	}
	if plan.httpProxy != nil || plan.wsDial == nil || !plan.useDialForHTTP {
		t.Fatalf("SOCKS5 代理配置错误: %+v", plan)
	}

	for _, raw := range []string{"ftp://127.0.0.1:21", "http://", "127.0.0.1:3128"} {
		if _, err := newProxyPlan(raw); err == nil {
			t.Fatalf("非法代理 %q 应报错", raw)
		}
	}
}

func TestHTTPConnectDialer(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("监听代理: %v", err)
	}
	defer listener.Close()

	errCh := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			errCh <- err
			return
		}
		defer conn.Close()
		br := bufio.NewReader(conn)
		line, err := br.ReadString('\n')
		if err != nil {
			errCh <- err
			return
		}
		if !strings.HasPrefix(line, "CONNECT example.com:443 ") {
			errCh <- fmt.Errorf("CONNECT 请求行错误: %q", line)
			return
		}
		for {
			line, err = br.ReadString('\n')
			if err != nil {
				errCh <- err
				return
			}
			if line == "\r\n" || line == "\n" {
				break
			}
		}
		if _, err = io.WriteString(conn, "HTTP/1.1 200 Connection established\r\n\r\n"); err != nil {
			errCh <- err
			return
		}
		_, _ = io.Copy(conn, br)
		errCh <- nil
	}()

	dial, err := httpConnectDialContext(&url.URL{Scheme: "http", Host: listener.Addr().String()})
	if err != nil {
		t.Fatalf("创建 CONNECT 拨号器: %v", err)
	}
	conn, err := dial(context.Background(), "tcp", "example.com:443")
	if err != nil {
		t.Fatalf("CONNECT: %v", err)
	}
	defer conn.Close()
	if _, err = conn.Write([]byte("ping")); err != nil {
		t.Fatalf("写入隧道: %v", err)
	}
	buf := make([]byte, 4)
	if _, err = io.ReadFull(conn, buf); err != nil {
		t.Fatalf("读取隧道: %v", err)
	}
	if string(buf) != "ping" {
		t.Fatalf("隧道回声 = %q", buf)
	}
	_ = conn.Close()
	if err = <-errCh; err != nil {
		t.Fatalf("代理服务端: %v", err)
	}
}

func TestHTTPProxyUsedByTokenRequest(t *testing.T) {
	got := make(chan string, 1)
	proxyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got <- r.Host
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"access_token":"proxy-token","expires_in":7200}`)
	}))
	defer proxyServer.Close()

	d := New(&Config{
		AppID:        "app",
		ClientSecret: "secret",
		TokenURL:     "http://bots.invalid/token",
		APIBase:      "http://api.invalid",
		Proxy:        proxyServer.URL,
	})
	token, err := d.accessToken()
	if err != nil {
		t.Fatalf("经代理获取 token: %v", err)
	}
	if token != "proxy-token" {
		t.Fatalf("token = %q", token)
	}
	select {
	case host := <-got:
		if host != "bots.invalid" {
			t.Fatalf("代理收到的目标 = %q", host)
		}
	default:
		t.Fatal("请求没有经过代理")
	}
}

func TestConfigCheckProxy(t *testing.T) {
	if err := (&Config{AppID: "app", ClientSecret: "secret", Proxy: "ftp://127.0.0.1:21"}).Check(); err == nil {
		t.Fatal("非法 official.proxy 应校验失败")
	}
	if err := (&Config{AppID: "app", ClientSecret: "secret", Proxy: "socks5://127.0.0.1:1080"}).Check(); err != nil {
		t.Fatalf("合法 official.proxy 校验失败: %v", err)
	}
}
