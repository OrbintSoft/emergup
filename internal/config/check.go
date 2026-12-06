// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"encoding"
	"fmt"
	"maps"
	"math"
	"path"
	"reflect"
	"slices"
	"strings"
	"unicode"

	"github.com/pelletier/go-toml/v2/unstable"
)

// textValue is a value that a file writes as a string, read by UnmarshalText.
// The decoder would also store a TOML integer in one without calling
// UnmarshalText, so a file is checked to give these keys a string.
type textValue interface {
	encoding.TextUnmarshaler

	expected() string
}

// textProblems returns a problem for each key of textKeys that file gives
// something else than a string, which decoding does not report; keys are the
// keys the file sets.
func textProblems(file string, keys map[string]keyPlace) []*Error {
	var problems []*Error

	schema := schemaKeys(reflect.TypeFor[Config]())

	for key, place := range keys {
		typ, known := schema[schemaKey(schema, key)]
		if !known || place.kind == unstable.String {
			continue
		}

		value, isText := reflect.TypeAssert[textValue](reflect.New(typ))
		if !isText {
			continue
		}

		problems = append(problems, &Error{
			File: file, Line: place.line, Column: place.column, Key: key,
			Err: message(fmt.Sprintf("expected %s, found %s", value.expected(), describeKind(place.kind))),
		})
	}

	return problems
}

// valueProblems returns a problem for each value of file that valueRules
// reject, which decoding does not; keys are the keys the file sets and set
// is what the file alone decodes to.
func valueProblems(file string, keys map[string]keyPlace, set *Config) []*Error {
	var problems []*Error

	for _, rule := range valueRules() {
		place, isSet := keys[rule.key]
		if !isSet {
			continue
		}

		err := rule.check(set)
		if err != nil {
			problems = append(problems, &Error{File: file, Line: place.line, Column: place.column, Key: rule.key, Err: err})
		}
	}

	return problems
}

// valueRule checks the value a file gives to one key.
type valueRule struct {
	key   string
	check func(cfg *Config) error
}

// valueRules are the checks on values that decoding alone does not reject.
func valueRules() []valueRule {
	return slices.Concat(fileUpdatesRules(), kernelRules(), []valueRule{
		commandRule("steps.sync.command", func(cfg *Config) []string { return cfg.Steps.Sync.Command }),
		commandRule("steps.news.command", func(cfg *Config) []string { return cfg.Steps.News.Command }),
		commandRule("steps.update.command", func(cfg *Config) []string { return cfg.Steps.Update.Command }),
		commandRule("steps.live-rebuild.command", func(cfg *Config) []string { return cfg.Steps.LiveRebuild.Command }),
		commandRule("steps.live-rebuild.smart-command",
			func(cfg *Config) []string { return cfg.Steps.LiveRebuild.SmartCommand }),
		commandRule("steps.preserved-rebuild.command",
			func(cfg *Config) []string { return cfg.Steps.PreservedRebuild.Command }),
		commandRule("steps.config-files.command", func(cfg *Config) []string { return cfg.Steps.ConfigFiles.Command }),
		commandRule("steps.depclean.command", func(cfg *Config) []string { return cfg.Steps.Depclean.Command }),
		{key: "steps.update.target", check: func(cfg *Config) error { return checkTarget(cfg.Steps.Update.Target) }},
		{key: "steps.update.exclude", check: func(cfg *Config) error { return checkEntries(cfg.Steps.Update.Exclude) }},
		{key: "steps.sync.always-sync", check: func(cfg *Config) error { return checkEntries(cfg.Steps.Sync.AlwaysSync) }},
		{key: "elevation.keep-env", check: func(cfg *Config) error { return checkVariables(cfg.Elevation.KeepEnv) }},
		{key: "runs.keep", check: func(cfg *Config) error { return checkKeep(cfg.Runs.Keep) }},
		{key: "ai.command.command", check: func(cfg *Config) error { return checkTableCommand(cfg.AI.Command.Command) }},
		commandRule("ai.claude-code.command", func(cfg *Config) []string { return cfg.AI.ClaudeCode.Command }),
		{key: "ai.api.model", check: func(cfg *Config) error { return checkModel(cfg.AI.API.Model) }},
		{
			key: "ai.investigation.directories",
			check: func(cfg *Config) error {
				return checkDirectories(cfg.AI.Investigation.Directories, checkAbsolute)
			},
		},
		{
			key:   "ai.investigation.commands",
			check: func(cfg *Config) error { return checkInvestigationCommands(cfg.AI.Investigation.Commands, true) },
		},
		{
			key: "ai.investigation.denied-commands",
			check: func(cfg *Config) error {
				return checkInvestigationCommands(cfg.AI.Investigation.DeniedCommands, false)
			},
		},
		{key: "ai.investigation.budget", check: func(cfg *Config) error { return checkBudget(cfg.AI.Investigation.Budget) }},
		{key: "ai.investigation.tokens", check: func(cfg *Config) error { return checkTokens(cfg.AI.Investigation.Tokens) }},
	})
}

