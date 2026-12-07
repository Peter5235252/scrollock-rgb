package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/peter5235252/scrollock-rgb/internal/desktop"
	"github.com/peter5235252/scrollock-rgb/internal/util"
)

func triggerLabel(l *LedState) string {
	if l.hasTrigger {
		return "[" + l.triggerActive + "]"
	}
	return "-"
}

func cmdProbe() int {
	session := desktop.DetectSession()
	home, _ := homeDir()
	config, _ := configHome()
	fmt.Printf("session : %s\n", session.Label())
	if base, err := desktop.XkbOptionSupported(home); err == nil {
		fmt.Printf("xkb data: %s\n", base)
	} else {
		fmt.Printf("xkb data: unavailable (%s)\n", err)
	}
	if rt, ok := desktop.RuntimeXkb(session); ok {
		fmt.Printf("xkb live: [%s] (from %s)\n", rt.Options, rt.Source)
	} else {
		fmt.Println("xkb live: unavailable")
	}
	if cf, ok := desktop.ConfiguredXkb(session, home, config); ok {
		fmt.Printf("xkb conf: [%s] (%s)\n", cf.Options, cf.Source)
	} else {
		fmt.Println("xkb conf: no config file found")
	}
	legacy := "none"
	if desktop.LegacyPatchPresent(home) {
		legacy = "old symbols/pc patch present"
	}
	fmt.Printf("legacy  : %s\n", legacy)
	fmt.Println()

	kbs, err := discover()
	if err != nil {
		fmt.Fprintf(os.Stderr, "search: %s\n", util.IOErrorString(err))
		return 1
	}
	if len(kbs) == 0 {
		fmt.Println("no RGB keyboard found.")
		return 1
	}
	for i := range kbs {
		k := &kbs[i]
		fmt.Printf("keyboard: %s (%s)\n", k.input, k.deviceName)
		id := "?"
		if k.hasVidPid {
			id = k.vidPid
		}
		fmt.Printf("  id      : %s\n", id)
		ev := "-"
		if len(k.events) > 0 {
			ev = strings.Join(k.events, ", ")
		}
		fmt.Printf("  events  : %s\n", ev)
		fmt.Printf("  scroll  : %s brightness=%d/%d trigger=%s (this LED is the RGB switch)\n",
			k.scroll.base, k.scroll.brightness, k.scroll.maxBrightness, triggerLabel(&k.scroll))
		for _, e := range []struct {
			label string
			slot  *LedState
		}{{"caps", k.caps}, {"num", k.num}} {
			if e.slot != nil {
				fmt.Printf("  %-7s: brightness=%d trigger=%s\n", e.label, e.slot.brightness, triggerLabel(e.slot))
			} else {
				fmt.Printf("  %-7s: -\n", e.label)
			}
		}
		intent := "on (default)"
		if on, ok := loadIntended(k.input); ok {
			if on {
				intent = "on"
			} else {
				intent = "off"
			}
		}
		fmt.Printf("  intent  : %s\n", intent)
		fmt.Println()
	}
	return 0
}
