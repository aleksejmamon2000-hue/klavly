package engine

import (
	"strings"
	"sync"
	"unicode"
)

// Speller — внешняя проверка (на Windows это системный словарь). Может отсутствовать.
type Speller interface {
	// Valid сообщает, есть ли слово в словаре; ok=false — словарь недоступен.
	Valid(word string, ru bool) (valid, ok bool)
}

type Rules struct {
	Mode     string            `json:"mode"` // soft | balance | bold
	Typos    bool              `json:"typos"`
	Layout   bool              `json:"layout"`
	Split    bool              `json:"split"`
	Spaces   bool              `json:"spaces"`
	Names    bool              `json:"names"`
	Sentence bool              `json:"sentence"`
	TwoCaps  bool              `json:"twoCaps"`
	Commas   bool              `json:"commas"`
	Endings  bool              `json:"endings"`
	Yo       bool              `json:"yo"`
	Double   bool              `json:"double"`
	Abbr     bool              `json:"abbr"` // готовые сокращения
	Short    map[string]string `json:"short"`
	Mine     []string          `json:"mine"`
	Never    []string          `json:"never"`
}

func DefaultRules() Rules {
	return Rules{Mode: "balance", Typos: true, Layout: true, Split: true, Spaces: true, Names: true, Sentence: true,
		TwoCaps: true, Commas: true, Endings: true, Yo: true, Double: true, Short: map[string]string{}, Mine: []string{}, Never: []string{}}
}

type Engine struct {
	D  *Dict
	Sp Speller

	mu    sync.RWMutex
	r     Rules
	mine  map[string]string
	never map[string]bool
}

func New() *Engine {
	e := &Engine{D: Load()}
	e.SetRules(DefaultRules())
	return e
}

func (e *Engine) SetRules(r Rules) {
	m, n := map[string]string{}, map[string]bool{}
	for _, w := range r.Mine {
		m[strings.ToLower(w)] = w
	}
	for _, w := range r.Never {
		n[strings.ToLower(w)] = true
	}
	e.mu.Lock()
	e.r, e.mine, e.never = r, m, n
	e.mu.Unlock()
}

type Fix struct {
	Text  string `json:"text"`  // вся строка после исправления
	Kind  string `json:"kind"`  // чем исправлено (последнее сработавшее правило)
	ToRu  bool   `json:"toRu"`  // надо переключить раскладку на русскую
	ToEn  bool   `json:"toEn"`  // …на английскую
	Words int    `json:"words"` // сколько слов затронуто
}

var abbrs = map[string]string{
	"спс": "спасибо", "пж": "пожалуйста", "пжлст": "пожалуйста", "мб": "может быть", "оч": "очень", "щас": "сейчас", "ща": "сейчас",
	"чд": "что делаешь", "нзч": "не за что", "хз": "не знаю", "кст": "кстати", "нрм": "нормально", "лан": "ладно",
	"прив": "привет", "седн": "сегодня", "зв": "завтра", "тк": "так как", "тд": "так далее", "вчр": "вчера", "ппц": "ничего себе",
	"дз": "домашнее задание", "др": "день рождения", "нг": "новый год", "сбщ": "сообщение", "инфа": "информация", "комп": "компьютер",
	"прога": "программа", "кнч": "конечно", "понл": "понял", "собсно": "собственно", "скок": "сколько", "ск": "сколько", "чел": "человек", "крч": "короче", "пон": "понятно",
}

