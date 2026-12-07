package elevate

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"syscall"
	"testing"
)

func TestNeedsElevationError(t *testing.T) {
	for _, errno := range []syscall.Errno{syscall.EACCES, syscall.EPERM} {
		pe := &os.PathError{Op: "open", Path: "/x", Err: errno}
		if !NeedsElevationError(pe) {
			t.Errorf("%v should need elevation", errno)
		}
		wrapped := fmt.Errorf("outer: %w", fmt.Errorf("inner: %w", pe))
		if !NeedsElevationError(wrapped) {
			t.Errorf("wrapped %v should need elevation", errno)
		}
	}
	pe := &os.PathError{Op: "open", Path: "/x", Err: syscall.ENOENT}
	if NeedsElevationError(fmt.Errorf("wrapped: %w", pe)) {
		t.Error("ENOENT should not need elevation")
	}
	if NeedsElevationError(errors.New("permission denied")) {
		t.Error("plain string error should not need elevation")
	}
	if NeedsElevationError(nil) {
		t.Error("nil should not need elevation")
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
