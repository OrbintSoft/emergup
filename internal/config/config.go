// SPDX-License-Identifier: GPL-3.0-or-later

// Package config describes the configuration of an emergup run and its
// generic defaults: the values used for anything the configuration files do
// not set.
package config

import "time"

// Config is the configuration of a run.
type Config struct {
	Elevation   Elevation   `toml:"elevation"`
	Steps       Steps       `toml:"steps"`
	CustomSteps CustomSteps `toml:"custom-steps"`
	Hooks       Hooks       `toml:"hooks"`
	Colors      Colors      `toml:"colors"`
	Runs        Runs        `toml:"runs"`
	AI          AI          `toml:"ai"`
	Kernel      Kernel      `toml:"kernel"`
}

// Kernel is the configuration of `emergup kernel`, which upgrades a kernel
// built from sources: its steps, and its hooks, apart from those of a run,
// and its revert.
type Kernel struct {
	Steps  KernelSteps  `toml:"steps"`
	Hooks  Hooks        `toml:"hooks"`
	Revert KernelRevert `toml:"revert"`
}

// KernelRevert is the configuration of `emergup kernel revert`, which
// undoes the last upgrade: its hooks, apart from those of the upgrade. Its
// steps take the commands and directories of the upgrade's.
type KernelRevert struct {
	Hooks Hooks `toml:"hooks"`
}

// KernelSteps holds the steps of `emergup kernel`, in the order it performs
// them.
type KernelSteps struct {
	Sources    KernelSources    `toml:"sources"`
	Select     KernelSelect     `toml:"select"`
	Backup     KernelBackup     `toml:"backup"`
	Configure  KernelConfigure  `toml:"configure"`
	Build      KernelBuild      `toml:"build"`
	Modules    KernelModules    `toml:"modules"`
	Install    KernelInstall    `toml:"install"`
	Initramfs  KernelInitramfs  `toml:"initramfs"`
	Bootloader KernelBootloader `toml:"bootloader"`
	Clean      KernelClean      `toml:"clean"`
}

// KernelSources updates the package of the running kernel's sources and
// Packages: its command, then Options and the packages, after a --pretend.
type KernelSources struct {
	Step

	Options []string `toml:"options"`
	// Packages are updated with the sources, such as the kernel's headers.
	Packages Entries `toml:"packages"`
}

// KernelSelect chooses the tree to build, as Tree says, and makes it the
// tree of eselect kernel with Command, followed by the tree's name. It has
// no Enabled: the later steps build the tree it chooses, and with no newer
// tree it ends the run before their hooks.
type KernelSelect struct {
	Tree    SelectTree `toml:"tree"`
	Command []string   `toml:"command"`
}

// KernelBackup saves what the revert of an upgrade needs, the running
// kernel's configuration and a record of the upgrade, in a directory of
// BackupDir for each upgrade, which only root can read.
type KernelBackup struct {
	Enabled   bool   `toml:"enabled"`
	BackupDir string `toml:"backup-dir"`
}

// KernelConfigure makes the configuration of the tree to build from the
// running kernel's: Command, such as make olddefconfig, runs in the tree,
// as root, and so does Tool, a configuration tool on the terminal. On the
// copy of the configuration that values an AI proposed are set on, emergup
// adds KCONFIG_CONFIG=<copy> and KCONFIG_OVERWRITECONFIG=1 after Command.
// HelpCommand, such as make helpnewconfig, writes the help of the options
// a configuration has no value for, as root in a tree: emergup adds
// KCONFIG_CONFIG=<file> after it. DiffCommand shows the differences from
// the running kernel's configuration, and VisualDiffCommand, unset by
// default, shows them in a graphical session, both as the invoking user:
// emergup adds the two files after them.
type KernelConfigure struct {
	Step

	Tool              []string `toml:"tool"`
	HelpCommand       []string `toml:"help-command"`
	DiffCommand       []string `toml:"diff-command"`
	VisualDiffCommand []string `toml:"visual-diff-command"`
}

