// Package desktop implements desktop/WM detection and the cross-distro
// `scrollock-rgb fix` implementation.
//
// The permanent fix is the standard XKB option `scrolllock:mod3`. It is
// applied to the user's own compositor configuration, never by patching
// `/usr/share/X11/xkb/symbols/pc`. This is what makes Caps/Num stop killing
// RGB on every compositor, including Hyprland (which otherwise forces the
// ScrollLock LED back to its own XKB state and makes it flicker).
package desktop

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/peter5235252/scrollock-rgb/internal/elevate"
	"github.com/peter5235252/scrollock-rgb/internal/util"
	"github.com/peter5235252/scrollock-rgb/internal/xkbconf"
)

const (
	configBackupSuffix = ".bak-scrollock-rgb"
	legacyLine         = "modifier_map Mod3 { Scroll_Lock };"
	maxConfigBytes     = 2 * 1024 * 1024
)

/* ---------------- small path and string helpers ---------------- */

// joinPath joins without cleaning; an absolute name replaces base.
func joinPath(base, name string) string {
	if strings.HasPrefix(name, "/") {
		return name
	}
	if base == "" {
		return name
	}
	if strings.HasSuffix(base, "/") {
		return base + name
	}
	return base + "/" + name
}

// splitLinesTrimCR splits on '\n', strips a trailing '\r' from every line
// (including a final unterminated one), and does not yield a final empty line.
func splitLinesTrimCR(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, "\n")
	if parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	for i, p := range parts {
		parts[i] = strings.TrimSuffix(p, "\r")
	}
	return parts
}

func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func pathExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// canonicalize returns an absolute path with all symlinks resolved; the path
// must exist.
func canonicalize(p string) (string, error) {
	if p == "" {
		return "", &os.PathError{Op: "canonicalize", Path: p, Err: syscall.ENOENT}
	}
	abs := p
	if !filepath.IsAbs(abs) {
		wd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		abs = wd + "/" + abs
	}
	return filepath.EvalSymlinks(abs)
}

// pathStartsWith reports whether path is root or lies below it, comparing whole
// path components, for clean paths.
func pathStartsWith(path, root string) bool {
	if path == root {
		return true
	}
	if root == "/" {
		return strings.HasPrefix(path, "/")
	}
	return strings.HasPrefix(path, strings.TrimSuffix(root, "/")+"/")
}

func readToString(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(data) {
		return "", fmt.Errorf("%s: not valid UTF-8", path)
	}
	return string(data), nil
}

/* ---------------- thin wrappers over util (single adaptation point) ---------------- */

func runOutput(program string, args ...string) (success bool, stdout, stderr string, found bool) {
	return util.RunOutput(program, args)
}

func runCapture(program string, args ...string) (string, bool) {
	return util.RunCapture(program, args)
}

/* ---------------- session detection ---------------- */

// DesktopKind identifies the desktop environment or compositor.
type DesktopKind int

const (
	DesktopKindHyprland DesktopKind = iota
	DesktopKindSway
	DesktopKindKde
	DesktopKindGnome
	DesktopKindNiri
	DesktopKindX11
	DesktopKindOtherWayland
	DesktopKindUnknown
)

func (k DesktopKind) label() string {
	switch k {
	case DesktopKindHyprland:
		return "Hyprland"
	case DesktopKindSway:
		return "Sway"
	case DesktopKindKde:
		return "KDE Plasma"
	case DesktopKindGnome:
		return "GNOME"
	case DesktopKindNiri:
		return "niri"
	case DesktopKindX11:
		return "X11"
	case DesktopKindOtherWayland:
		return "Wayland compositor"
	default:
		return "unknown session"
	}
}

// String returns the human label of the kind.
func (k DesktopKind) String() string { return k.label() }

// Session describes the detected graphical session.
type Session struct {
	Kind    DesktopKind
	Wayland bool
	X11     bool
	desktop string
}

// Label returns the human-readable session description.
func (s Session) Label() string {
	label := s.Kind.label()
	if s.Kind != DesktopKindX11 && s.Kind != DesktopKindOtherWayland && s.Kind != DesktopKindUnknown {
		if s.Wayland {
			label += " (Wayland)"
		} else if s.X11 {
			label += " (X11)"
		}
	}
	if s.Kind == DesktopKindUnknown && s.desktop != "" {
		label += fmt.Sprintf(" [%s]", s.desktop)
	} else if s.Kind == DesktopKindUnknown {
		if s.Wayland {
			label += " (Wayland)"
		} else if s.X11 {
			label += " (X11)"
		}
	}
	return label
}

func envNonempty(name string) (string, bool) {
	v, ok := os.LookupEnv(name)
	if !ok {
		return "", false
	}
	v = strings.TrimSpace(v)
	if v == "" {
		return "", false
	}
	return v, true
}

func envNonemptyOr(name string) string {
	v, _ := envNonempty(name)
	return v
}

// DetectSession detects the session of the current effective user.
func DetectSession() Session {
	uid, ok := util.CurrentEuid()
	return DetectSessionFor(uid, ok)
}

