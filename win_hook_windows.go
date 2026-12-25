package main

import (
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode"
	"unsafe"

	"klavly/engine"
)

const magic = 0x4B4C4156 // метка собственных нажатий

const (
	vkBack, vkTab, vkReturn, vkShift, vkCapital, vkEscape, vkSpace = 0x08, 0x09, 0x0D, 0x10, 0x14, 0x1B, 0x20
	vkRight, vkLShift, vkRShift                                    = 0x27, 0xA0, 0xA1
)

type lastFix struct {
	before, after string // строка до и после, дополняются по мере набора
	word          string
	toRu, toEn    bool
	fresh         bool // после исправления ещё ничего не набрано
}

// Keyboard живёт в одном потоке — в обработчике клавиатурного хука.
type Keyboard struct {
	app *App
	fw  *focusWorker

	line    string
	start   bool // начало строки — точно начало предложения
	last    *lastFix
	fg      uintptr
	exe     string
	exeOK   bool
	checked time.Time
	askSeq  int64

	held       [256]bool
	shiftAt    time.Time
	shiftClean bool
	tapAt      time.Time
	hint       string
	hintSeq    int64
	hintShown  atomic.Int64
	session    map[string]bool

	hasLine atomic.Bool
	clicked atomic.Bool
}

var (
	seenMu  sync.Mutex
	seenSet = map[string]bool{}
)

func seenApps() []string {
	seenMu.Lock()
	defer seenMu.Unlock()
	o := []string{}
	for k := range seenSet {
		o = append(o, k)
	}
	sort.Strings(o)
	return o
}

func down(vk uintptr) bool { return call(pGetAsyncKeyState, vk)&0x8000 != 0 }

// watchMouse замечает щелчки, после которых курсор мог переехать. Работает, только пока есть что сбрасывать.
func (k *Keyboard) watchMouse() {
	for range time.Tick(25 * time.Millisecond) {
		if k.hasLine.Load() && (down(1) || down(2)) {
			k.clicked.Store(true)
			if k.hintShown.Load() != 0 {
				k.hintShown.Store(0)
				k.fw.hintN.Add(1)
				k.fw.ov.cmd <- ovCmd{hide: true}
			}
		}
	}
}

func (k *Keyboard) reset(start bool) {
	k.line, k.last, k.start = "", nil, start
	k.hasLine.Store(true) // следим за щелчками и для пустой строки, чтобы сбросить start
	k.hideHint()
}

func (k *Keyboard) hideHint() {
	if k.hint != "" {
		k.hint = ""
		k.hintSeq = k.fw.hintN.Add(1)
		k.hintShown.Store(0)
		select {
		case k.fw.ov.cmd <- ovCmd{hide: true}:
		default:
		}
	}
}

func (k *Keyboard) window() {
	w := call(pGetForegroundWindow)
	if w == k.fg && time.Since(k.checked) < 2*time.Second {
		return
	}
	if w != k.fg {
		k.reset(false)
		k.fg = w
		k.exe = exeOf(w)
	}
	k.checked = time.Now()
	k.exeOK = k.exe != "" && !k.fullscreenBlocked(w)
}

func exeOf(w uintptr) string {
	var pid uint32
	call(pGetWindowThreadPID, w, ptr(&pid))
	h := call(pOpenProcess, 0x1000, 0, uintptr(pid))
	if h == 0 {
		return ""
	}
	defer call(pCloseHandle, h)
	b := make([]uint16, 1024)
	n := uint32(len(b))
	if call(pQueryImageName, h, 0, ptr(&b[0]), ptr(&n)) == 0 {
		return ""
	}
	return strings.ToLower(filepath.Base(syscall.UTF16ToString(b[:n])))
}

func (k *Keyboard) fullscreenBlocked(w uintptr) bool {
	var st int32
	if call(pUserNotifState, ptr(&st)) == 0 && st == 3 { // игра в полноэкранном Direct3D
		return true
	}
	if k.app.cfg.Load().Full {
		return false
	}
	var r rect
	mi := monitorInfo{}
	mi.size = uint32(unsafe.Sizeof(mi))
	call(pGetWindowRect, w, ptr(&r))
	call(pGetMonitorInfo, call(pMonitorFromWindow, w, 2), ptr(&mi))
	return r == mi.mon
}

