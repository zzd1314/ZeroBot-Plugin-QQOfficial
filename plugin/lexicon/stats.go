package lexicon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

// botStats 机器人真实消息统计，按账号持久化到 database/<uin>/bot_stats.json
type botStats struct {
	Date      string          `json:"date"` // 今日统计对应的日期，格式 01-02
	TodayRecv int64           `json:"today_recv"`
	TodaySent int64           `json:"today_sent"`
	TotalRecv int64           `json:"total_recv"`
	TotalSent int64           `json:"total_sent"`
	Groups    map[string]bool `json:"groups"` // 收到过消息的群
	Users     map[string]bool `json:"users"`  // 发过消息的用户
}

var (
	statsMu    sync.Mutex
	statsCache = map[int64]*botStats{}
	statsDirty = map[int64]bool{}
)

func botStatsPath(uin int64) string {
	return filepath.Join(cfg.databaseRoot(), strconv.FormatInt(uin, 10), "bot_stats.json")
}

// loadBotStatsLocked 读取账号统计，调用方需持有 statsMu
func loadBotStatsLocked(uin int64) *botStats {
	if s, ok := statsCache[uin]; ok {
		s.rollDate()
		return s
	}
	s := &botStats{}
	if b, err := os.ReadFile(botStatsPath(uin)); err == nil {
		_ = json.Unmarshal(b, s)
	}
	if s.Groups == nil {
		s.Groups = map[string]bool{}
	}
	if s.Users == nil {
		s.Users = map[string]bool{}
	}
	s.rollDate()
	statsCache[uin] = s
	return s
}

// rollDate 跨天时清零今日计数
func (s *botStats) rollDate() {
	today := time.Now().Format("01-02")
	if s.Date != today {
		s.Date = today
		s.TodayRecv = 0
		s.TodaySent = 0
	}
}

// recordRecv 统计一条收到的消息
func recordRecv(uin, groupID, userID int64) {
	if uin == 0 {
		return
	}
	statsMu.Lock()
	defer statsMu.Unlock()
	s := loadBotStatsLocked(uin)
	s.TodayRecv++
	s.TotalRecv++
	if groupID != 0 {
		s.Groups[strconv.FormatInt(groupID, 10)] = true
	}
	if userID != 0 {
		s.Users[strconv.FormatInt(userID, 10)] = true
	}
	statsDirty[uin] = true
}

// recordSent 统计机器人发出的消息条数
func recordSent(uin int64, n int) {
	if uin == 0 || n <= 0 {
		return
	}
	statsMu.Lock()
	defer statsMu.Unlock()
	s := loadBotStatsLocked(uin)
	s.TodaySent += int64(n)
	s.TotalSent += int64(n)
	statsDirty[uin] = true
}

// statusStats 状态卡需要的统计快照
type statusStats struct {
	users     int64
	groups    int64
	todayRecv int64
	totalRecv int64
	todaySent int64
	totalSent int64
}

func getStatusStats(uin int64) statusStats {
	statsMu.Lock()
	defer statsMu.Unlock()
	s := loadBotStatsLocked(uin)
	return statusStats{
		users:     int64(len(s.Users)),
		groups:    int64(len(s.Groups)),
		todayRecv: s.TodayRecv,
		totalRecv: s.TotalRecv,
		todaySent: s.TodaySent,
		totalSent: s.TotalSent,
	}
}

// flushBotStats 把有变动的统计写入磁盘
func flushBotStats() {
	statsMu.Lock()
	defer statsMu.Unlock()
	for uin := range statsDirty {
		s := statsCache[uin]
		if s == nil {
			continue
		}
		b, err := json.Marshal(s)
		if err != nil {
			continue
		}
		path := botStatsPath(uin)
		if err = os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			continue
		}
		tmp := path + ".tmp"
		if err = os.WriteFile(tmp, b, 0o644); err != nil {
			continue
		}
		if err = os.Rename(tmp, path); err != nil {
			continue
		}
		delete(statsDirty, uin)
	}
}