// DetectSessionFor detects the session; hasUID=false means "any user".
func DetectSessionFor(uid uint32, hasUID bool) Session {
	desktop := ""
	var kind DesktopKind
	haveKind := false
	set := func(k DesktopKind) { kind, haveKind = k, true }

	if _, ok := envNonempty("HYPRLAND_INSTANCE_SIGNATURE"); ok {
		set(DesktopKindHyprland)
	} else if _, ok := envNonempty("SWAYSOCK"); ok {
		set(DesktopKindSway)
	} else if _, ok := envNonempty("NIRI_SOCKET"); ok {
		set(DesktopKindNiri)
	}

	if !haveKind {
		var names []string
		for _, k := range []string{"XDG_CURRENT_DESKTOP", "XDG_SESSION_DESKTOP", "DESKTOP_SESSION"} {
			if v, ok := envNonempty(k); ok {
				names = append(names, v)
			}
		}
		desktop = strings.Join(names, ":")
		lower := asciiLower(desktop)
		has := func(subs ...string) bool {
			for _, s := range subs {
				if strings.Contains(lower, s) {
					return true
				}
			}
			return false
		}
		switch {
		case has("hyprland"):
			set(DesktopKindHyprland)
		case has("sway"):
			set(DesktopKindSway)
		case has("kde", "plasma"):
			set(DesktopKindKde)
		case has("gnome", "ubuntu"):
			set(DesktopKindGnome)
		case has("niri"):
			set(DesktopKindNiri)
		case has("xfce", "lxde", "lxqt", "mate", "cinnamon", "budgie", "pantheon", "unity",
			"i3", "bspwm", "openbox", "awesome", "dwm", "icewm", "fluxbox", "enlightenment", "qtile"):
			set(DesktopKindX11)
		case has("river", "wayfire", "labwc", "cosmic"):
			set(DesktopKindOtherWayland)
		}
	}

	if !haveKind {
		if k, ok := detectFromProcesses(uid, hasUID); ok {
			set(k)
		}
	}

	sessionType := asciiLower(envNonemptyOr("XDG_SESSION_TYPE"))
	sessionSaysWayland := strings.Contains(sessionType, "wayland")
	sessionSaysX11 := strings.Contains(sessionType, "x11")
	var wayland bool
	switch {
	case sessionSaysWayland:
		wayland = true
	case sessionSaysX11:
		wayland = false
	default:
		_, hasWD := envNonempty("WAYLAND_DISPLAY")
		wayland = hasWD || (haveKind && (kind == DesktopKindHyprland || kind == DesktopKindSway || kind == DesktopKindNiri))
	}
	var x11 bool
	switch {
	case sessionSaysX11:
		x11 = true
	case sessionSaysWayland:
		x11 = false
	default:
		_, hasD := envNonempty("DISPLAY")
		x11 = hasD || (haveKind && kind == DesktopKindX11)
	}

	if !haveKind {
		switch {
		case wayland:
			kind = DesktopKindOtherWayland
		case x11:
			kind = DesktopKindX11
		default:
			kind = DesktopKindUnknown
		}
	}

	return Session{Kind: kind, Wayland: wayland, X11: x11, desktop: desktop}
}

func detectFromProcesses(uid uint32, hasUID bool) (DesktopKind, bool) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0, false
	}
	found := map[DesktopKind]bool{}
	for _, entry := range entries {
		pid := entry.Name()
		if pid == "" {
			continue
		}
		numeric := true
		for i := 0; i < len(pid); i++ {
			if pid[i] < '0' || pid[i] > '9' {
				numeric = false
				break
			}
		}
		if !numeric {
			continue
		}
		dir := "/proc/" + pid
		if hasUID {
			st, err := os.Stat(dir)
			if err != nil {
				continue
			}
			sys, ok := st.Sys().(*syscall.Stat_t)
			if !ok || sys.Uid != uid {
				continue
			}
		}
		comm, err := readToString(dir + "/comm")
		if err != nil {
			continue
		}
		switch strings.TrimSpace(comm) {
		case "Hyprland":
			found[DesktopKindHyprland] = true
		case "sway":
			found[DesktopKindSway] = true
		case "niri":
			found[DesktopKindNiri] = true
		case "kwin_wayland", "kwin_x11", "plasmashell":
			found[DesktopKindKde] = true
		case "gnome-shell":
			found[DesktopKindGnome] = true
		case "Xorg":
			found[DesktopKindX11] = true
		}
	}
	for _, k := range []DesktopKind{
		DesktopKindHyprland, DesktopKindSway, DesktopKindNiri,
		DesktopKindKde, DesktopKindGnome, DesktopKindX11,
	} {
		if found[k] {
			return k, true
		}
	}
	return 0, false
}

/* ---------------- config paths ---------------- */

func hyprConfigFile(config string) string {
	dir := joinPath(config, "hypr")
	lua := joinPath(dir, "hyprland.lua")
	conf := joinPath(dir, "hyprland.conf")
	if isFile(lua) {
		return lua
	}
	return conf
}

func swayConfigFile(config string) string { return joinPath(config, "sway/config") }

func kxkbrcFile(config string) string { return joinPath(config, "kxkbrc") }

func niriConfigFile(config string) string { return joinPath(config, "niri/config.kdl") }

func envdFile(config string) string {
	return joinPath(config, "environment.d/90-scrollock-rgb.conf")
}

func xprofileCandidates(home string) []string {
	var files []string
	for _, name := range []string{".xprofile", ".xsessionrc"} {
		p := joinPath(home, name)
		if isFile(p) {
			files = append(files, p)
		}
	}
	if len(files) == 0 {
		name := ".xprofile"
		if util.GetDistroFamily() == util.DistroFamilyDebian {
			name = ".xsessionrc"
		}
		files = append(files, joinPath(home, name))
	}
	return files
}

