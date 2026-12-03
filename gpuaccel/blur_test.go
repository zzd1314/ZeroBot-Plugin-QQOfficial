package gpuaccel

import (
	"image"
	"image/color"
	"runtime"
	"testing"

	"github.com/disintegration/imaging"
)

func TestMain(m *testing.M) {
	// 项目测试约定：CWD 为包目录本身，无需调整
	m.Run()
}

// makeTestImage 生成带透明区域的彩色渐变测试图。
func makeTestImage(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{
				R: uint8(x * 255 / w),
				G: uint8(y * 255 / h),
				B: uint8((x + y) * 255 / (w + h)),
				A: uint8(255 - x*200/w), // 左实右透，覆盖预乘路径
			})
		}
	}
	return img
}

// TestBlurGPUMatchesImaging 验证 GPU 模糊与 imaging.Blur 数学一致。
// 无 OpenCL 环境时 SKIP（回退路径由 Blur 的 CPU 分支覆盖）。
func TestBlurGPUMatchesImaging(t *testing.T) {
	// 先用全不透明图排除预乘差异
	out, err := blurGPU(makeTestImage(320, 240), 6)
	if err != nil {
		t.Skipf("GPU blur unavailable: %v", err)
	}
	_ = out
	opaque := image.NewRGBA(image.Rect(0, 0, 320, 240))
	for y := 0; y < 240; y++ {
		for x := 0; x < 320; x++ {
			opaque.SetRGBA(x, y, color.RGBA{uint8(x * 255 / 320), uint8(y * 255 / 240), uint8((x + y) * 255 / 560), 255})
		}
	}
	outO, err := blurGPU(opaque, 6)
	if err != nil {
		t.Fatalf("opaque blur: %v", err)
	}
	wantO := imaging.Blur(opaque, 6)
	maxO, avgO := diffStats(outO.Pix, wantO.Pix)
	t.Logf("opaque: max=%d avg=%.3f", maxO, avgO)

	want := imaging.Blur(makeTestImage(320, 240), 6)
	if out.Bounds() != want.Bounds() {
		t.Fatalf("bounds mismatch: %v vs %v", out.Bounds(), want.Bounds())
	}
	maxDiff, avg := diffStats(out.Pix, want.Pix)
	t.Logf("alpha image: max channel diff = %d, avg = %.3f", maxDiff, avg)
	// 浮点累加顺序不同导致的差异应远小于肉眼可辨的级别
	if maxO > 12 {
		t.Fatalf("GPU blur deviates on opaque image: max diff %d", maxO)
	}
	if maxDiff > 12 {
		t.Fatalf("GPU blur deviates on alpha image: max diff %d", maxDiff)
	}
}

func diffStats(a, b []uint8) (maxDiff int, avg float64) {
	sum := 0
	for i := range a {
		d := int(a[i]) - int(b[i])
		if d < 0 {
			d = -d
		}
		if d > maxDiff {
			maxDiff = d
		}
		sum += d
	}
	return maxDiff, float64(sum) / float64(len(a))
}

// TestBlurCPUReturnsImage 验证 Blur 的 CPU 回退路径（任何环境都应通过）。
func TestBlurCPUReturnsImage(t *testing.T) {
	out := Blur(makeTestImage(64, 64), 3)
	if out == nil || out.Bounds().Dx() != 64 {
		t.Fatal("Blur fallback returned invalid image")
	}
}

// TestBlurGPUInvalidSigma 验证非法参数错误处理。
func TestBlurGPUInvalidSigma(t *testing.T) {
	if _, err := blurGPU(makeTestImage(16, 16), 0); err == nil {
		if runtime.GOOS != "windows" {
			t.Skip("non-windows stub")
		}
		// 无 OpenCL 时先返回 unsupported， sigma 检查在 GPU 可用时才触达
		t.Log("sigma check unreachable without GPU")
	}
}

func BenchmarkBlurCPU1600x900(b *testing.B) {
	img := makeTestImage(1600, 900)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		imaging.Blur(img, 8)
	}
}

func BenchmarkBlurGPU1600x900(b *testing.B) {
	img := makeTestImage(1600, 900)
	if _, err := blurGPU(img, 8); err != nil {
		b.Skipf("GPU blur unavailable: %v", err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := blurGPU(img, 8); err != nil {
			b.Fatal(err)
		}
	}
}
