package official

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	xproxy "golang.org/x/net/proxy"
)

// proxyPlan 统一 HTTP 请求与 WebSocket 的出口代理配置。
//   - http/https：普通 API 请求使用 http.Transport 的 Proxy；
//     WebSocket 由本包手工发送 CONNECT（gorilla 自带 Proxy 仅支持 socks5）。
//   - socks5/socks5h：HTTP 与 WebSocket 都使用自定义 DialContext。
//   - 空字符串：HTTP 使用 HTTP_PROXY/HTTPS_PROXY；WebSocket 在连接时按网关地址解析。
type proxyPlan struct {
	httpProxy      func(*http.Request) (*url.URL, error)
	wsDial         func(context.Context, string, string) (net.Conn, error)
	useDialForHTTP bool // socks5：http.Transport 也使用 wsDial
}

func newProxyPlan(raw string) (*proxyPlan, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return &proxyPlan{httpProxy: http.ProxyFromEnvironment}, nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("解析代理地址失败: %w", err)
	}
	if u.Host == "" {
		return nil, fmt.Errorf("代理地址缺少主机: %q", raw)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		dial, err := httpConnectDialContext(u)
		if err != nil {
			return nil, err
		}
		return &proxyPlan{httpProxy: http.ProxyURL(u), wsDial: dial}, nil
	case "socks5", "socks5h":
		dial, err := socksDialContext(u)
		if err != nil {
			return nil, err
		}
		return &proxyPlan{wsDial: dial, useDialForHTTP: true}, nil
	default:
		return nil, fmt.Errorf("不支持的代理协议 %q（可选 http/https/socks5）", u.Scheme)
	}
}

// wsDialFor 返回连接网关时使用的拨号器。
// 显式配置代理时直接使用；留空时按网关地址读取 HTTP_PROXY/HTTPS_PROXY/NO_PROXY。
func (d *Driver) wsDialFor(gateway string) (func(context.Context, string, string) (net.Conn, error), error) {
	if d.proxy.wsDial != nil {
		return d.proxy.wsDial, nil
	}
	if d.proxy.httpProxy == nil {
		return nil, nil
	}
	req, err := http.NewRequest(http.MethodGet, gateway, nil)
	if err != nil {
		return nil, fmt.Errorf("解析网关地址失败: %w", err)
	}
	proxyURL, err := d.proxy.httpProxy(req)
	if err != nil {
		return nil, err
	}
	if proxyURL == nil {
		return nil, nil
	}
	return dialContextForProxy(proxyURL)
}

// dialContextForProxy 把环境变量解析出的代理 URL 转成 WebSocket 拨号器。
func dialContextForProxy(u *url.URL) (func(context.Context, string, string) (net.Conn, error), error) {
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return httpConnectDialContext(u)
	case "socks5", "socks5h":
		return socksDialContext(u)
	default:
		return nil, fmt.Errorf("不支持的代理协议 %q（可选 http/https/socks5）", u.Scheme)
	}
}

func socksDialContext(u *url.URL) (func(context.Context, string, string) (net.Conn, error), error) {
	dialer, err := xproxy.FromURL(u, xproxy.Direct)
	if err != nil {
		return nil, err
	}
	if cd, ok := dialer.(xproxy.ContextDialer); ok {
		return cd.DialContext, nil
	}
	return func(_ context.Context, network, address string) (net.Conn, error) {
		return dialer.Dial(network, address)
	}, nil
}

// httpConnectDialContext 通过 HTTP CONNECT 建立到目标的隧道。
// 该拨号器用于 WebSocket（gorilla 的 Proxy 字段不支持 http/https 代理）。
func httpConnectDialContext(proxyURL *url.URL) (func(context.Context, string, string) (net.Conn, error), error) {
	scheme := strings.ToLower(proxyURL.Scheme)
	port := proxyURL.Port()
	if port == "" {
		if scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	proxyAddr := net.JoinHostPort(proxyURL.Hostname(), port)
	auth := ""
	if proxyURL.User != nil {
		password, _ := proxyURL.User.Password()
		auth = "Basic " + base64.StdEncoding.EncodeToString(
			[]byte(proxyURL.User.Username()+":"+password))
	}
	return func(ctx context.Context, network, target string) (net.Conn, error) {
		if network != "tcp" && network != "tcp4" && network != "tcp6" {
			return nil, fmt.Errorf("HTTP 代理仅支持 TCP, 收到 %q", network)
		}
		dialer := &net.Dialer{Timeout: 15 * time.Second}
		conn, err := dialer.DialContext(ctx, "tcp", proxyAddr)
		if err != nil {
			return nil, fmt.Errorf("连接代理 %s 失败: %w", proxyAddr, err)
		}
		if scheme == "https" {
			tlsConn := tls.Client(conn, &tls.Config{ServerName: proxyURL.Hostname()})
			if err = tlsConn.HandshakeContext(ctx); err != nil {
				_ = conn.Close()
				return nil, fmt.Errorf("代理 %s TLS 握手失败: %w", proxyAddr, err)
			}
			conn = tlsConn
		}
		var req strings.Builder
		fmt.Fprintf(&req, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n", target, target)
		if auth != "" {
			fmt.Fprintf(&req, "Proxy-Authorization: %s\r\n", auth)
		}
		req.WriteString("\r\n")
		if _, err = io.WriteString(conn, req.String()); err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("向代理发送 CONNECT 失败: %w", err)
		}
		br := bufio.NewReader(conn)
		status, err := br.ReadString('\n')
		if err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("读取代理响应失败: %w", err)
		}
		fields := strings.SplitN(strings.TrimSpace(status), " ", 3)
		if len(fields) < 2 || fields[1] != "200" {
			_ = conn.Close()
			return nil, fmt.Errorf("代理 CONNECT %s 失败: %s", target, strings.TrimSpace(status))
		}
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				_ = conn.Close()
				return nil, fmt.Errorf("读取代理响应头失败: %w", err)
			}
			if line == "\r\n" || line == "\n" {
				break
			}
		}
		if br.Buffered() > 0 {
			return &bufferedConn{Conn: conn, r: br}, nil
		}
		return conn, nil
	}, nil
}

// bufferedConn 保留 bufio.Reader 中可能已缓冲的隧道数据。
type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) { return c.r.Read(p) }
