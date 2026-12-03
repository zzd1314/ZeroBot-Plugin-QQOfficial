// Command ipwatch 监测本机公网出口 IPv4，变化时提醒更新 QQ 开放平台 IP 白名单。
//
// 平台没有公开的「修改 IP 白名单」API，本工具只负责发现变化并提醒，不自动填写白名单。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode"

	xproxy "golang.org/x/net/proxy"
)

const version = "1.0.0"

// defaultEndpoints 都是只返回 IPv4 的纯文本接口，按顺序回退。
var defaultEndpoints = []string{
	"https://4.ipw.cn",
	"https://api.ipify.org",
	"https://ipv4.icanhazip.com",
	"https://ifconfig.me/ip",
}

func main() {
	var (
		intervalFlag  = flag.Duration("interval", 5*time.Minute, "检测间隔，例如 30s、5m")
		onceFlag      = flag.Bool("once", false, "只检测一次后退出")
		timeoutFlag   = flag.Duration("timeout", 10*time.Second, "单次检测超时")
		endpointFlag  = flag.String("endpoint", "", "自定义检测地址，多个用英文逗号分隔；留空使用内置端点")
		proxyFlag     = flag.String("proxy", "", "出口代理，支持 http://、https://、socks5://、socks5h://；留空读取环境变量")
		stateFlag     = flag.String("state", "ipwatch_state.json", "记录上次 IP 的状态文件")
		verboseFlag   = flag.Bool("verbose", false, "输出端点失败原因与 IP 来源")
		clipboardFlag = flag.Bool("clipboard", runtime.GOOS == "windows", "IP 变化时把新 IP 复制到剪贴板")
		beepFlag      = flag.Bool("beep", true, "IP 变化时蜂鸣提醒")
		versionFlag   = flag.Bool("version", false, "显示版本")
	)
	flag.Usage = usage
	flag.Parse()

	if *versionFlag {
		fmt.Println("ipwatch", version)
		return
	}
	if *timeoutFlag <= 0 {
		fatal("timeout 必须大于 0")
	}
	if !*onceFlag && *intervalFlag <= 0 {
		fatal("interval 必须大于 0")
	}
	endpoints, err := resolveEndpoints(*endpointFlag)
	if err != nil {
		fatal(err.Error())
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	opts := options{
		endpoints: endpoints,
		timeout:   *timeoutFlag,
		proxy:     *proxyFlag,
		statePath: *stateFlag,
		interval:  *intervalFlag,
		once:      *onceFlag,
		verbose:   *verboseFlag,
		clipboard: *clipboardFlag,
		beep:      *beepFlag,
	}
	if err := run(ctx, opts); err != nil {
		fatal(err.Error())
	}
}

func fatal(msg string) {
	fmt.Fprintln(os.Stderr, "[ipwatch] 错误:", msg)
	os.Exit(1)
}

func usage() {
	out := flag.CommandLine.Output()
	fmt.Fprintf(out, `ipwatch %s - 公网出口 IPv4 监测，变化时提醒更新 QQ 开放平台 IP 白名单

用法:
  ipwatch [选项]

示例:
  ipwatch                                 每 5 分钟检测一次
  ipwatch -once -verbose                  只检测一次，显示端点和来源
  ipwatch -interval 30s -proxy socks5://127.0.0.1:1080

选项:
`, version)
	flag.PrintDefaults()
}

type options struct {
	endpoints []string
	timeout   time.Duration
	proxy     string
	statePath string
	interval  time.Duration
	once      bool
	verbose   bool
	clipboard bool
	beep      bool
}

func run(ctx context.Context, o options) error {
	client, err := newHTTPClient(o.proxy, o.timeout)
	if err != nil {
		return err
	}
	det := &detector{client: client, endpoints: o.endpoints, verbose: o.verbose}

	for {
		err := checkOnce(ctx, det, o)
		if err != nil {
			if o.once {
				return err
			}
			if ctx.Err() != nil {
				return nil
			}
			logf("检测失败: %v", err)
		}
		if o.once {
			return nil
		}

		timer := time.NewTimer(o.interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			logf("已停止")
			return nil
		case <-timer.C:
		}
	}
}

func checkOnce(ctx context.Context, det *detector, o options) error {
	ip, source, err := det.detect(ctx)
	if err != nil {
		return err
	}

	st, err := loadState(o.statePath)
	if err != nil {
		logf("读取状态文件 %s 失败(%v)，将重新记录", o.statePath, err)
		st = state{}
	}

	now := time.Now()
	switch {
	case st.IP == "":
		if err := saveState(o.statePath, state{IP: ip, ChangedAt: now}); err != nil {
			return fmt.Errorf("写入状态文件 %s: %w", o.statePath, err)
		}
		logf("当前公网 IPv4: %s（来源 %s）", ip, source)
		logf("首次记录已保存到 %s；IP 变化时会提醒更新 QQ 开放平台白名单", o.statePath)
	case st.IP != ip:
		oldIP := st.IP
		if err := saveState(o.statePath, state{IP: ip, ChangedAt: now}); err != nil {
			return fmt.Errorf("写入状态文件 %s: %w", o.statePath, err)
		}
		reportChange(oldIP, ip, source, now, o)
	default:
		if o.verbose {
			logf("公网 IPv4 未变化: %s（来源 %s）", ip, source)
		} else {
			logf("公网 IPv4 未变化: %s", ip)
		}
	}
	return nil
}

func reportChange(oldIP, newIP, source string, at time.Time, o options) {
	logf("公网出口 IP 已变化: %s -> %s（来源 %s）", oldIP, newIP, source)
	fmt.Println("============================================================")
	fmt.Println("公网出口 IP 已变化，QQ 官方机器人会返回 401 白名单错误！")
	fmt.Printf("  旧 IP: %s\n", oldIP)
	fmt.Printf("  新 IP: %s\n", newIP)
	fmt.Printf("  时间 : %s\n", at.Format("2006-01-02 15:04:05"))
	fmt.Println()
	fmt.Println("请更新 QQ 开放平台 IP 白名单：")
	fmt.Println("  https://q.qq.com/  ->  机器人  ->  开发设置  ->  IP 白名单")
	fmt.Println("  把新 IP 加入白名单，旧 IP 可以删除。")
	fmt.Println("  若使用固定出口代理，请确认 official.proxy 指向的 VPS IP 未变化。")
	fmt.Println("============================================================")

	if o.clipboard {
		if err := copyToClipboard(newIP); err != nil {
			logf("复制到剪贴板失败: %v", err)
		} else {
			logf("已把新 IP 复制到剪贴板: %s", newIP)
		}
	}
	if o.beep {
		beep()
	}
}

func logf(format string, args ...any) {
	fmt.Printf("[ipwatch] %s %s\n", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, args...))
}

