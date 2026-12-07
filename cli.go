package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
)

const version = "0.2.0"

const longAbout = "RGB control for keyboards whose backlight follows the ScrollLock LED.\n\nEXAMPLES:\n  scrollock-rgb               show RGB state\n  scrollock-rgb on            turn RGB on\n  scrollock-rgb off           turn RGB off\n  scrollock-rgb toggle        flip RGB on/off\n  scrollock-rgb fix           one-time setup so ScrollLock toggles RGB\n  scrollock-rgb doctor        check what is wrong"

// usageError marks errors that clap would report with exit code 2.
type usageError struct{ err error }

func (u usageError) Error() string { return u.err.Error() }

// newRootCmd builds the cobra command tree. `rc` receives the exit code of the
// executed command.
func newRootCmd(rc *int) *cobra.Command {
	var noElevate, showVersion bool

	root := &cobra.Command{
		Use:           "scrollock-rgb",
		Short:         "RGB control for ScrollLock-driven keyboards (ScrollLock toggles RGB)",
		Long:          longAbout,
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if showVersion {
				fmt.Printf("scrollock-rgb %s\n", version)
				return nil
			}
			*rc = cmdStatus(nil)
			return nil
		},
	}
	root.CompletionOptions.DisableDefaultCmd = true
	root.SetFlagErrorFunc(func(c *cobra.Command, err error) error { return usageError{err} })
	root.Flags().BoolVarP(&showVersion, "version", "V", false, "Print version")
	root.PersistentFlags().BoolVar(&noElevate, "no-elevate", false, "Do not try pkexec/sudo elevation (internal flag, prevents recursion)")
	_ = root.PersistentFlags().MarkHidden("no-elevate")

	deviceUsage := "Only this keyboard: input name (input5), name part (SEMICO), or VID:PID"
	addDevice := func(c *cobra.Command, usage string) *string {
		s := new(string)
		c.Flags().StringVar(s, "device", "", usage)
		return s
	}
	devPtr := func(c *cobra.Command, s *string) *string {
		if c.Flags().Changed("device") {
			return s
		}
		return nil
	}
	hiddenBool := func(c *cobra.Command, name string) *bool {
		b := new(bool)
		c.Flags().BoolVar(b, name, false, "")
		_ = c.Flags().MarkHidden(name)
		return b
	}

	// status
	status := &cobra.Command{
		Use:     "status",
		Short:   "Show RGB state for your keyboards",
		Aliases: []string{"st", "list", "show"},
		Args:    cobra.NoArgs,
	}
	statusDev := addDevice(status, deviceUsage)
	status.RunE = func(cmd *cobra.Command, args []string) error {
		*rc = cmdStatus(devPtr(cmd, statusDev))
		return nil
	}

	// on
	on := &cobra.Command{
		Use:     "on",
		Short:   "Turn RGB on",
		Aliases: []string{"enable", "start"},
		Args:    cobra.NoArgs,
	}
	onDev := addDevice(on, "")
	onAll := hiddenBool(on, "all")
	hiddenBool(on, "isolate-locks")
	on.RunE = func(cmd *cobra.Command, args []string) error {
		*rc = cmdSet(1, devPtr(cmd, onDev), *onAll, noElevate)
		return nil
	}

	// off
	off := &cobra.Command{
		Use:     "off",
		Short:   "Turn RGB off",
		Aliases: []string{"disable", "stop"},
		Args:    cobra.NoArgs,
	}
	offDev := addDevice(off, "")
	offAll := hiddenBool(off, "all")
	off.RunE = func(cmd *cobra.Command, args []string) error {
		*rc = cmdSet(0, devPtr(cmd, offDev), *offAll, noElevate)
		return nil
	}

	// toggle
	toggle := &cobra.Command{
		Use:     "toggle",
		Short:   "Flip RGB on/off",
		Aliases: []string{"tgl", "switch", "flip"},
		Args:    cobra.NoArgs,
	}
	togDev := addDevice(toggle, "")
	togAll := hiddenBool(toggle, "all")
	toggle.RunE = func(cmd *cobra.Command, args []string) error {
		*rc = cmdSet(-1, devPtr(cmd, togDev), *togAll, noElevate)
		return nil
	}

	// guard
	guard := &cobra.Command{
		Use:     "guard",
		Short:   "Repair Caps/Num kills without fighting the desktop's ScrollLock state",
		Aliases: []string{"watch", "daemon", "protect"},
		Args:    cobra.NoArgs,
	}
	gDev := addDevice(guard, "")
	gAll := hiddenBool(guard, "all")
	var suppress, emulate bool
	var intervalMs, iterations uint64
	guard.Flags().BoolVar(&suppress, "suppress-lock-leds", false,
		"Keep Caps/Num indicator LEDs off (legacy workaround for broken\nfirmware; normally unnecessary after 'scrollock-rgb fix')")
	hiddenBool(guard, "keep-lock-leds")
	guard.Flags().BoolVar(&emulate, "emulate-toggle", false,
		"Toggle the LED yourself on ScrollLock key presses. Only needed for\nold/compositor-less setups where ScrollLock is not handled at all;\nthis is what caused flicker on Hyprland before 'fix'.")
	guard.Flags().Uint64Var(&intervalMs, "interval-ms", 50, "Check interval in ms (smaller = faster repair, more wakeups)")
	guard.Flags().Uint64Var(&iterations, "iterations", 0, "Run only N checks then exit (0 = forever). Used for tests.")
	_ = guard.Flags().MarkHidden("iterations")
	hiddenBool(guard, "isolate-locks")
	guard.RunE = func(cmd *cobra.Command, args []string) error {
		*rc = cmdGuard(devPtr(cmd, gDev), *gAll, suppress, emulate, intervalMs, iterations, noElevate)
		return nil
	}

	// doctor
	doctor := &cobra.Command{
		Use:     "doctor",
		Short:   "Check what is wrong (XKB setup, LED state)",
		Aliases: []string{"check", "diag"},
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			*rc = cmdDoctor()
			return nil
		},
	}

	// fix
	var dryRun, restoreLegacy bool
	fix := &cobra.Command{
		Use:     "fix",
		Short:   "One-time setup so ScrollLock toggles RGB (no root needed)",
		Aliases: []string{"fix-xkb", "repair", "setup"},
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			*rc = cmdFixXkb(dryRun, restoreLegacy, noElevate)
			return nil
		},
	}
	fix.Flags().BoolVar(&dryRun, "dry-run", false, "Show what would change without writing anything")
	fix.Flags().BoolVar(&restoreLegacy, "restore-legacy", false, "Undo the old system-wide symbols/pc patch (safe check)")

	// probe
	probe := &cobra.Command{
		Use:     "probe",
		Short:   "Low-level hardware details (for bug reports)",
		Aliases: []string{"info", "details"},
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			*rc = cmdProbe()
			return nil
		},
	}

	root.AddCommand(status, on, off, toggle, guard, doctor, fix, probe)
	return root
}

