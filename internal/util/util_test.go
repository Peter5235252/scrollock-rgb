package util

import (
	"errors"
	"os"
	"syscall"
	"testing"
)

func TestDistroDetection(t *testing.T) {
	cases := []struct {
		in   string
		want DistroFamily
	}{
		{"ID=cachyos\nID_LIKE=arch\n", DistroFamilyArch},
		{"ID=ubuntu\nID_LIKE=debian\n", DistroFamilyDebian},
		{"ID=fedora\n", DistroFamilyFedora},
		{"ID=\"opensuse-tumbleweed\"\nID_LIKE=\"opensuse suse\"\n", DistroFamilySuse},
		{"ID=nixos\n", DistroFamilyNixOS},
		{"ID=alpine\n", DistroFamilyAlpine},
		{"ID=void\n", DistroFamilyVoid},
		{"ID=gentoo\n", DistroFamilyGentoo},
		{"ID=weirdos\n", DistroFamilyOther},
	}
	for _, c := range cases {
		if got := DistroFamilyFrom(c.in); got != c.want {
			t.Errorf("DistroFamilyFrom(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestIOErrorString(t *testing.T) {
	_, err := os.ReadFile("/nonexistent/x")
	if got, want := IOErrorString(err), "No such file or directory (os error 2)"; got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	if got := IOErrorString(&os.PathError{Op: "open", Path: "/x", Err: syscall.EACCES}); got != "Permission denied (os error 13)" {
		t.Fatalf("got %q", got)
	}
	if got := IOErrorString(errors.New("boom")); got != "boom" {
		t.Fatalf("got %q", got)
	}
}
