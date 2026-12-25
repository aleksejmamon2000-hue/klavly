package main

import "unsafe"

// Размеры структур Windows x64: при несовпадении программа не соберётся.
var (
	_ = [1]int{}[unsafe.Sizeof(keyInput{})-40]
	_ = [1]int{}[unsafe.Sizeof(msgT{})-48]
	_ = [1]int{}[unsafe.Sizeof(guiThreadInfo{})-72]
	_ = [1]int{}[unsafe.Sizeof(notifyIcon{})-976]
	_ = [1]int{}[unsafe.Sizeof(wndClassEx{})-80]
	_ = [1]int{}[unsafe.Sizeof(waveHdr{})-48]
	_ = [1]int{}[unsafe.Sizeof(monitorInfo{})-40]
	_ = [1]int{}[unsafe.Sizeof(kbdll{})-24]
)
