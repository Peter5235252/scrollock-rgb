package elevate

import (
	"reflect"
	"testing"
)

func TestNeedsElevationError(t *testing.T) {
	for _, s := range []string{"Permission denied", "x permission denied", "Operation not permitted", "operation not permitted"} {
		if !NeedsElevationError(s) {
			t.Errorf("%q should need elevation", s)
		}
	}
	if NeedsElevationError("no such file") {
		t.Error("unexpected true")
	}
}

func TestElevatorOrder(t *testing.T) {
	cases := map[string][]string{
		"":       {"pkexec", "sudo", "doas"},
		"bogus":  {"pkexec", "sudo", "doas"},
		"pkexec": {"pkexec", "sudo", "doas"},
		"sudo":   {"sudo", "pkexec", "doas"},
		"doas":   {"doas", "pkexec", "sudo"},
	}
	for in, want := range cases {
		if got := elevatorOrder(in); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: got %v want %v", in, got, want)
		}
	}
}

func TestElevatorArgs(t *testing.T) {
	if got := elevatorArgs("pkexec", "/x", []string{"a"}); !reflect.DeepEqual(got, []string{"/x", "a"}) {
		t.Errorf("pkexec: %v", got)
	}
	if got := elevatorArgs("sudo", "/x", []string{"a"}); !reflect.DeepEqual(got, []string{"--", "/x", "a"}) {
		t.Errorf("sudo: %v", got)
	}
	if got := withNoElevate([]string{"a"}); !reflect.DeepEqual(got, []string{"a", "--no-elevate"}) {
		t.Errorf("append: %v", got)
	}
	if got := withNoElevate([]string{"--no-elevate", "a"}); len(got) != 2 {
		t.Errorf("dup: %v", got)
	}
}