// KernelBuild builds the kernel in the tree chosen: Command, such as make,
// runs there as root; with PortageMakeopts, emergup adds Portage's MAKEOPTS
// after it.
type KernelBuild struct {
	Step

	PortageMakeopts bool `toml:"portage-makeopts"`
}

// KernelModules installs the modules of the kernel built: Command, such as
// make modules_install, runs in its tree, as root. RebuildCommand, such as
// emerge @module-rebuild, rebuilds as root the external modules of the
// packages that have modules for the running kernel, when there are any.
// UnpackagedRebuildCommand, unset by default, rebuilds as root the running
// kernel's modules that no package installed, when there are any; without
// it, DKMS's does when DKMS is installed. emergup replaces
// PlaceholderRelease with the new kernel's release in each of its
// arguments.
type KernelModules struct {
	Step

	RebuildCommand           []string `toml:"rebuild-command"`
	UnpackagedRebuildCommand []string `toml:"unpackaged-rebuild-command"`
}

// KernelInstall installs the kernel built: Command, such as make install,
// runs in its tree, as root. Before it, the files under ListedDirs, where
// the kernel is installed, are listed into the upgrade's backup, so that
// the revert finds the files the install added.
type KernelInstall struct {
	Step

	ListedDirs Entries `toml:"listed-dirs"`
}

// KernelInitramfs makes and checks the initramfs of the kernel installed.
// Command, unset by default, makes it as root every time; without it,
// dracut makes it as root when the running kernel has its own, Image with
// its release, and the install made none. Then, when Command ran or the
// running kernel has its own, the new kernel's Image must be there and not
// be empty. emergup replaces PlaceholderRelease with the kernel's release
// in each argument of Command and in Image.
type KernelInitramfs struct {
	Enabled bool     `toml:"enabled"`
	Command []string `toml:"command"`
	Image   string   `toml:"image"`
}

// KernelBootloader updates the bootloader's configuration for the kernel
// installed: Command, unset to only check, runs as root; then one of
// CheckFiles, files or directories searched whole, must name the new
// kernel's release and, when the kernel has one, its initramfs.
type KernelBootloader struct {
	Enabled    bool     `toml:"enabled"`
	Command    []string `toml:"command"`
	CheckFiles Entries  `toml:"check-files"`
}

// KernelClean cleans up after the upgrade, keeping Keep kernels: the new
// one, the running one, then the newest older ones. Command, such as
// emerge, runs as root with emergup's options after it: to keep in the
// world set the slots of the kept kernels' sources, to take out of it
// those of the other trees older than the new kernel, then to remove them
// with a depclean. Cleaner, unset by default, removes as root what Portage
// does not own of the kernels not kept, such as their files in /boot;
// emergup replaces PlaceholderKeep with Keep in each of its arguments.
type KernelClean struct {
	Step

	Keep    int      `toml:"keep"`
	Cleaner []string `toml:"cleaner"`
}

// PlaceholderRelease stands for the release of a kernel, in the
// initramfs's command and image.
const PlaceholderRelease = "{release}"

// PlaceholderKeep stands for the number of kernels that clean keeps, in
// its cleaner.
const PlaceholderKeep = "{keep}"

// SelectTree chooses how the select step of `emergup kernel` chooses the
// tree to build; the configuration writes it by name, see String.
type SelectTree int

// The ways of choosing the tree to build.
const (
	// SelectAsk asks which of the trees newer than the running kernel to
	// build, the newest being the usual answer.
	SelectAsk SelectTree = iota
	// SelectEselect builds the tree of eselect kernel, without asking, when
	// it is newer than the running kernel.
	SelectEselect
)

