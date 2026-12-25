//go:build !windows

package main

// Заглушка для разработки: на других системах работает только окно с пробой и тренажёром.

import (
	"fmt"
	"os"

	"klavly/engine"
)

func seenApps() []string {
	return []string{"telegram.exe", "chrome.exe", "notepad.exe", "discord.exe", "code.exe", "keepass.exe"}
}
func autostart() bool         { return false }
func setAutostart(bool) error { return nil }
func status() map[string]any  { return map[string]any{"hook": true, "spell": true} }

func main() {
	a := &App{dir: os.Getenv("KLAVLY_DIR"), eng: engine.New(), quit: func() { os.Exit(0) }}
	a.mix = newMixer(a.dir)
	a.load()
	go a.saver()
	u, err := a.serve(func() {})
	if err != nil {
		panic(err)
	}
	fmt.Println(u)
	select {}
}
