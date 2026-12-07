package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

const (
	ledsClass     = "/sys/class/leds"
	inputClass    = "/sys/class/input"
	stateDir      = "/var/lib/scrollock-rgb"
	keyScrolllock = 70
	keyCapslock   = 58
	keyNumlock    = 69
	evKey         = 1
)

// LedState is the cached state of one sysfs LED.
type LedState struct {
	base           string // e.g. /sys/class/leds/input5::scrolllock
	brightnessPath string
	triggerPath    string // empty == no trigger file
	hasTrigger     bool
	brightness     uint8
	maxBrightness  uint8
	triggerActive  string // e.g. "none" parsed from "[none]"
	triggerRaw     string
}

// Keyboard is one discovered keyboard.
type Keyboard struct {
	input      string // e.g. "input5"
	deviceName string
	vidPid     string
	hasVidPid  bool
	events     []string
	scroll     LedState
	caps       *LedState
	num        *LedState
}

// ioErrString renders an error like Rust's io::Error Display
// ("Permission denied (os error 13)").
func ioErrString(err error) string {
	var pe *os.PathError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	var le *os.LinkError
	if errors.As(err, &le) {
		err = le.Err
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		s := errno.Error()
		if s != "" {
			s = strings.ToUpper(s[:1]) + s[1:]
		}
		return fmt.Sprintf("%s (os error %d)", s, int(errno))
	}
	return err.Error()
}

func readTrim(path string) (string, bool) {
	b, err := os.ReadFile(path)
	if err != nil || !utf8.Valid(b) {
		return "", false
	}
	return strings.TrimSpace(string(b)), true
}

func parseU8(s string) (uint8, bool) {
	v, err := strconv.ParseUint(strings.TrimPrefix(s, "+"), 10, 8)
	if err != nil {
		return 0, false
	}
	return uint8(v), true
}

// parseTriggerActive extracts the active trigger from e.g.
// "[none] usb-gadget ... kbd-scrolllock".
func parseTriggerActive(raw string) string {
	i := 0
	for i < len(raw) {
		if raw[i] == '[' {
			j := i + 1
			for j < len(raw) && raw[j] != ']' && j-i < 64 {
				j++
			}
			if j < len(raw) && raw[j] == ']' {
				s := strings.TrimSpace(raw[i+1 : j])
				if s != "" && len(s) <= 32 {
					return s
				}
			}
		}
		i++
	}
	return ""
}

func isDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func validInputName(name string) bool {
	n, ok := strings.CutPrefix(name, "input")
	return ok && n != "" && len(n) <= 8 && isDigits(n)
}