// AI says which backend, if any, assists at the questions of a run, and
// how each backend is set up, in a table of its own.
type AI struct {
	// Backend is the one that answers; BackendNone turns AI off.
	Backend AIBackend `toml:"backend"`
	// ClaudeCode is the Claude Code backend.
	ClaudeCode ClaudeCodeBackend `toml:"claude-code"`
	// Command is the command backend.
	Command CommandBackend `toml:"command"`
	// API is the Anthropic API backend.
	API APIBackend `toml:"api"`
	// Investigation is what the agent that investigates a failed step may
	// do.
	Investigation Investigation `toml:"investigation"`
}

// Investigation is what the agent that investigates a failed step may do,
// as the invoking user: read the files of the state directory and of
// Directories, and run the commands of Commands, each a program and its
// arguments, run exactly so, or ending with " *" for any arguments after
// them. The commands of DeniedCommands, with any arguments, are refused
// even when the backend deems them read-only. Budget is the most an
// investigation by Claude Code spends, in dollars, and Tokens the most an
// investigation through the API reads and writes, in tokens, without what
// it reads again from the API's cache; 0 sets no limit.
type Investigation struct {
	Directories    Entries `toml:"directories"`
	Commands       Entries `toml:"commands"`
	DeniedCommands Entries `toml:"denied-commands"`
	Budget         float64 `toml:"budget"`
	Tokens         int     `toml:"tokens"`
}

// ClaudeCodeBackend is Claude Code, run as the invoking user.
type ClaudeCodeBackend struct {
	// Command is its program and first arguments, such as a model, to
	// which emergup appends the options of each request.
	Command []string `toml:"command"`
}

// AIBackend names the backend that answers; the configuration writes it by
// name, see String.
type AIBackend int

// The AI backends.
const (
	// BackendNone turns AI assistance off.
	BackendNone AIBackend = iota
	// BackendCommand runs the program of the command backend.
	BackendCommand
	// BackendClaudeCode runs Claude Code.
	BackendClaudeCode
	// BackendAPI calls the Anthropic API.
	BackendAPI
)

// APIBackend is the Anthropic API, which emergup calls as the invoking
// user, with that user's credentials: Model answers, thinking as much as
// Effort says.
type APIBackend struct {
	Model  string `toml:"model"`
	Effort Effort `toml:"effort"`
}

// Effort is how much a model thinks before it answers, and how much it
// writes; the configuration writes it by name, see String.
type Effort int

// The efforts, from the least to the most.
const (
	EffortLow Effort = iota
	EffortMedium
	EffortHigh
	EffortXHigh
	EffortMax
)

// CommandBackend is a program that reads a request on its standard input
// and writes the answer on its standard output.
type CommandBackend struct {
	// Command is the program and its first arguments.
	Command []string `toml:"command"`
}

// Runs says how many run directories, each with the log of its run, are
// kept.
type Runs struct {
	// Keep is how many of the latest run directories are kept; 0 keeps them
	// all.
	Keep int `toml:"keep"`
}

// Elevation says how a command that needs root is run.
type Elevation struct {
	Method ElevationMethod `toml:"method"`
	// Validate makes sudo authenticate the invoking user, with sudo -v,
	// before each command run as root, so that a failed authentication is
	// not taken for the command's failure.
	Validate bool `toml:"validate"`
	// KeepEnv names the variables of the invoking user's environment that
	// the commands run as root keep, which the elevation would reset.
	KeepEnv Entries `toml:"keep-env"`
}

// ElevationMethod names the program that runs a command as root; the
// configuration writes it by name, see String.
type ElevationMethod int

// The elevation methods; ElevationAuto uses the first of sudo, doas and run0
// that is installed.
const (
	ElevationAuto ElevationMethod = iota
	ElevationSudo
	ElevationDoas
	ElevationRun0
)

// Entries is a list of entries, such as package atoms or repository names,
// that adds up across the configuration files like USE in make.conf: a later
// file adds entries, "-entry" removes one added earlier and "-*" clears the
// list. Every other list, a command line above all, is replaced as a whole.
type Entries []string

