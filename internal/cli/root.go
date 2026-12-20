package cli

import (
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"syscall"
	"time"

	"disguised-penguin/internal/container"
	"disguised-penguin/internal/db"
	"disguised-penguin/internal/models"
	"disguised-penguin/internal/remote"
	"disguised-penguin/internal/trap"
	"disguised-penguin/internal/workspace"

	"github.com/spf13/cobra"
)

var store *db.Store

var Version = "dev"

var containerRuntimeFlag string

// --yes on install/update: accept a package's extra run args unprompted.
var (
	installYesFlag bool
	updateYesFlag  bool
)

// --app/--audio on add: mark a manually added CLI as a graphical app, with audio.
var addAppFlag, addAudioFlag bool

// --yes on local variant build: accept the audio a project requests.
var variantBuildYesFlag bool

// --variants on update: also rebuild the tracked variants of updated CLIs.
var updateVariantsFlag bool

func SetupBindings(dbStore *db.Store) {
	store = dbStore
}

func getInstallSuggestions(cliName string) ([]string, error) {
	availableRemotes, err := store.ListRegistries()
	if err != nil {
		return nil, fmt.Errorf("failed to list registries: %w", err)
	}
	results, err := remote.FuzzySearchRemotePackages(availableRemotes, cliName)
	if err != nil {
		return nil, fmt.Errorf("failed to search remote packages: %w", err)
	}
	if len(results) == 0 {
		return nil, fmt.Errorf("no matching CLI found")
	}
	var names []string
	for name, _ := range results {
		names = append(names, name)
	}
	return names, nil
}

