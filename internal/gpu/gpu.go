package gpu

import (
	"context"
	"encoding/csv"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"example.com/ghrd/internal/naming"
)

// Device describes one NVIDIA GPU reported by nvidia-smi.
type Device struct {
	Index    int
	Name     string
	MemoryMB int
	Driver   string
}

// Info is the result of an NVIDIA GPU check.
type Info struct {
	Available      bool
	Tool           string
	Devices        []Device
	Err            string
	CUDAVersion    string
	CUDACompatible bool
	CUDAErr        string
}

var cudaVersionPattern = regexp.MustCompile("(?i)CUDA(?:\\s+UMD)?\\s+Version:\\s*([0-9]+)\\.([0-9]+)")

// Detect runs nvidia-smi with a short timeout and parses the installed GPUs.
func Detect(ctx context.Context) Info {
	tool := findNVIDIASMI()
	if tool == "" {
		return Info{Err: "nvidia-smi was not found"}
	}
	queryCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(queryCtx, tool,
		"--query-gpu=index,name,memory.total,driver_version",
		"--format=csv,noheader,nounits",
	)
	output, err := cmd.Output()
	if err != nil {
		message := strings.TrimSpace(string(output))
		if exitErr, ok := err.(*exec.ExitError); ok {
			if stderr := strings.TrimSpace(string(exitErr.Stderr)); stderr != "" {
				message = stderr
			}
		}
		if message == "" {
			message = err.Error()
		}
		return Info{Tool: tool, Err: truncate(message, 500)}
	}
	devices, err := Parse(output)
	if err != nil {
		return Info{Tool: tool, Err: err.Error()}
	}
	if len(devices) == 0 {
		return Info{Tool: tool, Err: "nvidia-smi reported no GPUs"}
	}
	info := Info{Available: true, Tool: tool, Devices: devices}
	cudaCtx, cudaCancel := context.WithTimeout(ctx, 10*time.Second)
	defer cudaCancel()
	cudaOutput, cudaErr := exec.CommandContext(cudaCtx, tool).Output()
	if cudaErr != nil {
		message := strings.TrimSpace(string(cudaOutput))
		if exitErr, ok := cudaErr.(*exec.ExitError); ok {
			if stderr := strings.TrimSpace(string(exitErr.Stderr)); stderr != "" {
				message = stderr
			}
		}
		if message == "" {
			message = cudaErr.Error()
		}
		info.CUDAErr = truncate(message, 500)
	} else if version, err := ParseCUDAVersion(cudaOutput); err != nil {
		info.CUDAErr = err.Error()
	} else {
		info.CUDAVersion = version
		info.CUDACompatible = CUDA12Compatible(version)
	}
	return info
}

func findNVIDIASMI() string {
	if path, err := exec.LookPath("nvidia-smi"); err == nil {
		return path
	}
	candidates := []string{
		"/usr/bin/nvidia-smi",
		"/usr/local/bin/nvidia-smi",
		"/usr/lib/wsl/lib/nvidia-smi",
	}
	if runtime.GOOS == "windows" {
		candidates = []string{
			filepath.Join(os.Getenv("SystemRoot"), "System32", "nvidia-smi.exe"),
			"C:\\Program Files\\NVIDIA Corporation\\NVSMI\\nvidia-smi.exe",
		}
	}
	for _, path := range candidates {
		if path == "" {
			continue
		}
		info, err := os.Stat(path)
		if err == nil && !info.IsDir() {
			return path
		}
	}
	return ""
}

// Parse parses nvidia-smi CSV output.
func Parse(output []byte) ([]Device, error) {
	reader := csv.NewReader(strings.NewReader(string(output)))
	reader.TrimLeadingSpace = true
	reader.FieldsPerRecord = -1
	records, err := reader.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("parse nvidia-smi output: %w", err)
	}
	devices := make([]Device, 0, len(records))
	for _, record := range records {
		if len(record) < 4 {
			continue
		}
		index, err := strconv.Atoi(strings.TrimSpace(record[0]))
		if err != nil {
			continue
		}
		memory, err := strconv.Atoi(strings.TrimSpace(record[2]))
		if err != nil {
			memory = 0
		}
		devices = append(devices, Device{
			Index:    index,
			Name:     strings.TrimSpace(record[1]),
			MemoryMB: memory,
			Driver:   strings.TrimSpace(record[3]),
		})
	}
	return devices, nil
}

// ParseCUDAVersion extracts the driver's CUDA version from nvidia-smi output.
func ParseCUDAVersion(output []byte) (string, error) {
	matches := cudaVersionPattern.FindSubmatch(output)
	if len(matches) != 3 {
		return "", fmt.Errorf("nvidia-smi did not report a CUDA version")
	}
	return string(matches[1]) + "." + string(matches[2]), nil
}

// CUDA12Compatible reports whether a CUDA version is 12.x or newer.
func CUDA12Compatible(version string) bool {
	parts := strings.SplitN(version, ".", 2)
	if len(parts) == 0 {
		return false
	}
	major, err := strconv.Atoi(parts[0])
	if err != nil {
		return false
	}
	return major >= 12
}

// Labels returns stable, ASCII-only labels for the detected GPUs.
func Labels(devices []Device) []string {
	if len(devices) == 0 {
		return nil
	}
	seen := make(map[string]bool)
	var labels []string
	add := func(value string) {
		value = naming.Label(value)
		if value == "" || len(value) > 64 || seen[value] {
			return
		}
		seen[value] = true
		labels = append(labels, value)
	}
	add("gpu")
	add("nvidia")
	for _, device := range devices {
		name := strings.TrimSpace(device.Name)
		name = strings.TrimPrefix(name, "NVIDIA ")
		add("nvidia-" + name)
		if device.MemoryMB > 0 {
			gigabytes := (device.MemoryMB + 512) / 1024
			add(fmt.Sprintf("vram-%dgb", gigabytes))
		}
	}
	return labels
}

func truncate(value string, max int) string {
	value = strings.TrimSpace(value)
	if len(value) <= max {
		return value
	}
	return value[:max] + "..."
}
