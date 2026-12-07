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