var rootCmd = &cobra.Command{
	Use:                "dp  [cli_name] [args...]",
	Short:              "Run CLI applications in a containerized environment",
	Long:               ``,
	Version:            Version,
	Args:               cobra.MinimumNArgs(1),
	DisableFlagParsing: true,
	ValidArgsFunction: func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) != 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}

		clis, err := store.ListCLIs()
		if err != nil {
			return nil, cobra.ShellCompDirectiveError
		}

		var names []string
		for _, cli := range clis {
			names = append(names, cli.Name)
		}
		return names, cobra.ShellCompDirectiveNoFileComp
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		var cliArgs []string = args
		workspaceName := "default"
		runtimeRequested := containerRuntimeFlag
		var mpSpecs []string
		monitor := false
		audioFlag := false
		commitFlag := false

		for len(cliArgs) > 0 {
			if cliArgs[0] == "-w" || cliArgs[0] == "--workspace" {
				if len(cliArgs) > 1 {
					workspaceName = cliArgs[1]
					cliArgs = cliArgs[2:]
				} else {
					return fmt.Errorf("flag needs an argument: '%s'", cliArgs[0])
				}
			} else if cliArgs[0] == "--mp" {
				if len(cliArgs) > 1 {
					mpSpecs = append(mpSpecs, cliArgs[1])
					cliArgs = cliArgs[2:]
				} else {
					return fmt.Errorf("flag needs an argument: '%s'", cliArgs[0])
				}
			} else if strings.HasPrefix(cliArgs[0], "--mp=") {
				mpSpecs = append(mpSpecs, strings.TrimPrefix(cliArgs[0], "--mp="))
				cliArgs = cliArgs[1:]
			} else if cliArgs[0] == "--runtime" {
				if len(cliArgs) > 1 {
					runtimeRequested = cliArgs[1]
					cliArgs = cliArgs[2:]
				} else {
					return fmt.Errorf("flag needs an argument: '%s'", cliArgs[0])
				}
			} else if strings.HasPrefix(cliArgs[0], "--runtime=") {
				runtimeRequested = strings.TrimPrefix(cliArgs[0], "--runtime=")
				cliArgs = cliArgs[1:]
			} else if cliArgs[0] == "--monitor" {
				monitor = true
				cliArgs = cliArgs[1:]
			} else if cliArgs[0] == "--audio" {
				audioFlag = true
				cliArgs = cliArgs[1:]
			} else if cliArgs[0] == "--commit" {
				commitFlag = true
				cliArgs = cliArgs[1:]
			} else if cliArgs[0] == "-v" || cliArgs[0] == "--version" {
				// DisableFlagParsing means cobra won't handle these itself; do it
				// here while we're still in the command position (before a cli name
				// is resolved), so "dp <tool> --version" still passes through to the tool.
				fmt.Printf("dp version %s\n", Version)
				return nil
			} else if cliArgs[0] == "-h" || cliArgs[0] == "--help" {
				return cmd.Help()
			} else {
				break
			}
		}

		if len(cliArgs) == 0 {
			return fmt.Errorf("requires at least 1 arg, only received 0")
		}

		cwd, err := os.Getwd()
		if err != nil {
			return fmt.Errorf("failed to get current directory: %w", err)
		}

		// Variants and local mounts come from the directory dp runs in.
		variants, err := loadVariants(cwd)
		if err != nil {
			return err
		}
		localMounts, err := loadLocalMounts(cwd)
		if err != nil {
			return err
		}

		cliName := cliArgs[0]
		cli, err := store.GetCliByName(cliName)
		if err != nil {
			suggestions, err := getInstallSuggestions(cliName)
			if err != nil {
				log.Printf("failed to get install suggestions: %v", err) // NEVER RETURN AN ERROR THAT IS NOT THE ORIGINAL
				suggestions = []string{}
			}
			suggestion_text := ""
			if len(suggestions) > 0 {
				suggestion_text = fmt.Sprintf("\nDid you mean one of these?\n  %s", strings.Join(suggestions, "\n  "))
			}
			return fmt.Errorf("CLI %s is not installed%s\n", cliName, suggestion_text)
		}

		if audioFlag && !cli.App {
			return fmt.Errorf("--audio only applies to graphical apps, and '%s' is not one", cliName)
		}

		// Check whether there is a local variant
		variant, isVariant := variants[cliName]

		dbWorkspace, exists, err := store.GetWorkspaceByName(workspaceName)

		if err != nil {
			return fmt.Errorf("failed to look up workspace '%s': %w", workspaceName, err)
		} else if !exists {
			return fmt.Errorf("workspace '%s' not found (create it with 'dp workspace add %s')", workspaceName, workspaceName)
		}

		runtime, err := container.ResolveRuntime(runtimeRequested)
		if err != nil {
			return err
		}

		// On SELinux-enforcing hosts (Fedora/RHEL and family, the common podman
		// platforms) the container's confined type cannot access host files that
		// carry their original labels, so bind mounts get "Permission denied" even
		// when the UID/GID is correct. The ":z" suffix asks the runtime to relabel
		// the mounted path to a shared container-accessible type. We use ":z"
		// (shared), not ":Z" (private/exclusive), because the workspace is the
		// user's cwd and a private relabel could break other tools' access to it.
		// The suffix is only added when SELinux is actually active, so non-SELinux
		// hosts (Ubuntu/Debian, macOS, Windows) are left untouched.
		selinux := container.SELinuxEnabled()
		mountSuffix := container.MountOpts("", selinux)

		runtimeArgs := []string{"run", "--rm"}
		runtimeArgs = append(runtimeArgs, container.InteractiveFlags(container.StdioIsTerminal())...)
		runtimeArgs = append(runtimeArgs, "-v", fmt.Sprintf("%s:/workspace%s", cwd, mountSuffix), "-w", "/workspace")

		// On Windows, os/user returns SID strings (not numeric IDs), and bind
		// mounts of Windows paths have no real POSIX ownership to match anyway,
		// so PUID/PGID would be meaningless (or break entrypoints expecting a number).
		if goruntime.GOOS != "windows" {
			if currentUser, err := user.Current(); err == nil {
				runtimeArgs = append(runtimeArgs, "-e", fmt.Sprintf("PUID=%s", currentUser.Uid))
				runtimeArgs = append(runtimeArgs, "-e", fmt.Sprintf("PGID=%s", currentUser.Gid))
			} else {
				fmt.Printf("Warning: Could not get current user info: %v. Container may run as root.\n", err)
			}

			// Rootless podman remaps container UIDs through /etc/subuid, so the
			// PUID/PGID dance above would drop privileges onto a subordinate UID
			// that doesn't own the bind-mounted host files. --userns=keep-id maps
			// the invoking user 1:1 into the container so the dropped-to user lines
			// up with the host owner, and --user=0 keeps the entrypoint starting as
			// root so it can still run usermod/chown before dropping privileges.
			// Docker doesn't understand keep-id, and rootful podman rejects it, so
			// this is gated to rootless podman only.
			if runtime == container.RuntimePodman && os.Geteuid() != 0 {
				runtimeArgs = append(runtimeArgs, "--userns=keep-id", "--user=0")
			}
		}

		// --monitor groups the container as an app for desktop system monitors.
		// That relies on the user's systemd session, so rootless podman on Linux only.
		// Graphical apps get it by default wherever it works, and skip it quietly
		// elsewhere; only an explicit --monitor errors.
		monitorSupported := goruntime.GOOS == "linux" && runtime == container.RuntimePodman && os.Geteuid() != 0
		if monitor && !monitorSupported {
			return fmt.Errorf("--monitor is only supported with rootless podman on Linux")
		}
		// The default also checks for systemd on cgroup v2, so a cosmetic
		// feature can never stop an app from starting.
		if monitor || (cli.App && monitorSupported && container.SystemdCgroups()) {
			runtimeArgs = append(runtimeArgs, container.AppCgroupFlags(cli.Name)...)
		}

		ws, err := workspace.Get(workspaceName)
		if err != nil {
			return fmt.Errorf("failed to resolve workspace '%s': %w", workspaceName, err)
		}

		for volumeName, mount := range cli.ConfigMounts {
			hostVolumePath := ws.VolumeDir(cli.Name, volumeName)
			if mount.IsFile() {
				// Bind a file: ensure the parent dir and an empty file exist, so
				// the runtime binds a file rather than auto-creating a directory.
				if err := os.MkdirAll(filepath.Dir(hostVolumePath), 0755); err != nil {
					return fmt.Errorf("failed to create host volume directory: %w", err)
				}
				if _, err := os.Stat(hostVolumePath); os.IsNotExist(err) {
					f, err := os.OpenFile(hostVolumePath, os.O_CREATE, 0644)
					if err != nil {
						return fmt.Errorf("failed to create host volume file: %w", err)
					}
					f.Close()
				}
			} else if err := os.MkdirAll(hostVolumePath, 0755); err != nil {
				return fmt.Errorf("failed to create host volume directory: %w", err)
			}
			runtimeArgs = append(runtimeArgs, "-v", fmt.Sprintf("%s:%s%s", hostVolumePath, mount.Path, mountSuffix))
		}

		// Mount protections (--mp PATH:MODE) and .dp/mounts.json overlay nested
		// mounts on top of the /workspace bind so a subpath can be made read-only,
		// writable, hidden, or write-trapped, or a folder under .dp/ can be exposed elsewhere. The
		// runtime mounts by destination depth, so these always shadow the broader
		// /workspace mount regardless of arg order.
		dbPath, err := db.GetDBPath()
		if err != nil {
			return fmt.Errorf("failed to resolve data directory: %w", err)
		}
		hides := container.NewHidePlaceholders(filepath.Join(filepath.Dir(dbPath), "placeholders"))

		// Workspace-level protections from the database apply to all CLIs in the
		// workspace.
		workspaceProtections, err := store.GetMountProtections(dbWorkspace.ID)
		if err != nil {
			return fmt.Errorf("failed to get mount protections: %w", err)
		}
		workspaceProtSpecs := make([]string, len(workspaceProtections))
		for i, prot := range workspaceProtections {
			workspaceProtSpecs[i] = prot.String()
		}

		// Priority on a shared destination is workspace-level < .dp-level < args-level.
		canTrap := goruntime.GOOS == "linux" && runtime == container.RuntimePodman && os.Geteuid() != 0
		overlays, trapMounts, err := buildWorkspaceOverlays(cwd, selinux, canTrap, hides, workspaceProtSpecs, localMounts, mpSpecs)
		if err != nil {
			return err
		}
		for _, overlay := range overlays {
			runtimeArgs = append(runtimeArgs, "-v", overlay)
		}

		wtValue, err := store.GetSetting(models.SettingWtCommit)
		if err != nil {
			return err
		}
		wtPolicy := models.WtCommit(wtValue)
		tty := container.StdioIsTerminal()

		// Offer what earlier runs left behind before this one starts, whether or
		// not it traps anything itself.
		if goruntime.GOOS == "linux" {
			if err := settleOrphans(wtPolicy, tty); err != nil {
				return err
			}
		}

		// wt mounts trap the tool's writes in an overlay layer dp owns, settled
		// after the run. They rely on podman's overlay volumes, and only rootless:
		// committing as root would mean a root process writing files a container
		// chose onto the host.
		var traps *trap.Session
		if len(trapMounts) > 0 {
			if !canTrap {
				return fmt.Errorf("wt mounts need rootless podman on Linux (requested for %s)", trapMounts[0].Rel)
			}
			if wtPolicy == models.WtDiscard && commitFlag {
				return fmt.Errorf("--commit has no effect while wt_commit is 'discard' (see 'dp settings set wt_commit')")
			}

			base, err := overlaysDir()
			if err != nil {
				return err
			}
			if traps, err = trap.NewSession(base, commitFlag); err != nil {
				return err
			}
			// Cleared once the run is settled; until then any return discards it.
			defer func() {
				if traps != nil {
					traps.Remove(removeTree)
				}
			}()
			for _, m := range trapMounts {
				layer, err := traps.Add(m.Host, m.Rel)
				if err != nil {
					return fmt.Errorf("failed to trap writes to %s: %w", m.Rel, err)
				}
				runtimeArgs = append(runtimeArgs, "-v", container.TrapMountArg(m.Host, m.Dest, layer.Upper(), layer.Work()))
			}
		} else if commitFlag {
			return fmt.Errorf("--commit only applies to wt mounts, and this run has none")
		}

		for hostPort, containerPort := range cli.PortMappings {
			runtimeArgs = append(runtimeArgs, "-p", fmt.Sprintf("%s:%s", hostPort, containerPort))
		}

		// Graphical apps get the display and GPU, worked out from the host on
		// every run, plus default hardening. Before the extra run args, so a
		// package can still override these (e.g. a bigger --shm-size, a
		// --cap-add, no-new-privileges=false).
		cuda := isVariant && variant.CUDA
		var host container.AppHost
		if cli.App || cuda {
			host = container.DetectAppHost(selinux)
		}
		if cli.App {
			appArgs, warnings, err := container.AppRunArgs(runtime, host)
			if err != nil {
				return fmt.Errorf("'%s' is a graphical app: %w", cli.Name, err)
			}
			for _, w := range warnings {
				fmt.Fprintf(os.Stderr, "Warning: %s\n", w)
			}
			runtimeArgs = append(runtimeArgs, appArgs...)

			// From the package, this run's --audio, or the project's variant, if
			// the user accepted that one when building it.
			audio := cli.Audio || audioFlag
			if !audio && isVariant && variant.Audio {
				audio, err = store.VariantAudioAccepted(cliName, projectKey(cwd))
				if err != nil {
					return fmt.Errorf("failed to look up audio consent: %w", err)
				}
				if !audio {
					fmt.Fprintf(os.Stderr, "Warning: this project requests audio for '%s' but you haven't accepted it, so it runs without. Accept it with 'dp local variant build %s'\n", cliName, cliName)
				}
			}
			if audio {
				audioArgs, warnings := container.AudioRunArgs(host)
				for _, w := range warnings {
					fmt.Fprintf(os.Stderr, "Warning: %s\n", w)
				}
				runtimeArgs = append(runtimeArgs, audioArgs...)
			}
		}

		// The NVIDIA GPU is opt-in per project, through the variant's "cuda",
		// for apps and headless CLIs alike.
		if cuda {
			cudaArgs, warnings := container.CUDARunArgs(runtime, host)
			for _, w := range warnings {
				fmt.Fprintf(os.Stderr, "Warning: %s\n", w)
			}
			runtimeArgs = append(runtimeArgs, cudaArgs...)
			// CUDA data loaders exhaust the 64MB default; apps already get 1g.
			if len(cudaArgs) > 0 && !cli.App {
				runtimeArgs = append(runtimeArgs, "--shm-size=1g")
			}
		}

		// The package's own runtime options, accepted by the user at install
		// time. They go after everything dp generates, so a package can
		// override a flag we set (e.g. --network), and before the image, so no
		// token can be mistaken for the image name or the in-container
		// command. models.ExtraRunArg rejects non-flag leading tokens on
		// decode, which is what makes that second guarantee hold.
		runtimeArgs = append(runtimeArgs, models.ExtraRunArgsFlat(cli.ExtraRunArgs)...)

		if isVariant {
			// If the CLI is a variant, check if it has already been built
			built, err := isVariantBuilt(runtime, cli.Image, cwd)
			if err != nil {
				return fmt.Errorf("failed to check if variant is built: %w", err)
			}
			if !built {
				return fmt.Errorf("variant of '%s' has not been built yet. Please run 'dp local variant build %s' first", cliName, cliName)
			}

			// If the CLI is a variant, use its variant image.
			variantImageRef := variantImage(cli.Image, cwd)
			runtimeArgs = append(runtimeArgs, variantImageRef)

			// Docker/Podman don't track last use, so dp does (for prune).
			if err := store.TouchVariant(cliName, projectKey(cwd), variantImageRef, time.Now()); err != nil {
				fmt.Fprintf(os.Stderr, "Warning: failed to record variant usage: %v\n", err)
			}
		} else {
			// If the CLI is not a variant, use its image directly.
			runtimeArgs = append(runtimeArgs, cli.Image)
		}

		runtimeArgs = append(runtimeArgs, cliArgs[1:]...)
		runtimeCmd := exec.Command(string(runtime), runtimeArgs...)
		runtimeCmd.Stdin = os.Stdin
		runtimeCmd.Stdout = os.Stdout
		runtimeCmd.Stderr = os.Stderr

		if traps == nil {
			return toolError(cmd, runtime, runtimeCmd.Run())
		}

		// dp has to outlive the container to settle the layers. A terminal's
		// Ctrl-C already reaches podman through the process group, so dp only
		// swallows its own copy; a SIGTERM or SIGHUP aimed at dp alone is passed
		// on so the container stops and the settle step still runs.
		sigs := make(chan os.Signal, 1)
		signal.Notify(sigs, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
		defer signal.Stop(sigs)
		runErr := runtimeCmd.Start()
		if runErr == nil {
			go func() {
				for sig := range sigs {
					if sig != os.Interrupt {
						runtimeCmd.Process.Signal(sig)
					}
				}
			}()
			runErr = runtimeCmd.Wait()
		}

		// Settled even when the tool failed: what it wrote may still be wanted.
		settleSession(traps, wtPolicy, tty)
		traps = nil
		return toolError(cmd, runtime, runErr)
	},
}