// Steps holds the built-in steps, in the order a run performs them.
type Steps struct {
	Sync             Sync        `toml:"sync"`
	News             Step        `toml:"news"`
	Update           Update      `toml:"update"`
	LiveRebuild      LiveRebuild `toml:"live-rebuild"`
	PreservedRebuild Step        `toml:"preserved-rebuild"`
	ConfigFiles      FileUpdates `toml:"config-files"`
	Depclean         Step        `toml:"depclean"`
}

// Step is what every step has: whether it runs, and the program it starts
// with its first arguments, to which the step appends the arguments it works
// out itself.
type Step struct {
	Enabled bool     `toml:"enabled"`
	Command []string `toml:"command"`
}

// Sync updates the repositories; the names of the repositories to sync are
// appended to its command.
type Sync struct {
	Step

	// MinInterval skips a repository synced more recently than this.
	MinInterval Duration `toml:"min-interval"`
	// AlwaysSync names the repositories synced on every run, whatever
	// MinInterval says.
	AlwaysSync Entries `toml:"always-sync"`
}

// Update updates a package set: its command is followed by Options, an
// --exclude for each entry of Exclude, and Target.
type Update struct {
	Step

	Options []string `toml:"options"`
	Target  string   `toml:"target"`
	// Exclude lists the packages left out of the update.
	Exclude Entries `toml:"exclude"`
}

// LiveRebuildMode chooses how the live packages are rebuilt; the
// configuration writes it by name, see String.
type LiveRebuildMode int

// The live-rebuild modes.
const (
	// LiveRebuildAuto is LiveRebuildSmart when smart-live-rebuild is
	// installed, LiveRebuildInterval otherwise.
	LiveRebuildAuto LiveRebuildMode = iota
	// LiveRebuildSmart rebuilds the live packages whose upstream has
	// changed, as smart-live-rebuild lists them.
	LiveRebuildSmart
	// LiveRebuildInterval rebuilds each live package built longer ago than
	// the interval.
	LiveRebuildInterval
	// LiveRebuildAlways rebuilds every live package.
	LiveRebuildAlways
)

// LiveRebuild rebuilds the live packages. Command, followed by the packages
// to rebuild, rebuilds them in every mode; SmartCommand lists them in the
// smart mode.
type LiveRebuild struct {
	Step

	Mode     LiveRebuildMode `toml:"mode"`
	Interval Duration        `toml:"interval"`

	// SmartCommand lists, in the smart mode, the live packages whose
	// upstream has changed: emergup adds --pretend after its program, and
	// the step's Command rebuilds the packages it lists.
	SmartCommand []string `toml:"smart-command"`
}

// FileUpdatesMode chooses who settles the pending configuration-file
// updates; the configuration writes it by name, see String.
type FileUpdatesMode int

// The config-files modes.
const (
	// FileUpdatesTool runs the step's Command, which asks about the files.
	FileUpdatesTool FileUpdatesMode = iota
	// FileUpdatesEmergup has emergup ask about each file itself.
	FileUpdatesEmergup
)

// FileUpdates settles the configuration-file updates that the packages left
// pending: Command, such as dispatch-conf, does it in the tool mode, and
// emergup asks about each file in its own mode.
type FileUpdates struct {
	Step

	Mode FileUpdatesMode `toml:"mode"`
	// DiffCommand shows the differences between a file and its update,
	// which emergup names after it.
	DiffCommand []string `toml:"diff-command"`
	// BackupDir holds a directory for each run, with the files it replaced
	// as they were.
	BackupDir string `toml:"backup-dir"`
	// ArchiveDir holds the version of each file the package last
	// distributed, the base of the next merge.
	ArchiveDir string `toml:"archive-dir"`
	// MergeCommand merges a file and its update when they do not merge
	// by themselves: emergup replaces the placeholders of its arguments
	// with the files' paths, see the Placeholder constants.
	MergeCommand []string `toml:"merge-command"`
	// DispatchConfArchive is dispatch-conf's archive, whose copy of a file
	// is its base when ArchiveDir has none; empty for none.
	DispatchConfArchive string `toml:"dispatch-conf-archive"`
	// VisualDiffCommand and VisualMergeCommand show the differences and
	// merge in a window, in a graphical session, with the placeholders of
	// MergeCommand; empty, they are not offered.
	VisualDiffCommand  []string `toml:"visual-diff-command"`
	VisualMergeCommand []string `toml:"visual-merge-command"`
}