// kernelRules are the checks on the values of the steps of `emergup kernel`
// that decoding alone does not reject.
func kernelRules() []valueRule {
	return append([]valueRule{
		commandRule("kernel.steps.sources.command", func(cfg *Config) []string { return cfg.Kernel.Steps.Sources.Command }),
		{
			key:   "kernel.steps.sources.packages",
			check: func(cfg *Config) error { return checkEntries(cfg.Kernel.Steps.Sources.Packages) },
		},
		commandRule("kernel.steps.select.command", func(cfg *Config) []string { return cfg.Kernel.Steps.Select.Command }),
		{
			key:   "kernel.steps.backup.backup-dir",
			check: func(cfg *Config) error { return checkDirectory(cfg.Kernel.Steps.Backup.BackupDir) },
		},
		commandRule("kernel.steps.configure.command",
			func(cfg *Config) []string { return cfg.Kernel.Steps.Configure.Command }),
		commandRule("kernel.steps.configure.tool", func(cfg *Config) []string { return cfg.Kernel.Steps.Configure.Tool }),
		commandRule("kernel.steps.configure.help-command",
			func(cfg *Config) []string { return cfg.Kernel.Steps.Configure.HelpCommand }),
		commandRule("kernel.steps.configure.diff-command",
			func(cfg *Config) []string { return cfg.Kernel.Steps.Configure.DiffCommand }),
		commandRule("kernel.steps.build.command", func(cfg *Config) []string { return cfg.Kernel.Steps.Build.Command }),
		commandRule("kernel.steps.modules.command",
			func(cfg *Config) []string { return cfg.Kernel.Steps.Modules.Command }),
		commandRule("kernel.steps.modules.rebuild-command",
			func(cfg *Config) []string { return cfg.Kernel.Steps.Modules.RebuildCommand }),
		{
			key: "kernel.steps.modules.unpackaged-rebuild-command",
			check: func(cfg *Config) error {
				return checkTableCommand(cfg.Kernel.Steps.Modules.UnpackagedRebuildCommand)
			},
		},
		{
			key: "kernel.steps.configure.visual-diff-command",
			check: func(cfg *Config) error {
				return checkTableCommand(cfg.Kernel.Steps.Configure.VisualDiffCommand)
			},
		},
	}, kernelInstallRules()...)
}

// kernelInstallRules are the checks on the values of the steps of
// `emergup kernel` from install on that decoding alone does not reject.
func kernelInstallRules() []valueRule {
	return []valueRule{
		commandRule("kernel.steps.install.command",
			func(cfg *Config) []string { return cfg.Kernel.Steps.Install.Command }),
		{
			key:   "kernel.steps.initramfs.command",
			check: func(cfg *Config) error { return checkTableCommand(cfg.Kernel.Steps.Initramfs.Command) },
		},
		{
			key:   "kernel.steps.initramfs.image",
			check: func(cfg *Config) error { return checkImage(cfg.Kernel.Steps.Initramfs.Image) },
		},
		{
			key:   "kernel.steps.bootloader.command",
			check: func(cfg *Config) error { return checkTableCommand(cfg.Kernel.Steps.Bootloader.Command) },
		},
		{
			key: "kernel.steps.bootloader.check-files",
			check: func(cfg *Config) error {
				return checkDirectories(cfg.Kernel.Steps.Bootloader.CheckFiles, checkCheckFile)
			},
		},
		{
			key: "kernel.steps.install.listed-dirs",
			check: func(cfg *Config) error {
				return checkDirectories(cfg.Kernel.Steps.Install.ListedDirs, checkDirectory)
			},
		},
		commandRule("kernel.steps.clean.command", func(cfg *Config) []string { return cfg.Kernel.Steps.Clean.Command }),
		{
			key:   "kernel.steps.clean.keep",
			check: func(cfg *Config) error { return checkKernelsKept(cfg.Kernel.Steps.Clean.Keep) },
		},
		{
			key:   "kernel.steps.clean.cleaner",
			check: func(cfg *Config) error { return checkTableCommand(cfg.Kernel.Steps.Clean.Cleaner) },
		},
	}
}

