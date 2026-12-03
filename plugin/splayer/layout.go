package splayer

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"sync"
)

// fmtF1 保留一位小数的格式化（用于缓存 key）
func fmtF1(v float64) string { return fmt.Sprintf("%.1f", v) }

// cardLayout 播放卡全部可调参数。
// 与网页设计器 tools/nowplaying-designer.html 的导出 JSON 字段一一对应，
// 保存到 data/splayer/layout.json 后，下一次渲染（发一次 音乐状态）即生效，无需重启。
type cardLayout struct {
	// 画布与输出
	CardW, CardH, JpegQ float64
	// 背景：模糊半径、整体压暗(0-255)、左侧渐变压暗(0-255)、渐变宽度
	BgBlur, BgDark, BgLeftDark, BgLeftW float64
	// 封面：位置、边长、圆角
	CoverX, CoverY, CoverS, CoverR float64
	// 标题/歌手
	TitleY, TitleSize, ArtistY, ArtistSize float64
	// 收藏/更多按钮
	StarX, StarY, MoreX, BtnR float64
	// 进度条
	ProgressY, ProgressW, ProgressH float64
	// 时间行
	TimesY, TimeSize float64
	// 控制栏：行高与五个图标中心 x、图标尺寸
	ControlsY, HeartX, RewX, PlayX, FwdX, RepX float64
	HeartSize, RwFwdSize, PlaySize, RepSize    float64
	// 音量行
	VolumeY, SpkLX, SpkRX, SpkSize                           float64
	VolTrackX, VolTrackW, VolH, VolFill, VolTrackA, VolFillA float64
	// 歌词：区域与行距
	LyricX, LyricY, LyricW, LyricLH float64
	// 当前行：字号、换行行距；翻译；罗马音
	CurSize, CurLH, TransSize, TransGap, RomanSize, RomanGap, RomanA float64
	// 非当前行：字号、主行距、翻译字号、下一句高亮透明度、侧行模糊、四档透明度
	SideSize, SideLH, SideTransSize, NextA, SideBlur float64
	SideA1, SideA2, SideA3, SideA4                   float64
	// 右下角按钮
	BrX1, BrX2, BrY, BrSize float64
}

// defaultCardLayout 当前渲染效果的默认值
func defaultCardLayout() cardLayout {
	return cardLayout{
		CardW: 1024, CardH: 640, JpegQ: 95,
		BgBlur: 38, BgDark: 150, BgLeftDark: 110, BgLeftW: 560,
		CoverX: 68, CoverY: 47, CoverS: 318, CoverR: 12,
		TitleY: 400, TitleSize: 16, ArtistY: 417, ArtistSize: 12,
		StarX: 341, StarY: 408, MoreX: 373, BtnR: 13,
		ProgressY: 438, ProgressW: 318, ProgressH: 5.5,
		TimesY: 461, TimeSize: 11,
		ControlsY: 480,
		HeartX:    99.8, RewX: 163.4, PlayX: 227, FwdX: 290.6, RepX: 354.2,
		HeartSize: 20, RwFwdSize: 25, PlaySize: 21, RepSize: 24,
		VolumeY: 528, SpkLX: 77, SpkRX: 384, SpkSize: 20,
		VolTrackX: 100, VolTrackW: 254, VolH: 5, VolFill: 0.38, VolTrackA: 40, VolFillA: 135,
		LyricX: 485, LyricY: 262, LyricW: 475, LyricLH: 78,
		CurSize: 21, CurLH: 26, TransSize: 15, TransGap: 29, RomanSize: 13, RomanGap: 22, RomanA: 105,
		SideSize: 19, SideLH: 22, SideTransSize: 14, NextA: 225, SideBlur: 1.9,
		SideA1: 170, SideA2: 140, SideA3: 114, SideA4: 94,
		BrX1: 942, BrX2: 982, BrY: 596, BrSize: 24,
	}
}

var (
	layoutMu    sync.RWMutex
	layoutVal         = defaultCardLayout()
	layoutMTime int64 = -1
)

// currentLayout 返回当前布局；layout.json 有变动时自动重载
func currentLayout() cardLayout {
	const path = "data/splayer/layout.json"
	st, err := os.Stat(path)
	if err != nil {
		return lockedLayout()
	}
	mt := st.ModTime().UnixNano()
	layoutMu.RLock()
	changed := mt != layoutMTime
	layoutMu.RUnlock()
	if !changed {
		return lockedLayout()
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return lockedLayout()
	}
	l := defaultCardLayout()
	if err := json.Unmarshal(b, &l); err != nil {
		log.Printf("[splayer] 解析 layout.json 失败，使用默认布局: %v", err)
		return lockedLayout()
	}
	layoutMu.Lock()
	layoutVal = l
	layoutMTime = mt
	layoutMu.Unlock()
	log.Printf("[splayer] 已加载自定义播放卡布局 data/splayer/layout.json")
	return lockedLayout()
}

func lockedLayout() cardLayout {
	layoutMu.RLock()
	defer layoutMu.RUnlock()
	return layoutVal
}