func focusLayout() uintptr {
	h := call(pGetForegroundWindow)
	if g, ok := guiInfo(); ok && g.focus != 0 {
		h = g.focus
	}
	return call(pGetKeyboardLayout, call(pGetWindowThreadPID, h, 0))
}

func isPasswordEdit() bool {
	g, ok := guiInfo()
	if !ok || g.focus == 0 {
		return false
	}
	b := make([]uint16, 64)
	n := call(pGetClassName, g.focus, ptr(&b[0]), 64)
	if !strings.Contains(strings.ToLower(syscall.UTF16ToString(b[:n])), "edit") {
		return false
	}
	return call(pGetWindowLongPtr, g.focus, ^uintptr(15))&0x20 != 0 // GWL_STYLE & ES_PASSWORD
}

func (k *Keyboard) char(vk, scan uint32, hkl uintptr) string {
	var st [256]byte
	if down(vkShift) {
		st[vkShift] = 0x80
	}
	if call(pGetKeyState, vkCapital)&1 != 0 {
		st[vkCapital] = 1
	}
	b := make([]uint16, 8)
	n := int32(call(pToUnicodeEx, uintptr(vk), uintptr(scan), ptr(&st[0]), ptr(&b[0]), 8, 4, hkl))
	if n <= 0 {
		return ""
	}
	return syscall.UTF16ToString(b[:n])
}

// onKey возвращает true, если нажатие надо проглотить.
func (k *Keyboard) onKey(e *kbdll, isDown bool) bool {
	if e.flags&0x10 != 0 { // синтетический ввод: свой и чужой
		return false
	}
	vk := e.vk & 255
	c := k.app.cfg.Load()
	repeat := isDown && k.held[vk]
	k.held[vk] = isDown
	if vk == vkLShift || vk == vkRShift || vk == vkShift {
		return k.shift(isDown, repeat, c)
	}
	if !isDown {
		return false
	}
	k.shiftClean, k.tapAt = false, time.Time{}
	k.window()
	if !repeat && k.exeOK && !c.Pause {
		if vk == vkSpace || vk == vkReturn {
			k.app.mix.play("low")
		} else {
			k.app.mix.play("key")
		}
	}
	if k.clicked.Swap(false) {
		k.reset(false)
	}
	if c.Pause || !k.exeOK || k.app.ownActive() {
		if k.line != "" {
			k.reset(false)
		}
		return false
	}
	switch {
	case vk >= 0xA2 && vk <= 0xA5, vk == 0x11, vk == 0x12, vk == 0x5B, vk == 0x5C, vk == vkCapital, vk == 0x90, vk == 0x91, vk >= 0x70 && vk <= 0x87, vk >= 0xAD && vk <= 0xB7:
		return false // модификаторы, F-клавиши, громкость
	}
	if down(0x11) || down(0x12) || down(0x5B) || down(0x5C) {
		k.reset(false)
		return false
	}
	if in := k.fw.info.Load(); k.line != "" && in != nil && in.seq == k.askSeq && in.password {
		k.line, k.last = "", nil
		k.hideHint()
		return false
	}
	switch vk {
	case vkBack:
		return k.back(c)
	case vkTab, vkRight:
		if k.hint != "" && k.hintShown.Load() == k.hintSeq && (vk == vkTab) == (c.Hint.Key != "right") && !down(vkShift) {
			k.accept(c)
			return true
		}
		k.reset(false)
		return false
	case vkReturn:
		sw := false
		if c.Undo.Enter && k.line != "" && k.allowed() {
			sw = k.fix("", vkReturn, c)
		}
		k.reset(true)
		return sw
	case vkSpace:
		k.hideHint()
		if k.line == "" || !k.allowed() {
			if k.line != "" {
				k.line += " "
				k.typed(" ")
			}
			return false
		}
		return k.fix(" ", 0, c)
	}
	if vk >= 0x21 && vk <= 0x2E || vk == vkEscape || vk == 0x5D {
		k.reset(false)
		return false
	}
	hkl := focusLayout()
	s := k.char(e.vk, e.scan, hkl)
	if s == "" || s[0] < 32 {
		return false
	}
	if l := hkl & 0x3FF; l != 0x19 && l != 0x09 { // только русская и английская раскладки
		if k.line != "" {
			k.reset(false)
		}
		return false
	}
	if k.line == "" {
		k.askSeq = time.Now().UnixNano()
		select {
		case k.fw.ask <- k.askSeq:
		default:
		}
	}
	k.line += s
	k.typed(s)
	if r := []rune(k.line); len(r) > 400 {
		cut := string(r[len(r)-250:])
		if i := strings.IndexByte(cut, ' '); i >= 0 {
			k.line, k.start, k.last = cut[i+1:], false, nil
		}
	}
	k.suggest(c)
	return false
}