// The placeholders of MergeCommand: the current file, its update, the base
// they both come from, and the file the merge is written to.
const (
	PlaceholderCurrent = "{current}"
	PlaceholderNew     = "{new}"
	PlaceholderBase    = "{base}"
	PlaceholderOutput  = "{output}"
)

// CustomSteps maps the name of each custom step to the step. A file adds a
// custom step with a table of its own, [custom-steps.<name>], and a later
// file changes the values it sets of a custom step an earlier one added.
type CustomSteps map[string]CustomStep

// CustomStep is a step that the configuration adds to those of a run, after
// a built-in step.
type CustomStep struct {
	Enabled bool `toml:"enabled"`
	// After is the name of the built-in step the custom step follows.
	After string `toml:"after"`
	// Title says what the step does, for its heading; empty, the heading
	// names the program.
	Title string `toml:"title"`
	// Command is the program the step starts, with its arguments.
	Command []string `toml:"command"`
	// Elevated runs Command as root; a custom step runs as the invoking
	// user otherwise.
	Elevated bool `toml:"elevated"`
	// Optional skips the step, with a notice, when its program is not
	// installed; the step fails then otherwise.
	Optional bool `toml:"optional"`
}

// NewCustomStep returns what a custom step is before a file sets its values:
// enabled, run as the invoking user, and not optional.
func NewCustomStep() CustomStep {
	return CustomStep{Enabled: true, After: "", Title: "", Command: []string{}, Elevated: false, Optional: false}
}

// Hooks maps the name of each hook to the hook. A file adds a hook with a
// table of its own, [hooks.<name>], and a later file changes the values it
// sets of a hook an earlier one added.
type Hooks map[string]Hook

// Hook is a command run before or after the whole run or a step.
type Hook struct {
	Enabled bool `toml:"enabled"`
	// At is where the hook runs, such as before the update.
	At HookPlace `toml:"at"`
	// Command is the program the hook starts, with its arguments.
	Command []string `toml:"command"`
	// Elevated runs Command as root, as the commands of the steps that need
	// root are; a hook runs as the invoking user otherwise.
	Elevated bool `toml:"elevated"`
	// InteractiveOnly runs the hook only when someone answers the
	// questions: a run that answers them by itself skips it.
	InteractiveOnly bool `toml:"interactive-only"`
	// OnFailure says what a hook that fails does to the run.
	OnFailure HookFailure `toml:"on-failure"`
	// Remedy is the command a hook that asks offers to run when it fails,
	// before it runs again; RemedyElevated runs it as root, and
	// RemedyInteractiveOnly offers it only when someone answers the
	// questions.
	Remedy                []string `toml:"remedy"`
	RemedyElevated        bool     `toml:"remedy-elevated"`
	RemedyInteractiveOnly bool     `toml:"remedy-interactive-only"`
	// RemedyStatus lists the exit statuses of the hook for which it offers
	// its remedy; any other failure only asks whether to go on. Empty, any
	// failure offers it.
	RemedyStatus []int `toml:"remedy-status"`
}

// HookPlace is where a hook runs, written "before-<step>" or
// "after-<step>", where the step is the name of a built-in or a custom step,
// or "run" for the whole run: "before-update", "after-run". The empty place
// is no place, that of a hook a file has not finished. Load checks the place
// a file writes, see checkHookPlace, and the step it names once every file is
// read, see misplacedHooks.
type HookPlace string

// HookFailure says what a hook that fails does to the run; the
// configuration writes it by name, see String.
type HookFailure int

// The hook failures.
const (
	// HookStop ends the run as a failure.
	HookStop HookFailure = iota
	// HookContinue only shows a notice, and the run goes on.
	HookContinue
	// HookAsk makes the hook a check: its failure asks whether to run its
	// remedy and check again, to go on, or to abort the run.
	HookAsk
)

