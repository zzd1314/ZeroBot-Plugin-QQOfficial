package lexicon

import (
	"strconv"
	"strings"
	"time"
)

var processStart = time.Now()

func formatTime(t time.Time, layout string) string {
	r := strings.NewReplacer(
		"yyyy", "2006",
		"MM", "01",
		"dd", "02",
		"HH", "15",
		"mm", "04",
		"ss", "05",
		"w", strconv.Itoa(int(t.Weekday())),
		"j", strconv.Itoa(t.YearDay()),
	)
	return t.Format(r.Replace(layout))
}

func timeLayoutNow(layout string) string {
	return formatTime(time.Now(), layout)
}

func timestampToLayout(ts int64, layout string) string {
	if ts <= 0 {
		return ""
	}
	return formatTime(time.Unix(ts, 0), layout)
}
