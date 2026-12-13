# ghrd

ghrd is a small CLI for registering and operating a pool of GitHub Actions
self-hosted runners for one organization. It does not require the gh CLI. All
GitHub operations use the REST API directly.

The current release is focused on Linux with systemd. The code builds on
Windows 10 and later and the host capability checks are portable, but Windows
service deployment is not implemented yet.

## What it does

- Creates organization runners in batches and names them
  ORG-runner-MACHINEHASH-RANDOM. The machine hash is stable for the machine;
  the last four characters are random.
- Uses a TOML configuration file, including the organization token.
- Checks for NVIDIA GPUs, the driver CUDA version, and a reachable Docker
  daemon, and adds the corresponding runner labels.
- Downloads the Actions runner once and hard-links its immutable files into
  every runner directory. The runner auto-updater is disabled.
- Runs each runner as a separate systemd service.
- Removes a runner from GitHub when it is stopped, which revokes that runner's
  credentials. Local services and files are removed as well.
- Supports boot startup with enable and disable, including --now.
- Prints a status table with GitHub, systemd, boot, and GPU state.

## Requirements

- Linux: Ubuntu 24.04 or newer with systemd.
- Windows: builds and host capability detection only in this version. start,
  stop, enable, and disable report that service management is not implemented.
- Go 1.23 or newer to build from source.
- An organization fine-grained token with "Read and write access to
  organization self-hosted runners".

The token is read from TOML. Initial versions do not add a secret store. Keep
the file mode at 0600 and do not commit it.

## Build

```sh
cp config.example.toml ghrd.toml
chmod 600 ghrd.toml
# Edit ghrd.toml: organization, token, and install_dir.

go build -trimpath -ldflags "-s -w -X main.version=v0.1.0" -o ghrd ./cmd/ghrd
```

Or use make:

```sh
make build
make test
make build-linux
```

The binary has no dependency on gh, curl, or a GitHub-hosted runner.

## Configuration

The default path is ./ghrd.toml. Use -c or GHRD_CONFIG to select another file:

```sh
./ghrd -c /etc/ghrd.toml ps
```

Important settings:

| Key | Meaning | Default |
| --- | --- | --- |
| github.organization | Organization login | required |
| github.token | PAT with self-hosted runner access | required for GitHub commands |
| github.api_version | REST API version | 2026-03-10 |
| runner.version | Actions runner release | 2.338.2 |
| runner.install_dir | State, packages, and runner instances | /var/lib/ghrd for root |
| runner.extra_labels | Additional comma-free labels | empty |
| runner.download_url | Archive URL; {version} is replaced | Linux x64 release |
| runner.download_sha256 | Optional archive checksum | empty |
| gpu.enabled | Run nvidia-smi checks | true |
| gpu.require | Fail new runner creation without an NVIDIA GPU | false |
| gpu.add_labels | Publish detected GPU and CUDA labels | true |
| service.scope | auto, system, or user | auto |
| service.enable_on_start | Enable units when start creates them | false |
| network.timeout | GitHub API timeout | 60s |
| network.download_timeout | Runner archive timeout | 15m |

When install_dir is relative, it is resolved relative to the configuration
file. ~ and environment variables are expanded.

## Commands

### ps

```sh
./ghrd ps
```

Shows managed runners only, with GitHub online/offline state, busy state,
systemd active state, boot startup state, GPU presence, and remote runner ID.
The last line also shows the organization total.

### start

```sh
./ghrd start       # ensure one runner
./ghrd start 4     # ensure four managed runners
```

start N is an absolute target, not a delta. It repairs services that are
inactive, then creates new runners until N are managed. If more than N are
already managed, use stop first.

Every new runner is registered immediately and can accept matching jobs.
Runner labels include the GitHub default labels plus ghrd and, when detected,
gpu, nvidia, nvidia-<model>, vram-<size>gb, cuda12, and docker.

The docker label is added only when both the docker CLI and its daemon are
usable. The cuda12 label is added when nvidia-smi reports CUDA 12.0 or newer;
newer major versions are intentionally included because they remain compatible
with CUDA 12 workloads. All GPU-derived labels, including cuda12, are controlled
by gpu.enabled and gpu.add_labels. The docker label is independent of those
settings.

Labels are fixed when a runner registers. Existing runners do not receive new
capability labels automatically; use stop and start to recreate them.

### stop

```sh
./ghrd stop        # stop and remove all managed runners
./ghrd stop all    # same
./ghrd stop 2      # remove the two newest managed runners
```

