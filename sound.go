package main

import (
	"encoding/binary"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"sync"
)

const rate = 44100

type voice struct {
	buf       []float32
	pos, step float64
	gain      float32
}

// Mixer смешивает короткие звуки. Сами звуки синтезируются, записей чужих клавиатур внутри нет.
type Mixer struct {
	dir  string
	mu   sync.Mutex
	v    []voice
	c    *Config
	bank [][]float32
	key  string
	bell []float32
	wake chan struct{}
}

func newMixer(dir string) *Mixer {
	return &Mixer{dir: dir, wake: make(chan struct{}, 1), bell: synthBell()}
}

func (m *Mixer) configure(c *Config) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.c = c
	m.bank = m.make(c.Sound.Profile, c.Sound.Len)
}

func (m *Mixer) make(profile string, length float64) [][]float32 {
	if profile == "custom" {
		if b, err := os.ReadFile(filepath.Join(m.dir, "custom.pcm")); err == nil && len(b) > 200 {
			f := make([]float32, len(b)/2)
			n := int(float64(len(f)) * (.3 + .7*length))
			for i := range f {
				f[i] = float32(int16(binary.LittleEndian.Uint16(b[i*2:]))) / 32768
				if k := n - i; k < 400 {
					f[i] *= float32(math.Max(0, float64(k)/400))
				}
			}
			return [][]float32{f[:n]}
		}
		profile = "juicy"
	}
	out := make([][]float32, 5)
	for i := range out {
		out[i] = synth(profile, length, int64(i+1))
	}
	return out
}

type prof struct {
	body, bodyDec   float64 // низ корпуса
	noise, noiseDec float64 // шум удара
	cut             float64 // срез фильтра
	ping, pingF     float64 // звон пружины
	click           float64 // второй щелчок
	delay           float64
}

var profs = map[string]prof{
	"juicy":   {150, .05, .9, .012, .22, .05, 1900, .35, .018},
	"creamy":  {190, .035, .5, .008, .12, 0, 0, .15, .02},
	"deep":    {85, .09, .6, .02, .08, 0, 0, .2, .03},
	"crisp":   {260, .015, 1, .005, .55, .08, 3100, .25, .009},
	"quiet":   {170, .025, .25, .008, .07, 0, 0, .08, .015},
	"mech":    {210, .03, .9, .009, .38, .16, 2650, .55, .014},
	"clicky":  {240, .02, .8, .005, .7, .3, 4200, .95, .008},
	"typer":   {120, .06, 1, .02, .5, .28, 1450, .9, .035},
	"button":  {420, .014, .5, .004, .4, .1, 1250, .6, .045},
	"bubbles": {0, 0, 0, 0, 0, 0, 0, 0, 0},
}

func synth(name string, length float64, seed int64) []float32 {
	p, ok := profs[name]
	if !ok {
		p, name = profs["juicy"], "juicy"
	}
	r := rand.New(rand.NewSource(seed))
	k := .5 + length
	n := int(rate * .22 * k)
	o := make([]float64, n)
	j := func(v float64) float64 { return v * (1 + (r.Float64()-.5)*.12) }
	if name == "bubbles" {
		f0, ph := j(420), 0.0
		for i := range o {
			t := float64(i) / rate
			ph += 2 * math.Pi * f0 * (1 + 9*t/k) / rate
			o[i] = math.Sin(ph) * math.Min(1, t/.003) * math.Exp(-t/(.028*k))
		}
	} else {
		body, pf := j(p.body), j(p.pingF)
		lp, lp2 := 0.0, 0.0
		hit := func(at, amp float64) {
			s := int(at * rate)
			for i := s; i < n; i++ {
				t := float64(i-s) / rate
				lp += p.cut * (r.Float64()*2 - 1 - lp)
				lp2 += p.cut * (lp - lp2)
				v := p.noise * lp2 * 2.2 * math.Exp(-t/(p.noiseDec*k))
				v += .9 * math.Sin(2*math.Pi*body*t*(1-.8*t)) * math.Exp(-t/(p.bodyDec*k))
				v += p.ping * math.Sin(2*math.Pi*pf*t) * math.Exp(-t/(.03*k))
				o[i] += amp * v * math.Min(1, t/.0006)
			}
		}
		hit(0, 1)
		if p.click > 0 {
			hit(j(p.delay), p.click)
		}
	}
	return norm(o, .8)
}

