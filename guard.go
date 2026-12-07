package main

import (
	"fmt"
	"os"
	"time"

	"github.com/peter5235252/scrollock-rgb/internal/desktop"
	"github.com/peter5235252/scrollock-rgb/internal/elevate"
	"github.com/peter5235252/scrollock-rgb/internal/util"
)

const monitorChanSize = 1024

// guardStep applies the intended RGB state and repairs Caps/Num kills
// (--emulate-toggle legacy mode). Returns a log line ("" for none).
func guardStep(kb *Keyboard, intendedOn *bool, suppressLocks bool) (string, error) {
	lockActivity := false
	if suppressLocks {
		for _, led := range []*LedState{kb.caps, kb.num} {
			if led == nil {
				continue
			}
			cur := reread(led)
			trigBad := cur.hasTrigger && cur.triggerActive != "none"
			lit := cur.brightness != 0
			if trigBad {
				if err := writeTriggerNone(cur); err != nil {
					return "", err
				}
			}
			if lit {
				if err := writeBrightness(reread(led), 0); err != nil {
					return "", err
				}
			}
			if trigBad || lit {
				lockActivity = true
			}
		}
	}

	s := reread(&kb.scroll)
	if s.hasTrigger && s.triggerActive != "none" {
		if err := writeTriggerNone(s); err != nil {
			return "", err
		}
	}

	want := b2u(*intendedOn)
	s2 := reread(&kb.scroll)
	cur := b2u(s2.brightness > 0)
	if cur == want {
		return "", nil
	}
	if err := writeBrightness(s2, want); err != nil {
		return "", err
	}
	verify := reread(&kb.scroll)
	got := b2u(verify.brightness > 0)
	if got != want {
		return "", fmt.Errorf("%s: could not set RGB (wanted %d, got %d, trigger=%s)",
			kb.input, want, verify.brightness, verify.triggerActive)
	}
	if want == 1 && lockActivity {
		return fmt.Sprintf("%s: RGB back on (a Caps/Num press had turned it off)", kb.input), nil
	}
	if want == 1 {
		return fmt.Sprintf("%s: RGB on", kb.input), nil
	}
	return fmt.Sprintf("%s: RGB off", kb.input), nil
}

// optU8 is Rust's Option<u8>.
type optU8 struct {
	v  uint8
	ok bool
}

func (o optU8) String() string {
	if !o.ok {
		return "None"
	}
	return fmt.Sprintf("Some(%d)", o.v)
}

func (o optU8) orZero() uint8 {
	if o.ok {
		return o.v
	}
	return 0
}

// FollowState is the state for the default "follow the compositor" mode.
type FollowState struct {
	lastOn bool
	caps   optU8
	num    optU8
	// last state-file record seen, used to recognise on/off/toggle commands.
	fileRecord intentRecord
	// zero time == None.
	lockUntil   time.Time
	scrollUntil time.Time
}

func lockBrightness(led *LedState) optU8 {
	if led == nil {
		return optU8{}
	}
	return optU8{reread(led).brightness, true}
}

// FollowAction is the decision for an observed ScrollLock LED state.
type FollowAction int

const (
	FollowActionKeep FollowAction = iota
	FollowActionAdopt
	FollowActionRepair
)

func followAction(lastOn, curOn, recentLock, userToggle, commandChanged bool) FollowAction {
	if curOn == lastOn {
		return FollowActionKeep
	} else if commandChanged || userToggle {
		return FollowActionAdopt
	} else if !curOn && lastOn && recentLock {
		return FollowActionRepair
	}
	return FollowActionAdopt
}

