// Package util holds small cross-distro helpers shared by the CLI, the guard
// and the XKB setup.
package util

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// FindInPath resolves an executable the same way a shell would.
func FindInPath(name string) (string, bool) {
	if strings.Contains(name, "/") {
		if isExecutable(name) {
			return name, true
		}
		return "", false
	}
	path, ok := os.LookupEnv("PATH")
	if !ok {
		return "", false
	}
	dirs := filepath.SplitList(path)
	if path == "" {
		dirs = []string{""}
	}
	for _, dir := range dirs {
		p := filepath.Join(dir, name)
		if isExecutable(p) {
			return p, true
		}
	}
	return "", false
}

func isExecutable(path string) bool {
	m, err := os.Stat(path)
	if err != nil {
		return false
	}
	return m.Mode().IsRegular() && (m.Mode().Perm()&0o111) != 0
}

// RunOutput runs a command and returns (success, stdout, stderr, ok); ok is
// false when the program was not found or could not be spawned.
func RunOutput(program string, args []string) (success bool, stdout, stderr string, ok bool) {
	path, found := FindInPath(program)
	if !found {
		return false, "", "", false
	}
	cmd := exec.Command(path, args...)
	var outBuf, errBuf strings.Builder
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	if err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			return false, "", "", false
		}
		return false, strings.ToValidUTF8(outBuf.String(), "�"), strings.ToValidUTF8(errBuf.String(), "�"), true
	}
	return true, strings.ToValidUTF8(outBuf.String(), "�"), strings.ToValidUTF8(errBuf.String(), "�"), true
}

// RunCapture runs a command and returns stdout only when it succeeded.
func RunCapture(program string, args []string) (string, bool) {
	success, out, _, ok := RunOutput(program, args)
	if !ok || !success {
		return "", false
	}
	return out, true
}

// IsRoot reports whether the effective uid is 0.
func IsRoot() bool {
	euid, ok := CurrentEuid()
	return ok && euid == 0
}

// CurrentEuid returns the effective uid.
func CurrentEuid() (uint32, bool) {
	euid := os.Geteuid()
	if euid < 0 {
		return 0, false
	}
	return uint32(euid), true
}

// HomeDir returns $HOME, falling back to the passwd entry for the effective uid.
func HomeDir() (string, bool) {
	if h := os.Getenv("HOME"); h != "" {
		return h, true
	}
	uid, ok := CurrentEuid()
	if !ok {
		return "", false
	}
	_, home, ok := PasswdByUID(uid)
	if !ok {
		return "", false
	}
	return home, true
}

// ConfigHome returns $XDG_CONFIG_HOME when absolute, otherwise ~/.config.
func ConfigHome() (string, bool) {
	if x, ok := os.LookupEnv("XDG_CONFIG_HOME"); ok && filepath.IsAbs(x) {
		return x, true
	}
	h, ok := HomeDir()
	if !ok {
		return "", false
	}
	// Path::join semantics: no cleaning.
	if strings.HasSuffix(h, "/") {
		return h + ".config", true
	}
	return h + "/.config", true
}

// PasswdByUID looks up (name, home) for a uid in /etc/passwd.
func PasswdByUID(uid uint32) (string, string, bool) {
	for _, e := range passwdEntries() {
		if e.uid == uid {
			return e.name, e.home, true
		}
	}
	return "", "", false
}

type passwdEntry struct {
	name string
	uid  uint32
	home string
}

func passwdEntries() []passwdEntry {
	data, _ := os.ReadFile("/etc/passwd")
	var out []passwdEntry
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if strings.HasPrefix(line, "#") || strings.TrimSpace(line) == "" {
			continue
		}
		fields := strings.SplitN(line, ":", 7)
		if len(fields) < 6 {
			continue
		}
		uid, err := strconv.ParseUint(fields[2], 10, 32)
		if err != nil {
			continue
		}
		name, home := fields[0], fields[5]
		if name == "" || home == "" {
			continue
		}
		out = append(out, passwdEntry{name: name, uid: uint32(uid), home: home})
	}
	return out
}

// ArgsWithoutFirst returns the process arguments without the program name.
func ArgsWithoutFirst() []string {
	if len(os.Args) <= 1 {
		return []string{}
	}
	return append([]string{}, os.Args[1:]...)
}

// DistroFamily classifies the running Linux distribution.
type DistroFamily int

const (
	DistroFamilyArch DistroFamily = iota
	DistroFamilyDebian
	DistroFamilyFedora
	DistroFamilySuse
	DistroFamilyAlpine
	DistroFamilyVoid
	DistroFamilyGentoo
	DistroFamilyNixOS
	DistroFamilyOther
)

