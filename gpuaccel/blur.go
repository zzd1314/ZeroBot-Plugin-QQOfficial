// Package gpuaccel 提供 GPU 加速的图像处理算子（当前：可分离高斯模糊）。
// 通过显卡驱动自带的 OpenCL runtime 工作（优先 NVIDIA 平台），纯 Go 实现，
// 无 CGO、无 CUDA toolkit 依赖；运行环境无 OpenCL 时自动回退 CPU 实现。
//
// 模糊算法与 disintegration/imaging 的 Blur 数学一致（边界跳过采样 + 预乘浮点累加），
// kernel 源码与 FloatTech/gg 的 blur_ocl.cl 同源。
package gpuaccel

import (
	_ "embed"
	"errors"
	"image"
	"math"
	"sync"
	"sync/atomic"

	"github.com/disintegration/imaging"
	"github.com/sirupsen/logrus"
)

//go:embed cl/blur.cl
var blurCLSrc string

// maxBlurRadius 限制高斯窗口半径上限，避免极端 sigma 时设备端循环过长
// （接入点最大 sigma=24 → radius 72，仍在限内；imaging 本身无上限）。
const maxBlurRadius = 128

var (
	errOpenCLUnsupported = errors.New("OpenCL is not available on this platform")
	errGPUDisabled       = errors.New("GPU path disabled after previous failure")

	// 懒初始化状态（initOK 在平台相关代码中设置）
	initOnce sync.Once
	initOK   bool

	// disabled 在 GPU 执行发生错误后永久降级到 CPU，避免反复报错
	disabled atomic.Bool
)

func logInit(name string) {
	logrus.Infof("[gpuaccel] OpenCL ready: %s", name)
}

func logInitErr(err error) {
	logrus.Debugln("[gpuaccel] OpenCL init skipped:", err)
}

// logExecErr 在 GPU 执行失败导致降级 CPU 时记录一次告警（仅首次），
// 避免静默回退后无从排查（表现为"接入 GPU 后并没有变快"）。
var logExecErrOnce sync.Once

func logExecErr(step string, err error) {
	logExecErrOnce.Do(func() {
		logrus.Warnf("[gpuaccel] GPU 执行失败(%s): %v，后续图像模糊将使用 CPU", step, err)
	})
}

// gaussianBlurWeights 计算 imaging.Blur 同款权重形状：radius = ceil(3*sigma)，
// 共 radius+1 个对称权重（索引取 abs）。imaging 额外除以常数 sigma*sqrt(2π)
//（effects.go gaussianBlurKernel），该常数因子在 kernel 的 a/wsum 与 r/a 中
// 完全抵消，故这里省去缩放，结果与 imaging 数学一致。
func gaussianBlurWeights(sigma float64) (radius int, weights []float32) {
	radius = int(math.Ceil(sigma * 3.0))
	if radius < 1 {
		radius = 1
	}
	if radius > maxBlurRadius {
		radius = maxBlurRadius
	}
	weights = make([]float32, radius+1)
	for i := range weights {
		x := float64(i)
		weights[i] = float32(math.Exp(-(x * x) / (2 * sigma * sigma)))
	}
	return radius, weights
}

// Blur 用 GPU（OpenCL）执行可分离高斯模糊；GPU 不可用或执行失败时自动回退 CPU。
// 返回 *image.NRGBA，结果与 imaging.Blur 一致。
func Blur(img image.Image, sigma float64) *image.NRGBA {
	if out, err := blurGPU(img, sigma); err == nil {
		return out
	}
	return imaging.Blur(img, sigma)
}

// GPUAvailable 报告 GPU 模糊通路当前是否可用（OpenCL 已就绪且未因故障降级）。
// 首次调用会尝试初始化 OpenCL；仅用于 UI 展示渲染来源，调用 Blur 前无须检查
//（Blur 自带回退）。
func GPUAvailable() bool {
	initOnce.Do(oclInit)
	return initOK && !disabled.Load()
}