// fileUpdatesRules are the checks on the values of the config-files step
// that decoding alone does not reject.
func fileUpdatesRules() []valueRule {
	return []valueRule{
		commandRule("steps.config-files.diff-command",
			func(cfg *Config) []string { return cfg.Steps.ConfigFiles.DiffCommand }),
		{
			key:   "steps.config-files.backup-dir",
			check: func(cfg *Config) error { return checkDirectory(cfg.Steps.ConfigFiles.BackupDir) },
		},
		{
			key:   "steps.config-files.archive-dir",
			check: func(cfg *Config) error { return checkDirectory(cfg.Steps.ConfigFiles.ArchiveDir) },
		},
		{
			key:   "steps.config-files.merge-command",
			check: func(cfg *Config) error { return checkMergeCommand(cfg.Steps.ConfigFiles.MergeCommand) },
		},
		{
			key:   "steps.config-files.visual-diff-command",
			check: func(cfg *Config) error { return checkTableCommand(cfg.Steps.ConfigFiles.VisualDiffCommand) },
		},
		{
			key: "steps.config-files.visual-merge-command",
			check: func(cfg *Config) error {
				if len(cfg.Steps.ConfigFiles.VisualMergeCommand) == 0 {
					return nil
				}

				return checkMergeCommand(cfg.Steps.ConfigFiles.VisualMergeCommand)
			},
		},
		{
			key: "steps.config-files.dispatch-conf-archive",
			check: func(cfg *Config) error {
				if cfg.Steps.ConfigFiles.DispatchConfArchive == "" {
					return nil
				}

				return checkDirectory(cfg.Steps.ConfigFiles.DispatchConfArchive)
			},
		},
	}
}

// hookTable is a table of hooks, with the steps their places can name:
// those of a run, of `emergup kernel` or of its revert.
type hookTable struct {
	prefix string
	hooks  Hooks
	// steps are the steps a place can name, besides the whole run.
	steps []string
	// expected says what a place looks like.
	expected string
	// example is a place, for a hook that has none.
	example HookPlace
}

// hookTables returns the tables of hooks of cfg, whose custom steps are
// custom.
func hookTables(cfg *Config, custom []string) []hookTable {
	return []hookTable{
		{
			prefix: hooksTable, hooks: cfg.Hooks, steps: slices.Concat(StepNames(), custom),
			expected: hookPlaceExpected(custom), example: "before-update",
		},
		{
			prefix: kernelHooksTable, hooks: cfg.Kernel.Hooks, steps: KernelStepNames(),
			expected: kernelHookPlaceExpected(), example: "before-select",
		},
		{
			prefix: kernelRevertHooksTable, hooks: cfg.Kernel.Revert.Hooks, steps: KernelRevertStepNames(),
			expected: kernelRevertHookPlaceExpected(), example: "before-uninstall",
		},
	}
}

// hookProblems returns a problem for each hook of set, what file alone
// decodes to, whose name a key cannot hold, and for each place and command
// of a hook that keys, the keys the file sets, holds and that is wrong. A
// hook's place and command may be empty here, as a hook a file turns off
// needs neither: a hook that runs without them is found once every file is
// read, see incompleteHooks.
func hookProblems(file string, keys map[string]keyPlace, set *Config) []*Error {
	tables := hookTables(set, nil)
	problems := make([]*Error, 0, len(tables))

	for _, table := range tables {
		problems = append(problems, tableHookProblems(file, keys, table)...)
	}

	return problems
}

