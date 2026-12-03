//go:build windows

package gpuaccel

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"sync"
	"syscall"
	"unsafe"
)

// OpenCL ICD loader（显卡驱动自带，通常位于 C:\Windows\System32\OpenCL.dll）
var ocl = syscall.NewLazyDLL("OpenCL.dll")

var (
	procGetPlatformIDs      = ocl.NewProc("clGetPlatformIDs")
	procGetPlatformInfo     = ocl.NewProc("clGetPlatformInfo")
	procGetDeviceIDs        = ocl.NewProc("clGetDeviceIDs")
	procGetDeviceInfo       = ocl.NewProc("clGetDeviceInfo")
	procCreateContext       = ocl.NewProc("clCreateContext")
	procCreateCommandQueue  = ocl.NewProc("clCreateCommandQueue")
	procCreateBuffer        = ocl.NewProc("clCreateBuffer")
	procCreateProgramSource = ocl.NewProc("clCreateProgramWithSource")
	procBuildProgram        = ocl.NewProc("clBuildProgram")
	procGetProgramBuildInfo = ocl.NewProc("clGetProgramBuildInfo")
	procCreateKernel        = ocl.NewProc("clCreateKernel")
	procSetKernelArg        = ocl.NewProc("clSetKernelArg")
	procEnqueueNDRange      = ocl.NewProc("clEnqueueNDRangeKernel")
	procEnqueueReadBuffer   = ocl.NewProc("clEnqueueReadBuffer")
	procFinish              = ocl.NewProc("clFinish")
	procReleaseMemObject    = ocl.NewProc("clReleaseMemObject")
	procReleaseKernel       = ocl.NewProc("clReleaseKernel")
	procReleaseProgram      = ocl.NewProc("clReleaseProgram")
	procReleaseCommandQueue = ocl.NewProc("clReleaseCommandQueue")
	procReleaseContext      = ocl.NewProc("clReleaseContext")
)

// 最小用到的 OpenCL 常量
const (
	clPlatformName    = 0x0902
	clDeviceTypeGPU   = 1 << 2
	clDeviceName      = 0x102B
	clProgramBuildLog = 0x1183
	clMemReadWrite    = 1 << 0
	clMemCopyHostPtr  = 1 << 5
	clTrue            = 1
)

var (
	clContext  uintptr
	clQueue    uintptr
	clProgram  uintptr
	blurhFunc  uintptr
	blurvFunc  uintptr
	deviceName string

	// clMu 串行化 OpenCL 调用：同一 command queue 非线程安全
	clMu sync.Mutex
)

// oclInit 建立平台/设备/上下文/程序。失败时 initOK 保持 false，全部走 CPU。
func oclInit() {
	_, dev, name, err := oclPlatform("NVIDIA")
	if err != nil {
		logInitErr(err)
		return
	}
	deviceName = name
	// properties 传 NULL（规范允许）：本机 NVIDIA ICD 下带 CL_CONTEXT_PLATFORM 的
	// props 反而返回 CL_INVALID_VALUE(-30)；NULL + 显式设备列表工作正常
	var ec int32
	clContext = clCall(procCreateContext, 0, 1,
		uintptr(unsafe.Pointer(&dev)), 0, 0, uintptr(unsafe.Pointer(&ec)))
	if clContext == 0 || ec != 0 {
		logInitErr(fmt.Errorf("clCreateContext: %d", ec))
		return
	}
	clQueue = clCall(procCreateCommandQueue, clContext, dev, 0, uintptr(unsafe.Pointer(&ec)))
	if clQueue == 0 || ec != 0 {
		logInitErr(fmt.Errorf("clCreateCommandQueue: %d", ec))
		return
	}
	// clCreateProgramWithSource 第二参数为 const char**，需指向"指针变量"
	src := append([]byte(blurCLSrc), 0)
	srcPtr := uintptr(unsafe.Pointer(&src[0]))
	srcLen := uintptr(len(src) - 1)
	clProgram = clCall(procCreateProgramSource, clContext, 1,
		uintptr(unsafe.Pointer(&srcPtr)), uintptr(unsafe.Pointer(&srcLen)), uintptr(unsafe.Pointer(&ec)))
	if clProgram == 0 || ec != 0 {
		logInitErr(fmt.Errorf("clCreateProgramWithSource: %d", ec))
		return
	}
	opts := []byte("-cl-mad-enable -cl-fast-relaxed-math -cl-single-precision-constant\x00")
	if rc := clCall(procBuildProgram, clProgram, 1, uintptr(unsafe.Pointer(&dev)),
		uintptr(unsafe.Pointer(&opts[0])), 0, 0); rc != 0 {
		logInitErr(fmt.Errorf("clBuildProgram: %d, log: %s", rc, clBuildLog(clProgram, dev)))
		return
	}
	var ok bool
	if blurhFunc, ok = kernelCreate(clProgram, "blurh"); !ok {
		return
	}
	if blurvFunc, ok = kernelCreate(clProgram, "blurv"); !ok {
		return
	}
	initOK = true
	logInit(deviceName)
}

