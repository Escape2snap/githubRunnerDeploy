package cli

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestVersion(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{"--version"}, "v1.2.3", &stdout, &stderr)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, stderr.String())
	}
	if stdout.String() != "ghrd v1.2.3\n" {
		t.Fatalf("stdout = %q", stdout.String())
	}
}

func TestHelp(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run(nil, "dev", &stdout, &stderr)
	if code != 0 {
		t.Fatalf("code = %d", code)
	}
	if !strings.Contains(stdout.String(), "Usage:") || !strings.Contains(stdout.String(), "start [N]") {
		t.Fatalf("help = %s", stdout.String())
	}
	if stdout.Len() > 3000 {
		t.Fatalf("help is unexpectedly large: %d", stdout.Len())
	}
}

func TestCommandHelp(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{"enable", "--help"}, "dev", &stdout, &stderr)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "ghrd enable [--now]") {
		t.Fatalf("stdout = %q", stdout.String())
	}
}

func TestCheckHelp(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{"check", "--help"}, "dev", &stdout, &stderr)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "ghrd check") {
		t.Fatalf("stdout = %q", stdout.String())
	}
}

func TestUnknownCommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{"wat"}, "dev", &stdout, &stderr)
	if code != 2 {
		t.Fatalf("code = %d", code)
	}
	if !strings.Contains(stderr.String(), "unknown command") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestMissingConfig(t *testing.T) {
	var stdout, stderr bytes.Buffer
	path := filepath.Join(t.TempDir(), "missing.toml")
	code := Run([]string{"-c", path, "ps"}, "dev", &stdout, &stderr)
	if code != 1 {
		t.Fatalf("code = %d", code)
	}
	if !strings.Contains(stderr.String(), "missing.toml") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestParseStart(t *testing.T) {
	tests := []struct {
		args  []string
		count int
		ok    bool
	}{
		{nil, 1, true},
		{[]string{"3"}, 3, true},
		{[]string{"0"}, 0, false},
		{[]string{"-1"}, 0, false},
		{[]string{"a"}, 0, false},
		{[]string{"1", "2"}, 0, false},
	}
	for _, test := range tests {
		count, err := parseStart(test.args)
		if test.ok && err != nil {
			t.Fatalf("%v: %v", test.args, err)
		}
		if !test.ok && err == nil {
			t.Fatalf("%v: expected error", test.args)
		}
		if test.ok && count != test.count {
			t.Fatalf("%v: count = %d", test.args, count)
		}
	}
}

func TestParseStop(t *testing.T) {
	tests := []struct {
		args  []string
		count int
		ok    bool
	}{
		{nil, 0, true},
		{[]string{"all"}, 0, true},
		{[]string{"ALL"}, 0, true},
		{[]string{"2"}, 2, true},
		{[]string{"0"}, 0, false},
		{[]string{"x"}, 0, false},
		{[]string{"1", "2"}, 0, false},
	}
	for _, test := range tests {
		count, err := parseStop(test.args)
		if test.ok && err != nil {
			t.Fatalf("%v: %v", test.args, err)
		}
		if !test.ok && err == nil {
			t.Fatalf("%v: expected error", test.args)
		}
		if test.ok && count != test.count {
			t.Fatalf("%v: count = %d", test.args, count)
		}
	}
}

func TestParseGlobal(t *testing.T) {
	options, help, err := parseGlobal([]string{"-c", "custom.toml", "start", "2"})
	if err != nil || help {
		t.Fatalf("err = %v help = %v", err, help)
	}
	if options.configPath != "custom.toml" || options.command != "start" {
		t.Fatalf("options = %+v", options)
	}
	if len(options.args) != 1 || options.args[0] != "2" {
		t.Fatalf("args = %v", options.args)
	}
	if _, _, err := parseGlobal([]string{"-c"}); err == nil {
		t.Fatal("expected missing config path error")
	}
	if _, _, err := parseGlobal([]string{"--nope"}); err == nil {
		t.Fatal("expected unknown option error")
	}
}

func TestParseNowFlag(t *testing.T) {
	now, err := parseNowFlag("enable", []string{"--now"})
	if err != nil || !now {
		t.Fatalf("now = %v, err = %v", now, err)
	}
	if _, err := parseNowFlag("enable", []string{"unexpected"}); err == nil {
		t.Fatal("expected positional argument error")
	}
}

func TestUnexpectedArguments(t *testing.T) {
	tests := [][]string{
		{"version", "extra"},
		{"ps", "extra"},
		{"gpu", "extra"},
		{"check", "extra"},
	}
	for _, args := range tests {
		var stdout, stderr bytes.Buffer
		if code := Run(args, "dev", &stdout, &stderr); code != 2 {
			t.Fatalf("%v: code = %d, stderr = %s", args, code, stderr.String())
		}
	}
}

func TestNoNonASCIIOutput(t *testing.T) {
	var stdout, stderr bytes.Buffer
	Run(nil, "dev", &stdout, &stderr)
	for _, output := range []string{stdout.String(), stderr.String()} {
		for _, r := range output {
			if r > 127 {
				t.Fatalf("non-ASCII output: %q", r)
			}
		}
	}
}