// tableHookProblems returns the problems of hookProblems of the hooks of
// table.
func tableHookProblems(file string, keys map[string]keyPlace, table hookTable) []*Error {
	var problems []*Error

	for _, name := range slices.Sorted(maps.Keys(table.hooks)) {
		prefix := table.prefix + "." + name

		if problem := nameProblem(file, keys, prefix, "hook", name); problem != nil {
			problems = append(problems, problem)

			continue
		}

		hook := table.hooks[name]
		problems = append(problems, keyProblems(file, keys, []keyCheck{
			{key: prefix + ".at", err: checkHookPlace(hook.At, table.expected)},
			{key: prefix + ".command", err: checkTableCommand(hook.Command)},
			{key: prefix + ".remedy", err: checkTableCommand(hook.Remedy)},
			{key: prefix + ".remedy-status", err: checkRemedyStatus(hook.RemedyStatus)},
		})...)
	}

	return problems
}

// customStepProblems returns a problem for each custom step of set, what
// file alone decodes to, whose name a key cannot hold or is taken, and for
// each place and command of a custom step that keys, the keys the file
// sets, holds and that is wrong. As for hooks, a custom step that runs
// without them is found once every file is read, see incompleteCustomSteps.
func customStepProblems(file string, keys map[string]keyPlace, set *Config) []*Error {
	var problems []*Error

	for _, name := range slices.Sorted(maps.Keys(set.CustomSteps)) {
		prefix := customStepsTable + "." + name

		problem := nameProblem(file, keys, prefix, "custom step", name)
		if problem == nil {
			problem = takenNameProblem(file, keys, prefix, name)
		}

		if problem != nil {
			problems = append(problems, problem)

			continue
		}

		step := set.CustomSteps[name]
		problems = append(problems, keyProblems(file, keys, []keyCheck{
			{key: prefix + ".after", err: checkAfter(step.After)},
			{key: prefix + ".command", err: checkTableCommand(step.Command)},
		})...)
	}

	return problems
}

// nameProblem returns the problem of the table prefix of file, a kind of
// table named name, when a key cannot hold its name, or nil.
func nameProblem(file string, keys map[string]keyPlace, prefix, kind, name string) *Error {
	if isTableName(name) {
		return nil
	}

	place := firstPlace(keys, prefix+".")

	return &Error{
		File: file, Line: place.line, Column: place.column, Key: prefix,
		Err: message(fmt.Sprintf("%s name %q: use lowercase letters, digits and dashes", kind, name)),
	}
}

// takenNameProblem returns the problem of the custom step prefix of file,
// named name, when a hook's place could not tell it from a built-in step or
// from the whole run, or nil.
func takenNameProblem(file string, keys map[string]keyPlace, prefix, name string) *Error {
	var problem string

	switch {
	case name == RunName:
		problem = "hooks name the whole run so"
	case slices.Contains(StepNames(), name):
		problem = "a built-in step has it"
	default:
		return nil
	}

	place := firstPlace(keys, prefix+".")

	return &Error{
		File: file, Line: place.line, Column: place.column, Key: prefix,
		Err: message(fmt.Sprintf("custom step name %q: %s", name, problem)),
	}
}

// keyCheck is what is wrong, nil for nothing, with the value of a key.
type keyCheck struct {
	key string
	err error
}

// keyProblems returns a problem for each check of a key that keys, the keys
// file sets, holds and that is wrong.
func keyProblems(file string, keys map[string]keyPlace, checks []keyCheck) []*Error {
	var problems []*Error

	for _, check := range checks {
		if place, isSet := keys[check.key]; isSet && check.err != nil {
			problems = append(problems, &Error{
				File: file, Line: place.line, Column: place.column, Key: check.key, Err: check.err,
			})
		}
	}

	return problems
}

// checkTableCommand rejects the command of a hook, a custom step or an AI
// backend, or a hook's remedy, whose program is empty; an empty one is left
// to the checks made once every file is read.
func checkTableCommand(command []string) error {
	if len(command) == 0 {
		return nil
	}

	return checkCommand(command)
}

// maxExitStatus is the highest exit status a program can end with.
const maxExitStatus = 255

// checkRemedyStatus rejects, among the statuses for which a check offers its
// remedy, 0, the status of a check that passes, and a number that is no exit
// status.
func checkRemedyStatus(statuses []int) error {
	for _, status := range statuses {
		switch {
		case status == 0:
			return message("exit status 0 is a check that passes: list the statuses from 1 to 255 that the remedy fixes")
		case status < 0 || status > maxExitStatus:
			return message(fmt.Sprintf("exit status %d: an exit status is from 1 to 255", status))
		}
	}

	return nil
}

