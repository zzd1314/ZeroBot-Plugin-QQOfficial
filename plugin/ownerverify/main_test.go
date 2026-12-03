package ownerverify

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestRandomCode(t *testing.T) {
	re := regexp.MustCompile(`^\d{6}$`)
	seen := make(map[string]bool)
	for i := 0; i < 200; i++ {
		code, err := randomCode()
		if err != nil {
			t.Fatalf("randomCode: %v", err)
		}
		if !re.MatchString(code) {
			t.Fatalf("验证码格式错误: %q", code)
		}
		seen[code] = true
	}
	if len(seen) < 50 {
		t.Fatalf("200 次只生成了 %d 个不同验证码，随机性异常", len(seen))
	}
}

func TestAppendSuperUserFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "superusers.txt")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	// 已有内容且末尾没有换行，追加时不能和旧内容粘连。
	if err := os.WriteFile(path, []byte("# 注释\n2062271425"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := appendSuperUserFile(path, 123456); err != nil {
		t.Fatalf("追加: %v", err)
	}
	if err := appendSuperUserFile(path, 123456); err != nil {
		t.Fatalf("重复追加: %v", err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content := string(b)
	if strings.Count(content, "123456") != 1 {
		t.Fatalf("重复追加应去重，内容:\n%s", content)
	}
	if !superUserInFile(content, 2062271425) || !superUserInFile(content, 123456) {
		t.Fatalf("文件内容缺少超级用户:\n%s", content)
	}
	if !strings.Contains(content, "# 注释") {
		t.Fatalf("原有注释被破坏:\n%s", content)
	}
}

func TestAppendSuperUserFileCreate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "superusers.txt")
	if err := appendSuperUserFile(path, 42); err != nil {
		t.Fatalf("新建文件: %v", err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "42\n" {
		t.Fatalf("文件内容 = %q", b)
	}
}

func TestSuperUserInFile(t *testing.T) {
	content := "# 123456 是注释里的数字\n\n2062271425\n  42  \n"
	if superUserInFile(content, 123456) {
		t.Fatal("注释行不应被当作超级用户")
	}
	for _, id := range []int64{2062271425, 42} {
		if !superUserInFile(content, id) {
			t.Fatalf("应识别超级用户 %d", id)
		}
	}
	if superUserInFile(content, 999) {
		t.Fatal("不存在的 ID 不应命中")
	}
}

func TestSafeNickname(t *testing.T) {
	cases := map[string]string{
		"":                      "未知",
		"   ":                   "未知",
		"正常昵称":                  "正常昵称",
		"换行\n注入\r测试":            "换行 注入 测试",
		strings.Repeat("长", 40): "长长长长长长长长长长长长长长长长长长长长长长长长长长长长长长…",
	}
	for in, want := range cases {
		if got := safeNickname(in); got != want {
			t.Fatalf("safeNickname(%q) = %q, 期望 %q", in, got, want)
		}
	}
}

func TestCleanupLocked(t *testing.T) {
	now := time.Now()
	old := now.Add(-codeTTL - time.Second)
	mu.Lock()
	pending[1] = &claim{createdAt: old}
	pending[2] = &claim{createdAt: now}
	lastRequest[1] = old
	lastRequest[2] = now
	cleanupLocked(now)
	_, hasOldClaim := pending[1]
	_, hasNewClaim := pending[2]
	_, hasOldRequest := lastRequest[1]
	_, hasNewRequest := lastRequest[2]
	mu.Unlock()

	if hasOldClaim || hasOldRequest {
		t.Fatal("过期申请/冷却记录应被清理")
	}
	if !hasNewClaim || !hasNewRequest {
		t.Fatal("未过期记录不应被清理")
	}
	// 清理测试写入的全局状态，避免影响其他测试。
	mu.Lock()
	delete(pending, 1)
	delete(pending, 2)
	delete(lastRequest, 1)
	delete(lastRequest, 2)
	mu.Unlock()
}
