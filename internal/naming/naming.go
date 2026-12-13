package naming

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
)

// NamePattern is the accepted runner name format.
var NamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// MachineFingerprint returns stable identity material for the current machine.
// Linux uses machine-id when available. Other systems fall back to the hostname.
func MachineFingerprint() (string, error) {
	for _, path := range []string{"/etc/machine-id", "/var/lib/dbus/machine-id"} {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		if value := strings.TrimSpace(string(raw)); value != "" {
			return "machine-id:" + value, nil
		}
	}
	hostname, err := os.Hostname()
	if err != nil {
		return "", fmt.Errorf("read machine identity: %w", err)
	}
	hostname = strings.TrimSpace(hostname)
	if hostname == "" {
		return "", fmt.Errorf("read machine identity: hostname is empty")
	}
	return "hostname:" + hostname, nil
}

// MachineHash returns the fixed 8-character lowercase hexadecimal machine hash.
func MachineHash() (string, error) {
	fingerprint, err := MachineFingerprint()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte("ghrd-machine-v1\n" + fingerprint))
	return hex.EncodeToString(sum[:])[:8], nil
}

// HashFingerprint is the deterministic part of naming, exposed for diagnostics.
func HashFingerprint(fingerprint string) string {
	sum := sha256.Sum256([]byte("ghrd-machine-v1\n" + fingerprint))
	return hex.EncodeToString(sum[:])[:8]
}

// NewName builds ORG-runner-MACHINEHASH-RANDOM.
func NewName(org, machineHash string, randomness io.Reader) (string, error) {
	if randomness == nil {
		randomness = rand.Reader
	}
	org = strings.ToLower(strings.TrimSpace(org))
	machineHash = strings.ToLower(strings.TrimSpace(machineHash))
	if org == "" {
		return "", fmt.Errorf("organization is empty")
	}
	if !regexp.MustCompile(`^[a-f0-9]{8}$`).MatchString(machineHash) {
		return "", fmt.Errorf("machine hash must be 8 lowercase hexadecimal characters")
	}
	suffix := make([]byte, 2)
	if _, err := io.ReadFull(randomness, suffix); err != nil {
		return "", fmt.Errorf("generate random suffix: %w", err)
	}
	name := fmt.Sprintf("%s-runner-%s-%s", org, machineHash, hex.EncodeToString(suffix))
	if !IsValidName(name) {
		return "", fmt.Errorf("generated invalid runner name %q", name)
	}
	return name, nil
}

// IsValidName reports whether a name is safe to use as a single path segment.
func IsValidName(name string) bool {
	return NamePattern.MatchString(name) && !strings.Contains(name, "..")
}

// UnitName returns the systemd unit name for a runner.
func UnitName(runnerName string) string {
	return "ghrd-runner-" + runnerName + ".service"
}

// Label creates a conservative GitHub runner label from arbitrary text.
func Label(value string) string {
	value = strings.ToLower(value)
	var builder strings.Builder
	lastDash := false
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			builder.WriteRune(r)
			lastDash = false
		case r == '-' || r == '_' || r == '.':
			if !lastDash && builder.Len() > 0 {
				builder.WriteByte('-')
				lastDash = true
			}
		default:
			if !lastDash && builder.Len() > 0 {
				builder.WriteByte('-')
				lastDash = true
			}
		}
	}
	result := strings.Trim(builder.String(), "-.")
	if len(result) > 64 {
		result = strings.TrimRight(result[:64], "-.")
	}
	return result
}