// isTableName reports whether name can name a hook or a custom step:
// lowercase letters, digits and dashes, starting with a letter or a digit,
// as the keys of the configuration are written, so that a dotted key names
// one table only.
func isTableName(name string) bool {
	if name == "" || name[0] == '-' {
		return false
	}

	return !strings.ContainsFunc(name, func(char rune) bool {
		return (char < 'a' || char > 'z') && (char < '0' || char > '9') && char != '-'
	})
}

// firstPlace returns the first place of keys where a key that starts with
// prefix is set, or no place when there is none.
func firstPlace(keys map[string]keyPlace, prefix string) keyPlace {
	var first keyPlace

	for key, place := range keys {
		if strings.HasPrefix(key, prefix) && (first.line == 0 || place.offset < first.offset) {
			first = place
		}
	}

	return first
}

// configProblems returns the problems that only the whole configuration
// shows, once every file is read: those of the custom steps, then those of
// the hooks, then that of the AI backend.
func configProblems(cfg Config, origins Origins) []error {
	return slices.Concat(incompleteCustomSteps(cfg, origins), misplacedHooks(cfg, origins), incompleteHooks(cfg, origins),
		incompleteAI(cfg, origins))
}

// incompleteAI returns a problem when the AI backend of cfg lacks what it
// needs once every file is read, against the file that chooses it.
func incompleteAI(cfg Config, origins Origins) []error {
	if cfg.AI.Backend != BackendCommand || len(cfg.AI.Command.Command) > 0 {
		return nil
	}

	return []error{&Error{
		File: origins.Of(aiBackendKey), Line: 0, Column: 0, Key: aiBackendKey,
		Err: message("the command backend has no command: give the program that answers in [ai.command] command"),
	}}
}

// aiBackendKey is the key that chooses the AI backend.
const aiBackendKey = "ai.backend"

// commandKey is the key of the command of a hook or a custom step.
const commandKey = "command"

// missingValue is a value that a hook or a custom step that runs needs, and
// whether it is missing or does not go with the others.
type missingValue struct {
	key     string
	wrong   bool
	problem string
}

// tableProblems returns a problem for each value of the table prefix that
// is wrong, against the last file that writes the table.
func tableProblems(origins Origins, prefix string, values []missingValue) []error {
	var problems []error

	for _, value := range values {
		if value.wrong {
			problems = append(problems, &Error{
				File: origins.tables[prefix], Line: 0, Column: 0, Key: prefix + "." + value.key,
				Err: message(value.problem),
			})
		}
	}

	return problems
}

// incompleteCustomSteps returns a problem for each value of a custom step
// of cfg that runs which, once every file is read, is missing.
func incompleteCustomSteps(cfg Config, origins Origins) []error {
	var problems []error

	for _, name := range slices.Sorted(maps.Keys(cfg.CustomSteps)) {
		step := cfg.CustomSteps[name]
		if !step.Enabled {
			continue
		}

		problems = append(problems, tableProblems(origins, customStepsTable+"."+name, []missingValue{
			{"after", step.After == "", `missing: say which built-in step it follows, such as after = "preserved-rebuild"`},
			{commandKey, len(step.Command) == 0, "missing: give the program the step runs and its arguments"},
		})...)
	}

	return problems
}

// misplacedHooks returns a problem for each hook of cfg whose place names a
// step that, once every file is read, is neither the whole run nor a step
// of its table: a built-in or a custom step for a hook of a run, a step of
// `emergup kernel` for one of its hooks. The problem is where the file that
// sets the place sets it. A hook that is turned off is no exception: its
// place is wrong all the same.
func misplacedHooks(cfg Config, origins Origins) []error {
	var problems []error

	for _, table := range hookTables(&cfg, slices.Sorted(maps.Keys(cfg.CustomSteps))) {
		for _, name := range slices.Sorted(maps.Keys(table.hooks)) {
			place := table.hooks[name].At

			step := place.Step()
			if place == "" || step == RunName || slices.Contains(table.steps, step) {
				continue
			}

			key := table.prefix + "." + name + ".at"
			where := origins.places[key]
			problems = append(problems, &Error{
				File: origins.keys[key], Line: where.line, Column: where.column, Key: key,
				Err: unknownHookPlace(place, table.expected),
			})
		}
	}

	return problems
}