/* ---------------- XKB data discovery ---------------- */

// XkbBaseDirs lists existing xkeyboard-config data directories. An empty home
// means "unknown".
func XkbBaseDirs(home string) []string {
	var candidates []string
	if root, ok := os.LookupEnv("XKB_CONFIG_ROOT"); ok {
		candidates = append(candidates, root)
	}
	candidates = append(candidates,
		"/usr/share/X11/xkb",
		"/usr/share/xkeyboard-config-2",
		"/usr/local/share/X11/xkb",
		"/usr/share/xkb",
		"/run/current-system/sw/share/X11/xkb",
		"/nix/var/nix/profiles/default/share/X11/xkb",
	)
	if home != "" {
		candidates = append(candidates, joinPath(home, ".nix-profile/share/X11/xkb"))
		candidates = append(candidates, joinPath(home, ".local/share/X11/xkb"))
	}
	var out, seen []string
	for _, candidate := range candidates {
		if !isDir(candidate) {
			continue
		}
		key, err := canonicalize(candidate)
		if err != nil {
			key = candidate
		}
		dup := false
		for _, s := range seen {
			if s == key {
				dup = true
				break
			}
		}
		if !dup {
			seen = append(seen, key)
			out = append(out, candidate)
		}
	}
	return out
}

// XkbOptionSupported returns the xkeyboard-config base that provides the
// scrolllock:mod3 option.
func XkbOptionSupported(home string) (string, error) {
	for _, base := range XkbBaseDirs(home) {
		for _, rules := range []string{"rules/evdev", "rules/base"} {
			if text, err := readSmall(joinPath(base, rules)); err == nil {
				if strings.Contains(text, xkbconf.XkbOption) {
					return base, nil
				}
			}
		}
		if text, err := readSmall(joinPath(base, "symbols/scrolllock")); err == nil {
			if strings.Contains(text, "mod3") && strings.Contains(text, "Scroll_Lock") {
				return base, nil
			}
		}
	}
	if out, ok := runCapture("xkbcli", "compile-keymap", "--layout", "us", "--options", xkbconf.XkbOption); ok {
		for _, l := range splitLinesTrimCR(out) {
			if strings.Contains(l, "modifier_map Mod3") && strings.Contains(l, "<SCLK>") {
				return "xkbcli", nil
			}
		}
	}
	return "", errors.New("xkeyboard-config does not provide the scrolllock:mod3 option")
}

// LegacyPair is a (symbols/pc, backup) path pair.
type LegacyPair struct {
	Pc     string
	Backup string
}

func legacyPairs(home string) []LegacyPair {
	var out []LegacyPair
	for _, base := range XkbBaseDirs(home) {
		pc := joinPath(base, "symbols/pc")
		backup := joinPath(base, "symbols/pc"+configBackupSuffix)
		if isFile(pc) || isFile(backup) {
			out = append(out, LegacyPair{Pc: pc, Backup: backup})
		}
	}
	return out
}

func hasLegacyLine(text string) bool {
	for _, l := range splitLinesTrimCR(text) {
		if strings.TrimSpace(l) == legacyLine {
			return true
		}
	}
	return false
}

// LegacyPatchPresent reports whether the obsolete symbols/pc patch is present.
func LegacyPatchPresent(home string) bool {
	for _, p := range legacyPairs(home) {
		if text, err := readSmall(p.Pc); err == nil && hasLegacyLine(text) {
			return true
		}
	}
	return false
}

func readSmall(path string) (string, error) {
	meta, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if uint64(meta.Size()) > maxConfigBytes {
		return "", fmt.Errorf("%s: refusing oversized file", path)
	}
	text, err := readToString(path)
	if err != nil {
		return "", err
	}
	return text, nil
}

/* ---------------- runtime / configured option queries ---------------- */

// XkbOptions is a set of XKB options plus where they came from.
type XkbOptions struct {
	Options string
	Source  string
}

const gsettingsSchema = "org.gnome.desktop.input-sources"

// RuntimeXkb queries the live XKB options of the session.
func RuntimeXkb(session Session) (XkbOptions, bool) {
	switch {
	case session.Kind == DesktopKindHyprland:
		out, ok := runCapture("hyprctl", "getoption", "input:kb_options")
		if !ok {
			return XkbOptions{}, false
		}
		return XkbOptions{Options: xkbconf.ParseHyprGetoption(out), Source: "hyprctl"}, true
	case session.Kind == DesktopKindSway:
		return XkbOptions{}, false
	case session.Kind == DesktopKindKde:
		out, ok := runCapture("setxkbmap", "-query")
		if !ok {
			return XkbOptions{}, false
		}
		return XkbOptions{Options: xkbconf.ParseSetxkbmapOptions(out), Source: "setxkbmap (XWayland)"}, true
	case session.Kind == DesktopKindGnome:
		out, ok := runCapture("gsettings", "get", gsettingsSchema, "xkb-options")
		if !ok {
			return XkbOptions{}, false
		}
		return XkbOptions{Options: strings.Join(xkbconf.ParseGsettingsList(out), ","), Source: "gsettings"}, true
	case (session.Kind == DesktopKindX11 || session.Kind == DesktopKindUnknown) && session.X11:
		out, ok := runCapture("setxkbmap", "-query")
		if !ok {
			return XkbOptions{}, false
		}
		return XkbOptions{Options: xkbconf.ParseSetxkbmapOptions(out), Source: "setxkbmap"}, true
	}
	return XkbOptions{}, false
}

