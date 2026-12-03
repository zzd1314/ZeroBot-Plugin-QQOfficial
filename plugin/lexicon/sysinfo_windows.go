//go:build windows

package lexicon

import (
	"path/filepath"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32                 = windows.NewLazySystemDLL("kernel32.dll")
	procGetSystemTimes       = kernel32.NewProc("GetSystemTimes")
	procGlobalMemoryStatusEx = kernel32.NewProc("GlobalMemoryStatusEx")
	procGetDiskFreeSpaceEx   = kernel32.NewProc("GetDiskFreeSpaceExW")
)

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

var (
	cpuMu       sync.Mutex
	cpuPrevIdle uint64
	cpuPrevKern uint64
	cpuPrevUser uint64
	cpuHasPrev  bool
)

// sysCPUUsage 返回 CPU 使用率百分比。
// 首次调用返回开机以来的平均值，之后返回两次调用之间的实时值。
func sysCPUUsage() float64 {
	var idle, kernel, user windows.Filetime
	if r, _, _ := procGetSystemTimes.Call(
		uintptr(unsafe.Pointer(&idle)),
		uintptr(unsafe.Pointer(&kernel)),
		uintptr(unsafe.Pointer(&user)),
	); r == 0 {
		return 0
	}
	i := filetimeValue(idle)
	k := filetimeValue(kernel)
	u := filetimeValue(user)
	cpuMu.Lock()
	defer cpuMu.Unlock()
	if !cpuHasPrev {
		cpuHasPrev = true
		cpuPrevIdle, cpuPrevKern, cpuPrevUser = i, k, u
		if total := k + u; total > 0 {
			return clampPercent(float64(total-i) / float64(total) * 100)
		}
		return 0
	}
	di := i - cpuPrevIdle
	dk := k - cpuPrevKern
	du := u - cpuPrevUser
	cpuPrevIdle, cpuPrevKern, cpuPrevUser = i, k, u
	total := dk + du
	if total == 0 {
		return 0
	}
	return clampPercent(float64(total-di) / float64(total) * 100)
}

func filetimeValue(ft windows.Filetime) uint64 {
	return uint64(ft.HighDateTime)<<32 | uint64(ft.LowDateTime)
}

func clampPercent(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

// sysMemory 返回物理内存使用率、可用 GB、总 GB。
func sysMemory() (usedPercent, availGB, totalGB float64) {
	var m memoryStatusEx
	m.Length = uint32(unsafe.Sizeof(m))
	if r, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&m))); r == 0 {
		return 0, 0, 0
	}
	const gb = 1024 * 1024 * 1024
	return float64(m.MemoryLoad), float64(m.AvailPhys) / gb, float64(m.TotalPhys) / gb
}

// sysDisk 返回 path 所在磁盘的使用率、可用 GB、总 GB。
func sysDisk(path string) (usedPercent, availGB, totalGB float64) {
	vol := filepath.VolumeName(path)
	if vol == "" {
		vol = path
	}
	root := vol + string(filepath.Separator)
	p, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return 0, 0, 0
	}
	var free, total, totalFree uint64
	if r, _, _ := procGetDiskFreeSpaceEx.Call(
		uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&free)),
		uintptr(unsafe.Pointer(&total)),
		uintptr(unsafe.Pointer(&totalFree)),
	); r == 0 || total == 0 {
		return 0, 0, 0
	}
	const gb = 1024 * 1024 * 1024
	return float64(total-free) / float64(total) * 100, float64(free) / gb, float64(total) / gb
}
