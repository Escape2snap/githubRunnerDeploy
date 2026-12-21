package naming

import (
	"bytes"
	"regexp"
	"strings"
	"testing"
)

func TestNewName(t *testing.T) {
	name, err := NewName("Example-Org", "0123abcd", bytes.NewReader([]byte{0xac, 0x1d}))
	if err != nil {
		t.Fatal(err)
	}
	if name != "example-org-runner-0123abcd-ac1d" {
		t.Fatalf("name = %q", name)
	}
	if !IsValidName(name) {
		t.Fatalf("generated name is invalid: %q", name)
	}
}

func TestNewNameRejectsBadInput(t *testing.T) {
	if _, err := NewName("", "0123abcd", bytes.NewReader([]byte{1, 2})); err == nil {
		t.Fatal("expected empty org error")
	}
	if _, err := NewName("example-org", "NOTHEX", bytes.NewReader([]byte{1, 2})); err == nil {
		t.Fatal("expected machine hash error")
	}
	if _, err := NewName("example-org", "0123abcd", bytes.NewReader([]byte{1})); err == nil {
		t.Fatal("expected random suffix error")
	}
}

func TestMachineHashStable(t *testing.T) {
	first, err := MachineHash()
	if err != nil {
		t.Fatal(err)
	}
	second, err := MachineHash()
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatalf("machine hash changed: %q != %q", first, second)
	}
	if !regexp.MustCompile(`^[0-9a-f]{8}$`).MatchString(first) {
		t.Fatalf("machine hash = %q", first)
	}
}

func TestHashFingerprint(t *testing.T) {
	if HashFingerprint("abc") != HashFingerprint("abc") {
		t.Fatal("hash is not deterministic")
	}
	if HashFingerprint("abc") == HashFingerprint("def") {
		t.Fatal("different fingerprints collided")
	}
}

func TestIsValidName(t *testing.T) {
	valid := []string{"example-org-runner-0123abcd-ac1d", "a", "a-b"}
	for _, name := range valid {
		if !IsValidName(name) {
			t.Fatalf("expected valid: %q", name)
		}
	}
	invalid := []string{"", "Upper", "../x", "a/b", "-start", "a..b"}
	for _, name := range invalid {
		if IsValidName(name) {
			t.Fatalf("expected invalid: %q", name)
		}
	}
}

func TestLabel(t *testing.T) {
	if got := Label("NVIDIA RTX 4000"); got != "nvidia-rtx-4000" {
		t.Fatalf("label = %q", got)
	}
	if got := Label("  ---  "); got != "" {
		t.Fatalf("label = %q", got)
	}
	long := Label(strings.Repeat("a", 100))
	if len(long) > 64 {
		t.Fatalf("label too long: %d", len(long))
	}
	for _, r := range long {
		if r > 127 {
			t.Fatal("non-ASCII label")
		}
	}
}

func TestUnitName(t *testing.T) {
	if got := UnitName("example-org-runner-0123abcd-ac1d"); got != "ghrd-runner-example-org-runner-0123abcd-ac1d.service" {
		t.Fatalf("unit = %q", got)
	}
}