// ConfiguredXkb reads the options configured in the user's config files. An
// empty home or config means "unknown".
func ConfiguredXkb(session Session, home, config string) (XkbOptions, bool) {
	if home == "" || config == "" {
		return XkbOptions{}, false
	}
	fromFile := func(path string, parse func(string) string) (XkbOptions, bool) {
		text, err := readSmall(path)
		if err != nil {
			return XkbOptions{}, false
		}
		return XkbOptions{Options: parse(text), Source: path}, true
	}
	switch session.Kind {
	case DesktopKindHyprland:
		return fromFile(hyprConfigFile(config), xkbconf.HyprOptionsFromText)
	case DesktopKindSway:
		return fromFile(swayConfigFile(config), xkbconf.SwayOptionsFromText)
	case DesktopKindKde:
		return fromFile(kxkbrcFile(config), xkbconf.KdeOptionsFromText)
	case DesktopKindGnome:
		out, ok := runCapture("gsettings", "get", gsettingsSchema, "xkb-options")
		if !ok {
			return XkbOptions{}, false
		}
		return XkbOptions{Options: strings.Join(xkbconf.ParseGsettingsList(out), ","), Source: "gsettings"}, true
	case DesktopKindNiri:
		return fromFile(niriConfigFile(config), xkbconf.NiriOptionsFromText)
	default: // X11 | OtherWayland | Unknown
		for _, path := range xprofileCandidates(home) {
			if text, err := readSmall(path); err == nil {
				options := xkbconf.XprofileOptionsFromText(text)
				if options != "" {
					return XkbOptions{Options: options, Source: path}, true
				}
			}
		}
		return fromFile(envdFile(config), xkbconf.EnvdOptionsFromText)
	}
}

// XkbIsConfigured reports whether the scrolllock:mod3 option is active or
// configured by any known mechanism.
func XkbIsConfigured(session Session, home, config string) bool {
	if rt, ok := RuntimeXkb(session); ok {
		if xkbconf.XkbOptionsContain(rt.Options, xkbconf.XkbOption) {
			return true
		}
	}
	if cf, ok := ConfiguredXkb(session, home, config); ok {
		if xkbconf.XkbOptionsContain(cf.Options, xkbconf.XkbOption) {
			return true
		}
	}
	if v, ok := envNonempty("XKB_DEFAULT_OPTIONS"); ok && xkbconf.XkbOptionsContain(v, xkbconf.XkbOption) {
		return true
	}
	return LegacyPatchPresent(home)
}

func optionsForFix(session Session, home, config string) (string, string) {
	if rt, ok := RuntimeXkb(session); ok {
		if strings.TrimSpace(rt.Options) != "" {
			return rt.Options, rt.Source
		}
	}
	if cf, ok := ConfiguredXkb(session, home, config); ok {
		if strings.TrimSpace(cf.Options) != "" {
			return cf.Options, cf.Source
		}
	}
	return envNonemptyOr("XKB_DEFAULT_OPTIONS"), "environment"
}

/* ---------------- safe user config writing ---------------- */

func canonicalRoots(home, config string) ([]string, error) {
	var roots []string
	for _, p := range []string{home, config} {
		if err := os.MkdirAll(p, 0o777); err != nil {
			return nil, err
		}
		canon, err := canonicalize(p)
		if err != nil {
			return nil, err
		}
		dup := false
		for _, r := range roots {
			if r == canon {
				dup = true
				break
			}
		}
		if !dup {
			roots = append(roots, canon)
		}
	}
	return roots, nil
}

// parentDir returns the parent directory of p; ok is false for "" and "/".
func parentDir(p string) (string, bool) {
	if p == "" || p == "/" {
		return "", false
	}
	trimmed := strings.TrimRight(p, "/")
	i := strings.LastIndex(trimmed, "/")
	switch {
	case i < 0:
		return "", true
	case i == 0:
		return "/", true
	default:
		return strings.TrimRight(trimmed[:i], "/"), true
	}
}

// baseName returns the final path component; ok is false when there is none
// (empty, "/", ".", "..").
func baseName(p string) (string, bool) {
	trimmed := strings.TrimRight(p, "/")
	if trimmed == "" {
		return "", false
	}
	name := trimmed
	if i := strings.LastIndex(trimmed, "/"); i >= 0 {
		name = trimmed[i+1:]
	}
	if name == "" || name == "." || name == ".." {
		return "", false
	}
	return name, true
}

func safeUserPath(path string, roots []string) (string, error) {
	var resolved string
	if pathExists(path) {
		c, err := canonicalize(path)
		if err != nil {
			return "", err
		}
		resolved = c
	} else {
		parent, ok := parentDir(path)
		if !ok {
			return "", fmt.Errorf("%s: no parent directory", path)
		}
		if err := os.MkdirAll(parent, 0o777); err != nil {
			return "", err
		}
		canonParent, err := canonicalize(parent)
		if err != nil {
			return "", err
		}
		name, ok := baseName(path)
		if !ok {
			return "", fmt.Errorf("%s: invalid file name", path)
		}
		resolved = joinPath(canonParent, name)
	}
	inRoot := false
	for _, root := range roots {
		if pathStartsWith(resolved, root) {
			inRoot = true
			break
		}
	}
	if !inRoot {
		return "", fmt.Errorf("refusing to edit %s: it points outside your home/config directory", path)
	}
	return resolved, nil
}

