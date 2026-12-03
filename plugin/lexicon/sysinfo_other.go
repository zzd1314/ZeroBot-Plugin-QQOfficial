//go:build !windows

package lexicon

import "runtime"

// sysCPUUsage 非 Windows 环境暂不采集 CPU。
func sysCPUUsage() float64 { return 0 }

// sysMemory 非 Windows 环境退化为 Go 运行时内存。
func sysMemory() (usedPercent, availGB, totalGB float64) {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	const gb = 1024 * 1024 * 1024
	if m.Sys == 0 {
		return 0, 0, 0
	}
	return float64(m.Alloc) / float64(m.Sys) * 100, float64(m.Sys-m.Alloc) / gb, float64(m.Sys) / gb
}

// sysDisk 非 Windows 环境暂不采集磁盘。
func sysDisk(path string) (usedPercent, availGB, totalGB float64) { return 0, 0, 0 }