// NewHook returns what a hook is before a file sets its values: enabled,
// run as the invoking user, and stopping the run when it fails.
func NewHook() Hook {
	return Hook{
		Enabled: true, At: "", Command: []string{}, Elevated: false, InteractiveOnly: false,
		OnFailure: HookStop, Remedy: []string{}, RemedyElevated: false, RemedyInteractiveOnly: false,
		RemedyStatus: []int{},
	}
}

// emerge is Portage's command, which most built-in steps start, eselect
// Gentoo's tool for the news and the kernel's tree, and make the kernel's
// build tool, which configures it too; oneshot keeps what emerge installs
// out of the world set.
const (
	emerge   = "emerge"
	eselect  = "eselect"
	makeTool = "make"
	oneshot  = "--oneshot"
)

// grubConfig is GRUB's configuration, as the handbook makes it, which the
// bootloader step makes and checks by default.
const grubConfig = "/boot/grub/grub.cfg"

// defaultInterval is how old a sync or a live package's build may be before
// a run renews it.
const defaultInterval = Duration(24 * time.Hour)

// defaultKeep is how many run directories are kept: enough to look back
// at the last few weeks of updates, without filling the disk with their
// logs.
const defaultKeep = 10

// defaultBudget is the most an investigation by Claude Code spends by
// default, in dollars.
const defaultBudget = 1.0

// defaultTokens is the most an investigation through the API reads and
// writes by default: about what defaultBudget buys of the default model.
const defaultTokens = 250000

// defaultFileUpdates returns the default of the config-files step:
// dispatch-conf settles the updates, and emergup's own mode keeps its
// backups and its archive under /var/lib/emergup.
func defaultFileUpdates() FileUpdates {
	return FileUpdates{
		Step:        Step{Enabled: true, Command: []string{"dispatch-conf"}},
		Mode:        FileUpdatesTool,
		DiffCommand: []string{"diff", "--unified", "--color=auto"},
		BackupDir:   "/var/lib/emergup/config-backups",
		ArchiveDir:  "/var/lib/emergup/config-archive",
		MergeCommand: []string{
			"sdiff", "--suppress-common-lines", "--output=" + PlaceholderOutput, PlaceholderCurrent, PlaceholderNew,
		},
		DispatchConfArchive: "/etc/config-archive",
		VisualDiffCommand:   []string{},
		VisualMergeCommand:  []string{},
	}
}

// kernelsKept is how many kernels clean keeps by default: the new one, the
// running one, and the newest older one, to boot when both fail.
const kernelsKept = 3

// defaultKernel returns the default of `emergup kernel`: its steps
// enabled, the headers updated with the sources, and no hooks.
func defaultKernel() Kernel {
	return Kernel{
		Steps: KernelSteps{
			Sources: KernelSources{
				Step:     Step{Enabled: true, Command: []string{emerge}},
				Options:  []string{"--verbose", "--update", oneshot},
				Packages: Entries{"sys-kernel/linux-headers"},
			},
			Select: KernelSelect{Tree: SelectAsk, Command: []string{eselect, "kernel", "set"}},
			Backup: KernelBackup{Enabled: true, BackupDir: "/var/lib/emergup/kernel-backups"},
			Configure: KernelConfigure{
				Step:              Step{Enabled: true, Command: []string{makeTool, "olddefconfig"}},
				Tool:              []string{makeTool, "menuconfig"},
				HelpCommand:       []string{makeTool, "helpnewconfig"},
				DiffCommand:       []string{"diff", "--unified", "--color=auto"},
				VisualDiffCommand: []string{},
			},
			Build: KernelBuild{Step: Step{Enabled: true, Command: []string{makeTool}}, PortageMakeopts: true},
			Modules: KernelModules{
				Step:                     Step{Enabled: true, Command: []string{makeTool, "modules_install"}},
				RebuildCommand:           []string{emerge, oneshot, "--usepkg=n", "@module-rebuild"},
				UnpackagedRebuildCommand: []string{},
			},
			Install: KernelInstall{
				Step:       Step{Enabled: true, Command: []string{makeTool, "install"}},
				ListedDirs: Entries{"/boot"},
			},
			Initramfs: KernelInitramfs{
				Enabled: true, Command: []string{}, Image: "/boot/initramfs-" + PlaceholderRelease + ".img",
			},
			Bootloader: KernelBootloader{
				Enabled: true, Command: []string{"grub-mkconfig", "-o", grubConfig}, CheckFiles: Entries{grubConfig},
			},
			Clean: KernelClean{Step: Step{Enabled: true, Command: []string{emerge}}, Keep: kernelsKept, Cleaner: []string{}},
		},
		Hooks:  Hooks{},
		Revert: KernelRevert{Hooks: Hooks{}},
	}
}