func validLedName(name string) bool {
	head, tail, ok := strings.Cut(name, "::")
	if !ok {
		return false
	}
	if !(tail == "scrolllock" || tail == "capslock" || tail == "numlock") {
		return false
	}
	if !validInputName(head) || len(name) > 64 {
		return false
	}
	for i := 0; i < len(name); i++ {
		b := name[i]
		alnum := (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
		if !(alnum || b == ':' || b == '_' || b == '-') {
			return false
		}
	}
	return true
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func isHex4(s string) bool {
	if len(s) != 4 {
		return false
	}
	for i := 0; i < 4; i++ {
		b := s[i]
		if !((b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')) {
			return false
		}
	}
	return true
}

func findVidPid(inputSys string) (string, bool) {
	cur := filepath.Join(inputSys, "device")
	if canon, err := filepath.EvalSymlinks(cur); err == nil {
		if abs, err := filepath.Abs(canon); err == nil {
			cur = abs
		}
	}
	for i := 0; i < 8; i++ {
		v := filepath.Join(cur, "idVendor")
		p := filepath.Join(cur, "idProduct")
		if isFile(v) && isFile(p) {
			vid, _ := readTrim(v)
			pid, _ := readTrim(p)
			if isHex4(vid) && isHex4(pid) {
				return vid + ":" + pid, true
			}
		}
		par := filepath.Dir(cur)
		if par == cur {
			break
		}
		cur = par
	}
	return "", false
}

func readLed(input, kind string) *LedState {
	ledName := input + "::" + kind
	if !validLedName(ledName) {
		return nil
	}
	base := filepath.Join(ledsClass, ledName)
	if !isDir(base) {
		return nil
	}
	brightnessPath := filepath.Join(base, "brightness")
	if !isFile(brightnessPath) {
		return nil
	}
	triggerPath := filepath.Join(base, "trigger")
	hasTrigger := isFile(triggerPath)
	var brightness uint8
	if s, ok := readTrim(brightnessPath); ok {
		brightness, _ = parseU8(s)
	}
	maxBrightness := uint8(1)
	if s, ok := readTrim(filepath.Join(base, "max_brightness")); ok {
		if v, ok := parseU8(s); ok {
			maxBrightness = v
		}
	}
	if maxBrightness > 16 {
		maxBrightness = 16
	}
	triggerRaw := ""
	if hasTrigger {
		triggerRaw, _ = readTrim(triggerPath)
	}
	led := &LedState{
		base:           base,
		brightnessPath: brightnessPath,
		brightness:     brightness,
		maxBrightness:  maxBrightness,
		triggerActive:  parseTriggerActive(triggerRaw),
		triggerRaw:     triggerRaw,
	}
	if hasTrigger {
		led.hasTrigger = true
		led.triggerPath = triggerPath
	}
	return led
}

func discover() ([]Keyboard, error) {
	entries, err := os.ReadDir(inputClass)
	if err != nil {
		return nil, err
	}
	var out []Keyboard
	for _, entry := range entries {
		name := entry.Name()
		if !validInputName(name) || strings.Contains(name, "::") {
			continue
		}
		scroll := readLed(name, "scrolllock")
		if scroll == nil {
			continue
		}
		inputSys := filepath.Join(inputClass, name)
		deviceName, ok := readTrim(filepath.Join(inputSys, "name"))
		if !ok {
			deviceName = "(unknown)"
		}
		if r := []rune(deviceName); len(r) > 128 {
			deviceName = string(r[:128])
		}
		vidPid, hasVidPid := findVidPid(inputSys)

		var events []string
		if rd, err := os.ReadDir(inputSys); err == nil {
			for _, e := range rd {
				en := e.Name()
				rest, ok := strings.CutPrefix(en, "event")
				if !ok || rest == "" || len(rest) > 6 || !isDigits(rest) {
					continue
				}
				events = append(events, "/dev/input/"+en)
			}
		}
		sort.Strings(events)
		if len(events) > 8 {
			events = events[:8]
		}
		out = append(out, Keyboard{
			input:      name,
			deviceName: deviceName,
			vidPid:     vidPid,
			hasVidPid:  hasVidPid,
			events:     events,
			caps:       readLed(name, "capslock"),
			num:        readLed(name, "numlock"),
			scroll:     *scroll,
		})
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].input < out[b].input })
	return out, nil
}

func matches(kb *Keyboard, f string) bool {
	f = strings.ToLower(f)
	vp := ""
	if kb.hasVidPid {
		vp = kb.vidPid
	}
	return strings.Contains(strings.ToLower(kb.input), f) ||
		strings.Contains(strings.ToLower(kb.deviceName), f) ||
		strings.Contains(strings.ToLower(vp), f)
}

// filter applies to every keyboard without --device. `all` is accepted for
// compatibility with older installs and ignored.
func filter(kbs []Keyboard, device *string, all bool) ([]*Keyboard, error) {
	_ = all
	var hit []*Keyboard
	if device != nil {
		for i := range kbs {
			if matches(&kbs[i], *device) {
				hit = append(hit, &kbs[i])
			}
		}
		if len(hit) == 0 {
			return nil, fmt.Errorf("no keyboard matches '%s' (try without --device)", *device)
		}
		return hit, nil
	}
	for i := range kbs {
		hit = append(hit, &kbs[i])
	}
	return hit, nil
}

// ---- intended-state memory ----

func intendedPath(input string) (string, bool) {
	if !validInputName(input) {
		return "", false
	}
	return filepath.Join(stateDir, "intended-"+input), true
}

// intentRecord is the state-file record; ok == false means "no memory yet".
type intentRecord struct {
	ok    bool
	on    bool
	stamp uint64
}

func loadIntended(input string) (bool, bool) {
	r := loadIntentRecord(input)
	return r.on, r.ok
}

func loadIntentRecord(input string) intentRecord {
	p, ok := intendedPath(input)
	if !ok {
		return intentRecord{}
	}
	b, err := os.ReadFile(p)
	if err != nil || !utf8.Valid(b) {
		return intentRecord{}
	}
	fields := strings.Fields(string(b))
	if len(fields) == 0 {
		return intentRecord{}
	}
	var on bool
	switch fields[0] {
	case "1":
		on = true
	case "0":
		on = false
	default:
		return intentRecord{}
	}
	var stamp uint64
	if len(fields) > 1 {
		if v, err := strconv.ParseUint(fields[1], 10, 64); err == nil {
			stamp = v
		}
	}
	return intentRecord{ok: true, on: on, stamp: stamp}
}

// saveIntended remembers RGB intent. Best effort.
func saveIntended(input string, on bool) {
	p, ok := intendedPath(input)
	if !ok {
		return
	}
	if os.MkdirAll(stateDir, 0o777) != nil {
		return
	}
	stamp := time.Now().UnixNano()
	if stamp < 0 {
		stamp = 0
	}
	v := 0
	if on {
		v = 1
	}
	_ = os.WriteFile(p, []byte(fmt.Sprintf("%d\n%d\n", v, stamp)), 0o666)
}

// ---- validated privileged writes ----

func validateSysfsFile(path, expect string) (string, error) {
	if len(path) > 256 {
		return "", errors.New("sysfs path too long")
	}
	canon, err := filepath.EvalSymlinks(path)
	if err == nil {
		canon, err = filepath.Abs(canon)
	}
	if err != nil {
		return "", fmt.Errorf("canonicalize %s: %s", path, ioErrString(err))
	}
	if !strings.HasPrefix(canon, "/sys/devices/") {
		return "", fmt.Errorf("refusing to write outside /sys/devices: %s", path)
	}
	if filepath.Base(canon) != expect {
		return "", fmt.Errorf("refusing to write unexpected file: %s", path)
	}
	return canon, nil
}

func writeSysfs(path, expect, value string) error {
	ok := false
	switch expect {
	case "brightness":
		ok = value == "0\n" || value == "1\n"
	case "trigger":
		ok = value == "none\n"
	}
	if !ok {
		return errors.New("refusing to write unexpected sysfs value")
	}
	canon, err := validateSysfsFile(path, expect)
	if err != nil {
		return err
	}
	if err := os.WriteFile(canon, []byte(value), 0o666); err != nil {
		return fmt.Errorf("write %s: %s", path, ioErrString(err))
	}
	return nil
}

func writeTriggerNone(led *LedState) error {
	if !led.hasTrigger {
		return nil
	}
	if led.triggerActive == "none" {
		return nil
	}
	return writeSysfs(led.triggerPath, "trigger", "none\n")
}

func writeBrightness(led *LedState, value uint8) error {
	var v uint8
	if value > 0 {
		v = 1
	}
	if led.brightness == v {
		return nil
	}
	s := "0\n"
	if v > 0 {
		s = "1\n"
	}
	return writeSysfs(led.brightnessPath, "brightness", s)
}

// reread refreshes cached LED state from sysfs.
func reread(led *LedState) *LedState {
	l := *led
	if s, ok := readTrim(l.brightnessPath); ok {
		if v, ok := parseU8(s); ok {
			l.brightness = v
		}
	}
	if l.hasTrigger {
		raw, _ := readTrim(l.triggerPath)
		l.triggerActive = parseTriggerActive(raw)
		l.triggerRaw = raw
	}
	return &l
}

func b2u(b bool) uint8 {
	if b {
		return 1
	}
	return 0
}

// applyScroll sets the ScrollLock LED only. Order: trigger none, brightness,
// then verify.
func applyScroll(kb *Keyboard, wantOn bool) (bool, error) {
	scroll := reread(&kb.scroll)
	changed := false
	if scroll.hasTrigger && scroll.triggerActive != "none" {
		if err := writeTriggerNone(scroll); err != nil {
			return false, err
		}
		changed = true
	}
	want := b2u(wantOn)
	scroll2 := reread(&kb.scroll)
	cur := b2u(scroll2.brightness > 0)
	if cur != want {
		if err := writeBrightness(scroll2, want); err != nil {
			return false, err
		}
		changed = true
	}
	verify := reread(&kb.scroll)
	got := b2u(verify.brightness > 0)
	if got != want {
		return false, fmt.Errorf("%s: could not set RGB (wanted %d, got %d, trigger=%s)",
			kb.input, want, verify.brightness, verify.triggerActive)
	}
	return changed, nil
}

func sysfsWritable(kb *Keyboard) bool {
	return pathWritable(kb.scroll.brightnessPath) &&
		(!kb.scroll.hasTrigger || pathWritable(kb.scroll.triggerPath))
}

func pathWritable(path string) bool {
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err == nil {
		f.Close()
		return true
	}
	return !errors.Is(err, os.ErrPermission)
}