Before changing anything, stop checks GitHub for busy runners and refuses to
continue if a target is running a job. It then deletes the GitHub runner
registration first, which revokes its credentials, and stops/removes the local
service and directory. If the delete is rejected because a job started in the
meantime, the service is left alone and the command can be retried later.

Stopping deletes the runner registration; it does not keep a dormant runner.
The shared package and download cache remain so the next start is fast.

### enable and disable

```sh
./ghrd enable          # enable boot startup for all managed runners
./ghrd enable --now    # enable and start them now
./ghrd disable         # disable boot startup, leave services running
./ghrd disable --now   # disable and stop services, keep registrations
```

disable --now does not unregister runners. They remain in GitHub and appear
offline until they are started again or removed with stop. This distinction
mirrors systemctl semantics. Like stop, disable --now checks for busy runners
first and refuses to interrupt jobs.

Running as root uses system units in /etc/systemd/system. A non-root user uses
systemctl --user units. User units need lingering to start at boot; enable
attempts loginctl enable-linger and prints a warning if it lacks permission.
For production pools, running ghrd as root with system scope is the simplest
fully tested setup.

Unit names are ghrd-runner-<runner-name>.service. The service runs the runner
as root only when you invoked ghrd as root.

### gpu

```sh
./ghrd gpu
```

Runs nvidia-smi and prints devices, driver version, CUDA version, and the GPU
labels ghrd would add. It does not require GitHub access, but it does load the
TOML configuration. It exits with status 1 if no NVIDIA GPU is available.

### check

```sh
./ghrd check
```

Checks the NVIDIA GPU, CUDA version, and Docker daemon, then prints the exact
labels a new runner would receive. It does not contact GitHub or require a
token, but it does load the TOML configuration. It exits with status 1 only when
gpu.require is true and no NVIDIA GPU is available.

## Runner identity and files

A default name is:

```
[ORG]-runner-[stable machine hash, 8 hex]-[random suffix, 4 hex]
```

Example: example-org-runner-0123abcd-ac1d.

On Linux the stable machine hash is derived from /etc/machine-id (or the DBus
machine-id fallback), then from the hostname if neither exists. The hash is not
random from run to run. The random suffix is generated with crypto/rand and
checked against local state and the organization's current runners.

Layout under install_dir:

```
state.json                 local inventory, mode 0600
cache/                     downloaded runner archives
packages/actions-runner-VERSION/
runners/NAME/              one instance per runner
```

Package files are copied into each instance with hard links. Files such as
bin/Runner.Listener and the bundled external tools share one inode, so the
disk and page cache are not duplicated per runner. Files created after
registration (.runner, .credentials, .path, _diag, _work, and similar) are
private to that instance.

The runner is configured with --disableupdate. This keeps the shared package
immutable. Upgrade the configured version and recreate runners instead of
updating files in place.

## GitHub API behavior

ghrd uses these endpoints, with X-GitHub-Api-Version from the config:

- POST /orgs/{org}/actions/runners/registration-token
- GET /orgs/{org}/actions/runners
- GET /orgs/{org}/actions/runners/{runner_id}
- DELETE /orgs/{org}/actions/runners/{runner_id}

Registration tokens are short-lived and are never written to disk or state.
The credential that persists on the machine is the runner credential created by
config.sh. Deleting the runner from the organization revokes it.

A registration token is obtained for each new runner. Batches are registered
one at a time so a partial failure has a precise cleanup path. If service
startup or state writing fails, ghrd attempts to stop the service, delete the
new remote runner, and remove the local directory.

The local state file is protected by an advisory lock so two start/stop
operations cannot modify the pool at the same time.

## Safety notes

- This first version stores the PAT in plaintext TOML by design. Restrict file
  permissions and do not commit it.
- Running the system service as root is allowed because the runner requires
  RUNNER_ALLOW_RUNASROOT=1. A dedicated user and system scope would be safer,
  but user-level units add lingering setup.
- The runner will accept matching jobs as soon as it is online. Use extra_labels
  and GitHub runner groups if your organization needs job isolation.
- Deleting a runner is blocked by GitHub while it has a running job. ghrd
  checks first and uses a delete-before-stop order to avoid killing jobs.
- There is no automatic cleanup of a remote runner if the machine itself is
  destroyed. Use ps from another machine and the GitHub organization settings,
  or remove the name from local state with stop where possible.

## Development

```sh
go test ./...
go vet ./...
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build ./cmd/ghrd
```

The Linux lifecycle has been exercised with systemd, including registration,
service startup, GPU label generation, hard-linked runner files, enable/disable
--now, and runner deletion. The target minimum is Ubuntu 24.04.
