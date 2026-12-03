package selector

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/wdvxdr1123/ZeroBot/driver"

	"github.com/FloatTech/ZeroBot-Plugin/driver/official"
)

func TestConfigJSONSwitch(t *testing.T) {
	cfg, err := Load("../../config.json")
	if err != nil {
		t.Fatalf("加载 config.json: %v", err)
	}
	if cfg.Official == nil {
		t.Fatal("config.json 缺少 official 配置段")
	}

	// qq 模式，同时验证旧值 personal 仍兼容。
	cfg.W = []*driver.WSClient{driver.NewWebSocketClient("ws://127.0.0.1:6700", "")}
	for _, mode := range []string{"qq", "personal"} {
		cfg.Mode = mode
		cfg.Z.Driver = nil
		cfg.Z.SuperUsers = nil
		cfg.Z.NickName = nil
		if err := cfg.Build(); err != nil {
			t.Fatalf("%s 模式构建驱动: %v", mode, err)
		}
		if cfg.Mode != "qq" {
			t.Fatalf("mode %q 应归一化为 qq, got %q", mode, cfg.Mode)
		}
		if len(cfg.Z.Driver) != 1 {
			t.Fatalf("qq 模式驱动数量 = %d", len(cfg.Z.Driver))
		}
		if _, ok := cfg.Z.Driver[0].(*driver.WSClient); !ok {
			t.Fatalf("qq 模式驱动类型错误: %T", cfg.Z.Driver[0])
		}
	}

	// 仅修改配置文件即可切换到 QQ 官方机器人；旧值 official 仍兼容。
	cfg.Official.AppID = "123456"
	cfg.Official.ClientSecret = "secret"
	cfg.Official.AppToken = ""
	cfg.Official.Nickname = []string{"官方亚托莉"}
	cfg.Official.SuperUserOpenIDs = []string{"super-openid"}
	cfg.Official.UserMap = map[string]int64{"user-openid": 10002}
	for _, mode := range []string{"qbot", "official"} {
		cfg.Mode = mode
		cfg.Z.Driver = nil
		cfg.Z.SuperUsers = nil
		cfg.Z.NickName = nil
		if err := cfg.Build(); err != nil {
			t.Fatalf("%s 模式构建驱动: %v", mode, err)
		}
		if cfg.Mode != "qbot" {
			t.Fatalf("mode %q 应归一化为 qbot, got %q", mode, cfg.Mode)
		}
		if len(cfg.Z.Driver) != 1 {
			t.Fatalf("qbot 模式驱动数量 = %d", len(cfg.Z.Driver))
		}
		od, ok := cfg.Z.Driver[0].(*official.Driver)
		if !ok {
			t.Fatalf("qbot 模式驱动类型错误: %T", cfg.Z.Driver[0])
		}
		if od.Conf().AppID != "123456" {
			t.Fatalf("app_id 未传入驱动: %q", od.Conf().AppID)
		}
		if !containsID(cfg.Z.SuperUsers, official.SyntheticID("super-openid")) {
			t.Fatalf("官方超管 openid 未加入 SuperUsers: %v", cfg.Z.SuperUsers)
		}
		if !containsString(cfg.Z.NickName, "官方亚托莉") {
			t.Fatalf("官方昵称未加入 NickName: %v", cfg.Z.NickName)
		}
	}
}

func TestLoadJSONC(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	raw := "\xEF\xBB\xBF{\n" + // UTF-8 BOM
		"// 旧模式写法：\"mode\": \"personal\"\n" +
		`"mode": "qbot",` + "\n" +
		`"ws": [{"Url": "ws://127.0.0.1:6700", "AccessToken": "a//b"}],` + "\n" +
		"/* 官方机器人配置 */\n" +
		`"official": {"app_id": "123", "client_secret": "secret"}` + "\n" +
		"}\n"
	if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
		t.Fatalf("写入测试配置: %v", err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("加载 JSONC 配置: %v", err)
	}
	if cfg.Mode != "qbot" {
		t.Fatalf("mode = %q", cfg.Mode)
	}
	if len(cfg.W) != 1 || cfg.W[0].URL != "ws://127.0.0.1:6700" {
		t.Fatalf("ws 配置被注释处理破坏: %+v", cfg.W)
	}
	if cfg.W[0].AccessToken != "a//b" {
		t.Fatalf("字符串内的 // 被误删: %q", cfg.W[0].AccessToken)
	}
	if cfg.Official == nil || cfg.Official.AppID != "123" {
		t.Fatalf("official 配置解析失败: %+v", cfg.Official)
	}
}

func TestBuildInvalid(t *testing.T) {
	if err := (&Config{Mode: "telegram"}).Build(); err == nil {
		t.Fatal("未知 mode 应报错")
	}
	if err := (&Config{Mode: "qq"}).Build(); err == nil {
		t.Fatal("qq 模式无 ws/wss 应报错")
	}
	if err := (&Config{Mode: "qbot"}).Build(); err == nil {
		t.Fatal("qbot 模式缺少 official 段应报错")
	}
	if err := (&Config{Mode: "qbot", Official: &official.Config{}}).Build(); err == nil {
		t.Fatal("qbot 模式缺少 app_id 应报错")
	}
}

func TestDedupIDs(t *testing.T) {
	got := DedupIDs([]int64{1, 2, 2, 0, 3})
	if len(got) != 3 || got[0] != 1 || got[1] != 2 || got[2] != 3 {
		t.Fatalf("DedupIDs = %v", got)
	}
	got = MergeIDs([]int64{1}, 2, 1)
	if len(got) != 2 || got[0] != 1 || got[1] != 2 {
		t.Fatalf("MergeIDs = %v", got)
	}
}

func containsID(ids []int64, target int64) bool {
	for _, id := range ids {
		if id == target {
			return true
		}
	}
	return false
}

func containsString(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}