func backupPath(path string) string { return path + configBackupSuffix }

// readConfig returns (text, exists, err); a missing file is (_, false, nil).
func readConfig(path string) (string, bool, error) {
	meta, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", false, nil
		}
		return "", false, err
	}
	if uint64(meta.Size()) > maxConfigBytes {
		return "", false, fmt.Errorf("%s: refusing oversized config file", path)
	}
	text, err := readToString(path)
	if err != nil {
		return "", false, err
	}
	return text, true, nil
}

func readConfigOrEmpty(path string) (string, error) {
	text, _, err := readConfig(path)
	return text, err
}

func statMode(path string) (uint32, bool) {
	st, err := os.Stat(path)
	if err != nil {
		return 0, false
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return uint32(sys.Mode), true
}

// copyFile copies the contents and the full permission bits of src to dst.
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	mode, _ := statMode(src)
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, os.FileMode(mode&0o777))
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := syscall.Fchmod(int(out.Fd()), mode&0o7777); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// writeConfig writes a user config file atomically, keeping one backup. The
// returned backup path is "" when no backup was created.
func writeConfig(path, text string, roots []string) (string, error) {
	resolved, err := safeUserPath(path, roots)
	if err != nil {
		return "", err
	}
	existing, exists, err := readConfig(resolved)
	if err != nil {
		return "", err
	}
	if exists && existing == text {
		return "", nil
	}

	backup := backupPath(resolved)
	createdBackup := ""
	if exists && !pathExists(backup) {
		if err := copyFile(resolved, backup); err != nil {
			return "", fmt.Errorf("create backup: %w", err)
		}
		createdBackup = backup
	}

	parent, ok := parentDir(resolved)
	if !ok {
		return "", fmt.Errorf("%s: no parent directory", resolved)
	}
	name, ok := baseName(resolved)
	if !ok {
		return "", fmt.Errorf("%s: invalid file name", resolved)
	}
	tmp := joinPath(parent, fmt.Sprintf("%s.scrollock-rgb.tmp.%d", name, os.Getpid()))
	mode, haveMode := statMode(resolved)
	if err := os.WriteFile(tmp, []byte(text), 0o666); err != nil {
		return "", err
	}
	if haveMode {
		_ = syscall.Chmod(tmp, mode&0o7777)
	}
	if err := os.Rename(tmp, resolved); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return createdBackup, nil
}

func eprintln(a ...any) { fmt.Fprintln(os.Stderr, a...) }

func eprintf(format string, a ...any) { fmt.Fprintf(os.Stderr, format+"\n", a...) }

func printf(format string, a ...any) { fmt.Printf(format+"\n", a...) }

/* ---------------- fix ---------------- */

// FixXkb implements `scrollock-rgb fix` and returns the process exit code.
func FixXkb(dryRun, restoreLegacy, noElevate bool) int {
	if restoreLegacy {
		return restoreLegacyPatch(dryRun, noElevate)
	}
	if util.IsRoot() {
		eprintln("refusing to edit desktop configuration as root.")
		eprintln("Run `scrollock-rgb fix` as your normal desktop user; it needs no root.")
		return 1
	}

	home, ok := util.HomeDir()
	if !ok {
		eprintln("fix: cannot determine your home directory")
		return 1
	}
	config, ok := util.ConfigHome()
	if !ok {
		eprintln("fix: cannot determine your XDG config directory")
		return 1
	}
	session := DetectSession()

	fmt.Println("== scrollock-rgb fix ==")
	printf("session: %s", session.Label())

	base, err := XkbOptionSupported(home)
	if err != nil {
		eprintf("[FAIL] %s", err)
		eprintf("       Install/update xkeyboard-config: %s", util.XkbInstallHint())
		if LegacyPatchPresent(home) {
			eprintln("       A legacy symbols/pc patch is present; it still works on X11,")
			eprintln("       but the clean fix needs a current xkeyboard-config.")
		}
		return 1
	}
	printf("xkeyboard-config: %s", base)

	existing, source := optionsForFix(session, home, config)
	full := xkbconf.XkbOptionsMerge(existing, xkbconf.XkbOption)
	if existing == "" {
		printf("current XKB options: (none, from %s)", source)
	} else {
		printf("current XKB options: %s (from %s)", existing, source)
	}
	printf("will use: %s", full)

	switch session.Kind {
	case DesktopKindHyprland:
		err = fixHyprland(session, home, config, full, dryRun)
	case DesktopKindSway:
		err = fixSway(session, full, config, dryRun)
	case DesktopKindKde:
		err = fixKde(session, home, config, full, dryRun)
	case DesktopKindGnome:
		err = fixGnome(full, dryRun)
	case DesktopKindNiri:
		err = fixNiri(full, config, dryRun)
	case DesktopKindX11:
		err = fixX11(session, home, config, full, dryRun)
	case DesktopKindOtherWayland:
		err = fixOtherWayland(full, config, dryRun)
	default:
		if session.X11 {
			err = fixX11(session, home, config, full, dryRun)
		} else if session.Wayland {
			err = fixOtherWayland(full, config, dryRun)
		} else {
			eprintln("no graphical session detected; configure your compositor manually:")
			printManualInstructions()
			return 1
		}
	}

	if err != nil {
		eprintf("[FAIL] %s", err)
		return 1
	}

	if LegacyPatchPresent(home) {
		fmt.Println()
		fmt.Println("note: an old system-wide symbols/pc patch is still present.")
		fmt.Println("      It is obsolete. Undo it safely with:")
		fmt.Println("      scrollock-rgb fix --restore-legacy")
	}

	fmt.Println()
	if dryRun {
		fmt.Println("dry run: nothing was written.")
		return 0
	}
	fmt.Println("done. Press ScrollLock once to turn RGB on and lock the state.")
	fmt.Println("Caps/Num no longer turn RGB off.")
	return 0
}

