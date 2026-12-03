package lexicon

import (
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	zero "github.com/wdvxdr1123/ZeroBot"
)

var (
	lexMu   sync.Mutex
	byBot   = map[int64][]*Lexicon{}
	generic []*Lexicon
	botMu   sync.Mutex
	bots    = map[int64]*BotState{}
)

func lexiconsFor(uin int64) []*Lexicon {
	lexMu.Lock()
	defer lexMu.Unlock()
	out := append([]*Lexicon{}, generic...)
	specific := byBot[uin]
	if len(specific) == 0 && !cfg.LoadAll {
		// 没有与账号同名的目录时，合并全部账号目录，保证开箱可用
		for id, list := range byBot {
			if id == uin {
				continue
			}
			specific = append(specific, list...)
		}
	}
	out = append(out, specific...)
	return out
}

// currentLexicons 返回当前词库快照，避免自动重载替换时与读取并发
func (b *BotState) currentLexicons() []*Lexicon {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Lexicons
}

func ensureBot(uin int64) *BotState {
	botMu.Lock()
	b, ok := bots[uin]
	if ok && b.loaded {
		botMu.Unlock()
		return b
	}
	if !ok {
		b = &BotState{
			Uin:     uin,
			Globals: map[string]string{},
			Owners:  map[int64]bool{},
			cache:   map[string]cacheItem{},
		}
		bots[uin] = b
	}
	botMu.Unlock()

	b.mu.Lock()
	defer b.mu.Unlock()
	if b.loaded {
		return b
	}
	b.Lexicons = lexiconsFor(uin)
	b.loadOwnersLocked()
	for _, o := range cfg.Owners {
		b.Owners[o] = true
	}
	for _, o := range zero.BotConfig.SuperUsers {
		b.Owners[o] = true
	}
	b.loaded = true
	if len(b.Lexicons) == 0 {
		log.Printf("[lexicon] 账号 %d 没有加载到任何词库", uin)
	}
	return b
}

func getBotState(uin int64) *BotState {
	botMu.Lock()
	defer botMu.Unlock()
	return bots[uin]
}

func (b *BotState) addOwner(qq int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.Owners[qq] = true
	_ = b.saveOwnersLocked()
}

func (b *BotState) removeOwner(qq int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.Owners, qq)
	_ = b.saveOwnersLocked()
}

func (b *BotState) isOwner(qq int64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.Owners[qq] || qq == b.Uin {
		return true
	}
	return false
}

func (b *BotState) ownerFile() string {
	return filepath.Join(cfg.databaseRoot(), "lexicon_owners.txt")
}

func (b *BotState) loadOwnersLocked() {
	data, err := os.ReadFile(b.ownerFile())
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if v, err := strconv.ParseInt(line, 10, 64); err == nil {
			b.Owners[v] = true
		}
	}
}

func (b *BotState) saveOwnersLocked() error {
	if err := os.MkdirAll(filepath.Dir(b.ownerFile()), 0o755); err != nil {
		return err
	}
	var sb strings.Builder
	for qq := range b.Owners {
		sb.WriteString(strconv.FormatInt(qq, 10))
		sb.WriteByte('\n')
	}
	return os.WriteFile(b.ownerFile(), []byte(sb.String()), 0o644)
}

func (b *BotState) globalSet(key, val string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.Globals[key] = val
}

func (b *BotState) globalGet(key string) (string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	v, ok := b.Globals[key]
	return v, ok
}

func (b *BotState) cached(key string, ttl time.Duration, fn func() string) string {
	b.mu.Lock()
	if c, ok := b.cache[key]; ok && time.Now().Before(c.exp) {
		b.mu.Unlock()
		return c.value
	}
	b.mu.Unlock()
	v := fn()
	b.mu.Lock()
	b.cache[key] = cacheItem{value: v, exp: time.Now().Add(ttl)}
	b.mu.Unlock()
	return v
}