func guardStepFollow(kb *Keyboard, state *FollowState, suppressLocks bool) (string, error) {
	now := time.Now()
	caps := lockBrightness(kb.caps)
	num := lockBrightness(kb.num)

	lockActivity := caps != state.caps || num != state.num || caps.orZero() > 0 || num.orZero() > 0
	if lockActivity {
		state.lockUntil = now.Add(400 * time.Millisecond)
	}

	if suppressLocks {
		for _, led := range []*LedState{kb.caps, kb.num} {
			if led == nil {
				continue
			}
			cur := reread(led)
			trigBad := cur.hasTrigger && cur.triggerActive != "none"
			lit := cur.brightness != 0
			if trigBad {
				if err := writeTriggerNone(cur); err != nil {
					return "", err
				}
			}
			if lit {
				if err := writeBrightness(reread(led), 0); err != nil {
					return "", err
				}
			}
		}
		caps = lockBrightness(kb.caps)
		num = lockBrightness(kb.num)
	}
	state.caps = caps
	state.num = num

	s := reread(&kb.scroll)
	if s.hasTrigger && s.triggerActive != "none" {
		if err := writeTriggerNone(s); err != nil {
			return "", err
		}
	}

	cur := reread(&kb.scroll)
	curOn := cur.brightness > 0
	recentLock := !state.lockUntil.IsZero() && !now.After(state.lockUntil)
	userToggle := !state.scrollUntil.IsZero() && !now.After(state.scrollUntil)
	fileRecord := loadIntentRecord(kb.input)
	commandChanged := fileRecord != state.fileRecord
	if commandChanged {
		state.fileRecord = fileRecord
	}
	if _, ok := os.LookupEnv("SCROLLOCK_RGB_DEBUG"); ok {
		fmt.Fprintf(os.Stderr, "debug %s last_on=%t cur_on=%t caps=%s num=%s lock=%t scroll_key=%t command=%t\n",
			kb.input, state.lastOn, curOn, caps, num, recentLock, userToggle, commandChanged)
	}

	switch followAction(state.lastOn, curOn, recentLock, userToggle, commandChanged) {
	case FollowActionKeep:
		return "", nil
	case FollowActionRepair:
		if err := writeBrightness(cur, 1); err != nil {
			return "", err
		}
		verify := reread(&kb.scroll)
		if verify.brightness == 0 {
			return "", fmt.Errorf("%s: could not restore RGB (trigger=%s)", kb.input, verify.triggerActive)
		}
		state.lockUntil = time.Time{}
		return fmt.Sprintf("%s: RGB back on (a Caps/Num press had turned it off)", kb.input), nil
	default: // Adopt
		state.lastOn = curOn
		state.lockUntil = time.Time{}
		state.scrollUntil = time.Time{}
		saveIntended(kb.input, curOn)
		state.fileRecord = loadIntentRecord(kb.input)
		if curOn {
			return fmt.Sprintf("%s: RGB on", kb.input), nil
		}
		return fmt.Sprintf("%s: RGB off", kb.input), nil
	}
}

func clampU64(v, lo, hi uint64) uint64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func cmdGuard(device *string, all, suppressLocks, emulateToggle bool, intervalMs, iterations uint64, noElevate bool) int {
	interval := time.Duration(clampU64(intervalMs, 20, 2000)) * time.Millisecond
	pre, err := discover()
	if err != nil {
		fmt.Fprintf(os.Stderr, "watch: %s\n", util.IOErrorString(err))
		return 1
	}
	preTargets, err := filter(pre, device, all)
	if err != nil {
		fmt.Fprintf(os.Stderr, "watch: %s\n", err)
		return 1
	}
	if len(preTargets) == 0 {
		fmt.Fprintln(os.Stderr, "watch: no matching keyboards")
		return 1
	}
	if !noElevate {
		for _, t := range preTargets {
			if !sysfsWritable(t) {
				elevate.ElevateSelf()
				break
			}
		}
	}

	// Warn about the Hyprland flicker when running from a user session.
	session := desktop.DetectSession()
	if session.Kind == desktop.DesktopKindHyprland {
		home, _ := homeDir()
		config, _ := configHome()
		if !desktop.XkbIsConfigured(session, home, config) {
			fmt.Fprintln(os.Stderr, "warning: Hyprland controls the ScrollLock LED and scrolllock:mod3")
			fmt.Fprintln(os.Stderr, "         is not configured. The RGB may flicker while typing.")
			fmt.Fprintln(os.Stderr, "         Run `scrollock-rgb fix` once, then log out/in.")
		}
	}

	if !emulateToggle {
		return cmdGuardFollow(preTargets, device, all, interval, iterations, suppressLocks, noElevate)
	}

	// --emulate-toggle: the old pre-fix behaviour, opt-in only.
	intents := map[string]bool{}
	for _, t := range preTargets {
		v, ok := loadIntended(t.input)
		if !ok {
			saveIntended(t.input, true)
			v = true
		}
		intents[t.input] = v
	}

	tx := make(chan MonitorMsg, monitorChanSize)
	monitored := map[string]bool{}
	lastToggle := map[string]time.Time{}

	fmt.Printf("watching %d keyboard(s) every %d ms — ScrollLock toggles RGB (Ctrl-C to stop)…\n",
		len(preTargets), interval.Milliseconds())
	var n uint64
	for {
		kbs, err := discover()
		if err != nil {
			fmt.Fprintf(os.Stderr, "watch: %s\n", util.IOErrorString(err))
			return 1
		}
		targets, err := filter(kbs, device, all)
		if err != nil {
			fmt.Fprintf(os.Stderr, "watch: %s\n", err)
			return 1
		}
		if len(targets) == 0 {
			fmt.Fprintln(os.Stderr, "watch: no matching keyboards")
			return 1
		}

		syncMonitors(targets, monitored, tx)
		drainMonitorMessages(tx, intents, lastToggle, monitored)

		for _, t := range targets {
			drainMonitorMessages(tx, intents, lastToggle, monitored)
			intended, ok := intents[t.input]
			if !ok {
				v, found := loadIntended(t.input)
				if !found {
					saveIntended(t.input, true)
					v = true
				}
				intended = v
			}
			if v, found := loadIntended(t.input); found {
				intended = v
			}
			intents[t.input] = intended
			line, err := guardStep(t, &intended, suppressLocks)
			intents[t.input] = intended
			if err != nil {
				if !noElevate && elevate.NeedsElevationError(err.Error()) {
					elevate.ElevateSelf()
				}
				fmt.Fprintf(os.Stderr, "watch %s: %s\n", t.input, err)
			} else if line != "" {
				fmt.Println(line)
			}
		}
		n++
		if iterations > 0 && n >= iterations {
			return 0
		}
		time.Sleep(interval)
	}
}