func reportWrite(path, newText string, roots []string) error {
	backup, err := writeConfig(path, newText, roots)
	if err != nil {
		return err
	}
	printf("updated: %s", path)
	if backup != "" {
		printf("backup : %s", backup)
	}
	return nil
}

// liveOptions returns the runtime options merged with the scrolllock option,
// falling back to full when the runtime options are unknown.
func liveOptions(session Session, full string) string {
	if rt, ok := RuntimeXkb(session); ok {
		if v := xkbconf.XkbOptionsMerge(rt.Options, xkbconf.XkbOption); v != "" {
			return v
		}
	}
	return full
}

func fixHyprland(session Session, home, config, full string, dryRun bool) error {
	path := hyprConfigFile(config)
	text, err := readConfigOrEmpty(path)
	if err != nil {
		return err
	}
	isLua := filepath.Ext(path) == ".lua"
	var newText string
	var changed bool
	if isLua {
		newText, changed = xkbconf.EditHyprLua(text, xkbconf.XkbOption, full)
	} else {
		newText, changed = xkbconf.EditHyprConf(text, xkbconf.XkbOption, full)
	}

	if dryRun {
		printf("would update: %s", path)
		if !changed {
			fmt.Println("  already configured; no file change needed")
		} else if isLua {
			printf("  would set input.kb_options to: %s", full)
		} else {
			printf("  would set kb_options to: %s", full)
		}
		printf("  would apply live with: hyprctl keyword input:kb_options %s", full)
		return nil
	}

	roots, err := canonicalRoots(home, config)
	if err != nil {
		return err
	}
	if changed {
		if err := reportWrite(path, newText, roots); err != nil {
			return err
		}
	} else {
		printf("already configured: %s", path)
	}

	live := liveOptions(session, full)
	applied := false
	ok, _, errOut, found := runOutput("hyprctl", "keyword", "input:kb_options", live)
	switch {
	case found && ok:
		fmt.Println("applied live with hyprctl")
		applied = true
	case found:
		eprintf("hyprctl could not apply the option live: %s", strings.TrimSpace(errOut))
	default:
		eprintln("hyprctl not found; the config file will apply at next login")
	}
	if applied {
		if rt, ok := RuntimeXkb(session); ok {
			if !xkbconf.XkbOptionsContain(rt.Options, xkbconf.XkbOption) {
				runOutput("hyprctl", "reload")
				if rt, ok := RuntimeXkb(session); ok {
					if !xkbconf.XkbOptionsContain(rt.Options, xkbconf.XkbOption) {
						eprintf("warning: Hyprland still reports kb_options='%s'; log out/in", rt.Options)
					}
				}
			}
		}
	}
	return nil
}

func fixSway(session Session, full, config string, dryRun bool) error {
	path := swayConfigFile(config)
	text, err := readConfigOrEmpty(path)
	if err != nil {
		return err
	}
	newText, changed := xkbconf.EditSwayConf(text, xkbconf.XkbOption, full)

	if dryRun {
		printf("would update: %s", path)
		if changed {
			printf("  would set xkb_options to: %s", full)
		} else {
			fmt.Println("  already configured; no file change needed")
		}
		printf("  would apply live with: swaymsg input type:keyboard xkb_options %s", full)
		return nil
	}

	home, ok := util.HomeDir()
	if !ok {
		return errors.New("cannot determine home directory")
	}
	roots, err := canonicalRoots(home, config)
	if err != nil {
		return err
	}
	if changed {
		if err := reportWrite(path, newText, roots); err != nil {
			return err
		}
	} else {
		printf("already configured: %s", path)
	}

	live := liveOptions(session, full)
	ok, _, errOut, found := runOutput("swaymsg", "input", "type:keyboard", "xkb_options", live)
	switch {
	case found && ok:
		fmt.Println("applied live with swaymsg")
	case found:
		eprintf("swaymsg could not apply the option live: %s", strings.TrimSpace(errOut))
		eprintln("the config file will apply at next login")
	default:
		eprintln("swaymsg not found; the config file will apply at next login")
	}
	return nil
}

