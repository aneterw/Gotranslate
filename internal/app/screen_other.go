//go:build !windows

package app

// workAreaLogicalHeight：非 Windows 平台不設限（回 0）。
func workAreaLogicalHeight() int {
	return 0
}
