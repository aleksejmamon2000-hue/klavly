package main

import (
	"bytes"
	"errors"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"klavly/engine"
)

var (
	hookOK atomic.Bool
	spell  *winSpell
)

func status() map[string]any {
	return map[string]any{"hook": hookOK.Load(), "spell": spell != nil && spell.ru.Load()}
}

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`
const hkcu = 0x80000001

func autostart() bool {
	return call(pRegGetValue, hkcu, ptr(u16(runKey)), ptr(u16("Klavly")), 2, 0, 0, 0) == 0
}

func setAutostart(on bool) error {
	if !on {
		call(pRegDeleteKeyValue, hkcu, ptr(u16(runKey)), ptr(u16("Klavly")))
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	v, err := syscall.UTF16FromString(`"` + exe + `" --hidden`)
	if err != nil {
		return err
	}
	if r := call(pRegSetKeyValue, hkcu, ptr(u16(runKey)), ptr(u16("Klavly")), 1, ptr(&v[0]), uintptr(len(v)*2)); r != 0 {
		return errors.New("registry")
	}
	return nil
}

func alert(s string) { call(pMessageBox, 0, ptr(u16(s)), ptr(u16("Klavly")), 0x40) }

// openWindow открывает окно в режиме приложения Edge (он есть в любой Windows 10/11), иначе Chrome или обычный браузер.
func openWindow(a *App, u string) {
	if time.Now().UnixMilli()-a.seen.Load() < 5000 {
		if h := call(pFindWindow, 0, ptr(u16("Klavly"))); h != 0 {
			call(pShowWindow, h, 9)
			call(pSetForegroundWindow, h)
			return
		}
	}
	for _, v := range []string{"ProgramFiles(x86)", "ProgramFiles", "LocalAppData"} {
		for _, p := range []string{`Microsoft\Edge\Application\msedge.exe`, `Google\Chrome\Application\chrome.exe`} {
			exe := filepath.Join(os.Getenv(v), p)
			if _, err := os.Stat(exe); os.Getenv(v) == "" || err != nil {
				continue
			}
			cmd := exec.Command(exe, "--app="+u, "--user-data-dir="+filepath.Join(a.dir, "window"), "--window-size=1120,780", "--no-first-run", "--no-default-browser-check", "--disable-sync", "--disable-extensions")
			if cmd.Start() == nil {
				go func() { _ = cmd.Wait() }()
				return
			}
		}
	}
	call(pShellExecute, 0, ptr(u16("open")), ptr(u16(u)), 0, 0, 1)
}

type notifyIcon struct {
	size           uint32
	hwnd           uintptr
	id, flags, msg uint32
	icon           uintptr
	tip            [128]uint16
	state, mask    uint32
	info           [256]uint16
	ver            uint32
	title          [64]uint16
	infoFlags      uint32
	guid           guid
	balloon        uintptr
}

func main() {
	runtime.LockOSThread()
	call(pSetDpiCtx, ^uintptr(3)) // PER_MONITOR_AWARE_V2
	dir := filepath.Join(os.Getenv("APPDATA"), "Klavly")
	_ = os.MkdirAll(dir, 0o700)
	addrFile := filepath.Join(dir, "window.addr")

	_, _, e := pCreateMutex.Call(0, 0, ptr(u16("Local\\KlavlySingle")))
	if e == syscall.ERROR_ALREADY_EXISTS { // уже запущена — просим показать окно
		if b, err := os.ReadFile(addrFile); err == nil {
			if u, err := url.Parse(string(b)); err == nil {
				q, _ := http.NewRequest("POST", "http://"+u.Host+"/api/open", bytes.NewReader(nil))
				q.Header.Set("X-Key", u.Fragment)
				_, _ = (&http.Client{Timeout: 3 * time.Second}).Do(q)
			}
		}
		return
	}

	a := &App{dir: dir, eng: engine.New()}
	spell = newSpell()
	a.eng.Sp = spell
	a.mix = newMixer(dir)
	a.load()
	go a.saver()
	go func() { time.Sleep(time.Second); spell.Valid("привет", true); spell.Valid("hello", false) }() // разогреть словарь
	go runAudio(a.mix)

	ov := &Overlay{cmd: make(chan ovCmd, 16), app: a}
	fw := &focusWorker{ask: make(chan int64, 1), caret: make(chan caretJob, 8), app: a, ov: ov}
	kb := &Keyboard{app: a, fw: fw, session: map[string]bool{}}
	ov.shown = func(seq int64) {
		if fw.hintN.Load() == seq {
			kb.hintShown.Store(seq)
		} else {
			ov.hint.hide()
		}
	}
	go ov.run()
	go fw.runFocus()
	go fw.runCaret()
	go kb.watchMouse()

	var win string
	open := func() { openWindow(a, win) }
	win, err := a.serve(func() { open() })
	if err != nil {
		alert("Не удалось открыть окно программы: " + err.Error())
		return
	}
	_ = os.WriteFile(addrFile, []byte(win), 0o600)

	// скрытое окно для значка в трее
	inst := call(pGetModule, 0)
	const wmTray = 0x8001
	var hwnd uintptr
	icon := call(pLoadIcon, inst, 1)
	nid := notifyIcon{id: 1, flags: 1 | 2 | 4, msg: wmTray, icon: icon}
	nid.size = uint32(unsafe.Sizeof(nid))
	tip := func() {
		s := "Klavly — работает"
		if a.cfg.Load().Pause {
			s = "Klavly — на паузе"
		}
		nid.tip = [128]uint16{}
		copy(nid.tip[:127], syscall.StringToUTF16(s))
	}
	restart := uint32(call(pRegisterWindowMsg, ptr(u16("TaskbarCreated"))))
	proc := syscall.NewCallback(func(h uintptr, m uint32, wp, lp uintptr) uintptr {
		switch {
		case m == restart:
			tip()
			call(pShellNotifyIcon, 0, ptr(&nid))
		case m == wmTray && lp == 0x202: // левая кнопка
			go open()
		case m == wmTray && lp == 0x205:
			menu := call(pCreatePopupMenu)
			call(pAppendMenu, menu, 0, 1, ptr(u16("Открыть Klavly")))
			ps := "Поставить на паузу"
			if a.cfg.Load().Pause {
				ps = "Продолжить работу"
			}
			call(pAppendMenu, menu, 0, 2, ptr(u16(ps)))
			call(pAppendMenu, menu, 0x800, 0, 0)
			call(pAppendMenu, menu, 0, 3, ptr(u16("Выйти")))
			var p point
			call(pGetCursorPos, ptr(&p))
			call(pSetForegroundWindow, h)
			switch call(pTrackPopupMenu, menu, 0x100|0x2, uintptr(p.x), uintptr(p.y), 0, h, 0) {
			case 1:
				go open()
			case 2:
				a.mutate(func(c *Config) { c.Pause = !c.Pause })
				tip()
				call(pShellNotifyIcon, 1, ptr(&nid))
			case 3:
				call(pPostQuitMessage, 0)
			}
			call(pDestroyMenu, menu)
		case m == 0x8002, m == 0x11: // выход по просьбе окна или завершение сеанса
			a.flush()
			if m == 0x11 {
				return 1
			}
			call(pPostQuitMessage, 0)
		default:
			return call(pDefWindowProc, h, uintptr(m), wp, lp)
		}
		return 0
	})
	cls := u16("KlavlyTray")
	wc := wndClassEx{proc: proc, inst: inst, name: cls, icon: icon}
	wc.size = uint32(unsafe.Sizeof(wc))
	call(pRegisterClassEx, ptr(&wc))
	hwnd = call(pCreateWindowEx, 0, ptr(cls), 0, 0, 0, 0, 0, 0, 0, 0, inst, 0)
	nid.hwnd = hwnd
	tip()
	call(pShellNotifyIcon, 0, ptr(&nid))
	a.quit = func() { call(pPostMessage, hwnd, 0x8002, 0, 0) }

	hook := call(pSetWindowsHookEx, 13, syscall.NewCallback(func(code int32, wp uintptr, info *kbdll) uintptr {
		if code == 0 {
			if kb.onKey(info, wp == 0x100 || wp == 0x104) {
				return 1
			}
		}
		return call(pCallNextHookEx, 0, uintptr(code), wp, ptr(info))
	}), inst, 0)
	hookOK.Store(hook != 0)
	if hook == 0 {
		alert("Windows не разрешила следить за клавиатурой. Автозамена не будет работать; проверьте антивирус.")
	}
	if !strings.Contains(strings.Join(os.Args[1:], " "), "--hidden") {
		go open()
	}
	var m msgT
	for int32(call(pGetMessage, ptr(&m), 0, 0, 0)) > 0 {
		call(pTranslateMessage, ptr(&m))
		call(pDispatchMessage, ptr(&m))
	}
	call(pUnhookWindowsHookEx, hook)
	call(pShellNotifyIcon, 2, ptr(&nid))
	a.flush()
	_ = os.Remove(addrFile)
}

type waveHdr struct {
	data   uintptr
	n, rec uint32
	user   uintptr
	flags  uint32
	loops  uint32
	next   uintptr
	res    uintptr
}

// runAudio открывает звуковое устройство только на время звука и через пару секунд тишины отпускает его.
func runAudio(m *Mixer) {
	runtime.LockOSThread()
	const N, S = 4, 441
	ev := call(pCreateEvent, 0, 0, 0, 0)
	for range m.wake {
		fmtx := struct {
			tag, ch     uint16
			sps, bps    uint32
			align, bits uint16
			cb          uint16
		}{1, 1, rate, rate * 2, 2, 16, 0}
		var h uintptr
		if call(pWaveOutOpen, ptr(&h), 0xFFFFFFFF, ptr(&fmtx), ev, 0, 0x50000) != 0 {
			time.Sleep(time.Second)
			continue
		}
		bufs := make([][]int16, N)
		hdr := make([]waveHdr, N)
		var pin runtime.Pinner
		pin.Pin(&hdr[0])
		for i := range bufs {
			bufs[i] = make([]int16, S)
			pin.Pin(&bufs[i][0])
			hdr[i].data, hdr[i].n = ptr(&bufs[i][0]), S*2
			call(pWaveOutPrepare, h, ptr(&hdr[i]), unsafe.Sizeof(hdr[i]))
			hdr[i].flags |= 1
		}
		for quiet := 0; quiet < 250; {
			busy := false
			for i := range hdr {
				if atomic.LoadUint32(&hdr[i].flags)&1 != 0 {
					atomic.StoreUint32(&hdr[i].flags, hdr[i].flags&^1)
					if m.fill(bufs[i]) {
						quiet = 0
					} else {
						quiet++
					}
					call(pWaveOutWrite, h, ptr(&hdr[i]), unsafe.Sizeof(hdr[i]))
					busy = true
				}
			}
			if !busy {
				call(pWaitForSingle, ev, 50)
			}
		}
		call(pWaveOutReset, h)
		for i := range hdr {
			call(pWaveOutUnprep, h, ptr(&hdr[i]), unsafe.Sizeof(hdr[i]))
		}
		call(pWaveOutClose, h)
		pin.Unpin()
	}
}
