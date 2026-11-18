//go:build cgo

package main

// ioslib.go — 供 iOS App 通过 c-archive 调用的导出接口（符号名与 WBServer.m 对齐）。

/*
#include <stdlib.h>
#include <stdint.h>
*/
import "C"

import "unsafe"

//export WBG_Start
func WBG_Start(cpath *C.char, port C.int) C.int {
	if err := Start(C.GoString(cpath), int(port)); err != nil {
		logf("启动失败：%v", err)
		return 0
	}
	return 1
}

//export WBG_Stop
func WBG_Stop() {
	Stop()
}

//export WBG_Port
func WBG_Port() C.int {
	return C.int(currentPort())
}

// WBG_LastError transfers ownership of a fresh allocation to the caller.
// The Go side never retains or frees the returned pointer.
//
//export WBG_LastError
func WBG_LastError() *C.char {
	return C.CString(LastErrorText())
}

//export WBG_RuntimeGeneration
func WBG_RuntimeGeneration() C.uint64_t { return C.uint64_t(CurrentGeneration()) }

//export WBG_Uptime
func WBG_Uptime() C.int64_t {
	return C.int64_t(UptimeSeconds())
}

//export WBG_Free
func WBG_Free(p *C.char) {
	C.free(unsafe.Pointer(p))
}

//export WBG_SetLogFD
func WBG_SetLogFD(fd C.int) {
	AttachLog(int(fd))
}

//export WBG_State
func WBG_State() C.int {
	// 直接透传 Go 生命周期状态机：0 Stopped / 1 Starting / 2 Running / 3 Stopping。
	// State() 只取 svcMu 快照，不会阻塞 Stop 的 join 屏障，因此可在停止过程中安全轮询。
	return C.int(State())
}

func main() {}
