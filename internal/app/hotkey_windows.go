//go:build windows

// Package app — 全域快捷鍵（Win32 RegisterHotKey）。
// 免建視窗：hWnd=0 時 WM_HOTKEY 送「呼叫端執行緒」訊息佇列，
// 故掛一支 LockOSThread 專屬執行緒：GetMessage 建佇列 → RegisterHotKey →
// GetMessage 迴圈收 WM_HOTKEY → 回調。改快捷鍵＝先 Unregister 再重註冊。
package app

import (
	"log"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	goruntime "runtime"
)

const (
	wmHotKey    = 0x0312
	modAlt      = 0x1
	modCtrl     = 0x2
	modShift    = 0x4
	modWin      = 0x8
	modNoRepeat = 0x4000
)

var hotkeyUser32 = syscall.NewLazyDLL("user32.dll")

var (
	procRegisterHotKey   = hotkeyUser32.NewProc("RegisterHotKey")
	procUnregisterHotKey = hotkeyUser32.NewProc("UnregisterHotKey")
	procPeekMessageW     = hotkeyUser32.NewProc("PeekMessageW")
	procTranslateMsg     = hotkeyUser32.NewProc("TranslateMessage")
	procDispatchMsg      = hotkeyUser32.NewProc("DispatchMessageW")
)

const pmRemove = 0x01

// hotkeyMsg 是 Win32 MSG。
type hotkeyMsg struct {
	Hwnd   uintptr
	Msg    uint32
	WParam uintptr
	LParam uintptr
	Time   uint32
	PtX    int32
	PtY    int32
}

// parseHotkeySpec 解「Alt+=」式字串 → (modifiers, virtualKey)。
// 支援 Alt/Ctrl/Shift/Win（可多、順序任意）＋一個主鍵（=、-、A-Z、0-9、F1-F12）。
func parseHotkeySpec(spec string) (mods, vk uint32, ok bool) {
	s := strings.ToUpper(strings.TrimSpace(spec))
	if s == "" {
		return 0, 0, false
	}
	for _, pair := range []struct {
		name string
		flag uint32
	}{{"WIN", modWin}, {"CTRL", modCtrl}, {"SHIFT", modShift}, {"ALT", modAlt}} {
		if strings.HasPrefix(s, pair.name+"+") {
			mods |= pair.flag
			s = s[len(pair.name)+1:]
		}
	}
	if s == "" {
		return 0, 0, false // 沒有主鍵
	}
	switch s {
	case "=":
		vk = 0xBB // VK_OEM_PLUS（= 鍵）
	case "-":
		vk = 0xBD // VK_OEM_MINUS
	case ",":
		vk = 0xBC // VK_OEM_COMMA
	case ";":
		vk = 0xBA // VK_OEM_SEMICOLON
	case "'":
		vk = 0x27 // VK_OEM_1（' 鍵）
	default:
		if r := []rune(s); len(r) == 1 {
			c := r[0]
			if c >= 'A' && c <= 'Z' {
				vk = 0x41 + uint32(c-'A') // VK_A..VK_Z
			} else if c >= '0' && c <= '9' {
				vk = 0x30 + uint32(c-'0') // VK_0..VK_9
			} else {
				return 0, 0, false
			}
		} else if m, _ := regexp.MatchString(`^F([1-9]|1[0-2])$`, s); m {
			n, _ := strconv.Atoi(s[1:])
			vk = 0x70 + uint32(n-1) // VK_F1..VK_F12
		} else {
			return 0, 0, false
		}
	}
	if mods == 0 {
		return 0, 0, false // 要求帶修正鍵，免誤觸
	}
	return mods | modNoRepeat, vk, true
}

