package main

import (
	"runtime"
	"sync/atomic"
	"time"
	"unsafe"
)

// focusInfo — что известно о поле ввода. Запрашивается в отдельном потоке, чтобы не тормозить клавиши.
type focusInfo struct {
	seq      int64
	password bool
	empty    bool // поле было пустым в начале набора
}

type caretJob struct {
	hint string
	fix  string
	old  string
	seq  int64
}

type focusWorker struct {
	ask   chan int64
	caret chan caretJob
	info  atomic.Pointer[focusInfo]
	hintN atomic.Int64 // номер последней актуальной подсказки
	app   *App
	ov    *Overlay
}

func (f *focusWorker) runFocus() {
	runtime.LockOSThread()
	call(pCoInitializeEx, 0, 0)
	uia := createCOM(&guid{0xff48dba4, 0x60ef, 0x4201, [8]byte{0xaa, 0x87, 0x54, 0x10, 0x3e, 0xef, 0x59, 0x4e}},
		&guid{0x30cbe57d, 0xd9d0, 0x452a, [8]byte{0xab, 0x13, 0x7a, 0xc5, 0xac, 0x48, 0x25, 0xee}})
	for seq := range f.ask {
		in := focusInfo{seq: seq}
		var el uintptr
		if uia != 0 && !failed(com(uia, 8, ptr(&el))) && el != 0 { // GetFocusedElement
			var pw, ct int32
			if !failed(com(el, 35, ptr(&pw))) { // CurrentIsPassword
				in.password = pw != 0
			}
			com(el, 21, ptr(&ct))            // CurrentControlType
			if !in.password && ct == 50004 { // Edit
				var pat, bs uintptr
				if !failed(com(el, 16, 10002, ptr(&pat))) && pat != 0 { // ValuePattern
					if !failed(com(pat, 4, ptr(&bs))) { // CurrentValue: нужна только длина
						in.empty = bs == 0 || call(pSysStringLen, bs) <= 2
						if bs != 0 {
							call(pSysFreeString, bs)
						}
					}
					release(pat)
				}
			}
			release(el)
		}
		f.info.Store(&in)
	}
}

func (f *focusWorker) runCaret() {
	runtime.LockOSThread()
	call(pCoInitializeEx, 0, 0)
	for j := range f.caret {
		time.Sleep(22 * time.Millisecond) // дать программе сдвинуть курсор
		if j.hint != "" && f.hintN.Load() != j.seq {
			continue
		}
		r, ok := caretRect()
		if j.hint != "" {
			if !ok {
				r = fallbackRect()
			}
			if f.hintN.Load() == j.seq {
				f.ov.cmd <- ovCmd{hint: j.hint, at: r, seq: j.seq}
			}
		} else if ok {
			f.ov.cmd <- ovCmd{fix: j.fix, old: j.old, at: r}
		}
	}
}

func guiInfo() (guiThreadInfo, bool) {
	g := guiThreadInfo{}
	g.size = uint32(unsafe.Sizeof(g))
	ok := call(pGetGUIThreadInfo, 0, ptr(&g)) != 0
	return g, ok
}

func caretRect() (rect, bool) {
	g, ok := guiInfo()
	if !ok {
		return rect{}, false
	}
	if g.caret != 0 && g.rc.b-g.rc.t > 4 {
		p, q := point{g.rc.l, g.rc.t}, point{g.rc.r, g.rc.b}
		call(pClientToScreen, g.caret, ptr(&p))
		call(pClientToScreen, g.caret, ptr(&q))
		return rect{p.x, p.y, q.x, q.y}, true
	}
	h := g.focus
	if h == 0 {
		h = g.active
	}
	if h == 0 {
		return rect{}, false
	}
	// браузеры и программы на Electron сообщают курсор через MSAA
	iid := guid{0x618736e0, 0x3c3d, 0x11cf, [8]byte{0x81, 0x0c, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}
	var acc uintptr
	if failed(call(pAccFromWindow, h, uintptr(uint32(0xFFFFFFF8)), ptr(&iid), ptr(&acc))) || acc == 0 {
		return rect{}, false
	}
	defer release(acc)
	v := [3]uint64{3, 0, 0} // VARIANT{VT_I4, CHILDID_SELF}
	var x, y, w, hh int32
	if failed(com(acc, 22, ptr(&x), ptr(&y), ptr(&w), ptr(&hh), ptr(&v))) || hh < 5 || hh > 300 {
		return rect{}, false
	}
	return rect{x, y, x + w, y + hh}, true
}

func fallbackRect() rect { // курсор не найден — подсказка внизу активного окна
	var r rect
	call(pGetWindowRect, call(pGetForegroundWindow), ptr(&r))
	x := (r.l + r.r) / 2
	return rect{x, r.b - 90, x + 1, r.b - 66}
}
