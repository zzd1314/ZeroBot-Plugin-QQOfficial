package socmark

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// socScore 安兔兔芯片榜的一行
type socScore struct {
	Rank  int    `json:"rank"`
	Name  string `json:"name"`
	Cores string `json:"cores,omitempty"`
	CPU   int    `json:"cpu"`
	GPU   int    `json:"gpu"`
	Total int    `json:"total"`
}

// phoneScore 安兔兔手机性能榜的一行
type phoneScore struct {
	Rank  int    `json:"rank"`
	Name  string `json:"name"`
	Spec  string `json:"spec,omitempty"`
	CPU   int    `json:"cpu"`
	GPU   int    `json:"gpu"`
	MEM   int    `json:"mem"`
	UX    int    `json:"ux"`
	Total int    `json:"total"`
}

const (
	antutuSocURL   = "https://www.antutu.com/ranking/soc?level=1&order=0"
	antutuPhoneURL = "https://www.antutu.com/ranking?type=1&level=1&order=0"
	antutuTTL      = 3 * time.Hour
)

var (
	reAntutuPhoneRow = regexp.MustCompile(`(?s)<ul class="list-unstyled newrank-b">(.*?)</ul>`)
	reAntutuSocRow   = regexp.MustCompile(`(?s)<ul class="list-unstyled newrank-c">(.*?)</ul>`)
	reAntutuRank     = regexp.MustCompile(`class="numrank[^"]*">\s*(\d+)`)
	reAntutuModel    = regexp.MustCompile(`class="model-name">(.*?)</span>`)
	reAntutuSpec     = regexp.MustCompile(`class="memory">\((.*?)\)</span>`)
	reAntutuLiNum    = regexp.MustCompile(`<li>\s*(\d+)\s*</li>`)
	reAntutuBlast    = regexp.MustCompile(`class="blast">\s*(\d+)`)
)

var (
	socRankBox   cacheBox[[]socScore]
	phoneRankBox cacheBox[[]phoneScore]
)

func socRank() ([]socScore, error) {
	return socRankBox.get("antutu_soc.json", antutuTTL, func() ([]socScore, error) {
		body, err := httpGet(antutuSocURL)
		if err != nil {
			return nil, err
		}
		return parseSocRank(string(body)), nil
	})
}

func phoneRank() ([]phoneScore, error) {
	return phoneRankBox.get("antutu_phone.json", antutuTTL, func() ([]phoneScore, error) {
		body, err := httpGet(antutuPhoneURL)
		if err != nil {
			return nil, err
		}
		return parsePhoneRank(string(body)), nil
	})
}

func parseSocRank(page string) []socScore {
	rows := reAntutuSocRow.FindAllStringSubmatch(page, -1)
	out := make([]socScore, 0, len(rows))
	for _, m := range rows {
		row := m[1]
		name := ""
		if mm := reAntutuModel.FindStringSubmatch(row); mm != nil {
			name = cleanHTML(mm[1])
		}
		if name == "" {
			continue
		}
		r := socScore{Name: name}
		if mm := reAntutuRank.FindStringSubmatch(row); mm != nil {
			r.Rank, _ = strconv.Atoi(mm[1])
		}
		if mm := reAntutuSpec.FindStringSubmatch(row); mm != nil {
			r.Cores = cleanHTML(mm[1])
		}
		nums := reAntutuLiNum.FindAllStringSubmatch(row, -1)
		if len(nums) >= 2 {
			r.CPU, _ = strconv.Atoi(nums[0][1])
			r.GPU, _ = strconv.Atoi(nums[1][1])
		}
		if mm := reAntutuBlast.FindStringSubmatch(row); mm != nil {
			r.Total, _ = strconv.Atoi(mm[1])
		}
		if r.Rank == 0 {
			r.Rank = len(out) + 1
		}
		out = append(out, r)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Rank < out[j].Rank })
	return out
}

func parsePhoneRank(page string) []phoneScore {
	rows := reAntutuPhoneRow.FindAllStringSubmatch(page, -1)
	out := make([]phoneScore, 0, len(rows))
	for _, m := range rows {
		row := m[1]
		name := ""
		if mm := reAntutuModel.FindStringSubmatch(row); mm != nil {
			name = cleanHTML(mm[1])
		}
		if name == "" {
			continue
		}
		r := phoneScore{Name: name}
		if mm := reAntutuRank.FindStringSubmatch(row); mm != nil {
			r.Rank, _ = strconv.Atoi(mm[1])
		}
		if mm := reAntutuSpec.FindStringSubmatch(row); mm != nil {
			r.Spec = cleanHTML(mm[1])
		}
		nums := reAntutuLiNum.FindAllStringSubmatch(row, -1)
		if len(nums) >= 4 {
			r.CPU, _ = strconv.Atoi(nums[0][1])
			r.GPU, _ = strconv.Atoi(nums[1][1])
			r.MEM, _ = strconv.Atoi(nums[2][1])
			r.UX, _ = strconv.Atoi(nums[3][1])
		}
		if mm := reAntutuBlast.FindStringSubmatch(row); mm != nil {
			r.Total, _ = strconv.Atoi(mm[1])
		}
		if r.Rank == 0 {
			r.Rank = len(out) + 1
		}
		out = append(out, r)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Rank < out[j].Rank })
	return out
}

// sortPhoneRows 按指定维度重新排序并重排编号
func sortPhoneRows(rows []phoneScore, by string) []phoneScore {
	if by == "" || by == "总分" || by == "TOTAL" {
		return rows
	}
	key := func(r phoneScore) int {
		switch by {
		case "CPU":
			return r.CPU
		case "GPU":
			return r.GPU
		case "MEM":
			return r.MEM
		case "UX":
			return r.UX
		}
		return r.Total
	}
	out := make([]phoneScore, len(rows))
	copy(out, rows)
	sort.SliceStable(out, func(i, j int) bool { return key(out[i]) > key(out[j]) })
	for i := range out {
		out[i].Rank = i + 1
	}
	return out
}

func findPhoneScore(name string) (phoneScore, bool) {
	rows, err := phoneRank()
	if err != nil {
		return phoneScore{}, false
	}
	nk := normName(name)
	for _, r := range rows {
		if normName(r.Name) == nk || strings.Contains(normName(r.Name), nk) || strings.Contains(nk, normName(r.Name)) {
			return r, true
		}
	}
	return phoneScore{}, false
}

func fmtScore(n int) string {
	if n <= 0 {
		return "-"
	}
	return strconv.Itoa(n)
}

func (r socScore) String() string {
	return fmt.Sprintf("%s CPU%d GPU%d 总分%d", r.Name, r.CPU, r.GPU, r.Total)
}
