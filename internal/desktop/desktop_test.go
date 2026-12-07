package desktop

import "testing"

func TestLegacyLineRemovalRoundTrip(t *testing.T) {
	original := "key <SCLK> { [ Scroll_Lock ] };\nkey <PAUS> { [ Pause ] };\n"
	patched := "key <SCLK> { [ Scroll_Lock ] };\n    " + legacyLine + "\nkey <PAUS> { [ Pause ] };\n"
	got, ok := removeLegacyLine(patched)
	if !ok || got != original {
		t.Fatalf("got %q, %v", got, ok)
	}
	if _, ok := removeLegacyLine(original); ok {
		t.Fatal("expected no removal")
	}
}

func TestQueryFields(t *testing.T) {
	out := "rules: evdev\nmodel: pc105\nlayout: us,hu\nvariant: ,\n"
	if g := queryField(out, "layout"); g != "us,hu" {
		t.Fatal(g)
	}
	if g := queryField(out, "model"); g != "pc105" {
		t.Fatal(g)
	}
	if g := queryField(out, "missing"); g != "" {
		t.Fatal(g)
	}
}

func TestXkbPathsDoNotPanic(t *testing.T) {
	_ = XkbBaseDirs("")
	_ = legacyPairs("")
}

// On KDE Wayland, setxkbmap reports XWayland's default ("us"), so the
// bootstrap must take the layout from localectl, which is what KWin uses.
func TestKdeBootstrapPrefersLocalectl(t *testing.T) {
	localectl := "System Locale: LANG=hu_HU.UTF-8\n    VC Keymap: hu\n   X11 Layout: hu\n    X11 Model: pc105\n"
	got, err := kdeBootstrapFrom(localectl, "", "scrolllock:mod3")
	if err != nil {
		t.Fatal(err)
	}
	want := "[Layout]\nUse=true\nLayoutList=hu\nModel=pc105\nOptions=scrolllock:mod3\n"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	// localectl wins over setxkbmap even when both are given.
	got, err = kdeBootstrapFrom(localectl, "layout: us\nmodel: pc104\n", "scrolllock:mod3")
	if err != nil || got != want {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestKdeBootstrapX11Fallback(t *testing.T) {
	got, err := kdeBootstrapFrom("System Locale: LANG=C\n", "layout: de\nmodel: pc105\nvariant: nodeadkeys\n", "scrolllock:mod3")
	if err != nil {
		t.Fatal(err)
	}
	want := "[Layout]\nUse=true\nLayoutList=de\nModel=pc105\nVariantList=nodeadkeys\nOptions=scrolllock:mod3\n"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// With no localectl layout on Wayland, refuse rather than guess "us".
func TestKdeBootstrapWaylandNoLayout(t *testing.T) {
	if _, err := kdeBootstrapFrom("", "", "scrolllock:mod3"); err == nil {
		t.Fatal("expected an error when no layout is known")
	}
}
