package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"klavly/engine"
)

const version = "1.0"

type Config struct {
	Rules engine.Rules `json:"rules"`
	Hint  struct {
		On    bool   `json:"on"`
		Key   string `json:"key"` // tab | right
		Min   int    `json:"min"`
		Space bool   `json:"space"`
	} `json:"hint"`
	Undo struct {
		Shift     bool `json:"shift"`
		Swap      bool `json:"swap"` // двойной Shift без исправления меняет раскладку слова
		Backspace bool `json:"backspace"`
		Enter     bool `json:"enter"`
		Learn     bool `json:"learn"`
	} `json:"undo"`
	Switch bool `json:"switch"` // переключать раскладку Windows вслед за исправлением
	Anim   struct {
		Kind   string  `json:"kind"` // blik | ghost | wave | glow | sparks | none
		Hue    float64 `json:"hue"`
		Sat    float64 `json:"sat"`
		Spread float64 `json:"spread"`
		Speed  float64 `json:"speed"` // секунды
		Size   float64 `json:"size"`
		Bright float64 `json:"bright"`
	} `json:"anim"`
	Sound struct {
		On      bool    `json:"on"`
		Fix     bool    `json:"fix"`
		Vol     float64 `json:"vol"`
		Pitch   float64 `json:"pitch"`
		Len     float64 `json:"len"`
		Life    float64 `json:"life"`
		Low     bool    `json:"low"`
		Profile string  `json:"profile"`
		Custom  string  `json:"custom"` // имя загруженного файла
	} `json:"sound"`
	Theme string          `json:"theme"` // dark | light | system
	Lang  string          `json:"lang"`  // system | ru | en
	Eco   bool            `json:"eco"`
	Full  bool            `json:"full"` // работать в полноэкранных окнах
	Apps  map[string]bool `json:"apps"`
	Pause bool            `json:"pause"`
}

func defaults() *Config {
	c := &Config{Rules: engine.DefaultRules(), Switch: true, Theme: "dark", Lang: "system", Full: true, Apps: map[string]bool{}}
	c.Hint.On, c.Hint.Key, c.Hint.Min = true, "tab", 3
	c.Undo.Shift, c.Undo.Swap, c.Undo.Enter, c.Undo.Learn = true, true, true, true
	c.Anim.Kind, c.Anim.Hue, c.Anim.Sat, c.Anim.Spread, c.Anim.Speed, c.Anim.Size, c.Anim.Bright = "glow", 265, 0, .4, .8, .5, .8
	c.Sound.Vol, c.Sound.Pitch, c.Sound.Len, c.Sound.Life, c.Sound.Low, c.Sound.Profile = .6, .5, .5, .3, true, "juicy"
	return c
}

type Result struct {
	Time   int64   `json:"t"`
	Mode   string  `json:"mode"`
	WPM    float64 `json:"wpm"`
	Acc    float64 `json:"acc"`
	Rating int     `json:"rating"`
}

type Stats struct {
	Fixed    int                `json:"fixed"`
	Undone   int                `json:"undone"`
	Keys     int                `json:"keys"` // сэкономлено нажатий
	Hints    int                `json:"hints"`
	Days     map[string]int     `json:"days"`
	Results  []Result           `json:"results"`
	Rating   int                `json:"rating"`
	Best     int                `json:"best"` // рекорд в игре
	Miss     map[string]float64 `json:"miss"`
	undoneBy map[string]int
}

// offByDefault — программы, где автозамена скорее мешает: код, терминалы, хранилища паролей, удалённый доступ.
var offByDefault = map[string]bool{
	"code.exe": true, "cursor.exe": true, "devenv.exe": true, "idea64.exe": true, "pycharm64.exe": true, "webstorm64.exe": true, "clion64.exe": true, "rider64.exe": true, "goland64.exe": true, "studio64.exe": true,
	"sublime_text.exe": true, "notepad++.exe": true, "windowsterminal.exe": true, "cmd.exe": true, "powershell.exe": true, "pwsh.exe": true, "conhost.exe": true, "mintty.exe": true, "putty.exe": true,
	"keepass.exe": true, "keepassxc.exe": true, "1password.exe": true, "bitwarden.exe": true, "mstsc.exe": true, "anydesk.exe": true, "teamviewer.exe": true, "javaw.exe": true, "credentialuibroker.exe": true, "consent.exe": true, "logonui.exe": true,
}

