package host

import (
	"strings"
	"testing"

	"example.com/ghrd/internal/docker"
	"example.com/ghrd/internal/gpu"
)

func TestLabels(t *testing.T) {
	report := gpu.Info{
		Available:      true,
		Devices:        []gpu.Device{{Name: "NVIDIA RTX 4000", MemoryMB: 8192}},
		CUDACompatible: true,
	}
	labels := Labels(report, docker.Info{Available: true, Version: "27.5.1"}, true)
	joined := strings.Join(labels, ",")
	for _, want := range []string{"gpu", "nvidia", "nvidia-rtx-4000", "cuda12", "docker"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("labels %q missing %q", joined, want)
		}
	}
}

func TestLabelsGPUDisabled(t *testing.T) {
	report := gpu.Info{
		Available:      true,
		Devices:        []gpu.Device{{Name: "NVIDIA RTX 4000"}},
		CUDACompatible: true,
	}
	labels := Labels(report, docker.Info{Available: true}, false)
	if len(labels) != 1 || labels[0] != "docker" {
		t.Fatalf("labels = %v", labels)
	}
}

func TestLabelsWithoutDocker(t *testing.T) {
	report := gpu.Info{
		Available: true,
		Devices:   []gpu.Device{{Name: "NVIDIA RTX 4000"}},
	}
	labels := Labels(report, docker.Info{Installed: true}, true)
	for _, label := range labels {
		if label == "docker" || label == "cuda12" {
			t.Fatalf("unexpected label %q in %v", label, labels)
		}
	}
}