// incompleteHooks returns a problem for each value of a hook of cfg that
// runs which, once every file is read, is missing or does not go with the
// others.
func incompleteHooks(cfg Config, origins Origins) []error {
	var problems []error

	for _, table := range hookTables(&cfg, nil) {
		for _, name := range slices.Sorted(maps.Keys(table.hooks)) {
			hook := table.hooks[name]
			if hook.Enabled {
				problems = append(problems, tableProblems(origins, table.prefix+"."+name, missingOfHook(hook, table))...)
			}
		}
	}

	return problems
}

// missingOfHook returns the values that hook, of table, needs, and whether
// each is missing or does not go with the others.
func missingOfHook(hook Hook, table hookTable) []missingValue {
	return []missingValue{
		{"at", hook.At == "", fmt.Sprintf("missing: say where the hook runs, such as at = %q", table.example)},
		{commandKey, len(hook.Command) == 0, "missing: give the program the hook runs and its arguments"},
		{
			"remedy", len(hook.Remedy) > 0 && hook.OnFailure != HookAsk,
			`only a hook that asks has a remedy: set on-failure = "ask"`,
		},
		{"remedy-elevated", hook.RemedyElevated && len(hook.Remedy) == 0, "there is no remedy to elevate"},
		{
			"remedy-interactive-only", hook.RemedyInteractiveOnly && len(hook.Remedy) == 0,
			"there is no remedy to run only when someone answers",
		},
		{
			"remedy-status", len(hook.RemedyStatus) > 0 && len(hook.Remedy) == 0,
			"there is no remedy to offer for these statuses",
		},
	}
}

// commandRule checks the command line that command returns.
func commandRule(key string, command func(cfg *Config) []string) valueRule {
	return valueRule{key: key, check: func(cfg *Config) error { return checkCommand(command(cfg)) }}
}

// checkCommand rejects a command line without a program to run.
func checkCommand(command []string) error {
	switch {
	case len(command) == 0:
		return message("empty command: give the program to run and its first arguments")
	case command[0] == "":
		return message("empty program: the first element of the command is the program to run")
	}

	return nil
}

// checkTarget rejects an update with nothing to update.
func checkTarget(target string) error {
	if target == "" {
		return message(`empty target: give a package set such as "@world"`)
	}

	return nil
}

// checkKeep rejects a negative number of runs to keep.
func checkKeep(keep int) error {
	if keep < 0 {
		return message("must be 0 or more; 0 keeps every run")
	}

	return nil
}

// minKernelsKept is the fewest kernels clean keeps: the new one and the
// running one.
const minKernelsKept = 2

// checkKernelsKept rejects a clean that keeps fewer kernels than the new
// one and the running one.
func checkKernelsKept(keep int) error {
	if keep < minKernelsKept {
		return message(fmt.Sprintf("must be %d or more: clean always keeps the new kernel and the running one",
			minKernelsKept))
	}

	return nil
}

// checkEntries rejects an entry that names nothing, and an entry with a
// space, which is several entries written as one.
func checkEntries(entries Entries) error {
	for _, entry := range entries {
		if err := checkRemoval(entry); err != nil {
			return err
		}

		if strings.ContainsFunc(entry, unicode.IsSpace) {
			return message(fmt.Sprintf("entry %q contains a space: write each one as its own entry", entry))
		}
	}

	return nil
}

// checkDirectories rejects an entry that is no directory that check
// accepts; a removal names an entry added earlier, whatever it is.
func checkDirectories(entries Entries, check func(dir string) error) error {
	for _, entry := range entries {
		if err := checkRemoval(entry); err != nil {
			return err
		}

		if strings.HasPrefix(entry, "-") {
			continue
		}

		if err := check(entry); err != nil {
			return err
		}
	}

	return nil
}

// checkMergeCommand rejects a merge command that runs no program, or that
// does not name the file it writes the merge to.
func checkMergeCommand(command []string) error {
	if err := checkCommand(command); err != nil {
		return err
	}

	if !slices.ContainsFunc(command, func(arg string) bool { return strings.Contains(arg, PlaceholderOutput) }) {
		return message("the command must name " + PlaceholderOutput + ", the file the merge is written to")
	}

	return nil
}

// checkDirectory rejects a directory emergup writes into, or lists, as
// root that is not an absolute path, or that is the root directory.
func checkDirectory(dir string) error {
	if err := checkAbsolute(dir); err != nil {
		return err
	}

	if path.Clean(dir) == "/" {
		return message("cannot be the root directory")
	}

	return nil
}