type App struct {
	dir   string
	eng   *engine.Engine
	cfg   atomic.Pointer[Config]
	mu    sync.Mutex // охраняет st и запись файлов
	st    Stats
	dirty atomic.Bool
	own   atomic.Int64 // до какого момента (мс) печатают в самом окне Klavly
	seen  atomic.Int64 // последний опрос окна
	mix   *Mixer
	quit  func()
}

func (a *App) load() {
	c := defaults()
	if b, err := os.ReadFile(filepath.Join(a.dir, "config.json")); err == nil {
		if json.Unmarshal(b, c) != nil {
			c = defaults()
		}
	}
	a.st = Stats{Rating: 1000}
	if b, err := os.ReadFile(filepath.Join(a.dir, "stats.json")); err == nil {
		_ = json.Unmarshal(b, &a.st)
	}
	if a.st.Days == nil {
		a.st.Days = map[string]int{}
	}
	if a.st.Miss == nil {
		a.st.Miss = map[string]float64{}
	}
	a.st.undoneBy = map[string]int{}
	a.apply(c)
}

func (a *App) apply(c *Config) {
	if c.Apps == nil {
		c.Apps = map[string]bool{}
	}
	if c.Rules.Short == nil {
		c.Rules.Short = map[string]string{}
	}
	a.cfg.Store(c)
	a.eng.SetRules(c.Rules)
	a.mix.configure(c)
}

func writeFile(p string, v any) error {
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	if err = os.WriteFile(p+".tmp", b, 0o600); err != nil {
		return err
	}
	return os.Rename(p+".tmp", p)
}

func (a *App) saveConfig(c *Config) error {
	a.apply(c)
	a.mu.Lock()
	defer a.mu.Unlock()
	return writeFile(filepath.Join(a.dir, "config.json"), c)
}

// mutate безопасно меняет копию настроек.
func (a *App) mutate(f func(*Config)) {
	b, _ := json.Marshal(a.cfg.Load())
	c := defaults()
	_ = json.Unmarshal(b, c)
	f(c)
	_ = a.saveConfig(c)
}

func (a *App) saver() {
	for range time.Tick(5 * time.Second) {
		a.flush()
	}
}

func (a *App) flush() {
	if a.dirty.Swap(false) {
		a.mu.Lock()
		_ = writeFile(filepath.Join(a.dir, "stats.json"), &a.st)
		a.mu.Unlock()
	}
}

func (a *App) stat(f func(*Stats)) {
	a.mu.Lock()
	f(&a.st)
	a.mu.Unlock()
	a.dirty.Store(true)
}

func (a *App) countFix(saved int) {
	a.stat(func(s *Stats) {
		s.Fixed++
		s.Keys += saved
		s.Days[time.Now().Format("2006-01-02")]++
	})
}

// countUndo учитывает отмену; после второй отмены слово попадает в «Не трогать».
func (a *App) countUndo(word string) {
	n := 0
	a.stat(func(s *Stats) {
		s.Undone++
		if word != "" {
			s.undoneBy[word]++
			n = s.undoneBy[word]
		}
	})
	if n == 2 && a.cfg.Load().Undo.Learn {
		a.mutate(func(c *Config) { c.Rules.Never = append(c.Rules.Never, word) })
	}
}

func (a *App) allowed(exe string) bool {
	if v, ok := a.cfg.Load().Apps[exe]; ok {
		return v
	}
	return !offByDefault[exe]
}

func (a *App) ownActive() bool { return time.Now().UnixMilli() < a.own.Load() }
