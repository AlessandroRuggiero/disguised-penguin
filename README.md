# Disguised Penguin (dp)

[![CI](https://github.com/AlessandroRuggiero/disguised-penguin/actions/workflows/ci.yml/badge.svg)](https://github.com/AlessandroRuggiero/disguised-penguin/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/AlessandroRuggiero/disguised-penguin?style=flat&logo=github)](https://github.com/AlessandroRuggiero/disguised-penguin/releases/latest)
[![Go](https://img.shields.io/github/go-mod/go-version/AlessandroRuggiero/disguised-penguin?style=flat&logo=go)](go.mod)
[![License](https://img.shields.io/github/license/AlessandroRuggiero/disguised-penguin?style=flat&logo=opensourceinitiative&logoColor=white)](LICENSE)

Run CLI applications in secure, isolated containers (Docker or Podman) without cluttering your system. Disguised Penguin completely sandboxes your tools, preventing them from accessing sensitive files on your host machine, while keeping them as **seamless** to use as native applications.

### Examples:
- **AI CLI Agents (like `opencode`)**: Run AI assistants safely. They get full access to your current project workspace, but are physically blocked from reading your personal `~/.ssh` keys or browsing your private system files.
- **Node.js/NPM Packages (like `firebase`)**: Run tools like `firebase deploy` without polluting your host machine. Global npm packages and their sprawling dependency trees are frequently targets for supply chain attacks; running them through `dp` ensures any malicious scripts remain strictly isolated from your system.

To see practical usage examples, check out the [Usage Examples](#usage-examples) section below.

## Installation

Download the latest `dp` binary from the [GitHub Releases](https://github.com/AlessandroRuggiero/disguised-penguin/releases) page and place it in your PATH (e.g., `/usr/local/bin/dp` or `~/.local/bin/dp`).

```bash
# Linux (amd64)
mkdir -p ~/.local/bin
curl -L -o ~/.local/bin/dp https://github.com/AlessandroRuggiero/disguised-penguin/releases/latest/download/dp
chmod +x ~/.local/bin/dp
```

```bash
# macOS (Apple Silicon / Intel, auto-detected)
mkdir -p ~/.local/bin
arch=$([ "$(uname -m)" = "arm64" ] && echo arm64 || echo amd64)
curl -L -o ~/.local/bin/dp "https://github.com/AlessandroRuggiero/disguised-penguin/releases/latest/download/dp-darwin-$arch"
chmod +x ~/.local/bin/dp
```

```powershell
# Windows (PowerShell)
New-Item -ItemType Directory -Force -Path "$env:LOCALAPPDATA\dp" | Out-Null
Invoke-WebRequest -Uri "https://github.com/AlessandroRuggiero/disguised-penguin/releases/latest/download/dp-windows-amd64.exe" -OutFile "$env:LOCALAPPDATA\dp\dp.exe"
# Add $env:LOCALAPPDATA\dp to your PATH (e.g. via System Properties > Environment Variables)
```

Remember to install completions: [see below](#enabling-autocompletion).

### Updating `dp`

If you installed `dp` via the GitHub Releases binary, you can update it to the latest release with:

```bash
dp self-update
```

Note: this overwrites the currently running executable, so it may require write permissions to the install path (e.g. `/usr/local/bin`).

### Building from source

If you prefer to build it yourself:

```bash
git clone https://github.com/AlessandroRuggiero/disguised-penguin.git
cd disguised-penguin
make build
# Then manually move bin/dp to your PATH
# Or add an alias in your .bashrc
echo "alias dp='$(pwd)/bin/dp'" >> ~/.bashrc
source ~/.bashrc
```

### Enabling Autocompletion

To enable terminal autocompletion for `dp` commands and installed containerized CLI names, run:

```bash
dp install-completions
```

This will automatically add the completion script source command to your `~/.bashrc` or `~/.zshrc` (or, on Windows, your PowerShell profile). Restart your shell or open a new terminal for it to take effect.

## Usage

### Install a CLI from the remote repository

```bash
dp install <package-name>
```

This pulls the container image and registers the CLI locally.

If the package is a [graphical app](#graphical-apps) (with or without [audio](#audio)) or requests [extra run args](#extra-run-args), `dp` shows the access it needs and asks you to accept it before pulling anything. Use `--yes`/`-y` to skip the prompt.

### Container runtime (Docker/Podman)

By default, `dp` auto-detects a container runtime (prefers Docker if present, otherwise Podman).

- Use a flag: `dp --runtime=podman install <package-name>`
- Or use an env var: `DP_CONTAINER_RUNTIME=podman dp install <package-name>`

To run an installed CLI with Podman:

```bash
dp --runtime=podman <cli-name> [args...]
```

### Run a CLI in a container

```bash
dp <cli-name> [args...]
```

Your current working directory is mounted as `/workspace` inside the container.

### Run CLIs without the `dp` prefix

`dp` can define shell aliases so you can type `opencode` instead of `dp opencode`. Which CLIs get an alias is controlled by the `alias_mode` [setting](#settings):

| Value | Name   | Effect                                       |
|-------|--------|----------------------------------------------|
| `0`   | `none` | no aliases (default)                         |
| `1`   | `some` | only CLIs enabled with `dp alias add <cli>`  |
| `2`   | `all`  | every installed CLI                          |

```bash
# Alias every installed CLI
dp settings set alias_mode all

# Or pick individual CLIs
dp settings set alias_mode some
dp alias add opencode
dp alias remove opencode

# Show which CLIs are aliased right now
dp alias list
```

The aliases are printed together with the completion script, so they are loaded by the same line [`dp install-completions`](#enabling-autocompletion) adds to your shell profile. They are rebuilt every time a shell starts, so installs, removals and setting changes take effect in the next shell you open.

Aliases only exist in interactive shells (not in scripts or other programs), and they take precedence over a host command with the same name; `dp alias add` and `dp alias list` tell you when that happens. CLI names that aren't safe to use as a shell alias are skipped.

### Add a CLI manually

```bash
# This is not recommended for most users, use install instead to pull from a registry
dp add <name> <image>

# Mark it as a graphical app (see Graphical apps)
dp add --app <name> <image>
```

### Remove a CLI

```bash
dp remove <name>
```

### Update a CLI

```bash
dp update <name>
```
Updates the CLI package locally by pulling the latest mapped container image.

```bash
dp update
```
Updates every installed CLI. Failures for individual CLIs are reported but don't stop the rest from updating.

Add `--variants` to also rebuild the [project variants](#project-variants) of the CLIs that updated, in every project that has one.

If a package's [extra run args](#extra-run-args) changed since you accepted them, or it became a [graphical app](#graphical-apps) or started requesting [audio](#audio), `dp` shows what changed and asks again; declining leaves that CLI untouched. `--yes`/`-y` accepts the changes without prompting.

### Update `dp` itself

```bash
dp self-update
```
Downloads the latest `dp` binary from GitHub Releases and replaces the current executable. By default only stable releases are installed; to track pre-releases too, run `dp settings set update_channel prerelease`.

### List installed CLIs

```bash
dp list
```
Shows all local CLI configurations and mapped images.

### Manage Remote Registries

Add, list, or remove registries where `dp` searches for packages to install.

```bash
# Add a remote registry
dp registry add <uri> <type> [priority] [name]

# List remote registries
dp registry list

# Remove a remote registry
dp registry remove <uri>

# Display the CLIs in one or more registries matching a glob pattern
dp registry visit [glob]
```

### Manage Workspaces

Workspaces allow you to isolate the state and configurations of your CLIs by using separate persistent volume environments.

```bash
# Add a new workspace
dp workspace add <name>

# List workspaces
dp workspace list

# Remove a workspace
dp workspace remove <name>
```

### Run a CLI in a specific workspace

You can use the `-w` or `--workspace` flag *before* the CLI name to run a tool in a specific workspace environment (defaults to `default`).

```bash
dp -w <workspace-name> <cli-name> [args...]
# or
dp --workspace <workspace-name> <cli-name> [args...]
```
#### Example: Using Multiple Google Accounts with Gemini
If you have two Google accounts, you can create a separate workspace for the second one and run the CLI agent in the corresponding workspace to use that account's free Gemini tokens.

```bash
# start the CLI in the default workspace (google-account-1)
dp gemini

# create a new workspace for the second google account
dp workspace add google-account-2
# start the CLI in the second workspace (google-account-2)
dp -w google-account-2 gemini
```
### Protect Paths Within a Workspace

Your working directory is mounted read-write into the container by default. Mount protections let you lock down individual paths (relative to the workspace root) so a tool can't tamper with them. Each protection has a mode:

- `ro`: read-only (the tool can read the path but not modify it)
- `rw`: read-write (used to re-open a path that a broader protection covers)
- `h`: hidden (shadowed by an empty mount, so the tool sees nothing there)
- `wt`: write-trapped (the tool reads the real files and can write to them, but its writes are held back and only reach your files if you commit them after the run; see below)

Protections are stored per-workspace and applied automatically every time you run a CLI in that workspace.

```bash
# Protect a path in a workspace (PATH:MODE)
dp workspace protection add <workspace> <path>:<mode>

# List protections for a workspace
dp workspace protection list <workspace>

# Remove a protection
dp workspace protection remove <workspace> <path>
```

For example, to keep an AI agent out of your git history and secrets in the `default` workspace:

```bash
dp workspace protection add default .git:ro
dp workspace protection add default .env:h
```

To apply a protection for a single run instead of persisting it, use the `--mp` flag (repeatable) *before* the CLI name, just like `-w`:

```bash
dp --mp .git:ro --mp .env:h <cli-name> [args...]
```

#### Write-Trapped Paths (`wt`)

A `wt` directory behaves normally inside the container: the tool sees the real contents and its own writes, deletes included. Those writes are kept in an overlay layer outside your workspace, though, and when the CLI exits `dp` lists them and commits or discards them:

```
Write-trapped changes in vendor (3):
  A  lib/new.go
  M  lib/old.go
  D  lib/unused.go
Commit these changes to vendor? (y/N):
```

What happens is set by the `wt_commit` setting (`dp settings set wt_commit <value>`):

- `ask` (default): list the changes and ask, once per `wt` directory. With no terminal to ask on, they are discarded.
- `flag`: commit only when the run was started with `--commit`, otherwise discard.
- `discard`: always throw them away.

`--commit` goes before the CLI name, like `--mp`, and also skips the `ask` prompt:

```bash
dp --commit --mp vendor:wt <cli-name> [args...]
```

Things to know:

- `wt` needs **rootless podman on Linux**; with docker or as root, `dp` refuses to start. It works on directories only (not on single files, and not on the workspace root).
- Committing replays the tool's version over yours: if you edit a trapped file on the host during the run, the tool's copy wins. Podman also advises against changing an overlaid directory while it is mounted.
- A commit only writes inside the `wt` directory, never through a symlink out of it, and only creates directories, regular files and symlinks. Devices, FIFOs and sockets are skipped, and setuid/setgid bits are dropped.
- If `dp` is killed before it can settle a run, the layer is kept, and the next `dp` run offers it under the same `wt_commit` rules (honoring that run's `--commit`).
- Until a run is settled, its writes take space under `dp`'s data directory (`~/.local/share/disguised-penguin/overlays`).

### Show a CLI in the System Monitor

Use the `--monitor` flag *before* the CLI name to have the container show up as its own application in desktop system monitors (tested with KDE System Monitor), so you can follow its CPU and memory usage:

```bash
dp --monitor <cli-name> [args...]
```

The entry is named `dp.<cli-name>`. This only works with rootless Podman on Linux; with any other setup `dp` exits with an error. [Graphical apps](#graphical-apps) get it by default wherever it works, without the flag. It costs nothing: it only changes where the container's cgroup sits, and the kernel accounts CPU and memory for it either way.

### Project Variants

A variant is a project-local flavour of an installed CLI: an image built from the CLI's image plus whatever your project needs on top. It is declared in `.dp/variants.json`, and whenever you run that CLI from the project, `dp` uses the variant instead.

```bash
# Declare a variant and scaffold its build file (.dp/build/<cli>.Dockerfile)
dp local variant extend <cli>

# Build this project's variants (all of them, or one)
dp local variant build
dp local variant build <cli>

# Remove this project's variant images to get the space back (all of them, or one)
dp local variant destroy
dp local variant destroy <cli>
```

`destroy` removes the image and dp's record of it but leaves `.dp/variants.json` and the build files alone, so `dp local variant build` brings a variant back.

#### NVIDIA GPU and CUDA

No CLI gets the NVIDIA GPU by default, graphical apps included. A project that needs CUDA turns it on for the variant of the CLI it runs, with `"cuda": true` in `.dp/variants.json`:

```json
{
  "variants": {
    "code": { "build_file": ".dp/build/code.Dockerfile", "cuda": true }
  }
}
```

That CLI, app or headless, then gets every NVIDIA GPU with its matching driver libraries through the [NVIDIA Container Toolkit](https://docs.nvidia.com/datacenter/cloud-native/container-toolkit/): `--device nvidia.com/gpu=all` (CDI) on podman, `--gpus all` on docker. A headless CLI also gets `--shm-size=1g`, which CUDA data loaders need. The image must not ship its own NVIDIA driver libraries (CUDA runtimes such as PyTorch's are fine): the toolkit mounts the host's, which must match the kernel module. If there is no NVIDIA driver or no toolkit (on podman: no CDI spec; generate one with `sudo nvidia-ctk cdi generate --output=/etc/cdi/nvidia.yaml`, unless the toolkit's `nvidia-cdi-refresh` service already writes `/var/run/cdi/nvidia.yaml`), `dp` warns and runs it without CUDA.

Opt-in keeps the NVIDIA kernel driver out of reach of CLIs that don't use it, and on a hybrid laptop it stops an app from waking the dGPU, and draining the battery, just by opening it. Since `.dp/` is read-only or write-trapped inside the container, a CLI can't turn this on for itself.

`dp` keeps a record of every variant it builds or runs, across all your projects, so you can manage them from anywhere:

```bash
# Every tracked variant, with its project, when it was built and last used
dp variants list

# Update CLIs and rebuild their variants in every project
dp update --variants
dp update <cli> --variants

# Remove variants not run in 30 days, plus those whose project folder is gone
dp variants prune --older-than 30d
```

`--older-than` takes days (`30d`), weeks (`2w`) or any Go duration (`36h`). A variant that was never run counts from when it was built, and rebuilding doesn't count as using it. Prune lists what it will remove and asks first (`--yes` skips the question). It removes the image and the record but leaves `.dp/variants.json` alone, so `dp local variant build` brings a variant back.

Variants built before this tracking existed show up in `dp variants list` after they're next built or run.

### Project Mounts With `.dp/mounts.json`

A project can overlay its workspace for every CLI run from that directory by listing entries in `.dp/mounts.json`. `mounts` is a list of objects, each with a `path` (relative to the workspace root) and a `mode`:

- `ro` / `rw`: mount something at `path` read-only or read-write.
- `h`: hide `path` (shadow it with an empty mount).
- `wt`: write-trap `path` (see [Write-Trapped Paths](#write-trapped-paths-wt)); with a `source`, commits land in that `.dp/` folder.

An optional `source` names a folder under `.dp/` to expose at `path`. When set, that folder is mounted at `path` and **hidden at its original `.dp/` location**, so the tool only sees it where you put it. `source` works with `ro`, `rw` and `wt`, not with `h`.

```json
{
  "mounts": [
    { "source": "secrets", "path": "config/secrets", "mode": "ro" },
    { "source": "scratch", "path": "scratch", "mode": "rw" },
    { "path": "node_modules", "mode": "h" }
  ]
}
```

With the file above, `.dp/secrets` appears at `/workspace/config/secrets` read-only (and is no longer visible at `/workspace/.dp/secrets`), `.dp/scratch` is mounted read-write at `/workspace/scratch`, and `/workspace/node_modules` is hidden.

When the same destination is targeted from more than one place, the effective priority is **workspace-level protections → `.dp/mounts.json` → `--mp` args**, so a per-run `--mp` always wins.

The `.dp/` directory itself is dp's control plane (build files, `variants.json`, `mounts.json`, and a `README.md` guide that `dp local variant extend` writes once) and is consumed on the host, so a sandboxed tool must not tamper with the recipes that govern future runs. With rootless podman on Linux it is **write-trapped** by default (see [Write-Trapped Paths](#write-trapped-paths-wt)): a tool can propose changes to it, and you review them before they land. With any other runtime, where `wt` doesn't work, it is mounted **read-only**. This is the lowest-priority overlay, so a `.dp/mounts.json` entry or a `--mp .dp/...:rw` can still re-open a subpath if you really need it writable.

### Settings

Global settings are stored in the database. Each setting takes one of a fixed set of values, which you can pass by name or by number.

```bash
# List every setting with its current and allowed values
dp settings list

# Read or change a setting
dp settings get alias_mode
dp settings set alias_mode all   # same as: dp settings set alias_mode 2
```

| Setting      | Values                                   | Default |
|--------------|------------------------------------------|---------|
| `alias_mode` | `none` (0), `some` (1), `all` (2): see [Run CLIs without the `dp` prefix](#run-clis-without-the-dp-prefix) | `none` |
| `wt_commit` | `discard` (0), `ask` (1), `flag` (2): see [Write-Trapped Paths](#write-trapped-paths-wt) | `ask` |
| `update_channel` | `stable` (0), `prerelease` (1): which releases `dp self-update` installs | `stable` |

### Database Management

```bash
# Danger: Erases the entire CLI database
dp internal erase-db
```

## Usage Examples

```bash
# Install the 'opencode' AI CLI agent from the default registry
dp install opencode
# Run the 'opencode' CLI in a container
dp opencode
# Install the 'firebase' CLI tool
dp install firebase
# Run 'firebase deploy' in a container, with your current directory mounted as /workspace
dp firebase deploy

# Add a github registry and install a package from it
dp registry add https://raw.githubusercontent.com/YourUsername/YourRepo/main github
# Then you can install packages from that registry
dp install your-package-from-github
# List all registries and their packages
dp registry list
# Visit the newly added registry and see its packages
dp registry visit new-registry-name
```

## How It Works

Disguised Penguin maintains a local SQLite database (`~/.local/share/disguised-penguin/data.db` on Linux/macOS, `%LOCALAPPDATA%\disguised-penguin\data.db` on Windows) storing CLI configurations, registries, and workspaces. On startup, `dp` automatically applies embedded database migrations (and will create/seed the DB on first run, including a `default` registry and a `default` workspace).

Workspace state is stored alongside the database under a `workspaces/<workspace>/` directory (with per-CLI persistent volumes under `.../volumes/<cli>/`).

When you run a CLI, it spawns a container with:

- Your current directory mounted to `/workspace`
- Config volumes mounted at their configured paths
- Port mappings exposed as specified

A package's `configmounts` maps a volume name to a container path. A value can be a plain string (a **directory**, the default) or an object to mount a single **file**:

```json
"configmounts": {
  "config": "/penguin/.config/tool",
  "netrc":  { "path": "/penguin/.netrc", "type": "file" }
}
```

Each is a persistent host path under `.../volumes/<cli>/<volume>` and is created automatically (an empty directory, or an empty file for `type: file`).

### Extra run args

Some CLIs need runtime options that `dp` does not model. A package can request them with `extra_run_args`, and every entry **must** explain itself:

```json
"extra_run_args": [
  {
    "args": ["--cap-add", "SYS_PTRACE"],
    "description": "Lets the debugger attach to processes inside the container"
  },
  {
    "args": ["--network=host"],
    "description": "Needed to reach services running on your machine"
  }
]
```

The tokens are handed straight to `docker run` / `podman run`, immediately before the image name. Because they can weaken the container's isolation from your machine, `dp install` prints the whole list with its descriptions and asks you to accept it **before** pulling the image:

```
Warning: 'debugger' requests extra options for 'docker run':

  --cap-add SYS_PTRACE
      Lets the debugger attach to processes inside the container

These are passed to docker every time you run 'debugger' and may weaken
the container's isolation from your machine.

Continue with install? (y/N):
```

`dp update` re-asks only when the list has changed since you accepted it. Pass `--yes`/`-y` to accept without prompting; in a script or CI, where nothing answers the prompt, `dp` refuses and tells you to use that flag rather than accepting silently.

The name is a warning in itself: prefer `configmounts` and `portmappings`, and reach for `extra_run_args` only when nothing else expresses what the CLI needs. Each entry must start with a flag, so a manifest cannot smuggle in an image name or a command.

### Graphical apps

A package that opens windows (an editor, a desktop app) sets `"app": true` instead of listing the display and GPU plumbing itself:

```json
"code": {
  "container": "ghcr.io/example/code:main",
  "app": true
}
```

On every run, `dp` reads your session and adds:

- **Display**: your Wayland socket (from `WAYLAND_DISPLAY`/`XDG_RUNTIME_DIR`), bound into a private tmpfs `XDG_RUNTIME_DIR` inside the container (on Docker owned by your UID/GID with mode `0700`; podman rejects the `uid=`/`gid=` options, so there it is mode `1777`). Only the compositor socket is shared, not the rest of `/run/user`. `XDG_SESSION_TYPE=wayland` tells GTK, Qt and Electron to use it.
- **GPU**: `/dev/dri` when it exists, for Mesa (Intel, AMD, nouveau) rendering. The NVIDIA GPU and CUDA are opt-in per project, see [NVIDIA GPU and CUDA](#nvidia-gpu-and-cuda).
- **Time zone**: `TZ` set to your zone (your own `TZ`, else the zone `/etc/localtime` links to, else `/etc/timezone`), so the app doesn't show UTC times. Skipped if it can't be found.
- **Shared memory**: `--shm-size=1g`, which Chromium/Electron and CUDA data loaders need.
- **SELinux**: on SELinux hosts, `--security-opt label=disable`, because a confined container can't connect to the Wayland socket.

Since an app can see your display, `dp` also locks it down:

- **Capabilities**: `--cap-drop=ALL`, keeping only `CHOWN`, `DAC_OVERRIDE`, `SETUID` and `SETGID`, which the entrypoint needs to remap `penguin` to your UID/GID and drop to it.
- **No privilege escalation**: `--security-opt no-new-privileges`, so a setuid binary (`su`, `sudo`, a buggy `pkexec`) can't take the app back to root.
- **Process limit**: `--pids-limit=16384` (it counts threads), room for parallel builds on many-core machines, but a fork bomb still can't exhaust the host.
- **Memory limit**: `--memory` set to 75% of your RAM, sized to the machine rather than the app. A leak gets OOM-killed inside the container while your compositor and other apps keep the rest.

The image's entrypoint must run the app as `PUID` (as dp images do), since the runtime dir is `/run/user/<your UID>`. Apps need Linux and a Wayland session: anywhere else, `dp` refuses to start them. These flags go before the package's `extra_run_args`, so a package can override any of them: a larger `--shm-size`, `--pids-limit` or `--memory`, a `--cap-add` for a capability it needs, or `--security-opt no-new-privileges=false` if it really must escalate.

With rootless Podman, apps also show up in your system monitor as `dp.<cli-name>`, as if run with [`--monitor`](#show-a-cli-in-the-system-monitor). With Docker, rootful Podman, or a host without systemd on cgroup v2, that is skipped quietly.

#### Audio

An app that plays or records sound (a media player, a video call, voice input) also sets `"audio": true`:

```json
"player": {
  "container": "ghcr.io/example/player:main",
  "app": true,
  "audio": true
}
```

To give an app audio only where you need it, leave the package alone and use either of these:

- **One run**: `dp --audio <cli-name> [args...]`, with the flag *before* the CLI name.
- **One project**: `"audio": true` on the app's [variant](#project-variants) in `.dp/variants.json`, next to `build_file`. That file comes with the repo, so it can't grant the microphone by itself: `dp local variant build` asks you first (`--yes` skips the question) and `dp` remembers the answer for that project, outside the repo. Until you accept, the app runs without audio and `dp` says so.

`dp` then binds your PulseAudio socket (`$XDG_RUNTIME_DIR/pulse/native`, which `pipewire-pulse` provides on PipeWire desktops) into the app's runtime dir and sets `PULSE_SERVER`. The image needs the PulseAudio client library (`libpulse0` on Debian, `pulseaudio-libs` on Fedora). If the socket is missing, `dp` warns and starts the app without sound.

The protocol has no per-app permissions, so audio means **speakers and microphone**: the app can record without any further prompt, and can hear and change other apps' streams. That is why it is opt-in rather than part of every app. It only applies to graphical apps (`dp --audio` refuses any other CLI); `dp add --app --audio` marks a manually added one.

`dp list` marks graphical apps (and those with audio), and `dp install`/`dp update` ask you to accept the access first, like extra run args. An update that adds audio asks again.

## Requirements
- Platforms: Linux (amd64), macOS (amd64/arm64), and Windows (amd64)
- To run `dp` (release binary): Docker or Podman (available in `PATH`), on macOS/Windows, Docker Desktop or Podman Desktop/`podman machine`
- To build from source: Go 1.26+

## License

This project is licensed under the GNU General Public License v3.0 - see the [LICENSE](LICENSE) file for details.