// checkCheckFile rejects a file of the bootloader's check that is not an
// absolute path, or that is the root directory, which the check would
// search whole.
func checkCheckFile(file string) error {
	switch {
	case !path.IsAbs(file):
		return message(fmt.Sprintf("%q is not an absolute path", file))
	case path.Clean(file) == "/":
		return message("cannot be the root directory")
	}

	return nil
}

// checkImage rejects the initramfs of a kernel that is not an absolute
// path, or that does not name the kernel's release.
func checkImage(image string) error {
	switch {
	case !path.IsAbs(image):
		return message(fmt.Sprintf("image %q is not an absolute path", image))
	case !strings.Contains(image, PlaceholderRelease):
		return message("the image must name " + PlaceholderRelease + ", the release of its kernel")
	}

	return nil
}

// checkAbsolute rejects a directory that is not an absolute path.
func checkAbsolute(dir string) error {
	if !path.IsAbs(dir) {
		return message(fmt.Sprintf("directory %q is not an absolute path", dir))
	}

	return nil
}

// shellSyntax holds the characters of shell syntax, which the command of
// an investigation cannot have: no shell runs it.
const shellSyntax = "|&;<>()$`\\\"'?[]{}~!#\n\t"

// checkInvestigationCommands rejects a command of an investigation that
// runs no program, or that has shell syntax, or a * other than its last
// word, or a program with a relative path; when mayRun, the commands are
// those an investigation may run, which never elevate. A removal names an
// entry added earlier, whatever it is.
func checkInvestigationCommands(entries Entries, mayRun bool) error {
	for _, entry := range entries {
		if err := checkRemoval(entry); err != nil {
			return err
		}

		if strings.HasPrefix(entry, "-") {
			continue
		}

		if err := checkInvestigationCommand(entry, mayRun); err != nil {
			return err
		}
	}

	return nil
}

// checkInvestigationCommand rejects command as checkInvestigationCommands
// does.
func checkInvestigationCommand(command string, mayRun bool) error {
	if index := strings.IndexAny(command, shellSyntax); index >= 0 {
		return message(fmt.Sprintf("command %q has %q: no shell runs it, so it takes no shell syntax",
			command, command[index:index+1]))
	}

	words := strings.Fields(command)

	switch {
	case len(words) == 0 || words[0] == "*":
		return message(fmt.Sprintf("command %q has no program", command))
	case starOutOfPlace(words):
		return message(fmt.Sprintf("command %q: * goes only last, for any arguments after the others", command))
	case strings.Contains(words[0], "/") && !path.IsAbs(words[0]):
		return message(fmt.Sprintf("command %q: the program is a relative path", command))
	case mayRun && slices.Contains(elevatingPrograms(), path.Base(words[0])):
		return message(fmt.Sprintf("command %q runs as root: an investigation never does", command))
	}

	return nil
}

// starOutOfPlace reports whether a word of words, a command line, has a *
// other than its last word, a * alone.
func starOutOfPlace(words []string) bool {
	for index, word := range words {
		if strings.Contains(word, "*") && (word != "*" || index != len(words)-1) {
			return true
		}
	}

	return false
}

// elevatingPrograms are the programs that run a command as root.
func elevatingPrograms() []string {
	return []string{"sudo", "doas", "run0", "su", "pkexec"}
}

// checkRemoval rejects an empty entry, and "-", which removes nothing.
func checkRemoval(entry string) error {
	switch entry {
	case "":
		return message("empty entry")
	case "-":
		return message(`"-" removes nothing: write "-entry" to remove one entry or "-*" to remove them all`)
	}

	return nil
}

// checkModel rejects an API backend without a model to answer.
func checkModel(model string) error {
	if strings.TrimSpace(model) == "" {
		return message("empty model: name the model that answers, such as claude-opus-5-5")
	}

	return nil
}

// checkBudget rejects a budget that is no sum of dollars, 0 or more.
func checkBudget(budget float64) error {
	if budget < 0 || math.IsNaN(budget) || math.IsInf(budget, 0) {
		return message("must be 0 or more; 0 sets no limit")
	}

	return nil
}

// checkTokens rejects a limit of tokens below 0.
func checkTokens(tokens int) error {
	if tokens < 0 {
		return message("must be 0 or more; 0 sets no limit")
	}

	return nil
}

