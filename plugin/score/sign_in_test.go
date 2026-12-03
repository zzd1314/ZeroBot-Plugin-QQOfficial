package score

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestIsImage(t *testing.T) {
	if isImage(nil) {
		t.Fatal("空数据不应判定为图片")
	}
	if isImage([]byte("not an image")) {
		t.Fatal("文本数据不应判定为图片")
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	if !isImage(buf.Bytes()) {
		t.Fatal("PNG 数据应判定为图片")
	}
}

func TestPlaceholderAssets(t *testing.T) {
	if !isImage(placeholderAvatar()) {
		t.Fatal("兜底头像应是可解码图片")
	}
	path := filepath.Join(t.TempDir(), "bg.png")
	if err := writePlaceholderBackground(path); err != nil {
		t.Fatal(err)
	}
	if !isImageFile(path) {
		t.Fatal("兜底背景应是可解码图片")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}