func (k *Keyboard) typed(s string) {
	if k.last != nil {
		k.last.before += s
		k.last.after += s
		k.last.fresh = false
	}
}

func (k *Keyboard) allowed() bool {
	// пока не выяснили, не пароль ли это, ничего не делаем (но ждём не дольше полутора секунд)
	if in := k.fw.info.Load(); in == nil || in.seq != k.askSeq {
		if time.Since(time.Unix(0, k.askSeq)) < 1500*time.Millisecond {
			return false
		}
	}
	seenMu.Lock()
	if len(seenSet) < 60 {
		seenSet[k.exe] = true
	}
	seenMu.Unlock()
	return k.app.allowed(k.exe) && !isPasswordEdit()
}

func (k *Keyboard) lineStart() bool {
	if k.start {
		return true
	}
	in := k.fw.info.Load()
	return in != nil && in.seq == k.askSeq && in.empty
}

// fix проверяет последнее слово; если надо исправить — печатает замену и то, что было нажато.
func (k *Keyboard) fix(sep string, vk uint16, c *Config) bool {
	i := strings.LastIndexByte(k.line, ' ') + 1
	word := k.line[i:]
	if word == "" {
		k.line += sep
		k.typed(sep)
		return false
	}
	low := strings.ToLower(strings.TrimFunc(word, unicode.IsPunct))
	if k.session[low] {
		k.line += sep
		k.typed(sep)
		return false
	}
	f := k.app.eng.Process(k.line, k.lineStart())
	if f.Text == k.line {
		k.line += sep
		k.typed(sep)
		return false
	}
	var extra []keyInput
	if f.Kind == "twocaps" && call(pGetKeyState, vkCapital)&1 != 0 {
		extra = append(extra, press(vkCapital)...)
	}
	if vk != 0 {
		extra = append(extra, press(vk)...)
	}
	if !replace(k.line, f.Text+sep, extra) {
		k.line += sep
		return false
	}
	k.last = &lastFix{before: k.line + sep, after: f.Text + sep, word: low, toRu: f.ToRu, toEn: f.ToEn, fresh: true}
	saved := 2 * len([]rune(word)) // стереть и набрать заново
	nw := f.Text[strings.LastIndexByte(f.Text, ' ')+1:]
	k.line = f.Text + sep
	k.app.countFix(saved)
	k.app.mix.play("fix")
	if c.Switch {
		if f.ToRu {
			switchLayout(0x19)
		} else if f.ToEn {
			switchLayout(0x09)
		}
	}
	if vk == 0 {
		select {
		case k.fw.caret <- caretJob{fix: nw, old: word}:
		default:
		}
	}
	return true
}

func (k *Keyboard) undo() bool {
	l := k.last
	if l == nil || l.after != k.line {
		return false
	}
	if !replace(l.after, l.before, nil) {
		return false
	}
	k.line, k.last = l.before, nil
	k.session[l.word] = true
	if k.app.cfg.Load().Switch {
		if l.toRu {
			switchLayout(0x09)
		} else if l.toEn {
			switchLayout(0x19)
		}
	}
	go k.app.countUndo(l.word)
	return true
}

func (k *Keyboard) back(c *Config) bool {
	k.hideHint()
	if c.Undo.Backspace && k.last != nil && k.last.fresh && k.undo() {
		return true
	}
	if r := []rune(k.line); len(r) > 0 {
		k.line = string(r[:len(r)-1])
	} else {
		k.start = false
	}
	k.last = nil
	return false
}

