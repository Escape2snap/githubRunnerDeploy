// Package cli implements the ghrd command line interface.
package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"example.com/ghrd/internal/config"
	"example.com/ghrd/internal/gpu"
	"example.com/ghrd/internal/host"
	"example.com/ghrd/internal/manager"
)

var usageText = strings.Join([]string{
	"ghrd - manage GitHub Actions self-hosted runners",
	"",
	"Usage:",
	"  ghrd [-c FILE] <command> [arguments]",
	"",
	"Commands:",
	"  ps                 Show managed runners and their current states",
	"  start [N|NAME...]  Ensure at least N runners are active, or start named runners (default 1)",
	"  stop [N|all|NAME...] Stop the newest N active runners, named runners, or all (default all)",
	"  rm [N|all|NAME...] Remove the newest N registered runners, named runners, or all (default all)",
	"  restart [all|NAME...] Restart all managed runners or named runners",
	"  enable [--now]     Enable systemd boot startup for all managed runners",
	"  disable [--now]    Disable systemd boot startup for all managed runners",
	"  gpu                Check for NVIDIA GPUs and show resulting labels",
	"  check              Check NVIDIA GPU, CUDA, Docker, Buildx builder and resulting labels",
	"  version            Print the ghrd version",
	"  help [command]     Show help",
	"",
	"Global options:",
	"  -c, --config FILE  Configuration file (default: ghrd.toml, env: GHRD_CONFIG)",
	"  -h, --help         Show help",
	"      --version      Print the ghrd version",
	"",
	"Runner lifecycle:",
	"  start N ensures at least N runners are active: it starts stopped",
	"  registrations first and creates new runners only when needed. stop N stops",
	"  the newest N active instances and keeps their GitHub registrations. rm N",
	"  unregisters and removes the newest N managed runners, revoking their",
	"  credentials. restart starts or restarts the selected runners without",
	"  changing registrations. enable and disable control boot startup only;",
	"  disable --now stops services and keeps registrations. Counts and runner",
	"  names are alternatives; counts cannot be combined with names.",
	"",
}, "\n")

type globalOptions struct {
	configPath string
	command    string
	args       []string
}

