//go:build windows

package app

import (
	"sort"
	"strings"
	"syscall"
	"unsafe"
)

var (
	dwriteProc = syscall.NewLazyDLL("dwrite.dll").NewProc("DWriteCreateFactory")
	localeProc = syscall.NewLazyDLL("kernel32.dll").NewProc("GetUserDefaultLocaleName")
	coInitProc = syscall.NewLazyDLL("ole32.dll").NewProc("CoInitializeEx")
)

type winGuid struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

var iidIDWriteFactory = winGuid{
	Data1: 0xb859ee5a, Data2: 0xd838, Data3: 0x4b5b,
	Data4: [8]byte{0xa2, 0xe8, 0x1a, 0xdc, 0x7d, 0x93, 0xdb, 0x48},
}

func comRelease(obj uintptr) {
	if obj == 0 {
		return
	}
	vtbl := *(*uintptr)(unsafe.Pointer(obj))
	syscall.SyscallN((*(*[256]uintptr)(unsafe.Pointer(vtbl)))[2], obj)
}

func comCall(obj uintptr, idx int, args ...uintptr) uintptr {
	vtbl := *(*uintptr)(unsafe.Pointer(obj))
	fn := (*(*[256]uintptr)(unsafe.Pointer(vtbl)))[idx]
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{obj}, args...)...)
	return r
}

func dwLocalizedName(names, localePtr uintptr) string {
	var idx uint32
	var exists int32
	enw, _ := syscall.UTF16PtrFromString("en-US")
	comCall(names, 4, uintptr(unsafe.Pointer(enw)), uintptr(unsafe.Pointer(&idx)), uintptr(unsafe.Pointer(&exists)))
	if exists == 0 {
		comCall(names, 4, localePtr, uintptr(unsafe.Pointer(&idx)), uintptr(unsafe.Pointer(&exists)))
		if exists == 0 {
			idx = 0
		}
	}
	var slen uint32
	if hr := comCall(names, 7, uintptr(idx), uintptr(unsafe.Pointer(&slen))); hr != 0 {
		return ""
	}
	if slen == 0 {
		return ""
	}
	buf := make([]uint16, slen+1)
	comCall(names, 8, uintptr(idx), uintptr(unsafe.Pointer(&buf[0])), uintptr(slen+1))
	return syscall.UTF16ToString(buf)
}

// ListFontsDirectWrite lists installed font families via DirectWrite (localized names, Word/Excel style).
func ListFontsDirectWrite() []string {
	coInitProc.Call(0, 2)

	localeBuf := make([]uint16, 86)
	localePtr := uintptr(0)
	if l, _, _ := localeProc.Call(uintptr(unsafe.Pointer(&localeBuf[0])), 86); l > 0 {
		localePtr = uintptr(unsafe.Pointer(&localeBuf[0]))
	}

	var factory uintptr
	if hr, _, _ := dwriteProc.Call(1, uintptr(unsafe.Pointer(&iidIDWriteFactory)), uintptr(unsafe.Pointer(&factory))); hr != 0 || factory == 0 {
		return nil
	}
	defer comRelease(factory)

	var collection uintptr
	if hr := comCall(factory, 3, uintptr(unsafe.Pointer(&collection)), 0); hr != 0 || collection == 0 {
		return nil
	}
	defer comRelease(collection)

	count := uint32(comCall(collection, 3))

	out := make([]string, 0, count)
	for i := uint32(0); i < count; i++ {
		var family uintptr
		if hr := comCall(collection, 4, uintptr(i), uintptr(unsafe.Pointer(&family))); hr != 0 || family == 0 {
			continue
		}
		var names uintptr
		if hr2 := comCall(family, 6, uintptr(unsafe.Pointer(&names))); hr2 != 0 || names == 0 {
			comRelease(family)
			continue
		}
		name := dwLocalizedName(names, localePtr)
		comRelease(names)
		comRelease(family)
		if name == "" || strings.HasPrefix(name, "@") {
			continue
		}
		name = strings.TrimPrefix(name, "永")
		if name == "" {
			continue
		}
		out = append(out, name)
	}

	sort.Strings(out)
	return out
}