func (k *Keyboard) shift(isDown, repeat bool, c *Config) bool {
	now := time.Now()
	if isDown {
		if !repeat {
			k.shiftAt, k.shiftClean = now, true
		}
		return false
	}
	if !k.shiftClean || now.Sub(k.shiftAt) > 300*time.Millisecond {
		k.tapAt = time.Time{}
		return false
	}
	k.shiftClean = false
	if now.Sub(k.tapAt) > 450*time.Millisecond {
		k.tapAt = now
		return false
	}
	k.tapAt = time.Time{}
	k.window()
	if c.Pause || !k.exeOK || k.app.ownActive() || k.clicked.Load() || !k.app.allowed(k.exe) {
		return false
	}
	if c.Undo.Shift && k.undo() {
		return false
	}
	if c.Undo.Swap && k.line != "" { // ничего не исправляли — меняем раскладку последнего слова
		t := strings.TrimRight(k.line, " ")
		i := strings.LastIndexByte(t, ' ') + 1
		if t[i:] != "" {
			nw := k.line[:i] + engine.Swap(t[i:]) + k.line[len(t):]
			if replace(k.line, nw, nil) {
				k.line, k.last = nw, nil
				k.hideHint()
				if c.Switch {
					if strings.IndexFunc(nw[i:], func(r rune) bool { return r >= 'а' && r <= 'я' || r >= 'А' && r <= 'Я' }) >= 0 {
						switchLayout(0x19)
					} else {
						switchLayout(0x09)
					}
				}
			}
		}
	}
	return false
}

func (k *Keyboard) suggest(c *Config) {
	h := ""
	if c.Hint.On && k.allowed() {
		h = k.app.eng.Hint(k.line, max(2, c.Hint.Min))
	}
	if h == "" {
		k.hideHint()
		return
	}
	k.hint = h
	k.hintSeq = k.fw.hintN.Add(1)
	select {
	case k.fw.caret <- caretJob{hint: h, seq: k.hintSeq}:
	default:
		k.hideHint()
	}
}

func (k *Keyboard) accept(c *Config) {
	h := k.hint
	if c.Hint.Space {
		h += " "
	}
	n := len([]rune(k.hint))
	k.hideHint()
	if send(typeText(h)) {
		k.line += h
		k.typed(h)
		k.app.stat(func(s *Stats) { s.Hints++; s.Keys += n - 1 })
	}
}

// ---------- отправка нажатий ----------

func press(vk uint16) []keyInput {
	return []keyInput{{typ: 1, vk: vk, extra: magic}, {typ: 1, vk: vk, flags: 2, extra: magic}}
}

func typeText(s string) (o []keyInput) {
	for _, u := range syscall.StringToUTF16(s) {
		if u != 0 {
			o = append(o, keyInput{typ: 1, scan: u, flags: 4, extra: magic}, keyInput{typ: 1, scan: u, flags: 4 | 2, extra: magic})
		}
	}
	return
}

// replace стирает только отличающийся хвост и печатает новый.
func replace(old, nw string, extra []keyInput) bool {
	a, b := []rune(old), []rune(nw)
	p := 0
	for p < len(a) && p < len(b) && a[p] == b[p] {
		p++
	}
	var in []keyInput
	for i := p; i < len(a); i++ {
		in = append(in, press(vkBack)...)
	}
	in = append(in, typeText(string(b[p:]))...)
	return send(append(in, extra...))
}

func send(in []keyInput) bool {
	if len(in) == 0 {
		return true
	}
	return call(pSendInput, uintptr(len(in)), ptr(&in[0]), unsafe.Sizeof(in[0])) == uintptr(len(in))
}

// switchLayout просит активное окно перейти на раскладку нужного языка, если она установлена.
func switchLayout(primary uintptr) {
	var l [32]uintptr
	n := call(pGetKeyboardLayoutLst, 32, ptr(&l[0]))
	for i := uintptr(0); i < n; i++ {
		if l[i]&0x3FF == primary {
			h := call(pGetForegroundWindow)
			if g, ok := guiInfo(); ok && g.focus != 0 {
				h = g.focus
			}
			call(pPostMessage, h, 0x50, 0, l[i]) // WM_INPUTLANGCHANGEREQUEST
			return
		}
	}
}
