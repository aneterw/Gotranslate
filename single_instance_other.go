//go:build !windows

package main

// 非 Windows：無單實例鎖，一律放行。
func acquireSingleInstance() bool { return true }
func releaseSingleInstance()     {}
