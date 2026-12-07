// scrollock-rgb — friendly RGB control for ScrollLock-driven keyboards.
//
// See the Rust original (src/main.rs) for the design notes: `fix` adds the
// `scrolllock:mod3` XKB option to the current desktop's keyboard config, and
// the `guard` daemon follows the desktop's ScrollLock state, only repairing
// Caps/Num kills. Sysfs writes are allow-listed (0/1 brightness, `none`
// trigger), canonicalized and constrained to /sys/devices/.
package main

import "os"

func main() {
	os.Exit(run(os.Args[1:]))
}