func synthBell() []float32 {
	o := make([]float64, rate*7/10)
	for i := range o {
		t := float64(i) / rate
		for h, a := range map[float64]float64{1568: 1, 2349: .5, 3951: .25} {
			o[i] += a * math.Sin(2*math.Pi*h*t) * math.Exp(-t*(3+h/500))
		}
		o[i] *= math.Min(1, t/.004)
	}
	return norm(o, .35)
}

func norm(o []float64, to float64) []float32 {
	mx := 1e-9
	for _, v := range o {
		mx = math.Max(mx, math.Abs(v))
	}
	f := make([]float32, len(o))
	for i, v := range o {
		e := math.Min(1, float64(len(o)-i)/300)
		f[i] = float32(v / mx * to * e)
	}
	return f
}

// play: kind — "key", "low" (пробел и Enter) или "fix".
func (m *Mixer) play(kind string) {
	m.mu.Lock()
	c := m.c
	if c == nil || kind == "fix" && !c.Sound.Fix || kind != "fix" && !c.Sound.On {
		m.mu.Unlock()
		return
	}
	v := m.voice(kind)
	if len(m.v) > 24 {
		m.v = m.v[1:]
	}
	m.v = append(m.v, v)
	m.mu.Unlock()
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *Mixer) voice(kind string) voice {
	s := m.c.Sound
	g := float32(s.Vol * s.Vol)
	if kind == "fix" {
		return voice{m.bell, 0, 1, g}
	}
	step := math.Pow(2, (s.Pitch-.5)*1.4+(rand.Float64()-.5)*s.Life*.5)
	if kind == "low" && s.Low {
		step *= .74
	}
	g *= float32(1 - rand.Float64()*s.Life*.5)
	return voice{m.bank[rand.Intn(len(m.bank))], 0, step, g}
}

// fill заполняет буфер; false — играть больше нечего.
func (m *Mixer) fill(out []int16) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	keep := m.v[:0]
	mixb := make([]float32, len(out))
	for _, v := range m.v {
		for i := range mixb {
			k := int(v.pos)
			if k+1 >= len(v.buf) {
				break
			}
			fr := float32(v.pos - float64(k))
			mixb[i] += (v.buf[k]*(1-fr) + v.buf[k+1]*fr) * v.gain
			v.pos += v.step
		}
		if int(v.pos)+1 < len(v.buf) {
			keep = append(keep, v)
		}
	}
	m.v = keep
	for i, x := range mixb {
		out[i] = int16(math.Tanh(float64(x)) * 32000)
	}
	return len(keep) > 0
}

// wav — предпрослушивание в окне программы.
func (m *Mixer) wav(c *Config, kind string) []byte {
	t := &Mixer{dir: m.dir, bell: m.bell, c: c}
	t.bank = t.make(c.Sound.Profile, c.Sound.Len)
	t.v = []voice{t.voice(kind)}
	pcm := []int16{}
	b := make([]int16, 441)
	for more := true; more && len(pcm) < rate*3; {
		more = t.fill(b)
		pcm = append(pcm, b...)
	}
	h := make([]byte, 44, 44+len(pcm)*2)
	copy(h, "RIFF")
	le := binary.LittleEndian
	le.PutUint32(h[4:], uint32(36+len(pcm)*2))
	copy(h[8:], "WAVEfmt ")
	le.PutUint32(h[16:], 16)
	le.PutUint16(h[20:], 1)
	le.PutUint16(h[22:], 1)
	le.PutUint32(h[24:], rate)
	le.PutUint32(h[28:], rate*2)
	le.PutUint16(h[32:], 2)
	le.PutUint16(h[34:], 16)
	copy(h[36:], "data")
	le.PutUint32(h[40:], uint32(len(pcm)*2))
	for _, s := range pcm {
		h = le.AppendUint16(h, uint16(s))
	}
	return h
}