// Run executes the CLI and returns a process exit code.
func Run(args []string, version string, stdout, stderr io.Writer) int {
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	options, showHelp, err := parseGlobal(args)
	if err != nil {
		fmt.Fprintf(stderr, "ghrd: %v\n\n", err)
		fmt.Fprint(stderr, usageText)
		return 2
	}
	if showHelp {
		fmt.Fprint(stdout, usageText)
		return 0
	}
	if options.command == "version" {
		if len(options.args) > 0 {
			fmt.Fprintln(stderr, "ghrd: version does not accept arguments")
			return 2
		}
		fmt.Fprintf(stdout, "ghrd %s\n", version)
		return 0
	}
	if options.command == "help" {
		if len(options.args) == 0 {
			fmt.Fprint(stdout, usageText)
			return 0
		}
		if printCommandHelp(stdout, options.args[0]) {
			return 0
		}
		fmt.Fprintf(stderr, "ghrd: unknown command %q\n", options.args[0])
		return 2
	}
	if hasHelp(options.args) && printCommandHelp(stdout, options.command) {
		return 0
	}
	if !knownCommand(options.command) {
		fmt.Fprintf(stderr, "ghrd: unknown command %q\n\n", options.command)
		fmt.Fprint(stderr, usageText)
		return 2
	}
	if options.command == "gpu" || options.command == "check" {
		if len(options.args) > 0 {
			fmt.Fprintf(stderr, "ghrd: %s does not accept arguments\n", options.command)
			return 2
		}
		if options.command == "check" {
			return runCheck(options.configPath, stdout, stderr)
		}
		return runGPU(options.configPath, stdout, stderr)
	}
	if options.command == "ps" && len(options.args) > 0 {
		fmt.Fprintln(stderr, "ghrd: ps does not accept arguments")
		return 2
	}

	cfg, err := config.Load(options.configPath)
	if err != nil {
		fmt.Fprintf(stderr, "ghrd: %v\n", err)
		return 1
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	mgr, err := manager.New(cfg, stdout, stderr, version)
	if err != nil {
		fmt.Fprintf(stderr, "ghrd: %v\n", err)
		return 1
	}

	switch options.command {
	case "ps":
		err = mgr.Status(ctx)
	case "start":
		var selection manager.Selection
		selection, err = parseStart(options.args)
		if err != nil {
			fmt.Fprintf(stderr, "ghrd: %v\n", err)
			return 2
		}
		err = mgr.Start(ctx, selection)
	case "stop":
		var selection manager.Selection
		selection, err = parseStop(options.args)
		if err != nil {
			fmt.Fprintf(stderr, "ghrd: %v\n", err)
			return 2
		}
		err = mgr.Stop(ctx, selection)
	case "rm":
		var selection manager.Selection
		selection, err = parseRemove(options.args)
		if err != nil {
			fmt.Fprintf(stderr, "ghrd: %v\n", err)
			return 2
		}
		err = mgr.Remove(ctx, selection)
	case "restart":
		var selection manager.Selection
		selection, err = parseRestart(options.args)
		if err != nil {
			fmt.Fprintf(stderr, "ghrd: %v\n", err)
			return 2
		}
		err = mgr.Restart(ctx, selection)
	case "enable":
		var now bool
		now, err = parseNowFlag("enable", options.args)
		if err != nil {
			fmt.Fprintf(stderr, "ghrd: %v\n", err)
			return 2
		}
		err = mgr.Enable(ctx, now)
	case "disable":
		var now bool
		now, err = parseNowFlag("disable", options.args)
		if err != nil {
			fmt.Fprintf(stderr, "ghrd: %v\n", err)
			return 2
		}
		err = mgr.Disable(ctx, now)
	}
	if err != nil {
		fmt.Fprintf(stderr, "ghrd: %v\n", err)
		return 1
	}
	return 0
}

func knownCommand(command string) bool {
	switch command {
	case "ps", "start", "stop", "rm", "restart", "enable", "disable", "gpu", "check", "version", "help":
		return true
	default:
		return false
	}
}

func parseGlobal(args []string) (globalOptions, bool, error) {
	path := os.Getenv("GHRD_CONFIG")
	if strings.TrimSpace(path) == "" {
		path = config.DefaultPath
	}
	index := 0
	for index < len(args) {
		arg := args[index]
		switch {
		case arg == "-h" || arg == "--help":
			return globalOptions{}, true, nil
		case arg == "--version":
			return globalOptions{command: "version"}, false, nil
		case arg == "-c" || arg == "--config":
			if index+1 >= len(args) {
				return globalOptions{}, false, fmt.Errorf("%s requires a file path", arg)
			}
			path = args[index+1]
			index += 2
		case strings.HasPrefix(arg, "--config="):
			path = strings.TrimPrefix(arg, "--config=")
			if strings.TrimSpace(path) == "" {
				return globalOptions{}, false, fmt.Errorf("--config requires a file path")
			}
			index++
		case strings.HasPrefix(arg, "-"):
			return globalOptions{}, false, fmt.Errorf("unknown global option %q", arg)
		default:
			if strings.TrimSpace(path) == "" {
				return globalOptions{}, false, fmt.Errorf("configuration path is empty")
			}
			return globalOptions{
				configPath: path,
				command:    arg,
				args:       args[index+1:],
			}, false, nil
		}
	}
	return globalOptions{}, true, nil
}

func countArg(value string) (int, bool) {
	count, err := strconv.Atoi(value)
	if err != nil {
		return 0, false
	}
	return count, true
}

func parseStart(args []string) (manager.Selection, error) {
	if len(args) == 0 {
		return manager.Selection{Kind: manager.SelectCount, Count: 1}, nil
	}
	if len(args) == 1 {
		if count, ok := countArg(args[0]); ok {
			if count < 1 {
				return manager.Selection{}, fmt.Errorf("runner count must be a positive integer")
			}
			return manager.Selection{Kind: manager.SelectCount, Count: count}, nil
		}
	}
	for _, arg := range args {
		if _, ok := countArg(arg); ok {
			return manager.Selection{}, fmt.Errorf("runner count cannot be combined with runner names")
		}
	}
	return manager.Selection{Kind: manager.SelectNames, Names: args}, nil
}

func parseStop(args []string) (manager.Selection, error) {
	return parseStopLike(args, "stop")
}

func parseRemove(args []string) (manager.Selection, error) {
	return parseStopLike(args, "rm")
}

func parseStopLike(args []string, command string) (manager.Selection, error) {
	if len(args) == 0 {
		return manager.Selection{Kind: manager.SelectAll}, nil
	}
	if len(args) == 1 {
		if strings.EqualFold(args[0], "all") {
			return manager.Selection{Kind: manager.SelectAll}, nil
		}
		if count, ok := countArg(args[0]); ok {
			if count < 1 {
				return manager.Selection{}, fmt.Errorf("%s count must be a positive integer or all", command)
			}
			return manager.Selection{Kind: manager.SelectCount, Count: count}, nil
		}
	}
	for _, arg := range args {
		if strings.EqualFold(arg, "all") {
			return manager.Selection{}, fmt.Errorf("%s cannot combine all with runner names", command)
		}
		if _, ok := countArg(arg); ok {
			return manager.Selection{}, fmt.Errorf("%s count cannot be combined with runner names", command)
		}
	}
	return manager.Selection{Kind: manager.SelectNames, Names: args}, nil
}

func parseRestart(args []string) (manager.Selection, error) {
	if len(args) == 0 {
		return manager.Selection{Kind: manager.SelectAll}, nil
	}
	if len(args) == 1 && strings.EqualFold(args[0], "all") {
		return manager.Selection{Kind: manager.SelectAll}, nil
	}
	for _, arg := range args {
		if _, ok := countArg(arg); ok {
			return manager.Selection{}, fmt.Errorf("restart accepts runner names or all, not a runner count")
		}
		if strings.EqualFold(arg, "all") {
			return manager.Selection{}, fmt.Errorf("restart cannot combine all with runner names")
		}
	}
	return manager.Selection{Kind: manager.SelectNames, Names: args}, nil
}

func parseNowFlag(command string, args []string) (bool, error) {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	now := flags.Bool("now", false, "start or stop services immediately")
	if err := flags.Parse(args); err != nil {
		return false, err
	}
	if len(flags.Args()) > 0 {
		return false, fmt.Errorf("%s does not accept positional arguments", command)
	}
	return *now, nil
}

func hasHelp(args []string) bool {
	for _, arg := range args {
		if arg == "-h" || arg == "--help" {
			return true
		}
	}
	return false
}

func printCommandHelp(writer io.Writer, command string) bool {
	switch command {
	case "ps":
		fmt.Fprintln(writer, "Usage: ghrd ps")
		fmt.Fprintln(writer, "Show managed runners, GitHub status, systemd status, boot state, and GPU state.")
	case "start":
		fmt.Fprintln(writer, "Usage: ghrd start [N|NAME...]")
		fmt.Fprintln(writer, "Ensure at least N runners are active, or start named stopped runners (default N=1).")
		fmt.Fprintln(writer, "Start does not stop active runners or remove registrations.")
	case "stop":
		fmt.Fprintln(writer, "Usage: ghrd stop [N|all|NAME...]")
		fmt.Fprintln(writer, "Stop the newest N active runners, named runners, or all (default all).")
		fmt.Fprintln(writer, "Registrations and local runner files are kept.")
	case "rm":
		fmt.Fprintln(writer, "Usage: ghrd rm [N|all|NAME...]")
		fmt.Fprintln(writer, "Unregister and remove the newest N managed runners, named runners, or all (default all).")
		fmt.Fprintln(writer, "Removing a runner revokes its GitHub runner token.")
	case "restart":
		fmt.Fprintln(writer, "Usage: ghrd restart [all|NAME...]")
		fmt.Fprintln(writer, "Restart all managed runners or the named runners (default all).")
		fmt.Fprintln(writer, "Stopped runners are started; registrations are unchanged.")
	case "enable":
		fmt.Fprintln(writer, "Usage: ghrd enable [--now]")
		fmt.Fprintln(writer, "Enable systemd boot startup for every managed runner. --now also starts them.")
	case "disable":
		fmt.Fprintln(writer, "Usage: ghrd disable [--now]")
		fmt.Fprintln(writer, "Disable systemd boot startup. --now also stops services without unregistering runners.")
	case "gpu":
		fmt.Fprintln(writer, "Usage: ghrd gpu")
		fmt.Fprintln(writer, "Run nvidia-smi, print devices and CUDA version, and show GPU labels.")
	case "check":
		fmt.Fprintln(writer, "Usage: ghrd check")
		fmt.Fprintln(writer, "Check NVIDIA GPU, CUDA, Docker, shared Buildx builder config and show the labels ghrd would add.")
	case "version":
		fmt.Fprintln(writer, "Usage: ghrd version")
		fmt.Fprintln(writer, "Print the ghrd version.")
	case "help":
		fmt.Fprintln(writer, "Usage: ghrd help [command]")
	default:
		return false
	}
	return true
}

func runGPU(configPath string, stdout, stderr io.Writer) int {
	cfg, err := config.Load(configPath)
	if err != nil {
		fmt.Fprintf(stderr, "ghrd: %v\n", err)
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	info := gpu.Detect(ctx)
	fmt.Fprintln(stdout, "NVIDIA GPU check")
	if !info.Available {
		fmt.Fprintln(stdout, "status: unavailable")
		if info.Tool != "" {
			fmt.Fprintf(stdout, "tool: %s\n", info.Tool)
		}
		if info.Err != "" {
			fmt.Fprintf(stdout, "reason: %s\n", info.Err)
		}
		return 1
	}
	fmt.Fprintln(stdout, "status: available")
	fmt.Fprintf(stdout, "tool: %s\n", info.Tool)
	writer := tabwriter.NewWriter(stdout, 0, 8, 2, ' ', 0)
	fmt.Fprintln(writer, "INDEX\tNAME\tMEMORY_MB\tDRIVER")
	for _, device := range info.Devices {
		fmt.Fprintf(writer, "%d\t%s\t%d\t%s\n", device.Index, device.Name, device.MemoryMB, device.Driver)
	}
	if err := writer.Flush(); err != nil {
		fmt.Fprintf(stderr, "ghrd: %v\n", err)
		return 1
	}
	labels := gpu.Labels(info.Devices)
	if cfg.GPU.AddLabels && cfg.GPU.Enabled {
		if info.CUDACompatible {
			labels = append(labels, "cuda12")
		}
		fmt.Fprintf(stdout, "labels: %s\n", strings.Join(labels, ","))
	} else {
		fmt.Fprintln(stdout, "labels: disabled by configuration")
	}
	if info.CUDAVersion != "" {
		fmt.Fprintf(stdout, "cuda: %s (cuda12 label: %s)\n", info.CUDAVersion, yesNo(info.CUDACompatible))
	} else if info.CUDAErr != "" {
		fmt.Fprintf(stdout, "cuda: unavailable (%s)\n", info.CUDAErr)
	} else {
		fmt.Fprintln(stdout, "cuda: unavailable")
	}
	if cfg.GPU.Require {
		fmt.Fprintln(stdout, "required: yes")
	} else {
		fmt.Fprintln(stdout, "required: no")
	}
	return 0
}

func runCheck(configPath string, stdout, stderr io.Writer) int {
	cfg, err := config.Load(configPath)
	if err != nil {
		fmt.Fprintf(stderr, "ghrd: %v\n", err)
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	report := host.Check(ctx)

	fmt.Fprintln(stdout, "Host capability check")
	if report.GPU.Available {
		fmt.Fprintf(stdout, "GPU: available (%s)\n", report.GPU.Tool)
		writer := tabwriter.NewWriter(stdout, 0, 8, 2, ' ', 0)
		fmt.Fprintln(writer, "  INDEX\tNAME\tMEMORY_MB\tDRIVER")
		for _, device := range report.GPU.Devices {
			fmt.Fprintf(writer, "  %d\t%s\t%d\t%s\n", device.Index, device.Name, device.MemoryMB, device.Driver)
		}
		if err := writer.Flush(); err != nil {
			fmt.Fprintf(stderr, "ghrd: %v\n", err)
			return 1
		}
	} else {
		fmt.Fprintf(stdout, "GPU: unavailable (%s)\n", report.GPU.Err)
	}
	switch {
	case report.GPU.CUDAVersion != "":
		fmt.Fprintf(stdout, "CUDA: %s (cuda12 label: %s)\n", report.GPU.CUDAVersion, yesNo(report.GPU.CUDACompatible))
	case report.GPU.CUDAErr != "":
		fmt.Fprintf(stdout, "CUDA: unavailable (%s)\n", report.GPU.CUDAErr)
	default:
		fmt.Fprintln(stdout, "CUDA: unavailable")
	}
	fmt.Fprintf(stdout, "Docker: %s\n", report.Docker.Summary())
	if report.Docker.Installed && !report.Docker.Available && report.Docker.Err != "" {
		fmt.Fprintf(stdout, "Docker reason: %s\n", report.Docker.Err)
	}
	if cfg.Docker.SharedBuilder != "" {
		fmt.Fprintf(stdout, "Docker Buildx builder: %s (managed by ghrd)\n", cfg.Docker.SharedBuilder)
	} else {
		fmt.Fprintln(stdout, "Docker Buildx builder: disabled")
	}

	includeGPU := cfg.GPU.Enabled && cfg.GPU.AddLabels
	labels := uniqueLabels(append([]string{"ghrd"}, cfg.Runner.ExtraLabels...)...)
	labels = uniqueLabels(append(labels, host.Labels(report.GPU, report.Docker, includeGPU)...)...)
	fmt.Fprintf(stdout, "Labels: %s\n", strings.Join(labels, ","))
	if cfg.GPU.Require {
		fmt.Fprintln(stdout, "required: yes")
	} else {
		fmt.Fprintln(stdout, "required: no")
	}
	if cfg.GPU.Require && !report.GPU.Available {
		return 1
	}
	return 0
}

func uniqueLabels(values ...string) []string {
	seen := make(map[string]bool)
	labels := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		key := strings.ToLower(value)
		if value == "" || seen[key] {
			continue
		}
		seen[key] = true
		labels = append(labels, value)
	}
	return labels
}

func yesNo(value bool) string {
	if value {
		return "yes"
	}
	return "no"
}