// ToolExitError means the tool ran and exited non-zero. It has already reported
// its own failure, so dp only passes the code on.
type ToolExitError struct{ Code int }

func (e *ToolExitError) Error() string { return fmt.Sprintf("exit status %d", e.Code) }

// toolError turns the result of running a container into dp's own error.
func toolError(cmd *cobra.Command, runtime container.Runtime, err error) error {
	if err == nil {
		return nil
	}
	var exitErr *exec.ExitError
	// ExitCode is -1 when a signal killed the runtime itself: that one is reported.
	if errors.As(err, &exitErr) && exitErr.ExitCode() > 0 {
		cmd.SilenceErrors, cmd.SilenceUsage = true, true
		return &ToolExitError{Code: exitErr.ExitCode()}
	}
	return fmt.Errorf("failed to run container with %s: %w", runtime, err)
}

func Execute() error {
	hookCompletionCmd(os.Args[1:])
	return rootCmd.Execute()
}

func init() {
	rootCmd.PersistentFlags().StringVar(&containerRuntimeFlag, "runtime", string(container.RuntimeAuto), "Container runtime to use: auto, docker, podman (also supports env DP_CONTAINER_RUNTIME)")

	installCmd.Flags().BoolVarP(&installYesFlag, "yes", "y", false, "Accept the package's extra run args without prompting")
	addCmd.Flags().BoolVar(&addAppFlag, "app", false, "Mark it as a graphical app: dp passes it your Wayland display and GPU")
	addCmd.Flags().BoolVar(&addAudioFlag, "audio", false, "With --app: also pass it your sound server (speakers and microphone)")
	updateCmd.Flags().BoolVarP(&updateYesFlag, "yes", "y", false, "Accept changes to the package's extra run args without prompting")
	updateCmd.Flags().BoolVar(&updateVariantsFlag, "variants", false, "Also rebuild the variants of the updated CLIs, in every project")

	rootCmd.AddCommand(installCompletionsCmd)
	rootCmd.AddCommand(addCmd)
	rootCmd.AddCommand(rmCmd)
	rootCmd.AddCommand(installCmd)
	rootCmd.AddCommand(listCmd)
	rootCmd.AddCommand(updateCmd)
	rootCmd.AddCommand(selfUpdateCmd)

	rootCmd.AddCommand(internalCmd)
	internalCmd.AddCommand(eraseDBCmd)

	rootCmd.AddCommand(registryCmd)
	registryCmd.AddCommand(registryAddCmd)
	registryCmd.AddCommand(registryListCmd)
	registryCmd.AddCommand(registryRemoveCmd)
	registryCmd.AddCommand(registryVisitCmd)

	rootCmd.AddCommand(localCmd)
	localCmd.AddCommand(localVariantCmd)
	localVariantCmd.AddCommand(localVariantBuildCmd)
	localVariantBuildCmd.Flags().BoolVarP(&variantBuildYesFlag, "yes", "y", false, "Accept the audio access a variant requests without prompting")
	localVariantCmd.AddCommand(localVariantExtendCmd)
	localVariantCmd.AddCommand(localVariantDestroyCmd)

	rootCmd.AddCommand(variantsCmd)
	variantsCmd.AddCommand(variantsListCmd)
	variantsCmd.AddCommand(variantsPruneCmd)
	variantsPruneCmd.Flags().StringVar(&pruneOlderThanFlag, "older-than", "", "Remove variants not run within this age, e.g. 30d, 2w or 36h (required)")
	variantsPruneCmd.Flags().BoolVarP(&pruneYesFlag, "yes", "y", false, "Remove without asking")
	variantsPruneCmd.MarkFlagRequired("older-than")

	rootCmd.AddCommand(workspaceCmd)
	workspaceCmd.AddCommand(workspaceAddCmd)
	workspaceCmd.AddCommand(workspaceRemoveCmd)
	workspaceCmd.AddCommand(workspaceCleanCmd)
	workspaceCmd.AddCommand(workspaceListCmd)

	workspaceCmd.AddCommand(workspaceProtectionCmd)
	workspaceProtectionCmd.AddCommand(workspaceProtectionAddCmd)
	workspaceProtectionCmd.AddCommand(workspaceProtectionRemoveCmd)
	workspaceProtectionCmd.AddCommand(workspaceProtectionListCmd)

	rootCmd.AddCommand(settingsCmd)
	settingsCmd.AddCommand(settingsListCmd)
	settingsCmd.AddCommand(settingsGetCmd)
	settingsCmd.AddCommand(settingsSetCmd)

	rootCmd.AddCommand(aliasCmd)
	aliasCmd.AddCommand(aliasAddCmd)
	aliasCmd.AddCommand(aliasRemoveCmd)
	aliasCmd.AddCommand(aliasListCmd)
}
