package main

import "testing"

func TestTriggerParsing(t *testing.T) {
	cases := map[string]string{
		"[none] usb-gadget kbd-scrolllock":     "none",
		"default [kbd-scrolllock] kbd-numlock": "kbd-scrolllock",
		"no brackets":                          "",
	}
	for in, want := range cases {
		if got := parseTriggerActive(in); got != want {
			t.Errorf("parseTriggerActive(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestInputAndLedNamesAreValidated(t *testing.T) {
	for _, n := range []string{"input4", "input123"} {
		if !validInputName(n) {
			t.Errorf("%q should be valid", n)
		}
	}
	for _, n := range []string{"input", "input4::scrolllock", "input4/../x"} {
		if validInputName(n) {
			t.Errorf("%q should be invalid", n)
		}
	}
	for _, n := range []string{"input4::scrolllock", "input4::capslock"} {
		if !validLedName(n) {
			t.Errorf("%q should be valid", n)
		}
	}
	for _, n := range []string{"input4::backlight", "../../input4::scrolllock"} {
		if validLedName(n) {
			t.Errorf("%q should be invalid", n)
		}
	}
}

func TestFollowModeAdoptsTogglesAndRepairsKills(t *testing.T) {
	cases := []struct {
		last, cur, lock, user, cmd bool
		want                       FollowAction
	}{
		{true, false, false, false, false, FollowActionAdopt},
		{true, false, true, true, false, FollowActionAdopt},
		{true, false, true, false, true, FollowActionAdopt},
		{true, false, true, false, false, FollowActionRepair},
		{false, false, true, false, false, FollowActionKeep},
		{false, true, false, false, false, FollowActionAdopt},
	}
	for i, c := range cases {
		if got := followAction(c.last, c.cur, c.lock, c.user, c.cmd); got != c.want {
			t.Errorf("case %d: got %v want %v", i, got, c.want)
		}
	}
}

func TestMatchingIsCaseInsensitive(t *testing.T) {
	led := LedState{base: "/tmp", brightnessPath: "/tmp", maxBrightness: 1}
	kb := Keyboard{
		input:      "input4",
		deviceName: "SEMICO USB Keyboard",
		vidPid:     "1a2c:6003",
		hasVidPid:  true,
		scroll:     led,
	}
	if !matches(&kb, "semico") {
		t.Error("semico should match")
	}
	if !matches(&kb, "1A2C") {
		t.Error("1A2C should match")
	}
	if matches(&kb, "0c45") {
		t.Error("0c45 should not match")
	}
}