func set(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

var (
	chtoAfter = set("думаю думаешь думает думал думала думаем знаю знаешь знает знал знала знаем знают сказал сказала сказали скажи скажу говорит говорю говорят говорил говорила считаю считаешь считает считал кажется показалось надеюсь надеемся уверен уверена понял поняла поняли понимаю понимаешь вижу видишь видел видела слышал слышала пишет написал написала пишут помню помнишь помнит боюсь боялся жаль жалко рад рада ясно понятно видно оказалось оказывается обещал обещала верю чувствую заметил заметила забыл забыла узнал узнала решил решила решили представь представляешь странно хорошо получается значит говорили согласен согласна передай напомни")
	noComma   = set("и а но или да не ни даже только лишь именно особенно как что чтобы ну вот если то потому то-есть того тем всё-таки разве неужели")
	preps     = set("в во на о об обо с со к ко из у от до по за для при про под над без после через между перед среди около ради из-за")
	dblWords  = set("в во на с со и а но я ты он она мы вы они не что как это к по из у за для то так же бы о об от до при если или чтобы когда меня тебя его мне тебе the a to of in is it and")
	whose     = set("который которая которое которые которого которой которых которому которым которую котором которыми")
	infAfter  = set("могу можешь можем можете могут можно надо нужно буду будешь будет будем будете будут хочу хочешь хочет хотим хотят хотел хотела хотели начал начала начали начну пора стоит нельзя решил решила решили должен должна должны")
	pron3     = set("он она оно они")
	theirs    = map[string]string{"ихний": "их", "ихняя": "их", "ихнее": "их", "ихние": "их", "ихних": "их", "ихнего": "их", "ихней": "их", "ихнему": "их", "ихним": "их", "ихними": "их", "ихнюю": "их", "ихнем": "их", "евоный": "его", "евонный": "его", "евоная": "его", "евоные": "его", "ейный": "её", "ейная": "её"}
)

type tok struct{ pre, core, post string }

func splitTok(s string) tok {
	r := []rune(s)
	i, j := 0, len(r)
	ok := func(c rune) bool { return unicode.IsLetter(c) || unicode.IsDigit(c) }
	for i < j && !ok(r[i]) {
		i++
	}
	for j > i && !ok(r[j-1]) {
		j--
	}
	return tok{string(r[:i]), string(r[i:j]), string(r[j:])}
}

func capFirst(s string) string {
	r := []rune(s)
	if len(r) > 0 {
		r[0] = unicode.ToUpper(r[0])
	}
	return string(r)
}

func caseLike(src, dst string) string {
	r := []rune(src)
	up := 0
	for _, c := range r {
		if unicode.IsUpper(c) {
			up++
		}
	}
	if up > 1 && up == len(r) {
		return strings.ToUpper(dst)
	}
	if len(r) > 0 && unicode.IsUpper(r[0]) {
		return capFirst(dst)
	}
	return dst
}

// skip — то, что трогать нельзя: ссылки, почта, пути, код, числа, ники.
func skip(s string) bool {
	if strings.ContainsAny(s, "@#\\_=+*|0123456789") || strings.Contains(s, "://") || strings.Contains(s, "www.") {
		return true
	}
	t := splitTok(s)
	if strings.ContainsAny(t.core, "/.") && !hasCyr(s) {
		return !strings.HasSuffix(s, "/") && looksURL(t.core)
	}
	return strings.HasPrefix(s, "/") && len(s) > 1
}

func looksURL(s string) bool {
	i := strings.LastIndexByte(s, '.')
	if i < 0 {
		return strings.Contains(s, "/")
	}
	for _, z := range []string{"com", "ru", "ua", "net", "org", "io", "me", "exe", "txt", "py", "js", "html", "dev", "gg", "tv", "zip", "png", "jpg", "mp4", "json", "app", "info"} {
		if strings.HasPrefix(s[i+1:], z) {
			return true
		}
	}
	return strings.Contains(s, "/")
}

// Process принимает строку, набранную с последнего сброса (без завершающего пробела), и правит её последнее слово.
// start=true — строка точно начинается с начала предложения.
func (e *Engine) Process(line string, start bool) Fix {
	e.mu.RLock()
	r, mine, never := e.r, e.mine, e.never
	e.mu.RUnlock()

	fx := Fix{Text: line}
	i := strings.LastIndexAny(line, " \n\t") + 1
	head, word := line[:i], line[i:]
	if word == "" {
		return fx
	}
	mark := func(kind string) { fx.Kind = kind; fx.Words++ }

	// пробел перед знаком: «привет , как»
	if r.Spaces && len(head) > 1 && strings.HasSuffix(head, " ") && strings.ContainsAny(word[:1], ",.!?") && hasCyr(head) && !hasLat(word) {
		p := strings.TrimRight(head, " ")
		cut := 1
		for cut < len(word) && strings.IndexByte(",.!?", word[cut]) >= 0 {
			cut++
		}
		if l := []rune(p); len(l) > 0 && unicode.IsLetter(l[len(l)-1]) {
			head, word = p+word[:cut]+" ", word[cut:]
			mark("space")
			if word == "" {
				fx.Text = strings.TrimRight(head, " ")
				return fx
			}
		}
	}
	// «привет,как» → «привет, как»
	if k := strings.IndexByte(word, ','); r.Spaces && k > 0 && k < len(word)-1 && hasCyr(word) && !hasLat(word) && !skip(word) {
		a, b := splitTok(word[:k]).core, splitTok(word[k+1:]).core
		if e.D.ruKnown(strings.ToLower(a)) && b != "" {
			sub := e.Process(head+word[:k+1], start)
			head, word = sub.Text+" ", word[k+1:]
			mark("space")
		}
	}
	done := func(w string) Fix { fx.Text = head + w; return fx }
	t := splitTok(word)
	low := strings.ToLower(t.core)
	if never[low] || never[strings.ToLower(word)] || skip(word) && r.Short[strings.ToLower(word)] == "" {
		return done(word)
	}

	starts := e.sentenceStart(head, start)
	// 1. сокращения
	ab := ""
	if v, ok := r.Short[low]; ok {
		ab = v
	} else if r.Abbr {
		ab = abbrs[low]
	}
	if ab == "" && r.Layout && !hasCyr(word) { // сокращение в чужой раскладке
		c := splitTok(conv(word, en2ru))
		k := strings.ToLower(c.core)
		if v, ok := r.Short[k]; ok && !e.D.enKnown(low) {
			ab, t, fx.ToRu = v, c, true
		}
	}
	if ab != "" {
		mark("abbr")
		if r.Sentence && starts || t.core != "" && unicode.IsUpper([]rune(t.core)[0]) && len([]rune(t.core)) > 1 {
			ab = capFirst(ab)
		}
		return done(t.pre + ab + t.post)
	}
	// 2. раскладка
	if r.Layout {
		if nw, ru, ok := e.layout(word, head, mine, r.Mode); ok {
			if ru {
				head = e.convertTail(head)
			}
			word, fx.ToRu, fx.ToEn = nw, ru, !ru
			mark("layout")
			t = splitTok(word)
			low = strings.ToLower(t.core)
		}
	}
	if t.core == "" {
		return done(word)
	}
	if m, ok := mine[low]; ok {
		if m != t.core && m != strings.ToLower(m) {
			mark("mine")
			t.core = m
		} else if r.Sentence && starts && t.core == low {
			mark("caps")
			t.core = capFirst(t.core)
		}
		return done(t.pre + t.core + t.post)
	}
	if never[low] {
		return done(word)
	}
	mixed := hasCyr(t.core) && hasLat(t.core)
	cyr := hasCyr(t.core)
	rs := []rune(t.core)

	// 3. две заглавные и залипший Caps Lock
	if r.TwoCaps && !mixed && len(rs) > 2 {
		rest := string(rs[2:])
		tail := string(rs[1:])
		known := e.D.ruKnown(low) || e.D.enKnown(low)
		if unicode.IsUpper(rs[0]) && unicode.IsUpper(rs[1]) && rest == strings.ToLower(rest) && (known || len(rs) > 4) {
			t.core = capFirst(low)
			mark("twocaps")
		} else if unicode.IsLower(rs[0]) && tail == strings.ToUpper(tail) && known {
			t.core = capFirst(low)
			mark("twocaps")
		}
	}
	upper := 0
	for _, c := range t.core {
		if unicode.IsUpper(c) {
			upper++
		}
	}
	weird := mixed || upper > 1 && upper < len(rs)

	// 4. слово дважды
	prev, plain := lastWord(head)
	if r.Double && plain && t.pre == "" && prev == low && dblWords[low] {
		h := strings.TrimRight(head, " ")
		mark("double")
		fx.Text = h + t.post
		return fx
	}

	// 5. окончания, опечатки, слипшиеся слова
	if !weird && len(rs) > 1 {
		if v, ok := theirs[low]; r.Endings && ok {
			t.core = caseLike(t.core, v)
			mark("ending")
		} else if v, ok := e.D.typos[low]; r.Typos && ok {
			t.core = caseLike(t.core, v)
			mark("typo")
		} else {
			nameLike := upper == 1 && unicode.IsUpper(rs[0]) && !starts
			if v, kind := e.correct(low, cyr, nameLike, r); v != "" {
				t.core = caseLike(t.core, v)
				mark(kind)
			}
		}
		low = strings.ToLower(t.core)
		if r.Endings && cyr && plain {
			if v := e.ending(prev, low); v != "" {
				t.core = caseLike(t.core, v)
				low = v
				mark("ending")
			}
		}
	}
	// 6. буква ё
	if r.Yo && cyr {
		if v, ok := e.D.yo[low]; ok && upper < 2 {
			t.core = caseLike(t.core, v)
			low = v
			mark("yo")
		}
	}
	// 7. заглавные
	if r.Names && cyr {
		if v, ok := e.D.names[low]; ok && t.core == low {
			t.core = v
			mark("name")
		}
	}
	if r.Names && t.core == "i" && t.pre == "" && (hasLat(head) || starts) {
		t.core = "I"
		mark("name")
	}
	if r.Sentence && starts && t.core == strings.ToLower(t.core) && !mixed && t.pre == strings.TrimLeft(t.pre, ",.;:") {
		t.core = capFirst(t.core)
		mark("caps")
	}
	// 8. запятые
	if r.Commas && cyr && t.pre == "" {
		if h, ok := comma(head, low); ok {
			head = h
			mark("comma")
		}
	}
	return done(t.pre + t.core + t.post)
}

func (e *Engine) sentenceStart(head string, start bool) bool {
	h := strings.TrimRight(head, " \t")
	if h == "" {
		return start
	}
	if strings.HasSuffix(h, "\n") {
		return true
	}
	if strings.HasSuffix(h, "...") || strings.HasSuffix(h, "…") {
		return false
	}
	switch h[len(h)-1] {
	case '!', '?':
		return true
	case '.':
		w := splitTok(h[strings.LastIndexByte(h, ' ')+1:]).core
		if strings.Contains(w, ".") {
			return false
		}
		n := len([]rune(w)) // «т.», «ул.», «им.» — не конец предложения
		return n > 2 || n > 0 && e.D.freq[strings.ToLower(w)] > 0
	}
	return false
}

// lastWord — предыдущее слово; plain=true, если после него нет знаков.
func lastWord(head string) (string, bool) {
	h := strings.TrimRight(head, " ")
	i := strings.LastIndexAny(h, " \n") + 1
	t := splitTok(h[i:])
	return strings.ToLower(t.core), t.core != "" && t.post == "" && !strings.HasSuffix(h, "\n")
}

func (e *Engine) layout(word, head string, mine map[string]string, mode string) (string, bool, bool) {
	prev, _ := lastWord(head)
	if !hasCyr(word) && strings.IndexFunc(word, func(c rune) bool { return isLat(c) || strings.ContainsRune("[];',.`{}:\"<>~", c) }) >= 0 {
		t := splitTok(word)
		low := strings.ToLower(t.core)
		if _, ok := mine[low]; ok {
			return "", false, false
		}
		if t.core != "" && e.D.enKnown(low) && !(len(low) == 1 && hasCyr(prev)) {
			return "", false, false
		}
		// всё целиком по клавишам, либо знаки в конце оставить как есть
		best := conv(word, en2ru)
		alt := t.pre + conv(t.core, en2ru) + t.post
		ok := func(s string) bool {
			c := strings.ToLower(splitTok(s).core)
			if c == "" {
				return false
			}
			if len([]rune(c)) == 1 {
				return strings.Contains("явскуоаи", c) && hasCyr(prev)
			}
			_, m := mine[c]
			return m || e.D.ruKnown(c) || e.D.typos[c] != ""
		}
		if ok(best) {
			return best, true, true
		}
		if ok(alt) {
			return alt, true, true
		}
		if len(low) == 1 || t.core == "" {
			return "", false, false
		}
		// обе версии неизвестны: сравниваем правдоподобие
		c := splitTok(best)
		rc := strings.ToLower(c.core)
		if strings.IndexFunc(rc, func(x rune) bool { return !isCyr(x) && x != '-' }) >= 0 {
			return "", false, false
		}
		gap := 1.6
		if mode == "soft" {
			gap = 2.6
		}
		if n := len([]rune(rc)); n >= 4 && t.core == low && e.D.ru.plaus(rc)-e.D.en.plaus(low) > gap && e.D.ru.plaus(rc) > -3.4 {
			if a, _ := e.D.en.cands(low, 1.0); a.w != "" && a.v > -3 {
				return "", false, false
			}
			return best, true, true
		}
		return "", false, false
	}
	if hasCyr(word) && !hasLat(word) {
		t := splitTok(word)
		low := strings.ToLower(t.core)
		if _, ok := mine[low]; ok || len([]rune(low)) < 3 || e.D.ruKnown(low) || e.D.typos[low] != "" {
			return "", false, false
		}
		if v, ok := e.valid(low, true); ok && v {
			return "", false, false
		}
		lat := conv(t.core, ru2en)
		if e.D.enKnown(strings.ToLower(lat)) && (len(lat) > 3 || e.D.en.tier[strings.ToLower(lat)] == 3) {
			return t.pre + lat + t.post, false, true
		}
	}
	return "", false, false
}

// convertTail переводит стоящие перед словом одиночные латинские буквы («z » → «я »), если они явно набраны не в той раскладке.
func (e *Engine) convertTail(head string) string {
	h := strings.TrimRight(head, " ")
	i := strings.LastIndexAny(h, " \n") + 1
	w := h[i:]
	if len(w) == 1 && strings.Contains("zdcreojfbZDCREOJFB", w) && !hasCyr(h[:i]) {
		return h[:i] + conv(w, en2ru) + head[len(h):]
	}
	return head
}

func (e *Engine) valid(w string, ru bool) (bool, bool) {
	if e.Sp == nil {
		return false, false
	}
	return e.Sp.Valid(w, ru)
}

func (e *Engine) correct(low string, cyr, nameLike bool, r Rules) (string, string) {
	d := e.D
	l, n := d.en, len([]rune(low))
	known := d.enKnown(low)
	if cyr {
		l = d.ru
		known = d.ruKnown(low)
	}
	if !known && l.tier[low] == 0 {
		if _, ok := l.tier[low]; ok && nameLike { // известная фамилия или место
			return "", ""
		}
	}
	weak := false
	if known {
		// редкое слово, которого нет в системном словаре Windows, — вероятно, опечатка из сети
		if l.tier[low] != 1 || r.Mode == "soft" || d.names[low] != "" {
			return "", ""
		}
		v, ok := e.valid(low, cyr)
		if !ok || v {
			return "", ""
		}
		weak = true
	} else if v, ok := e.valid(low, cyr); ok && v {
		return "", ""
	}
	if strings.IndexFunc(low, func(c rune) bool { return !isCyr(c) && !isLat(c) }) >= 0 {
		return "", ""
	}
	// слипшиеся
	split, sv := "", 0.0
	if r.Split && cyr && n >= 5 && !weak {
		rs := []rune(low)
		for i := 1; i < n; i++ {
			a, b := string(rs[:i]), string(rs[i:])
			sa, sb := l.score[a], l.score[b]
			if sa == 0 || sb == 0 {
				continue
			}
			short := (i < 3 && sa < 5) || (n-i < 3 && sb < 5) || (i == 1 && !strings.Contains("явскуоаи", a)) || n-i == 1
			v := sa
			if sb < v {
				v = sb
			}
			if short || v < 3 || (sa < 5 && sb < 5) || (i < 3 || n-i < 3) && v < 5.5 {
				continue
			}
			if v > sv {
				split, sv = a+" "+b, v
			}
		}
	}
	if r.Typos && n >= 3 && !(nameLike && r.Mode != "bold") {
		lim, minV, gap := 1.1, -2.0, .8
		switch r.Mode {
		case "soft":
			lim, minV, gap = 1.0, 0.5, 2
		case "bold":
			lim, minV, gap = 1.2, -3.6, .3
			if n >= 6 {
				lim = 2.1
				minV = -6.5
			}
		default:
			if n >= 7 {
				lim = 1.7
				minV = -4.6
			}
		}
		if n == 3 {
			minV += 2
			gap += .7
		}
		if weak {
			minV += 1.5
			gap += .5
		}
		a, b := l.cands(low, lim)
		if a.w != "" && a.v >= minV && a.v-b.v >= gap && (split == "" || a.v > 1.5) {
			// растянутое намеренно: «привееет», «дааа»
			if (!stretched(low) || r.Mode == "bold") && !(cyr && r.Mode != "bold" && l.inflected(low, a.w)) {
				return a.w, "typo"
			}
		}
	}
	if split != "" && !stretched(low) {
		return split, "split"
	}
	return "", ""
}

// inflected — похоже ли незнакомое слово на правильную, но редкую форму найденного («пирогом» и «пирогов»).
func (l *lang) inflected(w, to string) bool {
	a, b := []rune(w), []rune(to)
	if len(a) < 5 {
		return false
	}
	p := 0
	for p < len(a) && p < len(b) && a[p] == b[p] {
		p++
	}
	if p < 4 || len(a)-p > 3 || len(b)-p > 3 {
		return false
	}
	return l.suf[string(a[len(a)-3:])] >= 5
}

func stretched(s string) bool {
	var p rune
	k := 0
	for _, c := range s {
		if c == p {
			if k++; k >= 2 {
				return true
			}
		} else {
			p, k = c, 0
		}
	}
	return false
}

func (e *Engine) ending(prev, w string) string {
	k := func(s string) bool { return e.D.ru.tier[s] > 0 }
	if infAfter[prev] && strings.HasSuffix(w, "тся") {
		st := strings.TrimSuffix(w, "тся")
		if v := strings.TrimSuffix(strings.TrimSuffix(st, "е"), "ё") + "ться"; k(v) { // делается → делаться
			return v
		}
		if v := st + "ться"; k(v) {
			return v
		}
	}
	if pron3[prev] && strings.HasSuffix(w, "ться") {
		if v := strings.TrimSuffix(w, "ться") + "тся"; k(v) {
			return v
		}
	}
	if len([]rune(w)) < 5 {
		return ""
	}
	for _, sfx := range []string{"", "сь"} {
		for _, end := range []string{"ла", "ли", "ло", "л"} {
			full := end + sfx
			if end == "л" && sfx != "" {
				full = "лся"
			}
			if !strings.HasSuffix(w, full) {
				continue
			}
			st := strings.TrimSuffix(w, full)
			m, f, p, o := st+"л", st+"ла"+sfx, st+"ли"+sfx, st+"ло"+sfx
			if sfx != "" {
				m += "ся"
			}
			if !k(m) || !k(f) || !k(p) || !k(o) {
				continue
			}
			want := map[string]string{"он": m, "она": f, "они": p, "оно": o, "мы": p}[prev]
			if want != "" && want != w {
				return want
			}
			return ""
		}
	}
	return ""
}

func comma(head, w string) (string, bool) {
	h := strings.TrimRight(head, " ")
	if h == "" || strings.HasSuffix(h, "\n") {
		return "", false
	}
	prev, plain := lastWord(head)
	if !plain || !hasCyr(prev) {
		return "", false
	}
	put := func() (string, bool) { return h + ", ", true }
	before := func() (string, bool) { // запятая перед предыдущим словом
		i := strings.LastIndexByte(h, ' ')
		if i < 0 {
			return "", false
		}
		p2, ok := lastWord(h[:i+1])
		if !ok || noComma[p2] || !hasCyr(p2) || preps[p2] {
			return "", false
		}
		return strings.TrimRight(h[:i], " ") + "," + h[i:] + " ", true
	}
	switch {
	case w == "что":
		if prev == "потому" {
			return before()
		}
		if chtoAfter[prev] {
			return put()
		}
	case w == "чтобы", w == "если":
		if !noComma[prev] && !preps[prev] && prev != "вместо" && prev != "без" {
			return put()
		}
	case w == "но", w == "зато", w == "хотя":
		if prev != "и" && prev != "а" && prev != "но" && prev != "не" && prev != "ну" && prev != "да" {
			return put()
		}
	case w == "а":
		if !noComma[prev] && !preps[prev] && !set("класс класса классе группа группе вариант буква букву гепатит витамин корпус дом пункт")[prev] {
			return put()
		}
	case whose[w]:
		if w == "который" && prev == "в" {
			return "", false
		}
		if preps[prev] {
			return before()
		}
		if !noComma[prev] {
			return put()
		}
	}
	return "", false
}

// ---------- подсказки ----------

var phrases = map[string][]string{
	"добрый": {"вечер", "день"}, "доброе": {"утро"}, "доброй": {"ночи"}, "спокойной": {"ночи"}, "как": {"дела", "обычно", "только", "будто"}, "большое": {"спасибо"},
	"спасибо": {"большое"}, "до": {"свидания", "завтра", "встречи"}, "с днём": {"рождения"}, "с новым": {"годом"}, "днём": {"рождения"}, "днем": {"рождения"}, "новым": {"годом"},
	"может": {"быть"}, "потому": {"что"}, "так": {"как", "далее"}, "самом": {"деле"}, "друг": {"друга"}, "всего": {"хорошего"}, "что": {"делаешь", "случилось", "нибудь"},
	"не": {"знаю", "могу", "понимаю", "хочу", "нужно"}, "я": {"думаю", "знаю", "хочу", "сейчас", "тебя"}, "домашнее": {"задание"}, "во": {"сколько", "время"}, "ещё": {"раз"}, "еще": {"раз"},
	"приятного": {"аппетита"}, "рад": {"видеть"}, "созвонимся": {"завтра"}, "скоро": {"буду"}, "хорошего": {"дня", "вечера"}, "прошу": {"прощения"}, "увидимся": {"завтра"},
}

// Hint предлагает продолжение незаконченного слова: возвращает недостающий хвост или "".
func (e *Engine) Hint(line string, minLen int) string {
	i := strings.LastIndexAny(line, " \n\t") + 1
	w := strings.ToLower(line[i:])
	n := len([]rune(w))
	if n == 0 || strings.IndexFunc(w, func(c rune) bool { return !isCyr(c) && !isLat(c) }) >= 0 {
		return ""
	}
	prev, plain := lastWord(line[:i])
	if plain {
		for _, p := range phrases[prev] {
			if strings.HasPrefix(p, w) && len([]rune(p))-n >= 2 {
				return p[len(w):]
			}
		}
	}
	if n < minLen {
		return ""
	}
	l := e.D.ru
	if !hasCyr(w) {
		l = e.D.en
	}
	best, sum := cand{}, 0.0
	for j := lower(l.sorted, w); j < len(l.sorted) && strings.HasPrefix(l.sorted[j], w); j++ {
		x := l.sorted[j]
		s := l.score[x]
		v := s * s * s
		if s < 5 {
			v = s * s * .4
		}
		if strings.ReplaceAll(x, "ё", "е") == strings.ReplaceAll(best.w, "ё", "е") {
			continue
		}
		sum += v
		if v > best.v {
			best = cand{x, v}
		}
	}
	if best.w == "" || len([]rune(best.w))-n < 2 {
		return ""
	}
	need := .5
	if n >= 5 {
		need = .34
	}
	if best.v/sum < need {
		return ""
	}
	return best.w[len(w):]
}

func lower(s []string, p string) int {
	a, b := 0, len(s)
	for a < b {
		m := (a + b) / 2
		if s[m] < p {
			a = m + 1
		} else {
			b = m
		}
	}
	return a
}

// Next — вероятность следующей буквы (для «живой клавиатуры»).
func (e *Engine) Next(line string) map[string]float64 {
	i := strings.LastIndexAny(line, " \n\t") + 1
	w := strings.ToLower(line[i:])
	if hasLat(w) {
		w = conv(w, en2ru)
	}
	l := e.D.ru
	m, mx := map[string]float64{}, 0.0
	for j := lower(l.sorted, w); j < len(l.sorted) && strings.HasPrefix(l.sorted[j], w); j++ {
		x := l.sorted[j]
		for _, c := range x[len(w):] {
			if s := l.score[x]; s > 0 {
				m[string(c)] += s * s * s
				if m[string(c)] > mx {
					mx = m[string(c)]
				}
			}
			break
		}
	}
	for k := range m {
		m[k] /= mx
	}
	return m
}

// Words — случайный набор ходовых слов для тренировки.
func (e *Engine) Words(n int, pick func(int) int) []string {
	var pool []string
	for w := range e.D.freq {
		if k := len([]rune(w)); k >= 2 && k <= 9 && !strings.Contains(w, "-") && w != strings.ReplaceAll(w, "ё", "е") == false {
			if y := e.D.yo[w]; y != "" {
				continue
			}
			pool = append(pool, w)
		}
	}
	out := make([]string, n)
	for i := range out {
		for {
			out[i] = pool[pick(len(pool))]
			if i == 0 || out[i] != out[i-1] {
				break
			}
		}
	}
	return out
}