func fixKde(session Session, home, config, full string, dryRun bool) error {
	path := kxkbrcFile(config)
	existing, exists, err := readConfig(path)
	if err != nil {
		return err
	}
	if exists {
		for _, l := range splitLinesTrimCR(existing) {
			if asciiLower(strings.TrimSpace(l)) == "use=false" {
				eprintln("warning: KDE custom keyboard layouts are disabled (Use=false in kxkbrc).")
				eprintln("         Enable System Settings → Keyboard → Layouts, or the option will not load.")
				break
			}
		}
	}
	var newText string
	var changed bool
	if exists {
		newText, changed = xkbconf.EditKxkbrc(existing, xkbconf.XkbOption, full)
	} else {
		newText, err = kdeBootstrapText(session, full)
		if err != nil {
			return err
		}
		changed = true
	}

	if dryRun {
		printf("would update: %s", path)
		if changed {
			printf("  would set [Layout] Options=%s", full)
			if !exists {
				fmt.Println("  would create the file with:")
				for _, l := range splitLinesTrimCR(newText) {
					if l != "" {
						printf("    %s", l)
					}
				}
			}
		} else {
			fmt.Println("  already configured; no file change needed")
		}
		if session.X11 {
			printf("  would apply live with: setxkbmap -option %s", full)
		} else {
			fmt.Println("  KDE reads kxkbrc at login; log out/in after applying")
		}
		return nil
	}

	roots, err := canonicalRoots(home, config)
	if err != nil {
		return err
	}
	if changed {
		if err := reportWrite(path, newText, roots); err != nil {
			return err
		}
	} else {
		printf("already configured: %s", path)
	}

	if session.X11 {
		if ok, _, _, found := runOutput("setxkbmap", "-option", full); found && ok {
			fmt.Println("applied live with setxkbmap")
		} else {
			eprintln("setxkbmap could not apply the option live; log out/in")
		}
	} else {
		fmt.Println("KDE reads keyboard options at login. Log out and back in to activate.")
	}
	return nil
}

func fixGnome(_ string, dryRun bool) error {
	current, _ := runCapture("gsettings", "get", gsettingsSchema, "xkb-options")
	existing := strings.Join(xkbconf.ParseGsettingsList(current), ",")
	merged := xkbconf.XkbOptionsMerge(existing, xkbconf.XkbOption)
	value := xkbconf.FormatGsettingsList(xkbconf.XkbOptionsSplit(merged))

	if dryRun {
		printf("would set GNOME xkb-options to: %s", value)
		return nil
	}

	if _, ok := util.FindInPath("gsettings"); !ok {
		return errors.New("gsettings not found; set the XKB option scrolllock:mod3 in GNOME Settings")
	}
	ok, _, errOut, found := runOutput("gsettings", "set", gsettingsSchema, "xkb-options", value)
	switch {
	case found && ok:
		printf("updated GNOME xkb-options (applies immediately): %s", value)
		return nil
	case found:
		return fmt.Errorf("gsettings failed: %s (try: gsettings set org.gnome.desktop.input-sources xkb-options \"%s\")",
			strings.TrimSpace(errOut), value)
	default:
		return errors.New("could not run gsettings")
	}
}

func fixNiri(full, config string, dryRun bool) error {
	path := niriConfigFile(config)
	text, err := readConfigOrEmpty(path)
	if err != nil {
		return err
	}
	newText, changed := xkbconf.EditNiriKdl(text, xkbconf.XkbOption, full)
	if dryRun {
		printf("would update: %s", path)
		if changed {
			printf("  would set xkb options to: %s", full)
		} else {
			fmt.Println("  already configured; no file change needed")
		}
		return nil
	}
	home, ok := util.HomeDir()
	if !ok {
		return errors.New("cannot determine home directory")
	}
	roots, err := canonicalRoots(home, config)
	if err != nil {
		return err
	}
	if changed {
		if err := reportWrite(path, newText, roots); err != nil {
			return err
		}
	} else {
		printf("already configured: %s", path)
	}
	fmt.Println("niri reloads its config automatically; if not, restart niri.")
	return nil
}

func fixX11(session Session, home, config, full string, dryRun bool) error {
	files := xprofileCandidates(home)
	if dryRun {
		for _, path := range files {
			printf("would update: %s", path)
		}
		printf("  would set setxkbmap -option \"%s\"", full)
		printf("  would apply live with: setxkbmap -option %s", full)
		return nil
	}
	roots, err := canonicalRoots(home, config)
	if err != nil {
		return err
	}
	for _, path := range files {
		text, err := readConfigOrEmpty(path)
		if err != nil {
			return err
		}
		newText, changed := xkbconf.EditXprofile(text, xkbconf.XkbOption, full)
		if changed {
			if err := reportWrite(path, newText, roots); err != nil {
				return err
			}
		} else {
			printf("already configured: %s", path)
		}
	}
	ok, _, errOut, found := runOutput("setxkbmap", "-option", full)
	switch {
	case found && ok:
		fmt.Println("applied live with setxkbmap")
	case found:
		eprintf("setxkbmap could not apply the option live: %s", strings.TrimSpace(errOut))
		eprintf("log out/in to apply it from %s", files[0])
	default:
		if session.X11 {
			eprintln("setxkbmap not found; install x11-xkb-utils / xorg-xsetxkbmap")
		}
	}
	return nil
}

func fixOtherWayland(_ string, config string, dryRun bool) error {
	path := envdFile(config)
	text, err := readConfigOrEmpty(path)
	if err != nil {
		return err
	}
	envExisting := envNonemptyOr("XKB_DEFAULT_OPTIONS")
	fileExisting := xkbconf.EnvdOptionsFromText(text)
	base := xkbconf.XkbOptionsMerge(envExisting, fileExisting)
	merged := xkbconf.XkbOptionsMerge(base, xkbconf.XkbOption)
	newText, changed := xkbconf.EditEnvd(text, xkbconf.XkbOption, merged)

	if dryRun {
		printf("would update: %s", path)
		if changed {
			printf("  would set XKB_DEFAULT_OPTIONS=%s", merged)
		} else {
			fmt.Println("  already configured; no file change needed")
		}
		fmt.Println("  applies to wlroots-based compositors at next login")
		return nil
	}
	home, ok := util.HomeDir()
	if !ok {
		return errors.New("cannot determine home directory")
	}
	roots, err := canonicalRoots(home, config)
	if err != nil {
		return err
	}
	if changed {
		if err := reportWrite(path, newText, roots); err != nil {
			return err
		}
	} else {
		printf("already configured: %s", path)
	}
	fmt.Println("applies at next login (systemd user environment / wlroots XKB_DEFAULT_OPTIONS).")
	return nil
}

