package xkbconf

import (
	"reflect"
	"strings"
	"testing"
)

func TestOptionListsMergeAndDedupe(t *testing.T) {
	eq := func(got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("got %q want %q", got, want)
		}
	}
	eq(XkbOptionsMerge("", XkbOption), XkbOption)
	eq(XkbOptionsMerge("caps:ctrl_modifier", XkbOption), "caps:ctrl_modifier,scrolllock:mod3")
	eq(XkbOptionsMerge("caps:ctrl_modifier,scrolllock:mod3", XkbOption), "caps:ctrl_modifier,scrolllock:mod3")
	if !XkbOptionsContain("a,scrolllock:mod3,b", XkbOption) {
		t.Error("expected contain")
	}
	if XkbOptionsContain("a,b", XkbOption) {
		t.Error("unexpected contain")
	}
}

func TestHyprConfEditsAndIsIdempotent(t *testing.T) {
	src := "input {\n    kb_options = caps:ctrl_modifier\n}\n"
	out, changed := EditHyprConf(src, XkbOption, XkbOption)
	if !changed {
		t.Fatal("expected changed")
	}
	if !strings.Contains(out, "kb_options = caps:ctrl_modifier,scrolllock:mod3") {
		t.Errorf("bad out %q", out)
	}
	again, changed := EditHyprConf(out, XkbOption, XkbOption)
	if changed || again != out {
		t.Errorf("not idempotent: %v %q", changed, again)
	}
}

func TestHyprConfAppendsBlock(t *testing.T) {
	out, changed := EditHyprConf("misc {\n}\n", XkbOption, XkbOption)
	if !changed {
		t.Fatal("expected changed")
	}
	if !strings.Contains(out, "input {\n    kb_options = scrolllock:mod3\n}") {
		t.Errorf("bad out %q", out)
	}
	if _, changed := EditHyprConf(out, XkbOption, XkbOption); changed {
		t.Error("expected unchanged")
	}
}

func TestHyprLuaReplacesOption(t *testing.T) {
	src := "hl.config({\n  input = {\n    kb_options = \"caps:ctrl_modifier\",\n  },\n})\n"
	out, changed := EditHyprLua(src, XkbOption, XkbOption)
	if !changed {
		t.Fatal("expected changed")
	}
	if !strings.Contains(out, "kb_options = \"caps:ctrl_modifier,scrolllock:mod3\"") {
		t.Errorf("bad out %q", out)
	}
	again, changed := EditHyprLua(out, XkbOption, XkbOption)
	if changed || again != out {
		t.Errorf("not idempotent: %v %q", changed, again)
	}
}

func TestHyprLuaUsesFullValueWhenEmpty(t *testing.T) {
	src := "hl.config({\n  input = {\n    kb_options = \"\",\n  },\n})\n"
	out, changed := EditHyprLua(src, XkbOption, "caps:ctrl_modifier,scrolllock:mod3")
	if !changed {
		t.Fatal("expected changed")
	}
	if !strings.Contains(out, "kb_options = \"caps:ctrl_modifier,scrolllock:mod3\"") {
		t.Errorf("bad out %q", out)
	}
}

func TestHyprLuaAppendsConfigCall(t *testing.T) {
	out, changed := EditHyprLua("-- empty\n", XkbOption, XkbOption)
	if !changed {
		t.Fatal("expected changed")
	}
	if !strings.Contains(out, "hl.config({ input = { kb_options = \"scrolllock:mod3\" } })") {
		t.Errorf("bad out %q", out)
	}
	if _, changed := EditHyprLua(out, XkbOption, XkbOption); changed {
		t.Error("expected unchanged")
	}
}

func TestSwayEditsAndAppends(t *testing.T) {
	src := "input \"type:keyboard\" {\n    xkb_options \"caps:ctrl_modifier\"\n}\n"
	out, changed := EditSwayConf(src, XkbOption, XkbOption)
	if !changed {
		t.Fatal("expected changed")
	}
	if !strings.Contains(out, "xkb_options \"caps:ctrl_modifier,scrolllock:mod3\"") {
		t.Errorf("bad out %q", out)
	}
	again, changed := EditSwayConf(out, XkbOption, XkbOption)
	if changed || again != out {
		t.Errorf("not idempotent: %v %q", changed, again)
	}

	out, changed = EditSwayConf("", XkbOption, XkbOption)
	if !changed {
		t.Fatal("expected changed")
	}
	if !strings.Contains(out, "input \"type:keyboard\" xkb_options scrolllock:mod3") {
		t.Errorf("bad out %q", out)
	}
}

func TestKxkbrcCreatesAndMergesOptions(t *testing.T) {
	out, changed := EditKxkbrc("", XkbOption, XkbOption)
	if !changed {
		t.Fatal("expected changed")
	}
	if !strings.Contains(out, "[Layout]") || !strings.Contains(out, "Options=scrolllock:mod3") {
		t.Errorf("bad out %q", out)
	}

	src := "[Layout]\nUse=true\nOptions=grp:alt_shift_toggle\n\n[Other]\nX=1\n"
	out, changed = EditKxkbrc(src, XkbOption, XkbOption)
	if !changed {
		t.Fatal("expected changed")
	}
	if !strings.Contains(out, "Options=grp:alt_shift_toggle,scrolllock:mod3") {
		t.Errorf("bad out %q", out)
	}
	if !strings.Contains(out, "[Other]\nX=1") {
		t.Errorf("bad out %q", out)
	}
	again, changed := EditKxkbrc(out, XkbOption, XkbOption)
	if changed || again != out {
		t.Errorf("not idempotent: %v %q", changed, again)
	}
}