// clapStyleError rewrites a cobra/pflag usage error into clap's wording
// (without clap's "tip:" suggestions).
func clapStyleError(root *cobra.Command, args []string, err error) string {
	cmd, _, _ := root.Find(args)
	if cmd == nil {
		cmd = root
	}
	usage := "scrollock-rgb"
	switch cmd.Name() {
	case "scrollock-rgb":
		usage += " [COMMAND]"
	case "doctor", "probe":
		usage += " " + cmd.Name()
	default:
		usage += " " + cmd.Name() + " [OPTIONS]"
	}
	msg := err.Error()
	var head string
	showUsage := true
	switch {
	case strings.HasPrefix(msg, "unknown flag: "):
		head = fmt.Sprintf("unexpected argument '%s' found", strings.TrimPrefix(msg, "unknown flag: "))
	case strings.HasPrefix(msg, "unknown shorthand flag: "):
		// unknown shorthand flag: 'x' in -x
		i := strings.Index(msg, " in ")
		head = fmt.Sprintf("unexpected argument '%s' found", msg[i+4:])
	case strings.HasPrefix(msg, "flag needs an argument: "):
		name := strings.TrimPrefix(msg, "flag needs an argument: ")
		head = fmt.Sprintf("a value is required for '%s <%s>' but none was supplied", name, flagValueName(name))
		showUsage = false
	case strings.HasPrefix(msg, "invalid argument "):
		// invalid argument "abc" for "--interval-ms" flag: strconv.ParseUint: ...
		var val, flag, rest string
		if _, e := fmt.Sscanf(msg, "invalid argument %q for %q flag: ", &val, &flag); e == nil {
			rest = msg[strings.Index(msg, " flag: ")+7:]
			reason := "invalid digit found in string"
			if strings.Contains(rest, "value out of range") {
				reason = "number too large to fit in target type"
			}
			if strings.HasPrefix(val, "-") {
				head = fmt.Sprintf("unexpected argument '%s' found", val)
			} else {
				head = fmt.Sprintf("invalid value '%s' for '%s <%s>': %s", val, flag, flagValueName(flag), reason)
				showUsage = false
			}
		} else {
			head = msg
		}
	case strings.HasPrefix(msg, "unknown command "):
		var name string
		fmt.Sscanf(msg, "unknown command %q", &name)
		if cmd == root {
			head = fmt.Sprintf("unrecognized subcommand '%s'", name)
		} else {
			head = fmt.Sprintf("unexpected argument '%s' found", name)
		}
	default:
		head = msg
	}
	out := "error: " + head + "\n\n"
	if showUsage {
		out += "Usage: " + usage + "\n\n"
	}
	return out + "For more information, try '--help'.\n"
}

func flagValueName(flag string) string {
	return strings.ToUpper(strings.ReplaceAll(strings.TrimLeft(flag, "-"), "-", "_"))
}

// run executes the CLI and returns the process exit code.
func run(args []string) int {
	rc := 0
	root := newRootCmd(&rc)
	root.SetArgs(args)
	if err := root.Execute(); err != nil {
		fmt.Fprint(os.Stderr, clapStyleError(root, args, err))
		return 2
	}
	return rc
}
