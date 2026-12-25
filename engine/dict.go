// Package engine — «мозг» Klavly: словари и правила исправления. Не зависит от Windows.
package engine

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"io"
	"math"
	"math/bits"
	"sort"
	"strings"
)

//go:embed data/ru.gz
var ruGz []byte

//go:embed data/en.gz
var enGz []byte

//go:embed data/yo.gz
var yoGz []byte

//go:embed data/names.gz
var namesGz []byte

//go:embed data/typos.gz
var typosGz []byte

//go:embed data/freq.gz
var freqGz []byte

func unz(b []byte) string {
	r, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		panic(err)
	}
	s, err := io.ReadAll(r)
	if err != nil {
		panic(err)
	}
	return string(s)
}

type entry struct {
	r []rune
	w string
	s float64
	m uint64 // какие буквы есть
}

type lang struct {
	tier   map[string]uint8 // слово → 0..3 (насколько оно ходовое); 0 — только как имя собственное
	score  map[string]float64
	first  map[rune][]entry // для поиска опечаток
	sorted []string         // для подсказок
	bi     map[[2]rune]float64
	suf    map[string]int // частые окончания
}

type Dict struct {
	ru, en *lang
	yo     map[string]string
	names  map[string]string
	typos  map[string]string
	freq   map[string]int
}

func newLang(src string, freq map[string]int) *lang {
	lines := strings.Split(src, "\n")
	l := &lang{tier: make(map[string]uint8, len(lines)), score: map[string]float64{}, first: map[rune][]entry{}, bi: map[[2]rune]float64{}, suf: map[string]int{}}
	uni := map[rune]float64{}
	for _, ln := range lines {
		i := strings.LastIndexByte(ln, ' ')
		if i < 0 {
			continue
		}
		w, t := ln[:i], ln[i+1]-'0'
		l.tier[w] = t
		if t == 0 {
			continue
		}
		s := float64(t)
		if r, ok := freq[w]; ok {
			s = 5 + 4*math.Exp(-float64(r)/250)
		}
		l.score[w] = s
		rs := []rune(w)
		l.first[rs[0]] = append(l.first[rs[0]], entry{rs, w, s, mask(rs)})
		if t >= 2 && len(rs) >= 5 {
			l.suf[string(rs[len(rs)-3:])]++
		}
		l.sorted = append(l.sorted, w)
		p := '^'
		for _, c := range rs {
			l.bi[[2]rune{p, c}] += s
			uni[p] += s
			p = c
		}
		l.bi[[2]rune{p, '$'}] += s
		uni[p] += s
	}
	for k, v := range l.bi {
		l.bi[k] = math.Log(v / uni[k[0]])
	}
	sort.Strings(l.sorted)
	return l
}

// plaus — насколько буквосочетания похожи на слово языка (средний логарифм, ближе к 0 — лучше).
func (l *lang) plaus(w string) float64 {
	p, sum, n := '^', 0.0, 0.0
	for _, c := range w + "$" {
		v, ok := l.bi[[2]rune{p, c}]
		if !ok {
			v = -9
		}
		sum += v
		n++
		p = c
	}
	return sum / n
}

func Load() *Dict {
	d := &Dict{yo: map[string]string{}, names: map[string]string{}, typos: map[string]string{}, freq: map[string]int{}}
	for i, w := range strings.Fields(unz(freqGz)) {
		d.freq[w] = i
	}
	enf := map[string]int{}
	for i, w := range strings.Fields("the to and a of i you is it in that for on this are be with have not was my what we can your so if do me just like will good know no get all but how out at up about go now time see one want they there when need think more thanks please hello hi yes really work today could would should make here love back who from some been had were than then other people because very right") {
		enf[w] = i
	}
	d.ru = newLang(unz(ruGz), d.freq)
	d.en = newLang(unz(enGz), enf)
	for _, w := range strings.Fields(unz(yoGz)) {
		d.yo[strings.ReplaceAll(w, "ё", "е")] = w
	}
	for _, w := range strings.Fields(unz(namesGz)) {
		d.names[strings.ToLower(w)] = w
	}
	for _, l := range strings.Split(unz(typosGz), "\n") {
		if a, b, ok := strings.Cut(l, "="); ok {
			d.typos[a] = b
		}
	}
	return d
}

func (d *Dict) ruKnown(w string) bool {
	if d.ru.tier[w] > 0 || d.names[w] != "" {
		return true
	}
	if i := strings.IndexByte(w, '-'); i > 0 { // составные через дефис
		return d.ruKnown(w[:i]) && d.ruKnown(w[i+1:])
	}
	for _, p := range []string{"-то", "-нибудь", "-ка"} {
		if strings.HasSuffix(w, p) && d.ru.tier[strings.TrimSuffix(w, p)] > 0 {
			return true
		}
	}
	return false
}

func (d *Dict) enKnown(w string) bool {
	return d.en.tier[strings.TrimSuffix(w, "'s")] > 0 || contractions[w]
}

var contractions = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields("i'm don't can't won't it's that's i'll i've i'd you're we're they're isn't aren't didn't doesn't wasn't couldn't wouldn't shouldn't let's what's he's she's haven't hasn't you'll we'll there's") {
		m[w] = true
	}
	return m
}()

// ---------- раскладки ----------

const enKeys = "`qwertyuiop[]asdfghjkl;'zxcvbnm,./~QWERTYUIOP{}ASDFGHJKL:\"ZXCVBNM<>?@#$^&"
const ruKeys = "ёйцукенгшщзхъфывапролджэячсмитьбю.ЁЙЦУКЕНГШЩЗХЪФЫВАПРОЛДЖЭЯЧСМИТЬБЮ,\"№;:?"