// clCall 调用 OpenCL 函数并返回 cl_int。Windows 下 OpenCL 不设置 errno，
// syscall 返回的 err 是随机的 last-error，必须只以返回值为准（0 = CL_SUCCESS）。
func clCall(p *syscall.LazyProc, args ...uintptr) uintptr {
	r, _, _ := p.Call(args...)
	return r
}

func clString(p *syscall.LazyProc, obj, param uintptr) (string, bool) {
	var size uintptr
	if clCall(p, obj, param, 0, 0, uintptr(unsafe.Pointer(&size))) != 0 || size == 0 {
		return "", false
	}
	buf := make([]byte, size)
	if clCall(p, obj, param, size, uintptr(unsafe.Pointer(&buf[0])), 0) != 0 {
		return "", false
	}
	for i, b := range buf {
		if b == 0 {
			return string(buf[:i]), true
		}
	}
	return string(buf), true
}

// oclPlatform 从候选平台中选定 OpenCL 平台与 GPU 设备。
// 优先名称包含 prefer 的平台（本机为 NVIDIA），否则选第一个含 GPU 设备的平台。
func oclPlatform(prefer string) (platform, device uintptr, name string, err error) {
	var n uint32
	if clCall(procGetPlatformIDs, 0, 0, uintptr(unsafe.Pointer(&n))) != 0 || n == 0 {
		return 0, 0, "", errors.New("no OpenCL platform")
	}
	platforms := make([]uintptr, n)
	if clCall(procGetPlatformIDs, uintptr(n), uintptr(unsafe.Pointer(&platforms[0])), 0) != 0 {
		return 0, 0, "", errors.New("clGetPlatformIDs failed")
	}
	var fbPlat, fbDev uintptr
	var fbName string
	for _, p := range platforms {
		pname, ok := clString(procGetPlatformInfo, p, clPlatformName)
		if !ok {
			continue
		}
		var dn uint32
		if clCall(procGetDeviceIDs, p, clDeviceTypeGPU, 0, 0, uintptr(unsafe.Pointer(&dn))) != 0 || dn == 0 {
			continue
		}
		devs := make([]uintptr, dn)
		if clCall(procGetDeviceIDs, p, clDeviceTypeGPU, uintptr(dn), uintptr(unsafe.Pointer(&devs[0])), 0) != 0 {
			continue
		}
		dname, _ := clString(procGetDeviceInfo, devs[0], clDeviceName)
		if prefer != "" && containsIgnoreCase(pname, prefer) {
			return p, devs[0], dname, nil
		}
		if fbPlat == 0 {
			fbPlat, fbDev, fbName = p, devs[0], dname
		}
	}
	if fbPlat != 0 {
		return fbPlat, fbDev, fbName, nil
	}
	return 0, 0, "", errors.New("no OpenCL GPU device found")
}

