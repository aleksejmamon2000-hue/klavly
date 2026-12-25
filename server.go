package main

import (
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"io"
	"math"
	mrand "math/rand"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"klavly/engine"
)

//go:embed ui/index.html
var page []byte

//go:embed ui/icon.png
var iconPNG []byte

var token = func() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}()

// serve поднимает окно настроек только на 127.0.0.1; без одноразового ключа и с чужих сайтов запросы отклоняются.
func (a *App) serve(open func()) (string, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	host := ln.Addr().String()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src 'self' data: blob:; media-src blob:; connect-src 'self'; frame-ancestors 'none'")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(page)
	})
	mux.HandleFunc("GET /icon.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(iconPNG)
	})
	api := func(p string, f func(r *http.Request, body []byte) (any, error)) {
		mux.HandleFunc(p, func(w http.ResponseWriter, r *http.Request) {
			if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Key")), []byte(token)) != 1 {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8<<20))
			if err != nil {
				http.Error(w, "too big", http.StatusRequestEntityTooLarge)
				return
			}
			v, err := f(r, b)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if raw, ok := v.([]byte); ok {
				_, _ = w.Write(raw)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(v)
		})
	}
	api("GET /api/state", func(*http.Request, []byte) (any, error) {
		a.seen.Store(time.Now().UnixMilli())
		a.mu.Lock()
		s, _ := json.Marshal(&a.st)
		a.mu.Unlock()
		c := a.cfg.Load()
		apps := map[string]bool{}
		for k := range c.Apps {
			apps[k] = true
		}
		for _, k := range seenApps() {
			if _, ok := apps[k]; !ok {
				apps[k] = a.allowed(k)
			}
		}
		for k := range c.Apps {
			apps[k] = c.Apps[k]
		}
		return map[string]any{"config": c, "stats": json.RawMessage(s), "apps": apps, "version": version, "autostart": autostart(), "status": status()}, nil
	})
	api("POST /api/config", func(_ *http.Request, b []byte) (any, error) {
		c := defaults()
		c.Rules.Short = nil
		if err := json.Unmarshal(b, c); err != nil {
			return nil, err
		}
		return true, a.saveConfig(c)
	})
	api("POST /api/autostart", func(_ *http.Request, b []byte) (any, error) {
		return true, setAutostart(string(b) == "true")
	})
	api("POST /api/own", func(_ *http.Request, b []byte) (any, error) {
		d := int64(0)
		if string(b) == "true" {
			d = time.Now().UnixMilli() + 1500
		}
		a.own.Store(d)
		return true, nil
	})
	api("POST /api/process", func(_ *http.Request, b []byte) (any, error) {
		var q struct {
			Line  string `json:"line"`
			Start bool   `json:"start"`
		}
		if err := json.Unmarshal(b, &q); err != nil {
			return nil, err
		}
		return a.eng.Process(q.Line, q.Start), nil
	})
	api("POST /api/hint", func(_ *http.Request, b []byte) (any, error) {
		c := a.cfg.Load()
		h := ""
		if c.Hint.On {
			h = a.eng.Hint(string(b), c.Hint.Min)
		}
		return map[string]any{"hint": h, "next": a.eng.Next(string(b))}, nil
	})
	api("GET /api/words", func(r *http.Request, _ []byte) (any, error) {
		n, _ := strconv.Atoi(r.URL.Query().Get("n"))
		if n < 1 || n > 400 {
			n = 25
		}
		return a.eng.Words(n, mrand.Intn), nil
	})
	api("POST /api/result", func(_ *http.Request, b []byte) (any, error) {
		var q struct {
			Mode string             `json:"mode"`
			WPM  float64            `json:"wpm"`
			Acc  float64            `json:"acc"`
			Miss map[string]float64 `json:"miss"`
		}
		if err := json.Unmarshal(b, &q); err != nil {
			return nil, err
		}
		var old, now int
		a.stat(func(s *Stats) {
			old = s.Rating
			// рейтинг плавно тянется к текущей силе: скорость × точность²
			power := 400 + 14*q.WPM*q.Acc*q.Acc
			s.Rating += int(math.Round((power - float64(s.Rating)) * .25))
			now = s.Rating
			s.Results = append(s.Results, Result{time.Now().Unix(), q.Mode, q.WPM, q.Acc, now})
			if len(s.Results) > 200 {
				s.Results = s.Results[len(s.Results)-200:]
			}
			for k := range s.Miss {
				s.Miss[k] *= .9
			}
			for k, v := range q.Miss {
				if len([]rune(k)) == 1 {
					s.Miss[k] += v
				}
			}
		})
		return map[string]int{"old": old, "now": now}, nil
	})
	api("POST /api/best", func(_ *http.Request, b []byte) (any, error) {
		n, _ := strconv.Atoi(string(b))
		a.stat(func(s *Stats) { s.Best = max(s.Best, n) })
		return true, nil
	})
	api("POST /api/reset", func(*http.Request, []byte) (any, error) {
		a.stat(func(s *Stats) {
			*s = Stats{Rating: 1000, Days: map[string]int{}, Miss: map[string]float64{}, undoneBy: map[string]int{}}
		})
		return true, nil
	})
	api("POST /api/sound", func(r *http.Request, b []byte) (any, error) {
		if len(b) < 400 || len(b) > rate*2*3 {
			return nil, errSound
		}
		return true, os.WriteFile(filepath.Join(a.dir, "custom.pcm"), b, 0o600)
	})
	api("POST /api/wav", func(r *http.Request, b []byte) (any, error) {
		c := defaults()
		if err := json.Unmarshal(b, c); err != nil {
			return nil, err
		}
		return a.mix.wav(c, r.URL.Query().Get("kind")), nil
	})
	api("POST /api/open", func(*http.Request, []byte) (any, error) { go open(); return true, nil })
	api("POST /api/quit", func(*http.Request, []byte) (any, error) {
		go func() { time.Sleep(200 * time.Millisecond); a.quit() }()
		return true, nil
	})

	srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		o := r.Header.Get("Origin")
		if r.Host != host || o != "" && o != "http://"+host || strings.EqualFold(r.Header.Get("Sec-Fetch-Site"), "cross-site") {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})}
	go func() { _ = srv.Serve(ln) }()
	return "http://" + host + "/#" + token, nil
}

type errStr string

func (e errStr) Error() string { return string(e) }

const errSound = errStr("sound length")

var _ = engine.New
