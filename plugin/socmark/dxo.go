package socmark

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

type dxoSubscores struct {
	Photo int `json:"photo"`
	Video int `json:"video"`
}

type dxoUsecase struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Score int    `json:"score"`
}

// dxoUsecases 兼容两种结构：数组（v5）与对象（v6）
type dxoUsecases struct {
	List []dxoUsecase
	Map  map[string]int
}

func (u *dxoUsecases) UnmarshalJSON(b []byte) error {
	if len(b) == 0 || string(b) == "null" {
		return nil
	}
	if b[0] == '[' {
		return json.Unmarshal(b, &u.List)
	}
	return json.Unmarshal(b, &u.Map)
}

func (u dxoUsecases) zoom() int {
	if u.Map != nil {
		return u.Map["zoom"]
	}
	for _, item := range u.List {
		id := strings.ToLower(item.ID + " " + item.Name)
		if strings.Contains(id, "zoom") || strings.Contains(item.Name, "变焦") {
			return item.Score
		}
	}
	return 0
}

type dxoMobile struct {
	Score     int          `json:"score"`
	Subscores dxoSubscores `json:"subscores"`
	Usecases  dxoUsecases  `json:"usecases"`
}

type dxoDevice struct {
	ID           int        `json:"id"`
	Name         string     `json:"name"`
	Brand        string     `json:"brand"`
	Model        string     `json:"model"`
	LaunchDate   string     `json:"launch_date"`
	LaunchPrice  float64    `json:"launch_price"`
	Link         string     `json:"link"`
	MobileScore  int        `json:"mobileScore"`
	SelfieScore  int        `json:"selfieScore"`
	AudioScore   int        `json:"audioScore"`
	DisplayScore int        `json:"displayScore"`
	Mobile       *dxoMobile `json:"mobile"`
}

func zoomScore(m *dxoMobile) int {
	if m == nil {
		return 0
	}
	return m.Usecases.zoom()
}

var dxoBox cacheBox[[]dxoDevice]

func dxoList() ([]dxoDevice, error) {
	return dxoBox.get("dxo.json", 12*time.Hour, func() ([]dxoDevice, error) {
		body, err := httpGet("https://www.dxomark.cn/smartphones/")
		if err != nil {
			return nil, err
		}
		raw := extractJSONArray(string(body), "smartphonesAsJson")
		if raw == "" {
			return nil, fmt.Errorf("页面结构变化，未找到榜单数据")
		}
		var all []dxoDevice
		if err := json.Unmarshal([]byte(raw), &all); err != nil {
			return nil, err
		}
		out := make([]dxoDevice, 0, len(all))
		for _, d := range all {
			if d.MobileScore > 0 {
				out = append(out, d)
			}
		}
		sort.SliceStable(out, func(i, j int) bool { return out[i].MobileScore > out[j].MobileScore })
		return out, nil
	})
}

func searchDXO(devices []dxoDevice, kw string) []dxoDevice {
	q := normName(kw)
	if q == "" {
		return nil
	}
	out := make([]dxoDevice, 0, 8)
	for _, d := range devices {
		if strings.Contains(normName(d.Name), q) || strings.Contains(normName(d.Brand+d.Model), q) {
			out = append(out, d)
			if len(out) >= 5 {
				break
			}
		}
	}
	return out
}

// extractJSONArray 从脚本中提取 `marker = [ ... ];` 的 JSON 数组
func extractJSONArray(page, marker string) string {
	i := strings.Index(page, marker)
	if i < 0 {
		return ""
	}
	start := strings.IndexByte(page[i:], '[')
	if start < 0 {
		return ""
	}
	start += i
	depth := 0
	inStr := false
	esc := false
	for j := start; j < len(page); j++ {
		ch := page[j]
		if inStr {
			if esc {
				esc = false
			} else if ch == '\\' {
				esc = true
			} else if ch == '"' {
				inStr = false
			}
			continue
		}
		switch ch {
		case '"':
			inStr = true
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return page[start : j+1]
			}
		}
	}
	return ""
}
