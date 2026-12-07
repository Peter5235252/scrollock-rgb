package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/peter5235252/scrollock-rgb/internal/desktop"
	"github.com/peter5235252/scrollock-rgb/internal/elevate"
	"github.com/peter5235252/scrollock-rgb/internal/util"
	"github.com/peter5235252/scrollock-rgb/internal/xkbconf"
)

// Thin adapters over internal/util (Option<PathBuf> -> (string, bool)).
func homeDir() (string, bool)    { return util.HomeDir() }
func configHome() (string, bool) { return util.ConfigHome() }

func onOff(brightness uint8) string {
	if brightness > 0 {
		return "on "
	}
	return "off"
}

func cmdDoctor() int {
	fmt.Println("== scrollock-rgb check ==")
	if util.IsRoot() {
		fmt.Println("note: running as root; session/config checks may be inaccurate.")
	}

	session := desktop.DetectSession()
	home, _ := homeDir()
	config, _ := configHome()
	fmt.Printf("session: %s\n", session.Label())

	rc := 0

	if base, err := desktop.XkbOptionSupported(home); err == nil {
		fmt.Printf("[OK] xkeyboard-config supports scrolllock:mod3 (%s)\n", base)
	} else {
		fmt.Printf("[FAIL] %s\n", err)
		fmt.Printf("       Install/update it: %s\n", util.XkbInstallHint())
		rc = 1
	}

	runtime, runtimeOk := desktop.RuntimeXkb(session)
	configured, configuredOk := desktop.ConfiguredXkb(session, home, config)
	runtimeHas := runtimeOk && xkbconf.XkbOptionsContain(runtime.Options, xkbconf.XkbOption)
	configuredHas := configuredOk && xkbconf.XkbOptionsContain(configured.Options, xkbconf.XkbOption)
	legacy := desktop.LegacyPatchPresent(home)

	if runtimeHas {
		source := "session"
		if runtimeOk {
			source = runtime.Source
		}
		fmt.Printf("[OK] XKB: ScrollLock is mapped to Mod3 (%s)\n", source)
	} else if configuredHas {
		source := "config"
		if configuredOk {
			source = configured.Source
		}
		if runtimeOk {
			fmt.Printf("[WARN] XKB: scrolllock:mod3 is configured (%s) but not active yet.\n", source)
			fmt.Println("       Log out/in so the compositor rebuilds its keymap.")
			if session.Kind == desktop.DesktopKindHyprland {
				fmt.Println("       Hyprland: `hyprctl reload` may be enough.")
			}
		} else {
			fmt.Printf("[OK] XKB: scrolllock:mod3 is configured (%s); live state unavailable\n", source)
		}
	} else if legacy {
		fmt.Println("[OK] XKB: old system-wide symbols/pc patch is active (obsolete)")
		fmt.Println("       Run `scrollock-rgb fix` to migrate to the clean per-desktop option.")
	} else {
		fmt.Println("[FAIL] XKB: ScrollLock is not mapped to Mod3 for this session.")
		fmt.Println("       Run `scrollock-rgb fix` (no root needed).")
		if session.Kind == desktop.DesktopKindHyprland {
			fmt.Println("       Hyprland re-syncs LEDs to its XKB state on every key press;")
			fmt.Println("       without this option the RGB backlight will flicker while typing.")
		}
		rc = 1
	}

	if legacy {
		fmt.Println("[WARN] old system-wide symbols/pc patch detected (obsolete).")
		fmt.Println("       Remove it safely with: scrollock-rgb fix --restore-legacy")
	}

	if _, stdout, _, found := util.RunOutput("systemctl", []string{"is-active", "scrollock-rgb.service"}); found {
		state := strings.TrimSpace(stdout)
		if state != "" {
			if state == "active" {
				fmt.Println("[OK] guard service is active")
			} else {
				fmt.Printf("[WARN] guard service: %s\n", state)
			}
		}
	}

	kbs, err := discover()
	switch {
	case err != nil:
		fmt.Printf("[FAIL] search: %s\n", util.IOErrorString(err))
		rc = 1
	case len(kbs) == 0:
		fmt.Println("[FAIL] no RGB keyboard found")
		rc = 1
	default:
		for i := range kbs {
			k := &kbs[i]
			fmt.Printf("[%s] %s (%s) Caps/Num lights=%d/%d\n",
				onOff(k.scroll.brightness), k.input, k.deviceName, ledBrightness(k.caps), ledBrightness(k.num))
		}
	}
	return rc
}

func ledBrightness(l *LedState) uint8 {
	if l == nil {
		return 0
	}
	return l.brightness
}

func cmdStatus(filterArg *string) int {
	kbs, err := discover()
	if err != nil {
		fmt.Fprintf(os.Stderr, "search: %s\n", util.IOErrorString(err))
		return 1
	}
	if len(kbs) == 0 {
		fmt.Println("no RGB keyboard found.")
		fmt.Println("hint: run `scrollock-rgb doctor`.")
		return 1
	}
	for i := range kbs {
		k := &kbs[i]
		if filterArg != nil && !matches(k, *filterArg) {
			continue
		}
		fmt.Printf("RGB %s — %s (%s) Caps light=%d Num light=%d\n",
			onOff(k.scroll.brightness), k.input, k.deviceName, ledBrightness(k.caps), ledBrightness(k.num))
	}
	return 0
}

// cmdSet: want < 0 means toggle; otherwise 0 = off, >0 = on.
func cmdSet(want int, device *string, all, noElevate bool) int {
	kbs, err := discover()
	if err != nil {
		fmt.Fprintf(os.Stderr, "search: %s\n", util.IOErrorString(err))
		return 1
	}
	if len(kbs) == 0 {
		fmt.Fprintln(os.Stderr, "no RGB keyboard found")
		return 1
	}
	targets, err := filter(kbs, device, all)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	turningOn := want < 0 || want > 0
	if turningOn && !util.IsRoot() {
		session := desktop.DetectSession()
		home, _ := homeDir()
		config, _ := configHome()
		if !desktop.XkbIsConfigured(session, home, config) {
			fmt.Fprintln(os.Stderr, "note: ScrollLock is not set up as an XKB modifier for this session.")
			fmt.Fprintln(os.Stderr, "      Run `scrollock-rgb fix` once (no root) so Caps/Num cannot kill RGB.")
			if session.Kind == desktop.DesktopKindHyprland {
				fmt.Fprintln(os.Stderr, "      Hyprland will make the RGB flicker until this is fixed.")
			}
			fmt.Fprintln(os.Stderr, "      Turning RGB on directly for now…")
		}
	}
	rc := 0
	for _, t := range targets {
		var wantOn bool
		if want >= 0 {
			wantOn = want > 0
		} else {
			wantOn = reread(&t.scroll).brightness == 0
		}
		// Write the command marker first: the guard may poll the LED between
		// the brightness write and a later save, especially while Caps is on.
		saveIntended(t.input, wantOn)
		if _, err := applyScroll(t, wantOn); err != nil {
			if !noElevate && elevate.NeedsElevationError(err.Error()) {
				elevate.ElevateSelf()
			}
			fmt.Fprintf(os.Stderr, "%s: %s\n", t.input, err)
			rc = 1
		} else {
			state := "off"
			if wantOn {
				state = "on"
			}
			fmt.Printf("%s (%s): RGB %s\n", t.input, t.deviceName, state)
		}
	}
	return rc
}

func cmdFixXkb(dryRun, restoreLegacy, noElevate bool) int {
	return desktop.FixXkb(dryRun, restoreLegacy, noElevate)
}