func resolveEndpoints(raw string) ([]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return append([]string(nil), defaultEndpoints...), nil
	}

	var endpoints []string
	seen := make(map[string]bool)
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		u, err := url.Parse(part)
		if err != nil {
			return nil, fmt.Errorf("解析检测地址 %q 失败: %w", part, err)
		}
		if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, fmt.Errorf("检测地址 %q 必须是 http:// 或 https:// 地址", part)
		}
		if !seen[part] {
			seen[part] = true
			endpoints = append(endpoints, part)
		}
	}
	if len(endpoints) == 0 {
		return nil, errors.New("没有可用的检测地址")
	}
	return endpoints, nil
}

type detector struct {
	client    *http.Client
	endpoints []string
	verbose   bool
}

// detect 依次尝试端点，返回第一个可用的公网 IPv4 及其来源地址。
func (d *detector) detect(ctx context.Context) (ip, source string, err error) {
	var errs []error
	for _, endpoint := range d.endpoints {
		ip, err = d.fetch(ctx, endpoint)
		if err == nil {
			return ip, endpoint, nil
		}
		if d.verbose {
			logf("端点 %s 失败: %v", endpoint, err)
		}
		errs = append(errs, fmt.Errorf("%s: %w", endpoint, err))
	}
	return "", "", fmt.Errorf("所有 IP 检测端点均失败: %w", errors.Join(errs...))
}

func (d *detector) fetch(ctx context.Context, endpoint string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "ZeroBot-Plugin-ipwatch/"+version)
	req.Header.Set("Accept", "text/plain")

	rsp, err := d.client.Do(req)
	if err != nil {
		return "", err
	}
	defer rsp.Body.Close()

	if rsp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %s", rsp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(rsp.Body, 4096))
	if err != nil {
		return "", err
	}
	return parseIPResponse(body)
}

// parseIPResponse 兼容纯文本与常见 JSON 返回格式。
func parseIPResponse(body []byte) (string, error) {
	text := strings.TrimSpace(strings.TrimPrefix(string(body), "\ufeff"))
	if text == "" {
		return "", errors.New("响应为空")
	}

	if strings.HasPrefix(text, "{") {
		var obj map[string]any
		if err := json.Unmarshal([]byte(text), &obj); err != nil {
			return "", fmt.Errorf("解析 JSON 响应: %w", err)
		}
		var lastErr error
		for _, key := range []string{"ip", "query", "origin", "IPv4", "YourFuckingIPAddress"} {
			value, ok := obj[key].(string)
			if !ok || strings.TrimSpace(value) == "" {
				continue
			}
			ip, err := normalizePublicIPv4(value)
			if err == nil {
				return ip, nil
			}
			lastErr = err
		}
		if lastErr != nil {
			return "", fmt.Errorf("JSON 响应中没有可用的公网 IPv4: %w", lastErr)
		}
		return "", errors.New("JSON 响应中没有 IP 字段")
	}

	line := text
	if i := strings.IndexAny(line, "\r\n"); i >= 0 {
		line = line[:i]
	}
	return normalizePublicIPv4(line)
}

