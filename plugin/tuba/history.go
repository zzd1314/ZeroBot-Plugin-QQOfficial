package tuba

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

type histData struct {
	Points map[string]map[string]int `json:"points"`
}

type histPoint struct {
	Date  string
	Price int
}

var (
	histOnce  sync.Once
	histMu    sync.Mutex
	histFile  string
	histCache = &histData{Points: map[string]map[string]int{}}
)

func initHistory() {
	histOnce.Do(func() {
		histFile = filepath.Join(dataDir, "history.json")
		b, err := os.ReadFile(histFile)
		if err == nil {
			if json.Unmarshal(b, histCache) == nil && histCache.Points == nil {
				histCache.Points = map[string]map[string]int{}
			}
		}
	})
}

func saveHistory() {
	histMu.Lock()
	b, err := json.Marshal(histCache)
	histMu.Unlock()
	if err != nil {
		return
	}
	if err = atomicWrite(histFile, b); err != nil {
		return
	}
}

func recordSnapshotQuiet(id string, price int) {
	if id == "" || price <= 0 {
		return
	}
	histMu.Lock()
	m := histCache.Points[id]
	if m == nil {
		m = map[string]int{}
		histCache.Points[id] = m
	}
	m[time.Now().Format("2006-01-02")] = price
	histMu.Unlock()
}

func recordSnapshot(id string, price int) {
	recordSnapshotQuiet(id, price)
	saveHistory()
}

func mergeZOLHistory(id string, prices map[string]int) {
	if len(prices) == 0 {
		return
	}
	histMu.Lock()
	m := histCache.Points[id]
	if m == nil {
		m = map[string]int{}
		histCache.Points[id] = m
	}
	for d, p := range prices {
		if p > 0 {
			m[d] = p
		}
	}
	histMu.Unlock()
	saveHistory()
}

func historyPoints(id string) []histPoint {
	histMu.Lock()
	defer histMu.Unlock()
	m := histCache.Points[id]
	pts := make([]histPoint, 0, len(m))
	for d, p := range m {
		pts = append(pts, histPoint{Date: d, Price: p})
	}
	sort.Slice(pts, func(i, j int) bool { return pts[i].Date < pts[j].Date })
	return pts
}

// pruneHistory 清理 120 天前的记录
func pruneHistory() {
	limit := time.Now().AddDate(0, 0, -120).Format("2006-01-02")
	histMu.Lock()
	for id, m := range histCache.Points {
		for d := range m {
			if d < limit {
				delete(m, d)
			}
		}
		if len(m) == 0 {
			delete(histCache.Points, id)
		}
	}
	histMu.Unlock()
}

// pctChange 计算相对 days 天前价格的变化百分比
func pctChange(points []histPoint, days int, now time.Time) (pct float64, base int, ok bool) {
	if len(points) == 0 {
		return 0, 0, false
	}
	cur := points[len(points)-1].Price
	target := now.AddDate(0, 0, -days).Format("2006-01-02")
	var found *histPoint
	for i := range points {
		if points[i].Date <= target {
			found = &points[i]
			continue
		}
		break
	}
	if found == nil {
		return 0, 0, false
	}
	// 基准点距离目标日期过远则不采用
	fd, err := time.Parse("2006-01-02", found.Date)
	if err != nil {
		return 0, 0, false
	}
	td, err := time.Parse("2006-01-02", target)
	if err != nil || fd.Sub(td) > 4*24*time.Hour || td.Sub(fd) > 4*24*time.Hour {
		return 0, 0, false
	}
	if found.Price <= 0 || cur <= 0 {
		return 0, 0, false
	}
	return float64(cur-found.Price) / float64(found.Price) * 100, found.Price, true
}

func latestSnapshot(id string) (price int, date string, ok bool) {
	pts := historyPoints(id)
	if len(pts) == 0 {
		return 0, "", false
	}
	last := pts[len(pts)-1]
	return last.Price, last.Date, true
}
