//go:build windows

// Package app — 内建截屏：kbinani/screenshot 抓主显示器整屏（不含本 APP 自身，
// 截前由 BeginScreenShot 先隐藏窗口）。免 Windows 剪取工具、免 C 工具链。
// 2026-12-16：自写 GDI BitBlt 在 5120x1440 高分辨率下尺寸/方向出错
//（图被挤边、像旋转），改用 kbinani/screenshot（处理 DPI 与多监视器）。
package app

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image/png"

	"github.com/kbinani/screenshot"
)

// DisplayBounds 回传主显示器的 (x, y, 宽, 高)，物理像素。
// 供 BeginScreenShot 决定选区窗口要放大到多大。
func DisplayBounds() (int, int, int, int) {
	b := screenshot.GetDisplayBounds(0)
	return b.Min.X, b.Min.Y, b.Dx(), b.Dy()
}

// captureScreenPNG 截主显示器整屏，回传 (base64 PNG, 宽, 高)。
func captureScreenPNG() (string, int, int, error) {
	img, err := screenshot.CaptureDisplay(0)
	if err != nil {
		return "", 0, 0, fmt.Errorf("kbinani/screenshot 抓屏失败: %v", err)
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return "", 0, 0, fmt.Errorf("PNG 编码失败: %v", err)
	}
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	return base64.StdEncoding.EncodeToString(out.Bytes()), w, h, nil
}