func containsIgnoreCase(s, sub string) bool {
	n := len(sub)
	if n == 0 {
		return true
	}
	for i := 0; i+n <= len(s); i++ {
		match := true
		for j := 0; j < n; j++ {
			a, b := s[i+j], sub[j]
			if 'A' <= a && a <= 'Z' {
				a += 'a' - 'A'
			}
			if 'A' <= b && b <= 'Z' {
				b += 'a' - 'A'
			}
			if a != b {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func clBuildLog(prog, dev uintptr) string {
	var size uintptr
	if clCall(procGetProgramBuildInfo, prog, dev, clProgramBuildLog, 0, 0, uintptr(unsafe.Pointer(&size))) != 0 || size == 0 {
		return ""
	}
	buf := make([]byte, size)
	if clCall(procGetProgramBuildInfo, prog, dev, clProgramBuildLog, size, uintptr(unsafe.Pointer(&buf[0])), 0) != 0 {
		return ""
	}
	for i, b := range buf {
		if b == 0 {
			return string(buf[:i])
		}
	}
	return string(buf)
}

func kernelCreate(prog uintptr, name string) (uintptr, bool) {
	n := append([]byte(name), 0)
	var ec int32
	k := clCall(procCreateKernel, prog, uintptr(unsafe.Pointer(&n[0])), uintptr(unsafe.Pointer(&ec)))
	if k == 0 || ec != 0 {
		logInitErr(fmt.Errorf("create kernel %s: %d", name, ec))
		return 0, false
	}
	return k, true
}

// blurGPU 仅走 GPU 路径（Blur 的 OpenCL 实现），失败返回 error。
func blurGPU(img image.Image, sigma float64) (*image.NRGBA, error) {
	initOnce.Do(oclInit)
	if !initOK {
		return nil, errOpenCLUnsupported
	}
	if disabled.Load() {
		return nil, errGPUDisabled
	}
	if sigma <= 0 {
		return nil, errors.New("sigma must be positive")
	}
	// 与 imaging.Blur 语义对齐：scanner 会先把输入统一为 STRAIGHT（去预乘）NRGBA
	// 再做卷积（scanner.go），因此这里 *image.RGBA 与其他预乘表示必须先去预乘，
	// 否则带透明区域的输出会系统性偏亮。*image.NRGBA 直接取 Pix。
	// 全 packed（Min=0,0 且 Stride=4w）时走快路径，其余统一走 At() 转换。
	var pixels []uint8
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	if w <= 0 || h <= 0 {
		return nil, errors.New("empty image")
	}
	packed := img.Bounds().Min.X == 0 && img.Bounds().Min.Y == 0
	switch src := img.(type) {
	case *image.RGBA:
		packed = packed && src.Stride == w*4
		if packed {
			n := image.NewNRGBA(image.Rect(0, 0, w, h))
			for i := 0; i < len(src.Pix); i += 4 {
				switch a := src.Pix[i+3]; a {
				case 0:
					// 全 0，NRGBA 初始即 0
				case 0xff:
					n.Pix[i], n.Pix[i+1], n.Pix[i+2], n.Pix[i+3] =
						src.Pix[i], src.Pix[i+1], src.Pix[i+2], a
				default:
					// imaging scanner.go:96 的整数去预乘公式
					a16 := uint16(a)
					n.Pix[i] = uint8(uint16(src.Pix[i]) * 0xff / a16)
					n.Pix[i+1] = uint8(uint16(src.Pix[i+1]) * 0xff / a16)
					n.Pix[i+2] = uint8(uint16(src.Pix[i+2]) * 0xff / a16)
					n.Pix[i+3] = a
				}
			}
			pixels = n.Pix
		}
	case *image.NRGBA:
		packed = packed && src.Stride == w*4
		if packed {
			pixels = src.Pix
		}
	}
	if !packed {
		// 通用路径：与 imaging scanner default 分支一致（At().RGBA() 后去预乘，
		// 即 color.NRGBAModel 的数学）
		n := image.NewNRGBA(image.Rect(0, 0, w, h))
		min := img.Bounds().Min
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				c := color.NRGBAModel.Convert(img.At(min.X+x, min.Y+y)).(color.NRGBA)
				i := (y*w + x) * 4
				n.Pix[i], n.Pix[i+1], n.Pix[i+2], n.Pix[i+3] = c.R, c.G, c.B, c.A
			}
		}
		pixels = n.Pix
	}
	npix := w * h
	if npix*16 > 1<<31 {
		return nil, errors.New("image too large to blur on gpu")
	}
	radius, weights := gaussianBlurWeights(sigma)

	clMu.Lock()
	defer clMu.Unlock()

	bufIn, err := clCreateBuffer(clContext, clMemReadWrite|clMemCopyHostPtr, uintptr(len(pixels)), unsafe.Pointer(&pixels[0]))
	if err != nil {
		logExecErr("clCreateBuffer(src)", err)
		return nil, err
	}
	defer clReleaseMem(bufIn)
	bufTmp, err := clCreateBuffer(clContext, clMemReadWrite, uintptr(npix*16), nil)
	if err != nil {
		logExecErr("clCreateBuffer(tmp)", err)
		return nil, err
	}
	defer clReleaseMem(bufTmp)
	bufOut, err := clCreateBuffer(clContext, clMemReadWrite, uintptr(len(pixels)), nil)
	if err != nil {
		logExecErr("clCreateBuffer(dst)", err)
		return nil, err
	}
	defer clReleaseMem(bufOut)
	bufWts, err := clCreateBuffer(clContext, clMemReadWrite|clMemCopyHostPtr,
		uintptr(len(weights)*4), unsafe.Pointer(&weights[0]))
	if err != nil {
		logExecErr("clCreateBuffer(wts)", err)
		return nil, err
	}
	defer clReleaseMem(bufWts)

	// 横向 pass: src RGBA8 -> tmp float4
	if err = setBlurArgs(blurhFunc, bufIn, bufTmp, uint32(w), uint32(h), int32(radius), bufWts); err != nil {
		logExecErr("setBlurArgs(h)", err)
		return nil, err
	}
	if err = enqueue(blurhFunc, w, h); err != nil {
		logExecErr("enqueue(h)", err)
		return nil, err
	}
	// 纵向 pass: tmp float4 -> dst RGBA8
	if err = setBlurArgs(blurvFunc, bufTmp, bufOut, uint32(w), uint32(h), int32(radius), bufWts); err != nil {
		logExecErr("setBlurArgs(v)", err)
		return nil, err
	}
	if err = enqueue(blurvFunc, w, h); err != nil {
		logExecErr("enqueue(v)", err)
		return nil, err
	}
	if rc := clCall(procFinish, clQueue); rc != 0 {
		disabled.Store(true)
		err := fmt.Errorf("clFinish: %d", rc)
		logExecErr("clFinish", err)
		return nil, err
	}
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	if rc := clCall(procEnqueueReadBuffer, clQueue, bufOut, clTrue, 0, uintptr(len(dst.Pix)),
		uintptr(unsafe.Pointer(&dst.Pix[0])), 0, 0, 0); rc != 0 {
		disabled.Store(true)
		err := fmt.Errorf("clEnqueueReadBuffer: %d", rc)
		logExecErr("read", err)
		return nil, err
	}
	if rc := clCall(procFinish, clQueue); rc != 0 {
		disabled.Store(true)
		err := fmt.Errorf("clFinish(after read): %d", rc)
		logExecErr("clFinish2", err)
		return nil, err
	}
	return dst, nil
}

func clCreateBuffer(ctx uintptr, flags, size uintptr, hostPtr unsafe.Pointer) (uintptr, error) {
	var ec int32
	buf := clCall(procCreateBuffer, ctx, flags, size, uintptr(unsafe.Pointer(hostPtr)), uintptr(unsafe.Pointer(&ec)))
	if buf == 0 || ec != 0 {
		return 0, fmt.Errorf("clCreateBuffer: %d", ec)
	}
	return buf, nil
}

func clReleaseMem(buf uintptr) { clCall(procReleaseMemObject, buf) }

// setBlurArgs 设置 blur kernel 参数：
// (global const uchar* src, global X* dst, uint w, uint h, int radius, global const float* wts)
// 注意标量参数宽度必须匹配 kernel 签名（uint/int = 4 字节，指针 = 8 字节）。
func setBlurArgs(fn uintptr, src, dst uintptr, w, h uint32, radius int32, wts uintptr) error {
	for i, size := 0, unsafe.Sizeof(src); ; i++ {
		switch i {
		case 0:
			if rc := clCall(procSetKernelArg, fn, 0, size, uintptr(unsafe.Pointer(&src))); rc != 0 {
				return fmt.Errorf("clSetKernelArg(0): %d", rc)
			}
		case 1:
			if rc := clCall(procSetKernelArg, fn, 1, size, uintptr(unsafe.Pointer(&dst))); rc != 0 {
				return fmt.Errorf("clSetKernelArg(1): %d", rc)
			}
			size = unsafe.Sizeof(w) // 后续为 4 字节标量
		case 2:
			if rc := clCall(procSetKernelArg, fn, 2, size, uintptr(unsafe.Pointer(&w))); rc != 0 {
				return fmt.Errorf("clSetKernelArg(2): %d", rc)
			}
		case 3:
			if rc := clCall(procSetKernelArg, fn, 3, size, uintptr(unsafe.Pointer(&h))); rc != 0 {
				return fmt.Errorf("clSetKernelArg(3): %d", rc)
			}
		case 4:
			if rc := clCall(procSetKernelArg, fn, 4, size, uintptr(unsafe.Pointer(&radius))); rc != 0 {
				return fmt.Errorf("clSetKernelArg(4): %d", rc)
			}
			size = unsafe.Sizeof(wts) // 最后一个为指针
		case 5:
			if rc := clCall(procSetKernelArg, fn, 5, size, uintptr(unsafe.Pointer(&wts))); rc != 0 {
				return fmt.Errorf("clSetKernelArg(5): %d", rc)
			}
			return nil
		}
	}
}

func enqueue(fn uintptr, w, h int) error {
	global := [2]uintptr{uintptr(w), uintptr(h)}
	rc := clCall(procEnqueueNDRange, clQueue, fn, 2, 0,
		uintptr(unsafe.Pointer(&global[0])), 0, 0, 0, 0)
	if rc != 0 {
		return fmt.Errorf("clEnqueueNDRangeKernel: %d", rc)
	}
	return nil
}
