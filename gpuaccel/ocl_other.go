//go:build !windows

package gpuaccel

import "image"

// blurGPU 非 Windows 平台暂未实现 OpenCL 绑定，恒走 CPU 回退。
func blurGPU(img image.Image, sigma float64) (*image.NRGBA, error) {
	return nil, errOpenCLUnsupported
}

// oclInit 非 Windows 平台无 OpenCL 初始化，initOK 恒为 false。
func oclInit() {}