// kdeBootstrapText builds a new kxkbrc that keeps the session's current
// layout. It queries the system keyboard config (systemd-localed), which KWin
// falls back to when kxkbrc does not exist, and uses setxkbmap only on X11:
// on Wayland, setxkbmap describes XWayland's default keymap (usually "us"),
// not the layout KWin actually uses.
func kdeBootstrapText(session Session, full string) (string, error) {
	localectl, _ := runCapture("localectl", "status")
	setxkbmap := ""
	if session.X11 {
		setxkbmap, _ = runCapture("setxkbmap", "-query")
	}
	return kdeBootstrapFrom(localectl, setxkbmap, full)
}

// kdeBootstrapFrom is the pure part of kdeBootstrapText. localectl is the
// output of `localectl status`; setxkbmap is the output of `setxkbmap -query`
// and must be empty on Wayland sessions.
func kdeBootstrapFrom(localectl, setxkbmap, full string) (string, error) {
	layout := queryField(localectl, "X11 Layout")
	model := queryField(localectl, "X11 Model")
	variant := queryField(localectl, "X11 Variant")
	if layout == "" && setxkbmap != "" {
		layout = queryField(setxkbmap, "layout")
		model = queryField(setxkbmap, "model")
		variant = queryField(setxkbmap, "variant")
	}
	if layout == "" {
		return "", errors.New("~/.config/kxkbrc does not exist and the current KDE layout could not be determined. " +
			"Set System Settings → Keyboard → Layouts → Configure → XKB options to scrolllock:mod3.")
	}
	text := "[Layout]\nUse=true\n"
	text += fmt.Sprintf("LayoutList=%s\n", layout)
	if model != "" {
		text += fmt.Sprintf("Model=%s\n", model)
	}
	if variant != "" {
		text += fmt.Sprintf("VariantList=%s\n", variant)
	}
	text += fmt.Sprintf("Options=%s\n", full)
	return text, nil
}

func queryField(output, key string) string {
	for _, line := range splitLinesTrimCR(output) {
		if i := strings.Index(line, ":"); i >= 0 {
			if strings.TrimSpace(line[:i]) == key {
				return strings.TrimSpace(line[i+1:])
			}
		}
	}
	return ""
}

func printManualInstructions() {
	fmt.Println("  Hyprland : input:kb_options = scrolllock:mod3")
	fmt.Println("  Sway     : input \"type:keyboard\" xkb_options scrolllock:mod3")
	fmt.Println("  KDE      : System Settings → Keyboard → Layouts → Configure → XKB options")
	fmt.Println("  GNOME    : gsettings set org.gnome.desktop.input-sources xkb-options \"['scrolllock:mod3']\"")
	fmt.Println("  niri     : input { keyboard { xkb { options \"scrolllock:mod3\" } } }")
	fmt.Println("  X11      : setxkbmap -option scrolllock:mod3")
}

/* ---------------- legacy system patch ---------------- */

// removeLegacyLine removes the first legacy line; ok is false if none found.
func removeLegacyLine(text string) (string, bool) {
	var sb strings.Builder
	sb.Grow(len(text))
	removed := false
	for _, line := range splitLinesTrimCR(text) {
		if !removed && strings.TrimSpace(line) == legacyLine {
			removed = true
			continue
		}
		sb.WriteString(line)
		sb.WriteByte('\n')
	}
	if !removed {
		return "", false
	}
	return sb.String(), true
}

func restoreLegacyPatch(dryRun, noElevate bool) int {
	home, _ := util.HomeDir()
	pairs := legacyPairs(home)
	anyPatch := false
	for _, p := range pairs {
		if isFile(p.Backup) {
			if current, err := readSmall(p.Pc); err == nil && hasLegacyLine(current) {
				anyPatch = true
				break
			}
		}
	}
	if !anyPatch {
		fmt.Println("no legacy symbols/pc patch found.")
		return 0
	}

	var pc, backup, current, saved string
	chosen := false
	for _, p := range pairs {
		cur, err := readSmall(p.Pc)
		if err != nil {
			continue
		}
		sv, err := readSmall(p.Backup)
		if err != nil {
			continue
		}
		without, ok := removeLegacyLine(cur)
		if !ok {
			continue
		}
		if without == sv {
			pc, backup, current, saved = p.Pc, p.Backup, cur, sv
			chosen = true
			break
		}
	}

	if !chosen {
		eprintln("no safe legacy patch found (the file was changed after the old fix).")
		eprintln("Restore /usr/share/X11/xkb/symbols/pc from your package manager instead.")
		return 1
	}

	if dryRun {
		printf("would restore: %s (from %s)", pc, backup)
		printf("current size: %d bytes, original size: %d bytes", len(current), len(saved))
		return 0
	}

	if err := os.WriteFile(pc, []byte(saved), 0o666); err != nil {
		if !noElevate && elevate.NeedsElevationError(err) {
			elevate.ElevateSelf() // never returns
			return 1
		}
		eprintf("restore failed: %v", err)
		return 1
	}
	_ = os.Remove(backup)
	printf("restored: %s", pc)
	printf("removed backup: %s", backup)
	return 0
}