// nonPublicIPv4Prefixes 覆盖私有、回环、CGNAT、链路本地、文档与保留地址。
var nonPublicIPv4Prefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("224.0.0.0/4"),
	netip.MustParsePrefix("240.0.0.0/4"),
}

func isPublicIPv4(addr netip.Addr) bool {
	if !addr.Is4() {
		return false
	}
	for _, prefix := range nonPublicIPv4Prefixes {
		if prefix.Contains(addr) {
			return false
		}
	}
	return true
}

func normalizePublicIPv4(raw string) (string, error) {
	s := strings.TrimSpace(strings.Trim(raw, `"'`))
	// 有些端点返回 "1.2.3.4, 5.6.7.8" 或带额外说明，只取第一个字段。
	if fields := strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == ';' || unicode.IsSpace(r)
	}); len(fields) > 0 {
		s = fields[0]
	}

	addr, err := netip.ParseAddr(s)
	if err != nil {
		return "", fmt.Errorf("%q 不是合法 IP", s)
	}
	addr = addr.Unmap()
	if !addr.Is4() {
		return "", fmt.Errorf("%q 不是 IPv4", s)
	}
	if !isPublicIPv4(addr) {
		return "", fmt.Errorf("%q 不是公网 IPv4", s)
	}
	return addr.String(), nil
}

type state struct {
	IP        string    `json:"ip"`
	ChangedAt time.Time `json:"changed_at"`
}

func loadState(path string) (state, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return state{}, nil
	}
	if err != nil {
		return state{}, err
	}
	var st state
	if err := json.Unmarshal(b, &st); err != nil {
		return state{}, fmt.Errorf("解析 %s: %w", path, err)
	}
	st.IP = strings.TrimSpace(st.IP)
	return st, nil
}

func saveState(path string, st state) error {
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')

	dir := filepath.Dir(path)
	if dir == "" {
		dir = "."
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".ipwatch-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

func newHTTPClient(proxyRaw string, timeout time.Duration) (*http.Client, error) {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	proxyRaw = strings.TrimSpace(proxyRaw)

	if proxyRaw == "" {
		tr.Proxy = http.ProxyFromEnvironment
	} else {
		u, err := url.Parse(proxyRaw)
		if err != nil {
			return nil, fmt.Errorf("解析代理地址 %q: %w", proxyRaw, err)
		}
		if u.Host == "" {
			return nil, fmt.Errorf("代理地址缺少主机: %q", proxyRaw)
		}
		switch strings.ToLower(u.Scheme) {
		case "http", "https":
			tr.Proxy = http.ProxyURL(u)
		case "socks5", "socks5h":
			dial, err := newSocksDialer(u)
			if err != nil {
				return nil, fmt.Errorf("创建 SOCKS5 拨号器: %w", err)
			}
			tr.Proxy = nil
			tr.DialContext = dial
		default:
			return nil, fmt.Errorf("不支持的代理协议 %q（可选 http/https/socks5/socks5h）", u.Scheme)
		}
	}
	return &http.Client{Transport: tr, Timeout: timeout}, nil
}

func newSocksDialer(u *url.URL) (func(ctx context.Context, network, addr string) (net.Conn, error), error) {
	copied := *u
	// x/net/proxy 只识别 socks5；socks5h 的「由代理解析域名」行为本来就是这个实现。
	copied.Scheme = "socks5"
	dialer, err := xproxy.FromURL(&copied, xproxy.Direct)
	if err != nil {
		return nil, err
	}
	if cd, ok := dialer.(xproxy.ContextDialer); ok {
		return cd.DialContext, nil
	}
	return func(_ context.Context, network, addr string) (net.Conn, error) {
		return dialer.Dial(network, addr)
	}, nil
}

func copyToClipboard(text string) error {
	var commands [][]string
	switch runtime.GOOS {
	case "windows":
		commands = [][]string{{"clip"}}
	case "darwin":
		commands = [][]string{{"pbcopy"}}
	default:
		commands = [][]string{{"wl-copy"}, {"xclip", "-selection", "clipboard"}}
	}

	var lastErr error
	for _, command := range commands {
		path, err := exec.LookPath(command[0])
		if err != nil {
			lastErr = err
			continue
		}
		cmd := exec.Command(path, command[1:]...)
		cmd.Stdin = strings.NewReader(text)
		if err := cmd.Run(); err != nil {
			lastErr = err
			continue
		}
		return nil
	}
	if lastErr == nil {
		lastErr = errors.New("没有可用的剪贴板命令")
	}
	return lastErr
}
