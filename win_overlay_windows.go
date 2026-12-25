package main

import (
	"math"
	"math/rand"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

type ovCmd struct {
	hint, fix, old string
	at             rect
	seq            int64
	hide           bool
}

// Overlay — прозрачное окно поверх всех: подсказка у курсора и анимация исправления. Не перехватывает мышь и фокус.
type Overlay struct {
	cmd   chan ovCmd
	app   *App
	hint  layer
	fx    layer
	mask  *textMask
	shown func(seq int64)
}

type layer struct {
	hwnd, dc, bmp uintptr
	w, h          int
	pix           []uint32
	vis           bool
}

func (l *layer) init(inst uintptr, cls *uint16) {
	const ex = 0x80000 | 0x20 | 0x8 | 0x80 | 0x08000000 // LAYERED TRANSPARENT TOPMOST TOOLWINDOW NOACTIVATE
	l.hwnd = call(pCreateWindowEx, ex, ptr(cls), 0, 0x80000000, 0, 0, 1, 1, 0, 0, inst, 0)
}

type bmi struct {
	size          uint32
	w, h          int32
	planes, bits  uint16
	comp, sz      uint32
	xp, yp        int32
	used, imp, _p uint32
}

func dib(w, h int) (dc, bmp uintptr, pix []uint32) {
	b := bmi{size: 40, w: int32(w), h: int32(-h), planes: 1, bits: 32}
	var bits unsafe.Pointer
	dc = call(pCreateCompatibleDC, 0)
	bmp = call(pCreateDIBSection, dc, ptr(&b), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 || bits == nil {
		return dc, 0, nil
	}
	call(pSelectObject, dc, bmp)
	return dc, bmp, unsafe.Slice((*uint32)(bits), w*h)
}

func (l *layer) resize(w, h int) bool {
	if w != l.w || h != l.h || l.bmp == 0 {
		if l.dc != 0 {
			call(pDeleteDC, l.dc)
			call(pDeleteObject, l.bmp)
		}
		l.dc, l.bmp, l.pix = dib(w, h)
		l.w, l.h = w, h
	}
	if l.pix == nil {
		return false
	}
	clear(l.pix)
	return true
}

func (l *layer) show(x, y int32) {
	p, sz, z := point{x, y}, size{int32(l.w), int32(l.h)}, point{}
	blend := uint32(255<<16 | 1<<24)
	call(pUpdateLayeredWindow, l.hwnd, 0, ptr(&p), ptr(&sz), l.dc, ptr(&z), 0, ptr(&blend), 2)
	if !l.vis {
		call(pShowWindow, l.hwnd, 4) // SW_SHOWNOACTIVATE
		l.vis = true
	}
}

func (l *layer) hide() {
	if l.vis {
		call(pShowWindow, l.hwnd, 0)
		l.vis = false
	}
}

// add накладывает цвет с прозрачностью (premultiplied BGRA).
func (l *layer) add(x, y int, r, g, b, a float64) {
	if x < 0 || y < 0 || x >= l.w || y >= l.h || a <= 0 {
		return
	}
	a = math.Min(a, 1)
	d := l.pix[y*l.w+x]
	f := func(sh uint, s float64) uint32 {
		return uint32(math.Min(255, s*a*255+float64(d>>sh&255)*(1-a)))
	}
	l.pix[y*l.w+x] = f(24, 1)<<24 | f(16, r)<<16 | f(8, g)<<8 | f(0, b)
}

type textMask struct {
	w, h int
	a    []float64
}

func fontOf(px int, weight int) uintptr {
	return call(pCreateFont, uintptr(int32(-px)), 0, 0, 0, uintptr(weight), 0, 0, 0, 1, 0, 0, 4, 0, ptr(u16("Segoe UI")))
}

func renderText(s string, px, weight int) *textMask {
	f := fontOf(px, weight)
	defer call(pDeleteObject, f)
	t, _ := syscall.UTF16FromString(s)
	n := uintptr(len(t) - 1)
	mdc := call(pCreateCompatibleDC, 0)
	call(pSelectObject, mdc, f)
	var sz size
	call(pGetTextExtent, mdc, ptr(&t[0]), n, ptr(&sz))
	call(pDeleteDC, mdc)
	w, h := int(sz.w)+4, int(sz.h)+2
	if w > 2000 || h > 400 {
		return nil
	}
	dc, bmp, pix := dib(w, h)
	if pix == nil {
		call(pDeleteDC, dc)
		return nil
	}
	old := call(pSelectObject, dc, f)
	call(pSetTextColor, dc, 0xFFFFFF)
	call(pSetBkMode, dc, 1)
	call(pTextOut, dc, 1, 0, ptr(&t[0]), n)
	m := &textMask{w, h, make([]float64, w*h)}
	for i, p := range pix {
		m.a[i] = float64(p>>8&255) / 255
	}
	call(pSelectObject, dc, old)
	call(pDeleteDC, dc)
	call(pDeleteObject, bmp)
	return m
}

func (l *layer) text(m *textMask, x, y int, r, g, b, a float64) {
	if m == nil {
		return
	}
	for j := 0; j < m.h; j++ {
		for i := 0; i < m.w; i++ {
			if v := m.a[j*m.w+i]; v > 0 {
				l.add(x+i, y+j, r, g, b, v*a)
			}
		}
	}
}

func rrect(px, py, x, y, w, h, r float64) float64 { // расстояние со знаком до скруглённого прямоугольника
	dx := math.Abs(px-x-w/2) - w/2 + r
	dy := math.Abs(py-y-h/2) - h/2 + r
	return math.Hypot(math.Max(dx, 0), math.Max(dy, 0)) + math.Min(math.Max(dx, dy), 0) - r
}

func hsl(h, s, l float64) (float64, float64, float64) {
	f := func(n float64) float64 {
		k := math.Mod(n+h/30+24, 12)
		return l - s*math.Min(l, 1-l)*math.Max(-1, math.Min(math.Min(k-3, 9-k), 1))
	}
	return f(0), f(8), f(4)
}

type spark struct{ x, y, vx, vy, life, hue float64 }

type fxRun struct {
	start  time.Time
	w, h   float64 // слово
	pad    float64
	at     point
	old    *textMask
	new    *textMask
	sparks []spark
}

func (o *Overlay) run() {
	runtime.LockOSThread()
	inst := call(pGetModule, 0)
	cls := u16("KlavlyOverlay")
	wc := wndClassEx{proc: pDefWindowProc.Addr(), inst: inst, name: cls}
	wc.size = uint32(unsafe.Sizeof(wc))
	call(pRegisterClassEx, ptr(&wc))
	o.hint.init(inst, cls)
	o.fx.init(inst, cls)
	var cur *fxRun
	pump := func() {
		var m msgT
		for call(pPeekMessage, ptr(&m), 0, 0, 0, 1) != 0 {
			call(pTranslateMessage, ptr(&m))
			call(pDispatchMessage, ptr(&m))
		}
	}
	idle := time.NewTicker(500 * time.Millisecond)
	for {
		if cur != nil {
			select {
			case c := <-o.cmd:
				cur = o.handle(c, cur)
			case <-time.After(15 * time.Millisecond):
			}
			if cur != nil && !o.frame(cur) {
				o.fx.hide()
				cur = nil
			}
		} else {
			select {
			case c := <-o.cmd:
				cur = o.handle(c, cur)
			case <-idle.C:
			}
		}
		pump()
	}
}

func (o *Overlay) handle(c ovCmd, cur *fxRun) *fxRun {
	cfg := o.app.cfg.Load()
	switch {
	case c.hide:
		o.hint.hide()
	case c.hint != "":
		o.drawHint(c, cfg)
	case c.fix != "" && !cfg.Eco && cfg.Anim.Kind != "none":
		h := float64(c.at.b - c.at.t)
		px := int(h * .72)
		r := &fxRun{start: time.Now(), h: h, new: renderText(c.fix, px, 400)}
		if r.new == nil {
			return cur
		}
		if cfg.Anim.Kind == "ghost" {
			r.old = renderText(c.old, px, 400)
		}
		r.w = float64(r.new.w)
		r.pad = math.Ceil(h * (.6 + 1.6*cfg.Anim.Size))
		// ширина пробела после слова ≈ 0.28 кегля; точную верстку чужого окна узнать нельзя
		r.at = point{int32(float64(c.at.l) - r.w - float64(px)*.28 - r.pad), int32(float64(c.at.t) - r.pad)}
		if cfg.Anim.Kind == "sparks" {
			for i := 0; i < 14+int(26*cfg.Anim.Size); i++ {
				r.sparks = append(r.sparks, spark{r.pad + rand.Float64()*r.w, r.pad + h*(.3+.4*rand.Float64()),
					(rand.Float64() - .5) * h * 3, -rand.Float64() * h * 2.6, .5 + rand.Float64()*.5, rand.Float64()*2 - 1})
			}
		}
		return r
	}
	return cur
}

func (o *Overlay) drawHint(c ovCmd, cfg *Config) {
	h := int(c.at.b - c.at.t)
	px := max(13, min(34, h*72/100))
	t := renderText(c.hint, px, 400)
	kname := "Tab"
	if cfg.Hint.Key == "right" {
		kname = "→"
	}
	k := renderText(kname, max(10, px*62/100), 600)
	if t == nil || k == nil {
		return
	}
	pad := px * 55 / 100
	W, H := t.w+k.w+pad*2+pad*3/4, t.h+px/3
	if !o.hint.resize(W+2, H+2) {
		return
	}
	bg, fg, edge := .07, 1.0, .42
	if cfg.Theme == "light" {
		bg, fg, edge = .98, .08, .72
	}
	for y := 0; y < H+2; y++ {
		for x := 0; x < W+2; x++ {
			d := rrect(float64(x)+.5, float64(y)+.5, 1, 1, float64(W), float64(H), float64(H)/2)
			o.hint.add(x, y, bg, bg, bg+.005, .94*clamp(.5-d))
			o.hint.add(x, y, edge, edge, edge, clamp(1-math.Abs(d+.6)))
		}
	}
	o.hint.text(t, 1+pad, (H+2-t.h)/2, fg, fg, fg, 1)
	o.hint.text(k, 1+pad+t.w+pad*3/4, (H+2-k.h)/2, fg, fg, fg, .5)
	o.hint.show(c.at.r+3, c.at.t-int32(H+2-h)/2)
	o.shown(c.seq)
}

func clamp(v float64) float64 { return math.Max(0, math.Min(1, v)) }

func (o *Overlay) frame(r *fxRun) bool {
	c := o.app.cfg.Load().Anim
	dur := math.Max(.15, c.Speed)
	t := time.Since(r.start).Seconds() / dur
	if t >= 1 {
		return false
	}
	W, H := int(r.w+2*r.pad), int(r.h+2*r.pad)
	if W*H > 1400*400 {
		return false
	}
	if !o.fx.resize(W, H) {
		return false
	}
	env := math.Sin(math.Pi*math.Sqrt(t)) * c.Bright
	col := func(u float64, up float64) (float64, float64, float64) { // u: −1…1 от середины слова
		return hsl(c.Hue+u*c.Spread*90, c.Sat, math.Min(.97, .62+(1-c.Sat)*.35+up))
	}
	ty := int(r.pad + (r.h-float64(r.new.h))/2)
	switch c.Kind {
	case "glow", "blik":
		soft := r.h * (.25 + .9*c.Size)
		for y := 0; y < H; y++ {
			for x := 0; x < W; x++ {
				d := rrect(float64(x), float64(y), r.pad+r.h*.15, r.pad+r.h*.3, math.Max(r.w-r.h*.3, 2), r.h*.4, r.h*.2)
				a := math.Exp(-math.Pow(math.Max(d, 0)/soft, 2)*4) * .5 * env
				u := (float64(x) - r.pad) / r.w
				if c.Kind == "blik" {
					q := (u - (t*1.5 - .25)) / .16
					a = math.Exp(-math.Pow(math.Max(d, 0)/soft, 2)*5) * math.Exp(-q*q) * .85 * c.Bright
				}
				if a > .004 {
					R, G, B := col(u*2-1, 0)
					o.fx.add(x, y, R, G, B, a)
				}
			}
		}
	case "wave":
		for x := int(r.pad); x < W-int(r.pad); x++ {
			u := (float64(x) - r.pad) / r.w
			q := (u - (t*1.6 - .3)) / .3
			a := math.Exp(-q*q) * c.Bright
			yy := r.pad + r.h*1.02 + math.Sin(u*14-t*16)*r.h*.12*(.4+c.Size)*math.Exp(-q*q)
			R, G, B := col(u*2-1, 0)
			for y := int(yy) - 6; y <= int(yy)+6; y++ {
				d := math.Abs(float64(y) - yy)
				o.fx.add(x, y, R, G, B, a*(clamp(1.6-d)+.25*math.Exp(-d*d/9)))
			}
		}
	case "ghost":
		R, G, B := col(0, 0)
		k := 1 - math.Pow(1-t, 2)
		o.fx.text(r.old, int(r.pad), ty-int(k*r.h*(.5+c.Size)), R, G, B, (1-t)*.75*c.Bright)
	case "sparks":
		s := t * dur
		for _, p := range r.sparks {
			l := 1 - t/p.life
			if l <= 0 {
				continue
			}
			x, y := p.x+p.vx*s, p.y+p.vy*s+r.h*4*s*s
			rad := r.h * .05 * (1 + 2*c.Size) * (.4 + l)
			R, G, B := col(p.hue, 0)
			for j := int(y - rad*3); j <= int(y+rad*3); j++ {
				for i := int(x - rad*3); i <= int(x+rad*3); i++ {
					d := math.Hypot(float64(i)-x, float64(j)-y) / rad
					o.fx.add(i, j, R, G, B, l*c.Bright*(clamp(1.4-d)+.3*math.Exp(-d*d/2)))
				}
			}
		}
	}
	o.fx.show(r.at.x, r.at.y)
	return true
}