// hotkeyThread 專屬執行緒：所有 Win32 熱鍵呼叫（Register/Unregister）都在此
// 執行緒做（hWnd=0 的熱鍵綁定「註冊端」執行緒，跨執行緒 Unregister 會殘留）。
// 命令經 cmdCh 派發：update＝unregister 舊＋register 新；stop＝unregister 全部＋退出。
// PeekMessage 輪詢收 WM_HOTKEY（每 10ms），兼顧 stop 即時性與 CPU。
func hotkeyThread(st *HotkeyState, initial map[uint32]string, onHotkey func(id uint32)) {
	goruntime.LockOSThread()
	defer goruntime.UnlockOSThread()
	var m hotkeyMsg
	// PeekMessage 建立本 thread 訊息佇列（hWnd=0 熱鍵前置）。
	procPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 0)

	var registered []struct {
		id, mods, vk uint32
	}
	// register 先解全部舊的再套新的（在同一執行緒，免跨執行緒殘留）。
	register := func(specs map[uint32]string) {
		for _, r := range registered {
			procUnregisterHotKey.Call(0, uintptr(r.id), uintptr(r.mods), uintptr(r.vk))
		}
		registered = nil
		for id, spec := range specs {
			mods, vk, ok := parseHotkeySpec(spec)
			if !ok {
				log.Printf("[hotkey] 無法解析 %q（id=%d），跳過", spec, id)
				continue
			}
			if ok2, _, _ := procRegisterHotKey.Call(0, uintptr(id), uintptr(mods), uintptr(vk)); ok2 != 0 {
				registered = append(registered, struct {
					id, mods, vk uint32
				}{id, mods, vk})
				log.Printf("[hotkey] 註冊 id=%d mods=0x%x vk=0x%x", id, mods, vk)
			} else {
				log.Printf("[hotkey] 註冊失敗 id=%d mods=0x%x vk=0x%x err=%v（可能被其他程式佔用）", id, mods, vk, syscall.GetLastError())
			}
		}
	}
	register(initial)

	for {
		select {
		case cmd := <-st.cmdCh:
			switch cmd.action {
			case "update":
				register(cmd.specs)
			case "stop":
				for _, r := range registered {
					procUnregisterHotKey.Call(0, uintptr(r.id), uintptr(r.mods), uintptr(r.vk))
				}
				log.Printf("[hotkey] 已全數解註冊")
				close(st.stop)
				return
			}
		default:
		}
		for {
			ret, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, pmRemove)
			if ret == 0 {
				break
			}
			if m.Msg == wmHotKey {
				onHotkey(uint32(m.WParam))
			}
			_, _, _ = procTranslateMsg.Call(uintptr(unsafe.Pointer(&m)))
			_, _, _ = procDispatchMsg.Call(uintptr(unsafe.Pointer(&m)))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// HotkeyState 是熱鍵執行緒句柄。
type HotkeyState struct {
	cmdCh   chan hotkeyCmd
	stop    chan struct{}
	mu      sync.Mutex
	stopped bool
}

// hotkeyCmd 是送給熱鍵執行緒的命令。
type hotkeyCmd struct {
	action string
	specs  map[uint32]string
}

// StartHotkeys 起熱鍵執行緒並註冊 specs（id → "Alt+=" 式字串）。
func StartHotkeys(specs map[uint32]string, onHotkey func(id uint32)) *HotkeyState {
	st := &HotkeyState{cmdCh: make(chan hotkeyCmd, 4), stop: make(chan struct{})}
	go hotkeyThread(st, specs, onHotkey)
	return st
}

// UpdateHotkeys 在熱鍵執行緒上重註冊新 specs（改快捷鍵用，免跨執行緒殘留）。
func (s *HotkeyState) UpdateHotkeys(specs map[uint32]string) {
	if s == nil {
		return
	}
	s.cmdCh <- hotkeyCmd{action: "update", specs: specs}
}

// StopHotkeys 解註冊並結束執行緒（等執行緒確認解註冊完成）。
func (s *HotkeyState) StopHotkeys() {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return
	}
	s.stopped = true
	s.mu.Unlock()
	s.cmdCh <- hotkeyCmd{action: "stop"}
	<-s.stop
}
