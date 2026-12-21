// Package host combines GPU, CUDA, and Docker capability checks.
package host

import (
	"context"
	"strings"

	"example.com/ghrd/internal/docker"
	"example.com/ghrd/internal/gpu"
)

// Report contains the host checks used during runner registration.
type Report struct {
	GPU    gpu.Info
	Docker docker.Info
}

// Check runs the available host capability checks.
func Check(ctx context.Context) Report {
	return Report{
		GPU:    gpu.Detect(ctx),
		Docker: docker.Detect(ctx),
	}
}

// Labels returns the capability labels for a report. includeGPU controls all
// GPU-derived labels, including cuda12. The docker label is independent.
func Labels(gpuInfo gpu.Info, dockerInfo docker.Info, includeGPU bool) []string {
	var labels []string
	if includeGPU && gpuInfo.Available {
		labels = append(labels, gpu.Labels(gpuInfo.Devices)...)
		if gpuInfo.CUDACompatible {
			labels = append(labels, "cuda12")
		}
	}
	if dockerInfo.Available {
		labels = append(labels, "docker")
	}
	return unique(labels)
}

func unique(values []string) []string {
	seen := make(map[string]bool, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		key := strings.ToLower(value)
		if value == "" || seen[key] {
			continue
		}
		seen[key] = true
		result = append(result, value)
	}
	return result
}