// checkVariables rejects, besides what checkEntries rejects, an entry that
// names no environment variable, removed or not: sudo takes the names as a
// list separated by commas.
func checkVariables(entries Entries) error {
	if err := checkEntries(entries); err != nil {
		return err
	}

	for _, entry := range entries {
		name := strings.TrimPrefix(entry, "-")
		if entry != "-*" && !isVariableName(name) {
			return message(fmt.Sprintf("entry %q is not a variable name: use letters, digits and underscores, "+
				"not starting with a digit", entry))
		}
	}

	return nil
}

// isVariableName reports whether name can name an environment variable as
// a shell writes one: letters, digits and underscores, not starting with a
// digit.
func isVariableName(name string) bool {
	if name == "" || (name[0] >= '0' && name[0] <= '9') {
		return false
	}

	return !strings.ContainsFunc(name, func(char rune) bool {
		return char != '_' && (char < 'a' || char > 'z') && (char < 'A' || char > 'Z') && (char < '0' || char > '9')
	})
}

// The tables of tables: those of the hooks of a run, of `emergup kernel`
// and of its revert, and of the custom steps.
const (
	hooksTable             = "hooks"
	kernelHooksTable       = "kernel.hooks"
	kernelRevertHooksTable = "kernel.revert.hooks"
	customStepsTable       = "custom-steps"
)

// anyName stands, in a key of the schema, for the name of an entry of a
// table of tables such as the hooks: "hooks.*.command".
const anyName = "*"

// schemaKeys maps every dotted key of the configuration type typ to its Go
// type; an embedded struct adds its keys to the table it is embedded in, and
// a map of tables adds the keys of its tables under anyName.
func schemaKeys(typ reflect.Type) map[string]reflect.Type {
	keys := make(map[string]reflect.Type)
	addSchemaKeys(keys, "", typ)

	return keys
}

func addSchemaKeys(keys map[string]reflect.Type, table string, typ reflect.Type) {
	for field := range typ.Fields() {
		if field.Anonymous {
			addSchemaKeys(keys, table, field.Type)

			continue
		}

		name, _, _ := strings.Cut(field.Tag.Get("toml"), ",")

		key := name
		if table != "" {
			key = table + "." + name
		}

		keys[key] = field.Type

		switch {
		case field.Type.Kind() == reflect.Struct && !isTextValue(field.Type):
			addSchemaKeys(keys, key, field.Type)
		case field.Type.Kind() == reflect.Map && field.Type.Elem().Kind() == reflect.Struct:
			keys[key+"."+anyName] = field.Type.Elem()
			addSchemaKeys(keys, key+"."+anyName, field.Type.Elem())
		}
	}
}

// schemaKey returns the key of schema that key, a dotted key of a file,
// sets: the name of an entry of a map of tables becomes anyName, so that
// "hooks.snapshot.at" is "hooks.*.at".
func schemaKey(schema map[string]reflect.Type, key string) string {
	parts := strings.Split(key, ".")

	for i := 1; i < len(parts); i++ {
		table, known := schema[strings.Join(parts[:i], ".")]
		if known && table.Kind() == reflect.Map {
			parts[i] = anyName
		}
	}

	return strings.Join(parts, ".")
}

// textKeys are the keys whose value must be a TOML string, in sorted order.
func textKeys() []string {
	var keys []string

	for key, typ := range schemaKeys(reflect.TypeFor[Config]()) {
		if isTextValue(typ) {
			keys = append(keys, key)
		}
	}

	slices.Sort(keys)

	return keys
}

func isTextValue(typ reflect.Type) bool {
	return reflect.PointerTo(typ).Implements(reflect.TypeFor[textValue]())
}

// describeKind names the kind of a TOML value the way the messages do.
func describeKind(kind unstable.Kind) string {
	names := map[unstable.Kind]string{
		unstable.String:        "a string",
		unstable.Integer:       anInteger,
		unstable.Float:         aNumber,
		unstable.Bool:          aBool,
		unstable.Array:         aList,
		unstable.InlineTable:   aTable,
		unstable.LocalDate:     "a date",
		unstable.LocalTime:     "a time",
		unstable.LocalDateTime: "a date and time",
		unstable.DateTime:      "a date and time",
	}

	name, known := names[kind]
	if !known {
		return "a " + kind.String()
	}

	return name
}
