//go:build linux

package service

import (
	"strconv"
	"strings"
	"testing"
)

var testNewline = string(byte(10))

func TestRenderUnit(t *testing.T) {
	spec := Spec{
		Name:          "example-org-runner-0123abcd-ac1d",
		WorkingDir:    "/var/lib/ghrd/runners/example-org-runner-0123abcd-ac1d",
		ToolCache:     "/var/lib/ghrd/tool-cache",
		BuildxBuilder: "ghrd-shared",
	}
	unit := renderUnit(spec, "system")
	for _, want := range []string{
		"Description=GitHub Actions runner example-org-runner-0123abcd-ac1d",
		"WorkingDirectory=" + spec.WorkingDir,
		"ExecStart=/bin/bash " + strconv.Quote(spec.WorkingDir+"/run.sh"),
		"WantedBy=multi-user.target",
		"Environment=RUNNER_ALLOW_RUNASROOT=1",
		`Environment="RUNNER_TOOL_CACHE=/var/lib/ghrd/tool-cache"`,
		`Environment="AGENT_TOOLSDIRECTORY=/var/lib/ghrd/tool-cache"`,
		`Environment="BUILDX_BUILDER=ghrd-shared"`,
	} {
		if !strings.Contains(unit, want) {
			t.Fatalf("unit missing %q: %s", want, unit)
		}
	}
}

func TestRenderUnitWithoutToolCache(t *testing.T) {
	spec := Spec{
		Name:       "example-org-runner-0123abcd-ac1d",
		WorkingDir: "/var/lib/ghrd/runners/example-org-runner-0123abcd-ac1d",
	}
	unit := renderUnit(spec, "system")
	if strings.Contains(unit, "RUNNER_TOOL_CACHE") || strings.Contains(unit, "AGENT_TOOLSDIRECTORY") ||
		strings.Contains(unit, "BUILDX_BUILDER") {
		t.Fatalf("unit has tool cache env while disabled: %s", unit)
	}
}

func TestRenderUnitToolCacheEscaping(t *testing.T) {
	spec := Spec{
		Name:       "example-org-runner-0123abcd-ac1d",
		WorkingDir: "/var/lib/ghrd/runners/example-org-runner-0123abcd-ac1d",
		ToolCache:  "/var/lib/ghrd/tool cache%x",
	}
	unit := renderUnit(spec, "system")
	for _, want := range []string{
		`Environment="RUNNER_TOOL_CACHE=/var/lib/ghrd/tool cache%%x"`,
		`Environment="AGENT_TOOLSDIRECTORY=/var/lib/ghrd/tool cache%%x"`,
	} {
		if !strings.Contains(unit, want) {
			t.Fatalf("unit missing %q: %s", want, unit)
		}
	}
}

func TestRenderUnitProxy(t *testing.T) {
	spec := Spec{
		Name:       "example-org-runner-0123abcd-ac1d",
		WorkingDir: "/var/lib/ghrd/runners/example-org-runner-0123abcd-ac1d",
		Proxy:      "http://127.0.0.1:7890",
	}
	unit := renderUnit(spec, "system")
	for _, want := range []string{
		`Environment="HTTP_PROXY=http://127.0.0.1:7890"`,
		`Environment="HTTPS_PROXY=http://127.0.0.1:7890"`,
		`Environment="http_proxy=http://127.0.0.1:7890"`,
		`Environment="https_proxy=http://127.0.0.1:7890"`,
	} {
		if !strings.Contains(unit, want) {
			t.Fatalf("unit missing %q: %s", want, unit)
		}
	}
}

func TestRenderUnitUserAndEscaping(t *testing.T) {
	description := "runner 100%" + testNewline + "with newline"
	spec := Spec{
		Name:        "example-org-runner-0123abcd-ac1d",
		Description: description,
		WorkingDir:  "/tmp/runner with space",
	}
	unit := renderUnit(spec, "user")
	if !strings.Contains(unit, "WantedBy=default.target") {
		t.Fatalf("unit = %s", unit)
	}
	if !strings.Contains(unit, "WorkingDirectory=/tmp/runner with space") {
		t.Fatalf("unit = %s", unit)
	}
	if strings.Contains(unit, "100%"+testNewline) {
		t.Fatalf("description newline was not escaped: %s", unit)
	}
	if !strings.Contains(unit, "100%%") {
		t.Fatalf("percent was not escaped: %s", unit)
	}
}

func TestSystemdQuote(t *testing.T) {
	quote := string(byte(34))
	backslash := string(byte(92))
	input := "/tmp/a" + quote + "b" + backslash + "c%d"
	got := systemdQuote(input)
	if !strings.HasPrefix(got, quote) || !strings.HasSuffix(got, quote) {
		t.Fatalf("quote = %s", got)
	}
	if !strings.Contains(got, "%%d") || !strings.Contains(got, backslash+quote) {
		t.Fatalf("quote = %s", got)
	}
}
