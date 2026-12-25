package main

import (
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

// winSpell — системный словарь Windows (ISpellChecker). Подключается, если для языка он установлен.
type winSpell struct {
	q      chan spellQ
	mu     sync.Mutex
	cache  map[string]bool
	ru, en atomic.Bool
}
type spellQ struct {
	w   string
	ru  bool
	out chan int
}

func newSpell() *winSpell {
	s := &winSpell{q: make(chan spellQ, 4), cache: map[string]bool{}}
	go s.run()
	return s
}

func (s *winSpell) run() {
	runtime.LockOSThread()
	call(pCoInitializeEx, 0, 0)
	fac := createCOM(&guid{0x7AB36653, 0x1796, 0x484B, [8]byte{0xBD, 0xFA, 0xE7, 0x4F, 0x1D, 0xB7, 0xC1, 0xDC}},
		&guid{0x8E018A9D, 0x2415, 0x4677, [8]byte{0xBF, 0x08, 0x79, 0x4E, 0xA6, 0x1F, 0x94, 0xBB}})
	mk := func(l string) uintptr {
		var c uintptr
		var ok int32
		if fac == 0 || failed(com(fac, 4, ptr(u16(l)), ptr(&ok))) || ok == 0 || failed(com(fac, 5, ptr(u16(l)), ptr(&c))) {
			return 0
		}
		return c
	}
	ru, en := mk("ru-RU"), mk("en-US")
	s.ru.Store(ru != 0)
	s.en.Store(en != 0)
	for q := range s.q {
		c := en
		if q.ru {
			c = ru
		}
		res := -1
		if c != 0 {
			var enum, e uintptr
			w := u16(q.w)
			if !failed(com(c, 4, ptr(w), ptr(&enum))) && enum != 0 {
				res = 1
				if hr := com(enum, 3, ptr(&e)); hr == 0 && e != 0 {
					res = 0
					release(e)
				}
				release(enum)
			}
			runtime.KeepAlive(w)
		}
		if res >= 0 {
			s.put(q.w, q.ru, res == 1)
		}
		q.out <- res
	}
}

func key(w string, ru bool) string {
	if ru {
		return "r" + w
	}
	return "e" + w
}

func (s *winSpell) put(w string, ru, v bool) {
	s.mu.Lock()
	if len(s.cache) > 5000 {
		s.cache = map[string]bool{}
	}
	s.cache[key(w, ru)] = v
	s.mu.Unlock()
}

func (s *winSpell) Valid(w string, ru bool) (bool, bool) {
	if ru && !s.ru.Load() || !ru && !s.en.Load() {
		return false, false
	}
	s.mu.Lock()
	v, ok := s.cache[key(w, ru)]
	s.mu.Unlock()
	if ok {
		return v, true
	}
	out := make(chan int, 1)
	select {
	case s.q <- spellQ{w, ru, out}:
	default:
		return true, true // словарь занят — не рискуем
	}
	select {
	case r := <-out:
		return r != 0, r >= 0
	case <-time.After(70 * time.Millisecond):
		return true, true
	}
}
