package gpu

import (
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	input := []byte("0, NVIDIA RTX 4000, 8192, 550.54\n1, NVIDIA A100, 40960, 550.54\n")
	devices, err := Parse(input)
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 2 {
		t.Fatalf("len = %d", len(devices))
	}
	if devices[0].Name != "NVIDIA RTX 4000" || devices[0].MemoryMB != 8192 {
		t.Fatalf("device = %+v", devices[0])
	}
	if devices[0].Driver != "550.54" {
		t.Fatalf("driver = %q", devices[0].Driver)
	}
}

func TestParseIgnoresShortRows(t *testing.T) {
	devices, err := Parse([]byte("0, GPU, 1024, 1.0\nbroken\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 1 {
		t.Fatalf("len = %d", len(devices))
	}
}

func TestLabels(t *testing.T) {
	labels := Labels([]Device{{Name: "NVIDIA RTX 4000", MemoryMB: 8192}})
	joined := strings.Join(labels, ",")
	for _, want := range []string{"gpu", "nvidia", "nvidia-rtx-4000", "vram-8gb"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("labels %q missing %q", joined, want)
		}
	}
	if got := Labels(nil); got != nil {
		t.Fatalf("expected nil labels, got %v", got)
	}
}

func TestLabelsAreDeduplicated(t *testing.T) {
	labels := Labels([]Device{
		{Name: "NVIDIA RTX 4000", MemoryMB: 8192},
		{Name: "NVIDIA RTX 4000", MemoryMB: 8192},
	})
	seen := make(map[string]bool)
	for _, label := range labels {
		if seen[label] {
			t.Fatalf("duplicate label %q", label)
		}
		seen[label] = true
	}
}