func TestNiriAddsOptionsBlock(t *testing.T) {
	out, changed := EditNiriKdl("", XkbOption, XkbOption)
	if !changed {
		t.Fatal("expected changed")
	}
	if !strings.Contains(out, "options \"scrolllock:mod3\"") || !strings.Contains(out, "xkb {") {
		t.Errorf("bad out %q", out)
	}
}

func TestNiriReplacesExistingOptions(t *testing.T) {
	src := "input {\n    keyboard {\n        xkb {\n            options \"caps:ctrl_modifier\"\n        }\n    }\n}\n"
	out, changed := EditNiriKdl(src, XkbOption, XkbOption)
	if !changed {
		t.Fatal("expected changed")
	}
	if !strings.Contains(out, "options \"caps:ctrl_modifier,scrolllock:mod3\"") {
		t.Errorf("bad out %q", out)
	}
	if _, changed := EditNiriKdl(out, XkbOption, XkbOption); changed {
		t.Error("expected unchanged")
	}
}

func TestEnvdMergesExistingValue(t *testing.T) {
	src := "XKB_DEFAULT_OPTIONS=caps:ctrl_modifier\n"
	out, changed := EditEnvd(src, XkbOption, XkbOption)
	if !changed {
		t.Fatal("expected changed")
	}
	if got := strings.TrimSpace(out); got != "XKB_DEFAULT_OPTIONS=caps:ctrl_modifier,scrolllock:mod3" {
		t.Errorf("got %q", got)
	}
	if _, changed := EditEnvd(out, XkbOption, XkbOption); changed {
		t.Error("expected unchanged")
	}
}

func TestXprofileBlockIsUpdatedInPlace(t *testing.T) {
	out, changed := EditXprofile("", XkbOption, XkbOption)
	if !changed {
		t.Fatal("expected changed")
	}
	if !strings.Contains(out, XprofileBegin) || !strings.Contains(out, "setxkbmap -option \"scrolllock:mod3\"") {
		t.Errorf("bad out %q", out)
	}
	again, changed := EditXprofile(out, XkbOption, XkbOption)
	if changed || again != out {
		t.Errorf("not idempotent: %v %q", changed, again)
	}

	empty := XprofileBegin + "\nsetxkbmap -option \"\"\n" + XprofileEnd + "\n"
	out, changed = EditXprofile(empty, XkbOption, XkbOption)
	if !changed {
		t.Fatal("expected changed")
	}
	if !strings.Contains(out, "setxkbmap -option \"scrolllock:mod3\"") {
		t.Errorf("bad out %q", out)
	}
	if n := strings.Count(out, "setxkbmap"); n != 1 {
		t.Errorf("count %d", n)
	}
}

func TestReadersFindTheOption(t *testing.T) {
	cases := []struct{ got, want string }{
		{HyprOptionsFromText("input {\n kb_options = us,ru\n}\n"), "us,ru"},
		{HyprOptionsFromText("hl.config({ input = { kb_options = \"us,ru\" } })\n"), "us,ru"},
		{SwayOptionsFromText("input type:keyboard xkb_options grp:alt_shift_toggle\n"), "grp:alt_shift_toggle"},
		{KdeOptionsFromText("[Layout]\nOptions=grp:alt_shift_toggle\n"), "grp:alt_shift_toggle"},
		{EnvdOptionsFromText("XKB_DEFAULT_OPTIONS=foo\n"), "foo"},
		{XprofileOptionsFromText("setxkbmap -option \"foo\"\n"), "foo"},
	}
	for i, c := range cases {
		if c.got != c.want {
			t.Errorf("case %d: got %q want %q", i, c.got, c.want)
		}
	}
}

func TestCommandOutputParsers(t *testing.T) {
	if got := ParseHyprGetoption("str: \"caps:ctrl_modifier\"\nset: true\n"); got != "caps:ctrl_modifier" {
		t.Errorf("got %q", got)
	}
	if got := ParseSetxkbmapOptions("rules: evdev\noptions: caps:ctrl_modifier\n"); got != "caps:ctrl_modifier" {
		t.Errorf("got %q", got)
	}
	if got := ParseGsettingsList("['caps:ctrl_modifier', 'scrolllock:mod3']"); !reflect.DeepEqual(got, []string{"caps:ctrl_modifier", "scrolllock:mod3"}) {
		t.Errorf("got %q", got)
	}
	if got := ParseGsettingsList("@as []"); len(got) != 0 {
		t.Errorf("got %q", got)
	}
	if got := FormatGsettingsList([]string{"a", "b"}); got != "['a', 'b']" {
		t.Errorf("got %q", got)
	}
	if got, ok := ExtractSetxkbmapOptions("setxkbmap -option \"foo,bar\""); !ok || got != "foo,bar" {
		t.Errorf("got %q %v", got, ok)
	}
}
