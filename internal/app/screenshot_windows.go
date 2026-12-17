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

// VirtualScreenBounds 回传「虚拟桌面」全幅 (x, y, 宽, 高)——所有显示器的并集
// （多屏横跨），物理像素。单屏时等于该屏，多屏时横跨全部。
// 选区窗口要「整个荧幕」就放大到这个范围（2026-12-17：5120x1440 被
// display 0 的 90%x75% 开成小窗、偏左，改用虚拟桌面全幅）。
func VirtualScreenBounds() (int, int, int, int) {
	n := screenshot.NumActiveDisplays()
	if n < 1 {
		n = 1
	}
	first := true
	minX, minY, maxX, maxY := 0, 0, 0, 0
	for i := 0; i < n; i++ {
		b := screenshot.GetDisplayBounds(i)
		if first {
			minX, minY, maxX, maxY = b.Min.X, b.Min.Y, b.Max.X, b.Max.Y
			first = false
			continue
		}
		if b.Min.X < minX {
			minX = b.Min.X
		}
		if b.Min.Y < minY {
			minY = b.Min.Y
		}
		if b.Max.X > maxX {
			maxX = b.Max.X
		}
		if b.Max.Y > maxY {
			maxY = b.Max.Y
		}
	}
	if maxX <= minX || maxY <= minY {
		return DisplayBounds() // 枚不到：落回主显示器
	}
	return minX, minY, maxX-minX, maxY-minY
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

// captureVirtualScreenPNG 截「虚拟桌面全幅」（所有显示器并集），
// 回传 (base64 PNG, 宽, 高, 左上角 x/y)。多屏时含全部；单屏＝整屏。
// 左上角可能为负（副屏在主屏左侧时），选区窗口放置与裁切座标都要加这个偏移。
func captureVirtualScreenPNG() (string, int, int, int, int, error) {
	x, y, w, h := VirtualScreenBounds()
	img, err := screenshot.Capture(x, y, w, h)
	if err != nil {
		return "", 0, 0, 0, 0, fmt.Errorf("抓虚拟桌面失败: %v", err)
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return "", 0, 0, 0, 0, fmt.Errorf("PNG 编码失败: %v", err)
	}
	return base64.StdEncoding.EncodeToString(out.Bytes()), w, h, x, y, nil
}
