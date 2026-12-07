package util

import (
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
