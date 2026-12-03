package socmark

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

var reResolution = regexp.MustCompile(`(?i)^(\d{3,5})\s*[x*×]\s*(\d{3,5})$`)

func calcPPI(sizeArg, resArg string) (string, error) {
	sizeArg = strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(sizeArg), "英寸"), "寸")
	size, err := strconv.ParseFloat(sizeArg, 64)
	if err != nil || size <= 0 || size > 100 {
		return "", fmt.Errorf("屏幕尺寸格式不对，例如 6.7")
	}
	m := reResolution.FindStringSubmatch(strings.ReplaceAll(strings.TrimSpace(resArg), " ", ""))
	if m == nil {
		return "", fmt.Errorf("分辨率格式不对，例如 2712x1220")
	}
	w, _ := strconv.Atoi(m[1])
	h, _ := strconv.Atoi(m[2])
	if w <= 0 || h <= 0 {
		return "", fmt.Errorf("分辨率格式不对，例如 2712x1220")
	}
	diagPx := math.Sqrt(float64(w*w + h*h))
	ppi := diagPx / size
	level := "偏低"
	switch {
	case ppi >= 450:
		level = "超细腻"
	case ppi >= 400:
		level = "很细腻"
	case ppi >= 330:
		level = "细腻"
	case ppi >= 280:
		level = "常规"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "屏幕：%.2f 英寸 · %d×%d\n", size, w, h)
	fmt.Fprintf(&b, "对角线：%.0f px\n", diagPx)
	fmt.Fprintf(&b, "PPI：约 %.1f（%s）\n", ppi, level)
	fmt.Fprintf(&b, "折算：1 英寸约 %.0f 个像素点", ppi)
	return b.String(), nil
}
