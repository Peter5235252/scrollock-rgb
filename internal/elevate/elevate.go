// Package elevate re-runs the binary through polkit (pkexec) first, then the
// classic sudo/doas.
package elevate

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/peter5235252/scrollock-rgb/internal/util"
)

// NeedsElevationError reports whether msg looks like a permissions failure.
func NeedsElevationError(msg string) bool {
	return strings.Contains(msg, "Permission denied") ||
		strings.Contains(msg, "permission denied") ||
		strings.Contains(msg, "Operation not permitted") ||
		strings.Contains(msg, "operation not permitted")
}

// withNoElevate appends --no-elevate unless already present.
func withNoElevate(args []string) []string {
	for _, a := range args {
		if a == "--no-elevate" {
			return args
		}
	}
	return append(args, "--no-elevate")
}

// elevatorOrder returns the elevator try-order: the preferred one (if it is
// one of pkexec/sudo/doas) first, then the rest in default order.
func elevatorOrder(preferred string) []string {
	var order []string
	switch preferred {
	case "pkexec", "sudo", "doas":
		order = append(order, preferred)
	}
	for _, name := range []string{"pkexec", "sudo", "doas"} {
		found := false
		for _, o := range order {
			if o == name {
				found = true
				break
			}
		}
		if !found {
			order = append(order, name)
		}
	}
	return order
}

// elevatorArgs builds the argument list passed to the elevator.
func elevatorArgs(name, exe string, args []string) []string {
	var out []string
	if name == "sudo" || name == "doas" {
		out = append(out, "--")
	}
	out = append(out, exe)
	return append(out, args...)
}

func currentExe() string {
	p, err := os.Executable()
	if err == nil {
		if c, err := filepath.EvalSymlinks(p); err == nil {
			if abs, err := filepath.Abs(c); err == nil {
				return abs
			}
		}
	}
	return "/proc/self/exe"
}

// ElevateSelf re-runs this executable through pkexec/sudo/doas and exits with
// its status. It never returns.
//
// pkexec (polkit) is preferred because it works on every desktop, gives the
// normal graphical authentication dialog, and does not depend on a sudoers
// file. If pkexec is not installed we fall back to sudo, then doas.
func ElevateSelf() {
	if util.IsRoot() {
		fmt.Fprintln(os.Stderr, "still cannot access the keyboard LEDs even as root.")
		fmt.Fprintln(os.Stderr, "They may be read-only in this kernel, or the device may not expose an RGB LED.")
		os.Exit(1)
	}

	exe := currentExe()
	args := withNoElevate(util.ArgsWithoutFirst())
	order := elevatorOrder(os.Getenv("SCROLLOCK_RGB_ELEVATOR"))

	lastProblem := ""
	for idx, name := range order {
		path, ok := util.FindInPath(name)
		if !ok {
			continue
		}
		cmd := exec.Command(path, elevatorArgs(name, exe, args)...)
		cmd.Stdin = os.Stdin
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		fmt.Fprintf(os.Stderr, "need permission, re-running with %s…\n", name)
		err := cmd.Run()
		var exitErr *exec.ExitError
		if err == nil || errors.As(err, &exitErr) {
			// ExitCode() is -1 when killed by a signal; Rust maps that to 1.
			code := cmd.ProcessState.ExitCode()
			if code < 0 {
				code = 1
			}
			if code == 127 && idx+1 < len(order) {
				// pkexec exists but cannot execute (e.g. polkit not usable
				// in this environment); try the next elevator.
				lastProblem = fmt.Sprintf("%s could not execute the command", name)
				continue
			}
			os.Exit(code)
		}
		var pe *fs.PathError
		if errors.As(err, &pe) {
			err = pe.Err
		}
		lastProblem = fmt.Sprintf("failed to run %s: %v", name, err)
	}

	if lastProblem != "" {
		fmt.Fprintln(os.Stderr, lastProblem)
	}
	fmt.Fprintln(os.Stderr, "need permission to touch keyboard LEDs, but no elevator worked.")
	fmt.Fprintf(os.Stderr, "Install polkit so `pkexec` is available: %s\n", util.PolkitInstallHint())
	fmt.Fprintln(os.Stderr, "Alternatively run this command as root (the boot service already does).")
	os.Exit(1)
}
