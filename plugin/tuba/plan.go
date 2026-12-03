package tuba

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

type planEntry struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Cat    string `json:"cat"`
	Vendor string `json:"vendor,omitempty"`
	Price  int    `json:"price"`
	Qty    int    `json:"qty"`
}

type planData struct {
	Entries []planEntry `json:"entries"`
	Updated int64       `json:"updated"`
}

var (
	planOnce  sync.Once
	planMu    sync.Mutex
	plansFile string
	plans     = map[string]*planData{}
)

func initPlans() {
	planOnce.Do(func() {
		plansFile = filepath.Join(dataDir, "plans.json")
		b, err := os.ReadFile(plansFile)
		if err == nil {
			if json.Unmarshal(b, &plans) == nil && plans == nil {
				plans = map[string]*planData{}
			}
		}
	})
}

func savePlansLocked() {
	b, err := json.Marshal(plans)
	if err != nil {
		return
	}
	if err = atomicWrite(plansFile, b); err != nil {
		return
	}
}

func planKey(qq int64) string { return strconv.FormatInt(qq, 10) }

func getPlan(qq int64) []planEntry {
	planMu.Lock()
	defer planMu.Unlock()
	p := plans[planKey(qq)]
	if p == nil {
		return nil
	}
	out := make([]planEntry, len(p.Entries))
	copy(out, p.Entries)
	return out
}

// addPlan 加入清单，返回该配件当前数量和清单总件数
func addPlan(qq int64, it Item, qty int) (int, int) {
	if qty <= 0 {
		qty = 1
	}
	if qty > 99 {
		qty = 99
	}
	price := priceByID(it.ID, it.Price)
	planMu.Lock()
	defer planMu.Unlock()
	key := planKey(qq)
	p := plans[key]
	if p == nil {
		p = &planData{}
		plans[key] = p
	}
	for i := range p.Entries {
		if p.Entries[i].ID == it.ID {
			p.Entries[i].Qty += qty
			if p.Entries[i].Qty > 99 {
				p.Entries[i].Qty = 99
			}
			if price > 0 {
				p.Entries[i].Price = price
			}
			p.Updated = time.Now().Unix()
			savePlansLocked()
			return p.Entries[i].Qty, len(p.Entries)
		}
	}
	p.Entries = append(p.Entries, planEntry{
		ID: it.ID, Name: it.Name, Cat: it.Cat, Vendor: it.Vendor, Price: price, Qty: qty,
	})
	p.Updated = time.Now().Unix()
	savePlansLocked()
	return qty, len(p.Entries)
}

// removePlan 按清单序号（从 1 开始）移除
func removePlan(qq int64, idx int) (planEntry, bool) {
	planMu.Lock()
	defer planMu.Unlock()
	p := plans[planKey(qq)]
	if p == nil || idx < 1 || idx > len(p.Entries) {
		return planEntry{}, false
	}
	e := p.Entries[idx-1]
	p.Entries = append(p.Entries[:idx-1], p.Entries[idx:]...)
	p.Updated = time.Now().Unix()
	savePlansLocked()
	return e, true
}

func clearPlan(qq int64) int {
	planMu.Lock()
	defer planMu.Unlock()
	p := plans[planKey(qq)]
	if p == nil {
		return 0
	}
	n := len(p.Entries)
	p.Entries = nil
	p.Updated = time.Now().Unix()
	savePlansLocked()
	return n
}

func planTotal(entries []planEntry) int {
	total := 0
	for _, e := range entries {
		total += e.Price * e.Qty
	}
	return total
}

func planItemCount(entries []planEntry) int {
	n := 0
	for _, e := range entries {
		n += e.Qty
	}
	return n
}

// priceByID 从配件索引里取最新参考价
func priceByID(id string, fallback int) int {
	initCatalog()
	catMu.RLock()
	defer catMu.RUnlock()
	for _, it := range catCache.Items {
		if it.ID == id && it.Price > 0 {
			return it.Price
		}
	}
	return fallback
}
