//go:build windows

// Package app — WebView2 殘留進程清理。
// 完全離開後 msedgewebview2.exe 樹（browser/renderer/GPU）不會自己退
// （taskkill 強殺必留孤兒；正常退出也可能殘留），兩條路清：
//   - 退出時 KillWebView2Descendants：殺「本程序」的 msedgewebview2 後代樹
//   - 啟動時 KillOrphanWebView2：殺「父 PID 已死」的孤兒（清舊 session 殘留）
// 兩者都只動 msedgewebview2.exe，不碰其他程式。
package app

import (
	"log"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	th32SnapProcess    = 2      // TH32CS_SNAPPROCESS
	invalidHandle      = ^uintptr(0)
	procTerminateRight = 0x0001 // PROCESS_TERMINATE
)

var (
	// 進程快照＋終止全在 kernel32（CreateToolhelp32Snapshot 無 W 後綴）
	k32                    = syscall.NewLazyDLL("kernel32.dll")
	procCreateSnapshot     = k32.NewProc("CreateToolhelp32Snapshot")
	procProcess32First     = k32.NewProc("Process32FirstW")
	procProcess32Next      = k32.NewProc("Process32NextW")
	procCloseHandle        = k32.NewProc("CloseHandle")
	procOpenProcess        = k32.NewProc("OpenProcess")
	procTerminateProcess   = k32.NewProc("TerminateProcess")
)

// procEntry32W 是 PROCESSENTRY32W（x/sys 未導出）。64 位 568 bytes：
// dwSize/cntUsage/th32ProcessID（3×DWORD）→ th32DefaultHeapID（ULONG_PTR，8 對齊）
// → th32ModuleID/cntThreads/th32ParentProcessID/pcPriClassBase/dwFlags → szExeFile[260]。
// 多一欄或少一欄 Sizeof 就會錯，Process32First 直接失敗。
type procEntry32W struct {
	DwSize            uint32
	CntUsage          uint32
	Th32ProcessID     uint32
	Th32DefaultHeapID uintptr
	Th32ModuleID      uint32
	Th32NumThreads    uint32
	Th32ParentPID     uint32
	PcPriorityClass   int32
	DwFlags           uint32
	SzExeFile         [260]uint16
}

type procInfo struct {
	ppid uint32
	name string
}

// snapshot 回全系統進程：pid → (父 pid、程序名小寫)。快照失敗回空 map。
func snapshot() map[uint32]procInfo {
	out := make(map[uint32]procInfo)
	h, _, _ := procCreateSnapshot.Call(th32SnapProcess, 0)
	if h == 0 || h == invalidHandle {
		return out
	}
	defer procCloseHandle.Call(h)
	var e procEntry32W
	e.DwSize = uint32(unsafe.Sizeof(e))
	if ok, _, _ := procProcess32First.Call(h, uintptr(unsafe.Pointer(&e))); ok == 0 {
		return out
	}
	for {
		out[e.Th32ProcessID] = procInfo{
			ppid: e.Th32ParentPID,
			name: strings.ToLower(syscall.UTF16ToString(e.SzExeFile[:])),
		}
		if ok, _, _ := procProcess32Next.Call(h, uintptr(unsafe.Pointer(&e))); ok == 0 {
			break
		}
	}
	return out
}

// killProcess 強制終止指定 PID（失敗只記 log，不炸）。
func killProcess(pid uint32) {
	h, _, _ := procOpenProcess.Call(procTerminateRight, 0, uintptr(pid))
	if h == 0 {
		log.Printf("[webview2] OpenProcess 失敗 PID=%d", pid)
		return
	}
	procTerminateProcess.Call(h, 1)
	procCloseHandle.Call(h)
	log.Printf("[webview2] 終止 PID=%d", pid)
}

// isWebView2 名稱是否 msedgewebview2.exe。
func isWebView2(name string) bool {
	return name == "msedgewebview2.exe"
}

// KillWebView2Descendants 殺 rootPID 子樹內所有 msedgewebview2.exe
// （退出時用：主程還活著、WebView2 樹還在，退前先清，避免留孤兒）。
func KillWebView2Descendants(rootPID uint32) {
	procs := snapshot()
	if len(procs) == 0 {
		log.Printf("[webview2] 快照失敗，跳過退出清理")
		return
	}
	children := make(map[uint32][]uint32)
	for pid, info := range procs {
		children[info.ppid] = append(children[info.ppid], pid)
	}
	// BFS 收 rootPID 全部後代
	seen := map[uint32]bool{rootPID: true}
	queue := []uint32{rootPID}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, ch := range children[cur] {
			if !seen[ch] {
				seen[ch] = true
				queue = append(queue, ch)
			}
		}
	}
	n := 0
	for pid := range seen {
		if pid != rootPID && isWebView2(procs[pid].name) {
			killProcess(pid)
			n++
		}
	}
	log.Printf("[webview2] 退出清理：root=%d 殺 %d 支 WebView2 後代", rootPID, n)
}

// KillOrphanWebView2 殺「父 PID 已死」的 msedgewebview2 孤兒（啟動時清舊 session 殘留）。
// 跨世代掃：WebView2 是樹（browser 的父是宿主 exe、renderers 的父是 browser），
// 殺完第一代 browser、下一輪 renderers 才變孤兒——最多 8 輪掃到清完。
func KillOrphanWebView2() {
	total := 0
	for round := 0; round < 8; round++ {
		procs := snapshot()
		if len(procs) == 0 {
			return
		}
		live := make(map[uint32]bool, len(procs))
		for pid := range procs {
			live[pid] = true
		}
		killed := 0
		for pid, info := range procs {
			if isWebView2(info.name) && !live[info.ppid] { // 父已死＝孤兒
				killProcess(pid)
				killed++
			}
		}
		total += killed
		if killed == 0 {
			break
		}
		time.Sleep(200 * time.Millisecond) // 等終止落地再掃下一輪
	}
	if total > 0 {
		log.Printf("[webview2] 啟動清理：殺 %d 支孤兒（跨世代）", total)
	}
}