func newFollowState(t *Keyboard, lastOn bool, caps, num optU8) *FollowState {
	return &FollowState{
		lastOn:     lastOn,
		caps:       caps,
		num:        num,
		fileRecord: loadIntentRecord(t.input),
	}
}

func cmdGuardFollow(preTargets []*Keyboard, device *string, all bool, interval time.Duration, iterations uint64, suppressLocks, noElevate bool) int {
	states := map[string]*FollowState{}

	// Apply the remembered intent once at startup, then follow the desktop.
	for _, t := range preTargets {
		intended, ok := loadIntended(t.input)
		if !ok {
			saveIntended(t.input, true)
			intended = true
		}
		before := reread(&t.scroll)
		if (before.brightness > 0) != intended {
			if err := writeBrightness(before, b2u(intended)); err != nil {
				if !noElevate && elevate.NeedsElevationError(err.Error()) {
					elevate.ElevateSelf()
				}
				fmt.Fprintf(os.Stderr, "watch %s: %s\n", t.input, err)
			}
		}
		nowOn := reread(&t.scroll).brightness > 0
		caps := lockBrightness(t.caps)
		num := lockBrightness(t.num)
		states[t.input] = newFollowState(t, nowOn, caps, num)
	}

	tx := make(chan MonitorMsg, monitorChanSize)
	monitored := map[string]bool{}

	fmt.Printf("watching %d keyboard(s) every %d ms — following the desktop; repairing Caps/Num kills (Ctrl-C to stop)…\n",
		len(preTargets), interval.Milliseconds())

	var n uint64
	for {
		kbs, err := discover()
		if err != nil {
			fmt.Fprintf(os.Stderr, "watch: %s\n", util.IOErrorString(err))
			return 1
		}
		targets, err := filter(kbs, device, all)
		if err != nil {
			fmt.Fprintf(os.Stderr, "watch: %s\n", err)
			return 1
		}
		if len(targets) == 0 {
			fmt.Fprintln(os.Stderr, "watch: no matching keyboards")
			return 1
		}
		for input := range states {
			found := false
			for _, t := range targets {
				if t.input == input {
					found = true
					break
				}
			}
			if !found {
				delete(states, input)
			}
		}

		for _, t := range targets {
			if _, ok := states[t.input]; !ok {
				nowOn := reread(&t.scroll).brightness > 0
				states[t.input] = newFollowState(t, nowOn, lockBrightness(t.caps), lockBrightness(t.num))
			}
		}

		syncMonitors(targets, monitored, tx)
		drainFollowMessages(tx, states, monitored)

		for _, t := range targets {
			state, ok := states[t.input]
			if !ok {
				continue
			}
			line, err := guardStepFollow(t, state, suppressLocks)
			if err != nil {
				if !noElevate && elevate.NeedsElevationError(err.Error()) {
					elevate.ElevateSelf()
				}
				fmt.Fprintf(os.Stderr, "watch %s: %s\n", t.input, err)
			} else if line != "" {
				fmt.Println(line)
			}
		}
		n++
		if iterations > 0 && n >= iterations {
			return 0
		}
		time.Sleep(interval)
	}
}