// String returns the Rust Debug name of the variant.
func (d DistroFamily) String() string {
	switch d {
	case DistroFamilyArch:
		return "Arch"
	case DistroFamilyDebian:
		return "Debian"
	case DistroFamilyFedora:
		return "Fedora"
	case DistroFamilySuse:
		return "Suse"
	case DistroFamilyAlpine:
		return "Alpine"
	case DistroFamilyVoid:
		return "Void"
	case DistroFamilyGentoo:
		return "Gentoo"
	case DistroFamilyNixOS:
		return "NixOS"
	default:
		return "Other"
	}
}

// GetDistroFamily reads /etc/os-release and classifies it.
func GetDistroFamily() DistroFamily {
	data, _ := os.ReadFile("/etc/os-release")
	return DistroFamilyFrom(string(data))
}

// DistroFamilyFrom classifies the contents of an os-release file.
func DistroFamilyFrom(osRelease string) DistroFamily {
	var id, like string
	for _, line := range strings.Split(osRelease, "\n") {
		line = strings.TrimSpace(line)
		key, value, found := strings.Cut(line, "=")
		if !found {
			continue
		}
		value = strings.TrimSpace(value)
		value = strings.Trim(value, "\"")
		value = strings.Trim(value, "'")
		value = asciiLower(value)
		switch strings.TrimSpace(key) {
		case "ID":
			id = value
		case "ID_LIKE":
			like = value
		}
	}
	words := strings.Fields(id + " " + like)
	has := func(word string) bool {
		for _, w := range words {
			if w == word {
				return true
			}
		}
		return false
	}
	switch {
	case has("arch") || has("cachyos") || has("endeavouros") || has("manjaro") || has("garuda"):
		return DistroFamilyArch
	case has("debian") || has("ubuntu") || has("linuxmint") || has("pop") || has("zorin"):
		return DistroFamilyDebian
	case has("fedora") || has("rhel") || has("centos") || has("rocky") || has("alma"):
		return DistroFamilyFedora
	case has("suse") || has("opensuse") || has("sles"):
		return DistroFamilySuse
	case has("alpine"):
		return DistroFamilyAlpine
	case has("void"):
		return DistroFamilyVoid
	case has("gentoo") || has("funtoo"):
		return DistroFamilyGentoo
	case has("nixos"):
		return DistroFamilyNixOS
	default:
		return DistroFamilyOther
	}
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

// XkbInstallHint returns the package install hint for xkeyboard-config.
func XkbInstallHint() string {
	switch GetDistroFamily() {
	case DistroFamilyArch:
		return "sudo pacman -S xkeyboard-config"
	case DistroFamilyDebian:
		return "sudo apt install xkb-data"
	case DistroFamilyFedora:
		return "sudo dnf install xkeyboard-config"
	case DistroFamilySuse:
		return "sudo zypper install xkeyboard-config"
	case DistroFamilyAlpine:
		return "sudo apk add xkeyboard-config"
	case DistroFamilyVoid:
		return "sudo xbps-install -S xkeyboard-config"
	case DistroFamilyGentoo:
		return "sudo emerge x11-misc/xkeyboard-config"
	case DistroFamilyNixOS:
		return "add xkeyboard-config to environment.systemPackages"
	default:
		return "install the xkeyboard-config package for your distro"
	}
}

// PolkitInstallHint returns the package install hint for polkit.
func PolkitInstallHint() string {
	switch GetDistroFamily() {
	case DistroFamilyArch:
		return "sudo pacman -S polkit"
	case DistroFamilyDebian:
		return "sudo apt install pkexec polkitd"
	case DistroFamilyFedora:
		return "sudo dnf install polkit"
	case DistroFamilySuse:
		return "sudo zypper install polkit"
	case DistroFamilyAlpine:
		return "sudo apk add polkit"
	case DistroFamilyVoid:
		return "sudo xbps-install -S polkit"
	case DistroFamilyGentoo:
		return "sudo emerge sys-auth/polkit"
	case DistroFamilyNixOS:
		return "add pkgs.polkit to environment.systemPackages"
	default:
		return "install polkit (provides pkexec)"
	}
}

// EscapeQuoted quotes a value for inclusion in a shell-free config file.
func EscapeQuoted(value string, quote rune) string {
	var out strings.Builder
	out.Grow(len(value))
	for _, ch := range value {
		switch {
		case ch == '\\':
			out.WriteString("\\\\")
		case ch == '\n':
			out.WriteString("\\n")
		case ch == '\r':
			out.WriteString("\\r")
		case ch == quote:
			out.WriteByte('\\')
			out.WriteRune(ch)
		default:
			out.WriteRune(ch)
		}
	}
	return out.String()
}

// IOErrorString renders an error the way Rust's io::Error Display does for OS
// errors ("Permission denied (os error 13)"). Non-errno errors are rendered
// with their plain text.
func IOErrorString(err error) string {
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