var en2ru, ru2en = func() (map[rune]rune, map[rune]rune) {
	a, b := map[rune]rune{}, map[rune]rune{}
	e, r := []rune(enKeys), []rune(ruKeys)
	for i := range e {
		a[e[i]] = r[i]
		if _, ok := b[r[i]]; !ok {
			b[r[i]] = e[i]
		}
	}
	return a, b
}()

func conv(s string, m map[rune]rune) string {
	return strings.Map(func(c rune) rune {
		if v, ok := m[c]; ok {
			return v
		}
		return c
	}, s)
}

// Swap переводит текст в другую раскладку, определяя направление по буквам.
func Swap(s string) string {
	if hasCyr(s) {
		return conv(s, ru2en)
	}
	return conv(s, en2ru)
}

func isCyr(c rune) bool {
	return c >= 'а' && c <= 'я' || c >= 'А' && c <= 'Я' || c == 'ё' || c == 'Ё'
}
func isLat(c rune) bool    { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }
func hasCyr(s string) bool { return strings.IndexFunc(s, isCyr) >= 0 }
func hasLat(s string) bool { return strings.IndexFunc(s, isLat) >= 0 }

// ---------- опечатки ----------

var rowsRu = []string{"йцукенгшщзхъ", "фывапролджэ", "ячсмитьбю"}
var rowsEn = []string{"qwertyuiop", "asdfghjkl", "zxcvbnm"}

type pt struct{ x, y float64 }

var keyPos = func() map[rune]pt {
	m := map[rune]pt{}
	for _, rows := range [][]string{rowsRu, rowsEn} {
		for y, r := range rows {
			for x, c := range []rune(r) {
				m[c] = pt{float64(x) + []float64{0, .3, .8}[y], float64(y)}
			}
		}
	}
	return m
}()

func near(a, b rune) bool {
	p, ok1 := keyPos[a]
	q, ok2 := keyPos[b]
	return ok1 && ok2 && math.Hypot(p.x-q.x, p.y-q.y) < 1.5
}

var soundPairs = map[[2]rune]bool{}

func init() {
	for _, p := range []string{"оа", "еи", "ие", "ея", "ыи", "тд", "дт", "зс", "сз", "гк", "вф", "пб", "бп", "жш", "шщ", "еэ", "ёо", "её", "йи", "ьъ"} {
		r := []rune(p)
		soundPairs[[2]rune{r[0], r[1]}] = true
		soundPairs[[2]rune{r[1], r[0]}] = true
	}
}

// dist — взвешенное расстояние Дамерау — Левенштейна с ограничением lim.
func dist(a, b []rune, lim float64) float64 {
	n, m := len(a), len(b)
	var buf [3][40]float64
	if m >= 39 || n >= 39 {
		return 99
	}
	pp, p, c := &buf[0], &buf[1], &buf[2]
	for j := 0; j <= m; j++ {
		p[j] = float64(j)
	}
	for i := 1; i <= n; i++ {
		c[0] = float64(i)
		best := c[0]
		for j := 1; j <= m; j++ {
			sub := 0.0
			if a[i-1] != b[j-1] {
				sub = 1.1
				if near(a[i-1], b[j-1]) || soundPairs[[2]rune{a[i-1], b[j-1]}] {
					sub = .8
				}
				if a[i-1] == 'е' && b[j-1] == 'ё' {
					sub = .05
				}
			}
			del, ins := 1.0, 1.0
			if i > 1 && a[i-1] == a[i-2] { // лишняя удвоенная
				del = .7
			}
			if j > 1 && b[j-1] == b[j-2] { // пропущенная удвоенная
				ins = .7
			}
			v := math.Min(p[j-1]+sub, math.Min(p[j]+del, c[j-1]+ins))
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] && a[i-1] != a[i-2] {
				v = math.Min(v, pp[j-2]+.6)
			}
			c[j] = v
			if v < best {
				best = v
			}
		}
		if best > lim+.7 {
			return 99
		}
		pp, p, c = p, c, pp
	}
	return p[m]
}

func mask(r []rune) (m uint64) {
	for _, c := range r {
		if c == 'ё' {
			c = 'е'
		}
		m |= 1 << (uint(c) & 63)
	}
	return
}

type cand struct {
	w string
	v float64
}

func (l *lang) cands(w string, lim float64) (a, b cand) {
	r := []rune(w)
	a.v, b.v = -99, -99
	wm := mask(r)
	try := func(first rune, extra float64) {
		for _, e := range l.first[first] {
			if d := len(e.r) - len(r); d > 2 || d < -2 || lim < 1.4 && (d > 1 || d < -1) || bits.OnesCount64(e.m^wm) > int(2*lim) {
				continue
			}
			ds := dist(r, e.r, lim-extra)
			if ds+extra > lim || ds == 0 {
				continue
			}
			v := e.s - 5*(ds+extra)
			if v > a.v {
				if strings.ReplaceAll(a.w, "ё", "е") != strings.ReplaceAll(e.w, "ё", "е") {
					b = a
				}
				a = cand{e.w, v}
			} else if v > b.v && strings.ReplaceAll(a.w, "ё", "е") != strings.ReplaceAll(e.w, "ё", "е") {
				b = cand{e.w, v}
			}
		}
	}
	try(r[0], 0)
	if len(r) > 3 { // первая буква тоже могла пострадать, но это редкость
		seen := map[rune]bool{r[0]: true}
		for c := range l.first {
			if !seen[c] && (c == r[1] || near(c, r[0])) {
				try(c, .15)
			}
		}
	}
	return
}