// Default returns the generic defaults, a new value on every call. They suit
// any Gentoo system: every built-in step enabled, running Portage's own tools,
// nothing excluded or always synced, and no custom steps or hooks. The colours are among the sixteen
// that every terminal's theme sets, so they suit light and dark themes.
func Default() Config {
	return Config{
		Elevation: Elevation{Method: ElevationAuto, Validate: true, KeepEnv: Entries{}},
		Steps: Steps{
			Sync: Sync{
				Step:        Step{Enabled: true, Command: []string{emerge, "--sync"}},
				MinInterval: defaultInterval,
				AlwaysSync:  Entries{},
			},
			News: Step{Enabled: true, Command: []string{eselect, "news", "read", "new"}},
			Update: Update{
				Step:    Step{Enabled: true, Command: []string{emerge}},
				Options: []string{"--verbose", "--update", "--deep", "--newuse", "--verbose-conflicts"},
				Target:  "@world",
				Exclude: Entries{},
			},
			LiveRebuild: LiveRebuild{
				Step:         Step{Enabled: true, Command: []string{emerge, oneshot}},
				Mode:         LiveRebuildAuto,
				Interval:     defaultInterval,
				SmartCommand: []string{"smart-live-rebuild"},
			},
			PreservedRebuild: Step{Enabled: true, Command: []string{emerge, "@preserved-rebuild"}},
			ConfigFiles:      defaultFileUpdates(),
			Depclean:         Step{Enabled: true, Command: []string{emerge, "--depclean"}},
		},
		CustomSteps: CustomSteps{},
		Hooks:       Hooks{},
		Colors: Colors{
			Heading: style(bold, named(blue)),
			Prompt:  style(bold, named(cyan)),
			Success: style(0, named(green)),
			Skip:    style(0, named(yellow)),
			Failure: style(bold, named(red)),
			Notice:  style(0, named(magenta)),
		},
		Runs:   Runs{Keep: defaultKeep},
		Kernel: defaultKernel(),
		AI: AI{
			Backend:    BackendNone,
			ClaudeCode: ClaudeCodeBackend{Command: []string{"claude", "--safe-mode"}},
			Command:    CommandBackend{Command: []string{}},
			API:        APIBackend{Model: "claude-opus-5-5", Effort: EffortMedium},
			Investigation: Investigation{
				Directories: Entries{
					"/etc/portage", "/var/db/repos", "/var/db/pkg", "/var/log/portage", "/var/tmp/portage",
					"/usr/src/linux",
				},
				Commands: Entries{
					"emerge --pretend *", "emerge --info", "emerge --version", "portageq *", "qlist *", "qfile *",
					"qdepends *", "quse *", "qsize *", "equery *", "eix *", "eselect profile show",
					"eselect profile list", "gcc --version", "uname -a", "df -h", "free -h",
				},
				DeniedCommands: Entries{"ps", "hostname", "who", "w", "last"},
				Budget:         defaultBudget,
				Tokens:         defaultTokens,
			},
		},
	}
}
