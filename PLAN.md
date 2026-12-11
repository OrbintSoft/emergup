# Plan — emergup

Roadmap from an empty repository to a released tool that replaces a hand-written
Gentoo update script. Rules for assistants live in [CLAUDE.md](CLAUDE.md); what
the tool promises is in [docs/FEATURES.md](docs/FEATURES.md).

**Status legend:** `[ ]` todo · `[~]` in progress · `[x]` done

**Invariant:** every item leaves the repo committable when done. Large items are
split into sub-steps in a gitignored `<activity>-steps.md`.

---

## Decisions taken

- **Language Go**, module `github.com/OrbintSoft/emergup`, binary `emergup`.
  Authorized languages: Go; Bash for example hooks, test harness and CI glue.
  Anything else needs the maintainer's approval first.
- **Go versions:** the `go` line in `go.mod` is the minimum supported Go
  (`1.26.0`) and is kept one Go release behind the latest; the `toolchain` line
  is the toolchain builds use (`go1.27.4`) and follows the latest release.
  Renovate moves the `go` line to the next `X.Y.0` once that release is 200
  days old (Go ships every six months, so its successor is out) and the
  `toolchain` line to the latest release.
- **Licence `GPL-3.0-or-later`**; contributions under the **DCO only** (no CLA).
- **Configuration:** TOML, **system-wide only**: `/etc/emergup/config.toml` plus
  `/etc/emergup/config.d/*.toml`, always supported, read in lexical order.
  Drop-ins avoid editing a shared file, so there are no merge conflicts between
  packages or admins. No per-user configuration. Keys are kebab-case, as in
  Portage's `repos.conf`; commands are argument lists, never shell strings;
  durations use Go's syntax (`24h`). Lists of entries add up across files like
  `USE` (`-entry` removes, `-*` clears); other values are replaced (CFG-5).
  The files are read with go-toml/v2 (MIT, no dependencies), which gives the
  line of an unknown key or a bad value (CFG-3); BurntSushi/toml lists unknown
  keys without their position.
- **Privileges:** the process runs as the invoking user; only privileged
  commands go through an elevation wrapper — auto-detected
  (`sudo` → `doas` → `run0`) or set in the configuration. Hooks and AI run
  unprivileged. Started as root, emergup runs the commands directly and turns
  AI off (PRIV-4).
- **Run directory:** each run writes its log, and later its failure report,
  in a directory of its own under the invoking user's state directory,
  `$XDG_STATE_HOME/emergup/runs/` (by default `~/.local/state/emergup/runs/`;
  root's is under `/root`). Writing there needs no elevation, and the user,
  like the AI backends that run as the user, reads the logs and reports
  without `sudo`; `/var/log/emergup/` would need root for every write.
- **CLI without a library:** subcommand dispatch, option parsing and the usage
  text are hand-written in `internal/cli`, so all of it is unit-tested;
  `cmd/emergup` holds only `os.Exit(cli.Main(ctx, …))`.
- **Interface:** a step-by-step CLI with confirmations and colours (honouring
  `NO_COLOR`), `--yes` for unattended runs, and subcommands (`run`, `news`,
  `config`, `version`, …). emergup asks, not emerge: it runs `--pretend`
  first and confirms itself, and never passes `--ask` (UPD-10).
- **AI:** pluggable backends behind one interface, off by default. Order:
  Claude Code CLI (`claude`) first, then the Anthropic API (official Go SDK,
  default model `claude-opus-5-5`), then a generic "prompt on stdin" command for
  any other LLM tool. Never run as root; the user sees what is sent first.
  The AI actions are keys of each question (explain, investigate, chat, and
  for the news do what they ask); emergup applies a proposal only once the
  user has confirmed the exact command or diff, and a chat hands over to
  Claude Code (9.0).
- **Tests:** unit tests with testify and fakes for every side effect;
  integration tests in Docker (`gentoo/stage3`), against a local test repository
  with synthetic ebuilds and news items so they are offline and deterministic.
- **Dependency bots:** Dependabot and Renovate both, on different days and hours
  (Europe/Rome): Renovate on Thursday from 12:00 to midnight, a half-day window
  so the hosted app's run lands inside it, for go.mod, the actions and the
  tool pins in the Makefile and the workflow; Dependabot on Saturday at 06:00
  for the Go modules and the actions. Updates are grouped (Dependabot one pull
  request per ecosystem, Renovate one for the actions and the tool pins), and
  the days are chosen so that the maintainer's repositories do not all open
  pull requests on the same day. Bot commits carry no sign-off: the DCO app
  exempts bots.
- **Repository:** public on GitHub, `OrbintSoft/emergup`, branch `master`;
  sponsors as for the other OrbintSoft repos (GitHub Sponsors, PayPal, Gentoo
  donations).
- **Branch protection:** the "Protect master" ruleset on the default branch,
  with no bypass: changes only through pull requests with every review thread
  resolved and the required checks passing (`make test` and `make lint` from
  GitHub Actions, `DCO` from the DCO app; the branch need not be up to date);
  no force push, no deletion.
- **Linters (CLAUDE.md rule 19):** `make lint` runs golangci-lint on Go,
  checkmake on the Makefile, markdownlint-cli2 on Markdown, yamllint on YAML,
  actionlint on the workflows, `go mod tidy -diff` on `go.mod`/`go.sum` and
  `renovate-config-validator --strict` on `renovate.json5` (the only JSON5
  file; no general JSON5 linter). TOML has no linter: the TOML files are
  emergup configuration files, which emergup's own strict loader checks
  (syntax, unknown keys, types, values), more than a generic TOML linter
  does. `make test` loads the example configuration and compares it with the
  defaults in the code; `make integration` loads the integration image's
  configuration and the fixtures of the integration tests, some of them
  broken on purpose, which a linter would reject. They are formatted by
  hand. hadolint lints the Dockerfile of the integration image (`make
  lint-docker`), run from its pinned image. The other files of that image
  have no linter: `visudo --check` checks the sudoers file when the image is
  built, and the one of the integration tests when a test installs it, and
  Portage reads the Portage files (make.conf, repos.conf, the set,
  the test repository's layout.conf and ebuilds) in every integration test,
  and its news item, a GLEP 42 text file, in the news tests. The
  instructions emergup sends to an AI are plain text files embedded in the
  binary, prose with no linter; the unit tests read them. The proposals
  the fake AI and the fake Claude Code of the integration tests answer
  with (JSON, and Claude Code's events, one JSON object a line) have no
  linter either, nor does the finding the fake API ends an investigation
  with, nor the merge the fake AI answers with: emergup's strict reading
  of a proposal, a finding or a merge reads them in the AI-7, AI-4, AI-14
  and AI-5 tests, which a broken one fails. Nor do the
  definitions of the tools
  of an investigation through the API (`internal/ai/investigate-tools.json`,
  JSON embedded in the binary): the unit tests compare what the API is sent
  with the file, and each schema with the input the tool decodes.
  pkgcheck is not used on the synthetic ebuilds: it needs the Gentoo tree and
  judges ebuilds meant for a real repository; nor on the stand-in eclass of
  the kernel tests (`kernel-install`), which Portage reads when a test
  installs the distribution kernel. The template of the kernel trees'
  Makefile (`files/Makefile.in`: the version, and stand-ins for the
  configuration targets) has no linter: checkmake judges a project's
  Makefile, and the kernel tests read the version and run the targets.
  The two C sources of the test
  library and program have no linter either: a few lines each, compiled by
  their ebuilds in the tests that need them. The shell scripts, the first
  being the hook of the integration tests, are linted by shellcheck (`make
  lint-shell`), run from its image pinned by digest like hadolint.

## Open questions

1. ~~**CLI library**~~ — answered: hand-written, see Decisions taken.
2. ~~**List merging across `config.d`**~~ — answered: lists add up like `USE`,
   see Decisions taken (CFG-5).
3. ~~**Where run logs and failure reports live**~~ — answered: in the
   invoking user's state directory, see Decisions taken.
4. ~~**emerge `--ask`**~~ — answered: `--pretend` first and emergup asks, see
   Decisions taken (UPD-10).
5. ~~**Running as root**~~ — answered: allowed, see Decisions taken (PRIV-4).
6. ~~**Applying AI fixes**~~ — answered: both, one per action. emergup
   applies a proposed command or diff after confirmation, and a chat hands
   over to Claude Code, see 9.0 (AI-4, AI-10).
7. ~~**`haskell-updater`**~~ — answered: no step for one ecosystem. It is
   run by a custom step (6.3), which can be optional: skipped with a notice
   when its program is not installed (UPD-4). The example configuration
   shows it.

---

## Phase 0 — Project definition  `[x]`

- [x] **0.1** Repository skeleton: README draft, LICENSE, COPYRIGHT, AUTHORS,
      CONTRIBUTING + DCO, CLAUDE.md, PLAN.md, docs/FEATURES.md, FUNDING.yml,
      `.gitignore` / `.gitattributes` / `.editorconfig`. No code. Landed as an
      initial commit plus one small PR per topic.
- [x] **0.2** Create the public GitHub repository, push the first commit; set the
      description and topics; enable the Sponsor button (repo settings).

## Phase 1 — Scaffolding and quality tooling  `[x]`

- [x] **1.1** `go.mod` (minimum Go and build toolchain), `cmd/emergup/main.go`
      and `internal/cli` with `emergup version` and `help` (CLI-1, CLI-2); SPDX
      headers; testify; a first `DEPENDENCIES.md`.
- [x] **1.2** Makefile (`build`, `test`, `race`, `vet`, `lint`, `fmt`, `check`,
      `install`/`uninstall` with `PREFIX`/`DESTDIR` for an ebuild, `help`), built
      with the `go.mod` toolchain; linters pinned and run with `go run`. checkmake
      passes with its defaults, so there is no `checkmake.ini`.
- [x] **1.3** `.golangci.yml` (starting from redo-backups'): every linter on, a
      few disabled with the reason; gofumpt as the formatter.
- [x] **1.4** markdownlint-cli2 (pinned, through `npx`) and yamllint (from
      `PATH`) wired into `make lint`, each with its configuration file.
- [x] **1.5** CI workflow running the Makefile targets: build, vet, test
      (race) and `make lint` (golangci-lint, `go mod tidy`, checkmake,
      actionlint, markdownlint-cli2, yamllint pinned there); DCO sign-off check
      on pull requests by the DCO GitHub App, required by the master ruleset.
- [x] **1.6** Dependabot (`.github/dependabot.yml`) and Renovate
      (`renovate.json5`, with custom managers for the tool pins) on different
      days and hours; the Renovate configuration is validated by
      `make lint-renovate`, part of `make lint` and so of CI. Renovate keeps
      the `go` line one Go release behind the latest and moves `toolchain` to
      the latest. Checked with a local `renovate --platform=local` dry run.
- [x] **1.7** `DEPENDENCIES.md` completed with the tooling, and
      `docs/DEVELOPMENT.md` (requirements, targets, layout, conventions,
      dependencies, pull requests).

## Phase 2 — Configuration  `[x]`  (CFG-*)

- [x] **2.1** Configuration schema as Go types, with generic defaults (CFG-2),
      in `internal/config`: elevation and the built-in steps of Phase 4.
      Hooks, news and AI add their sections in their phases.
- [x] **2.2** Loader: `config.toml` + `config.d/*.toml` in lexical order, lists
      merged like `USE` (CFG-1, CFG-5), through an `fs.FS` so tests use an
      in-memory file system. TOML read with go-toml/v2; durations and the
      named values (elevation method, live-rebuild mode) decode through
      `UnmarshalText`. Errors name the file; their line and key come in 2.3.
- [x] **2.3** Validation with file and line, unknown keys rejected (CFG-3).
      Every problem is a `config.Error` (`file:line:column: key: reason`);
      `Load` reports the problems of all the files and applies none of a file
      that has one. Besides the decoder's (unknown keys, types, syntax,
      invalid names and durations), it rejects an integer where a name or a
      duration is expected, an empty command or target, and an entry that is
      empty, a lone `-` or holds a space. Key positions come from go-toml's
      `unstable` parser, used only for that in `internal/config/keys.go`.
- [x] **2.4** `emergup config check` and `emergup config show` (CFG-3, CFG-4).
      `cli.Main` takes an `Env` (standard streams and the root file system);
      `config.Inspect` also returns the origin of every value and entry, which
      `config show` writes as a comment after each value. Its output reads
      back to the same configuration.
- [x] **2.5** Example configuration under `examples/etc/emergup/`: the main
      file shows every setting with its default, commented out, and two
      drop-ins hold the maintainer's choices (excluded packages, an
      always-synced overlay). A test loads them and checks that the main
      file, uncommented, gives exactly the defaults and shows every setting.

## Phase 3 — Core engine  `[x]`  (PRIV-*, UPD-2, UPD-6–8, UPD-11–15)

- [x] **3.1** Command runner interface (streamed output, tee to a log) and a fake
      for tests: `internal/runner` with three modes (stream to the terminal
      and the log, capture for parsing, terminal for interactive tools),
      through pipes rather than a pty; on Ctrl-C a command gets SIGTERM and
      30 seconds before SIGKILL (UPD-11); each Result has its duration, the
      base of the step times (UPD-12). The root context ends on SIGINT and
      SIGTERM. `runner/runnertest.Fake` scripts results for other tests.
- [x] **3.2** Elevation: auto-detection, configuration override, no-op as root
      (PRIV-1, PRIV-2, PRIV-4). `runner.Command.Root` marks a command that
      needs root; `elevation.Resolve` picks the prefix (none as root; `auto`
      tries sudo, doas, run0 in that order; a named method must be
      installed) through a small `System` interface, and `elevation.Runner`
      applies it. opendoas becomes the command itself, so it cannot be sent
      SIGTERM by unprivileged emergup; the terminal's Ctrl-C still reaches it.
- [x] **3.3** Terminal output and prompts: step headings, colours, confirmations,
      `--yes` (UPD-2, UPD-13, UPD-14). Two PRs: colours first, then the menu.
      - Colours are on when standard output is a terminal, `NO_COLOR` is unset
        or empty and `TERM` is not `dumb`. Each kind of output (heading,
        prompt, success, skip, failure, notice) has a key in `[colors]`
        (CFG-6), written as git writes its colours; the defaults use only the
        16 ANSI colours, which the terminal's theme remaps, so they suit light
        and dark themes alike. The key is `colors`, as in `NO_COLOR`,
        `--color` and git.
      - emerge gets `--color=y` with colours on and `--color=n` otherwise,
        since its output reaches the terminal through a pipe; the emerge
        command lines built in phase 4 add it. The runner strips escape
        sequences from what it copies to the log.
      - A confirmation is an action menu: Enter for the usual action, one key
        per action, `?` for the list, so later steps and the AI actions of 9.0
        add keys without changing it. A key is read on its own, without Enter
        (`golang.org/x/term`, raw mode only while the key is read); when
        standard input is not a terminal, a letter and Enter. The input
        pending from before the question is discarded first: commands run
        without standard input, so a key pressed during a long build would
        otherwise answer the next question. Ctrl-C and the end of the input
        abort, never take the usual action. `--yes` takes the usual action
        and says so; the flag itself comes with `run` in 3.4.
- [x] **3.4** Step model and pipeline: enable/disable, `--pretend`, final summary
      with the time of each step and of the run (UPD-3, UPD-6, UPD-7, UPD-12).
      Two PRs: the engine (`internal/pipeline`), then `emergup run`.
      - Each enabled step has a heading (`[2/6] update: update @world`), the
        question "Run this step?" (run it, skip it, abort the run), and an end
        line with its outcome and time. A failure stops the run; the
        diagnostics and the failure menu come in phases 8 and 9. A disabled
        step is neither announced nor asked about. The summary has a row per
        step: succeeded, skipped, failed, stopped (interrupted while it ran),
        disabled or not run, with its time and reason.
      - A step's time runs from its start to its end, without the question;
        the run's is the whole wall-clock time.
      - `--pretend` shows each enabled step and what it would run, asks
        nothing and runs nothing.
      - `run` exits with 0 when every step succeeded or was skipped, 1 when a
        step failed or the run could not start, 130 when it was stopped
        (Ctrl-C, the abort key, the end of the input, SIGTERM). The
        elevation is resolved before the first step (PRIV-2), and a run as
        root says so once (PRIV-4).
      - Until phase 4 the built-in steps are placeholders that run nothing
        and are skipped as "not available yet"; each phase-4 item replaces
        one, and 4.6 replaced the last. In phase 4 a step that confirms
        itself after its `--pretend` (update, depclean) replaces the
        pipeline's question with its own.
- [x] **3.5** Single-instance lock and run directory (UPD-8; open questions 3, 5).
      Two PRs: the lock, then the run directory.
      - The lock is per user: the file `run.lock` in the user's state
        directory, locked with `flock`. A system-wide lock (first an
        abstract Unix socket) needs a place every user can write, where any
        local user can take the lock and block the others' runs, root's
        crontab included, and where races, symlinks and the sticky bit have
        to be defended against. The kernel frees the lock when the process
        ends; the file is opened without following a symlink, must be a
        regular file of the user's, is never removed, and holds the pid of
        the run for the message of a second one. Only `run` takes it, not
        `--pretend`. Runs of different users are not kept apart; Portage's
        own locks keep the system consistent.
      - The state directory, and every directory above it, must belong to
        the user or root and be writable by nobody else, as OpenSSH's
        StrictModes asks of `~/.ssh`: then no other user can change anything
        along the path, and there is no window between a check and a use.
      - The run directory is `runs/<local time>/` under the state directory
        (0700), with `emergup.log` (0600): the whole transcript without
        colours. `[runs] keep` (10 by default, 0 keeps all) removes the
        oldest. `--pretend` creates none; without a usable state directory
        the run does not start.

## Phase 4 — Built-in steps: parity with the old script (MVP)  `[x]`

- [x] **4.1** Sync (`emerge --sync <repo>...`, configurable), per repository: a
      repository synced within the minimum interval is skipped, unless it is
      listed as always synced or `--force-sync` is given (SYNC-1–3). The last
      sync time is read from the repository on disk (git: `.git/FETCH_HEAD`,
      rsync: `metadata/timestamp.chk`), so syncs done outside emergup count
      and no state file is needed; other sync types are always synced.
      - The repositories come from `portageq repos_config /`, Portage's own
        view of `repos.conf`, run unprivileged: those with a `sync-type` and
        `auto-sync` on, which `emerge --sync` would sync, and every
        `always-sync` one, `auto-sync = no` or not; an `always-sync` name that
        is no repository gets a notice.
      - rsync and webrsync give their snapshot time in
        `metadata/timestamp.chk` (or its modification time); git the
        modification time of `.git/FETCH_HEAD`.
      - The repositories due are synced with one `emerge --sync`, elevated,
        so the post-sync hooks run once; it gets `--color=y` or `--color=n`
        as emergup's own output. A row says what is done with each
        repository; with none due the step is skipped.
- [x] **4.2** `@world` update with configurable options and exclusions, each
      passed as `--exclude`; `--pretend` first, then emergup's confirmation
      (EXC-1, UPD-10).
      - The pretend runs unprivileged, as it changes nothing; its output is
        shown as it comes and read for "Total: 0 packages", which skips the
        step. A failed pretend (conflicts, blockers) fails the step, its
        output on the terminal and in the log.
      - The step asks itself, after the pretend: update, skip the update or
        abort the run; `--yes` goes ahead. The pipeline does not ask its
        own question of a step that confirms itself, and a step can stop
        the run. The real command is elevated.
      - `emergup run --pretend` shows both command lines without running
        emerge, so it stays fast.
      - A `make.conf` that only root can read (binhost credentials) would
        show the unprivileged pretend another configuration than the real
        run's; no option for it yet.
- [x] **4.3** Live-package rebuild by mode (UPD-4, UPD-9): `smart`
      (smart-live-rebuild), `interval` (live packages of `@live-rebuild` whose
      `BUILD_TIME` in the Portage database is older than the interval, rebuilt
      `--oneshot`; no state file), `always`, `auto`.
      - The live packages are those of `@live-rebuild`: the installed
        packages with `live` in `PROPERTIES`, read from the database
        `portageq vdb_path` names, with their `BUILD_TIME`.
      - `interval` and `always` rebuild them with one elevated `emerge
        --oneshot =cat/pkg-version …`, the exact versions so that no other
        version is picked; a row says what is done with each. `smart` runs
        smart-live-rebuild, elevated, which checks the upstreams itself;
        not installed, the step is skipped with a notice. `auto` is `smart`
        when it is installed and `interval` otherwise, and says so.
      - The pipeline asks "Run this step?" as for any step: only the
        `@world` update and the depclean show a pretend first.
- [x] **4.4** Preserved-library rebuild, only when needed; `haskell-updater`
      (UPD-5; open question 7).
      - The preserved libraries come from `portageq list_preserved_libs /`,
        unprivileged; with none, the step is skipped without a question.
        Otherwise a row names each one, the step asks itself (rebuild,
        skip, abort the run) and runs `emerge @preserved-rebuild`, elevated.
      - With nothing to do the step skips without asking, so it confirms
        itself; `haskell-updater` is not a built-in step (open question 7).
- [x] **4.5** Config-file updates delegated to `dispatch-conf` (ETC-3).
      - The pending files (`._cfg????_*`) are looked for under
        `CONFIG_PROTECT`, as `portageq envvar` gives it, by one elevated and
        read-only `find`: several directories of `/etc` can be read by root
        alone, and an unprivileged scan would miss the files in them. The
        results are filtered as Portage does (next to a protected file with
        its name, not under `CONFIG_PROTECT_MASK`, not `~` or `.bak`).
      - With none the step is skipped without a question. Otherwise a row
        names each file it would replace (ETC-1), the step asks, and runs
        the tool elevated and attached to the terminal, since it reads the
        user's keys. With `--yes` the interactive tool cannot run, so the
        step is skipped and says to run it; `--pretend` elevates nothing.
- [x] **4.6** Depclean, `--pretend` first (UPD-10).
      - As the update: the pretend runs unprivileged, shown as it comes and
        read for "Number to remove: 0", which skips the step without a
        question; then the step asks (remove them, skip the depclean, abort
        the run) and runs the depclean elevated. `--yes` goes ahead, as
        UPD-10 says; emerge itself refuses a depclean whose dependencies it
        cannot resolve, which fails the step at the pretend.
- [x] **4.7** Held-back report for excluded packages (EXC-2).
      - Once the update has updated, or had nothing to update, the excluded
        entries are checked with one unprivileged `emerge --pretend --update
        --nodeps`, not shown: a line with `U` (not a downgrade) or a new
        slot (`NS`) is a package held back; a new install (`N`) is an
        excluded package that is not installed. Entries with a wildcard,
        which emerge refuses there, are named as not checked.
      - A step can leave notes, which the pipeline writes after the rows of
        the summary: "2 excluded packages have an update:" and a row for
        each. A failed check is a note, not a failure of the update.
- [x] **4.8** First tagged pre-release `v0.1.0`.
      - The README gets its badges, as the other OrbintSoft repositories have
        them: CI, release, coverage, licence and sponsor. The release and
        coverage badges need their workflows (coverage published to a branch
        of its own, as in redo-backups).
      - Releases are cut by hand, by pushing a tag `vX.Y.Z`: unlike
        redo-backups, which tags every change, each emergup release bumps the
        ebuild. The release workflow reuses the CI workflow as its gate, then
        `make dist` and `gh release create`; `0.x` is a pre-release. No
        GoReleaser: no deb, rpm or snap for a Gentoo tool.
      - `make dist` builds static binaries for linux amd64 and arm64 (`-s -w`,
        the version stamped) with the documents, the vendored modules for an
        offline package build (`<name>-<version>/vendor`, where the tag's
        source archive unpacks), and `SHA256SUMS`, with GNU tar options that
        make the archives the same on every machine.
      - The coverage workflow publishes a shields.io endpoint file on the
        orphan `badges` branch, as redo-backups does.
      - The tag itself is pushed with the maintainer's approval. `v0.1.0` was
        published on 2026-11-24: a pre-release with the two archives, the
        vendored modules and `SHA256SUMS`.
      - Releases by hand gave way to automatic ones in 12.0.
- [x] **4.9** Ebuild `app-portage/emergup` in the orbintsoft overlay
      (`orbintsoft-ebuild` repository), from `v0.1.0` on: the tool is
      packaged as soon as it can be used, and each pre-release bumps it.
      - `app-portage/emergup-0.1.0` (EAPI 9, `go-module`): the tag's source
        and the release's vendored modules, so the build is offline; built,
        tested and installed through the Makefile with `GOTOOLCHAIN=local`;
        the commented example as `/etc/emergup/config.toml`; `~amd64`. Its
        `src_test` passes in the Portage sandbox.
      - `BDEPEND` must name the go line of go.mod as it is written
        (`>=dev-lang/go-1.26.0:=`): go-module's EAPI 9 check dies otherwise,
        so a release that moves the go line moves it in the ebuild too.
- [x] **4.10** An excluded package that emerge cannot resolve does not hide
      the others (EXC-2). Seen in a run: every ebuild of one excluded
      package was masked, so the one `emerge --pretend` of the check exited
      with status 1, and no excluded package was checked. Such a package is
      named as not checked, with why, and the others are still checked.
      - The check is still one `emerge --pretend`, as fast as before when
        it succeeds. When it exits with a status other than 0, each
        excluded package is checked on its own: those with an update are
        listed as before, and those whose check fails get the note
        "excluded packages that emerge could not check for an update:",
        a row each. Why is in the log, where emerge says it: on its
        standard output for a package whose every ebuild is masked, on
        its standard error for one no longer in the tree.
      - A check that cannot start at all, emerge missing, stays the one
        note "could not check the excluded packages for an update".
      - Built: the update step checks the excluded packages together, then
        each on its own when that fails, a lone one not a second time. In
        the integration tests, a package excluded that is not in the tree
        is named, and the other one's update is listed. EXC-2 is done
        again.

## Phase 5 — Docker integration tests  `[x]`

- [x] **5.1** Harness: `gentoo/stage3` image (digest pinned, tracked by Renovate),
      local test repository with synthetic ebuilds and news, `make integration`.
      - The image (test/integration/image) is a `gentoo/stage3:amd64-openrc`
        with the tree of `gentoo/portage`, both pinned by dated tag and
        digest; Renovate bumps them together, Dependabot too. sudo comes
        from the binary host; `tester` may use it without a password.
      - The test repository `emergup-test` syncs with rsync from
        `file:///srv/emergup-test`, inside the image: the containers run
        with no network, and the Gentoo tree has `auto-sync = no`. News
        items join it with the tests that need them.
      - The image's emergup configuration updates `@emergup-test`, and every
        stage3 package is in the world set, so no test updates or removes a
        stage3 package. `emerge --depclean <atoms>` cannot restrict the
        depclean instead: it removes a named package even from the world
        set.
      - Go tests behind the `integration` build tag, one container each,
        named after the feature id (`TestUPD6_…`); `make integration`
        builds a static binary stamped `0.0.0-integration`, the image and
        runs them, `INTEGRATION_RUN` picks some. The first ones cover CLI-1
        and UPD-6; UPD-6 found the preserved-library query failing for a
        user outside the portage group, fixed in its own change.
- [x] **5.2** Integration tests for the Phase 2–4 features, each naming its id.
      - Configuration and command line: CLI-2, CLI-3 (status 130 at a
        question), CFG-1–6. The configuration files of a test are fixtures
        in test/integration/testdata, installed owned by root; the colours
        are checked on a terminal (`docker exec --tty`).
      - Sync: SYNC-1–3, each run with the sync alone. Portage cancels an
        rsync sync whose upstream timestamp has not changed ("already
        current"), so a test publishes a snapshot with a newer timestamp,
        and a file a sync brings shows whether one ran; a sync done with
        emerge before the run counts as a recent one.
      - Update, exclusions, live packages: UPD-4, UPD-9 (interval and
        always), UPD-10 (the update), EXC-1, EXC-2. Snapshots bring
        synthetic ebuilds (an upgrade, an excluded package, a live one with
        `PROPERTIES="live"`); an old build is an old `BUILD_TIME` in the
        Portage database. The smart mode itself needs smart-live-rebuild,
        which the image does not have.
      - Preserved libraries, configuration files, depclean: UPD-5, ETC-1,
        ETC-3, UPD-10 (the depclean). A library whose soname changes
        between versions, and a program linked against it without a slot
        operator, give Portage a library to preserve. A configuration file
        edited before its package is updated leaves a `._cfg0000_` file;
        dispatch-conf waits for keys, so the delegation is tested with
        `etc-update --automode -5`.
      - Privileges, lock, summary, colours, log: PRIV-2, PRIV-4, UPD-7,
        UPD-8, UPD-12, UPD-13, UPD-15. sudo is the image's only elevation
        tool: a test takes it off the PATH for a run without one, and for a
        run as root, which needs none; doas set by name stands for a method
        that is not installed. The lock is held by a run that waits at its
        first question, its input left open. A version of a test package
        that fails to build gives a failed step, and emerge's own colours
        are checked on the packages of the test repository.
      - The run itself: UPD-1, UPD-2, UPD-3, UPD-14. A key read without
        Enter needs a terminal whose keys the test presses: the test opens a
        pseudo-terminal for `docker exec --tty`. A key pressed while the
        update's pretend runs shows that the keys typed before a question
        are ignored.
- [x] **5.3** CI job for the integration suite.
      - The integration workflow runs `make integration` on every push to
        `master`, on demand, and on the pull requests that change the Go
        code, `go.mod`, the Makefile or test/integration. A check that runs
        only on some pull requests cannot be required by the ruleset (it
        would wait forever on the others), so it is not.
- [x] **5.4** A command that waits for the end of its input no longer
      hangs the suite. Seen twice in CI (2026-12-01, 2026-12-03): a run
      waiting at a question for the end of its input, which never came,
      until the suite's 30-minute timeout, with no result for the other
      tests. emergup reads it right; `docker exec --interactive` sometimes
      does not end the standard input it passes on when the host is busy:
      reproduced locally once in 3360 runs, 8 containers in parallel,
      and never in as many runs without it.
      - A command run with all its input at once no longer gets it
        through docker: `emergup-test-input`, a script of the image, runs
        it with the input on a pipe inside the container; with no input,
        its standard input is `/dev/null`. The runs in the background
        and on a terminal, whose input stays open while they go on, keep
        docker's, under their own timeouts.
      - Each container command gets 5 minutes; one that does not end
        fails its test, with what it printed.

From here on, every feature lands with its integration test.

## Phase 6 — Hooks and custom steps  `[x]`  (HOOK-*, PRIV-3, PRIV-5, PRIV-6, UPD-16)

This phase also brings what the old script still does and phase 4 left out:
`haskell-updater` after the preserved-library rebuild (6.3), the user's
editor in `dispatch-conf`, which the script kept with `sudo -E` (6.6), and the
live packages to rebuild shown before they are (6.7); and, new, a backup
check before the run (6.2, 6.4).

- [x] **6.1** Hooks before/after the run and each step, with context in the
      environment (HOOK-1, HOOK-4).
      - A hook is a named table, `[hooks.<name>]`, with `at`
        (`before-run`, `after-run`, `before-<step>`, `after-<step>`), its
        `command` and `on-failure` (`stop`, the default, or `continue`).
        Named tables let a drop-in add a hook, or turn one off with
        `enabled = false`, without repeating the others: an array of tables
        would be replaced as a whole. Hooks at the same place run in the
        order of their names, as the drop-ins are read.
      - A step's hooks run when the run reaches it, before its question,
        even if the step is then skipped: the same place for every step,
        update and depclean too, which ask after their own pretend.
      - A hook runs as the invoking user (PRIV-3), without a question; its
        output is shown and logged like a step's.
      - The hooks before a place stop at the first that fails; every hook
        after a place runs, whatever an earlier one did. A step whose hooks
        before it fail is not run and runs no hook after it; a hook after a
        step that fails keeps the step's status and stops the next steps.
        The summary lists the hooks that failed.
      - A hook's place is checked as a value of its own rather than decoded
        by a text unmarshaler: go-toml hands the raw text of an integer to
        one and returns its error without a position, which would hide the
        other problems of the file.
- [x] **6.2** Check hooks with an optional remedy and re-check (HOOK-2).
      - A check is a hook with `on-failure = "ask"`, and `remedy` its
        optional remedy. A failed check asks: run the remedy and check
        again, go on without it, or abort the run; Enter, and `--yes`, run
        the remedy, `--yes` only once, so that a remedy that does not help
        cannot loop. Without a remedy the question offers only to go on or
        abort, and abort is the usual action: an unattended run does not go
        on past a failed check.
      - Aborting at a check fails the run rather than stopping it: the
        check failed and nobody overrode it, which is a failure of the run,
        and the hooks after the run, a notification say, still run. Ctrl-C
        at the question stops the run, as anywhere.
      - The check runs as the invoking user; the remedy can be configured to
        be elevated (`remedy-elevated`), as a backup tool must, and so can a
        hook's own command (`elevated`) (PRIV-3).
- [x] **6.3** Custom steps (HOOK-3).
      - A custom step is a named table, `[custom-steps.<name>]`, with
        `after` (a built-in step), its `command`, an optional `title`, and
        `elevated` and `optional`; as for hooks, a drop-in adds one or turns
        one off by name. Its name is not that of a built-in step nor `run`,
        so that a hook can name it (`before-<name>`).
      - Custom steps go after a built-in step only, those after the same
        one in the order of their names: an order that needs no check for
        cycles, as custom steps after custom steps would.
      - A custom step whose command fails fails the run, as a built-in step
        does; it has no `on-failure`.
      - A custom step can be optional: when its program is not installed it
        is skipped with a notice instead of failing (UPD-4). The example
        configuration has one that runs `haskell-updater` after the
        preserved-library rebuild; nothing in emergup is specific to one
        language's tools. A program is installed when it is found as the
        invoking user would start it, on their `PATH`. An optional step
        whose program is missing is skipped without its question, as there
        is nothing to run; a custom step that is not optional fails then,
        so that a mistyped program does not go unnoticed.
      - A custom step runs as the invoking user unless it is configured to be
        elevated (PRIV-3), as `haskell-updater` must be. The example runs
        `haskell-updater --quiet -- --verbose`: emergup asks before the step,
        so the options of emerge have no `--ask`.
- [x] **6.4** The exit statuses for which a check offers its remedy (HOOK-2).
      - `remedy-status` lists them, from 1 to 255; without it any failure
        offers the remedy, as before. A check that fails otherwise, with
        another status, without starting or killed by a signal, says that
        its remedy is not for that failure and asks only whether to go on
        or abort; Enter and `--yes` abort, as for a check without a remedy.
        After the remedy the check runs again under the same rule. A backup
        check thus tells "the backup is too old", which the backup fixes,
        from "the backup disk is missing", which the backup would make
        worse by writing onto the root filesystem. The check alone cannot
        prevent that: its failure is what offers the remedy.
      - The list belongs to a check with a remedy. Empty, the default, any
        failure offers the remedy: `config show` writes the empty list and
        reads it back, and a drop-in sets it to bring the default back. A
        later file that sets it replaces it, as it does `command` and
        `remedy`: it is a value of the hook, not a list of entries added up
        like `USE`.
      - `--pretend` names the statuses: "if it fails with exit status 1,
        offers to run …; otherwise asks whether to go on".
      - What a check checks is the business of its command: emergup knows
        no backup format nor where a backup is, and the maximum age of a
        backup is an argument of the check. No `[backup]` section either:
        without a check of its own, it would be a check hook under another
        name. A backup tool can have the check itself (redo-backup is to get
        `redo-backup check`, with an exit status for "too old" and another
        for "destination missing"); otherwise the user writes a script.
      - The example configuration shows a backup check before the run, with
        the backup tool as its remedy, elevated, and `remedy-status`;
        emergup ships no script for it.
- [x] **6.5** Hooks that run only when someone answers the questions
      (HOOK-5).
      - `interactive-only = true` skips the hook when the run answers the
        questions by itself, under `--yes` and in the unattended runs of
        phase 14: a notice at its place, on the terminal and so in the log,
        and the run goes on as if the hook had passed. A hook skipped so has
        not failed, and the summary does not list it.
      - `remedy-interactive-only = true` keeps a check running but offers
        its remedy only when someone answers: under `--yes` a failure says
        so and aborts the run, as for a check without a remedy. It needs a
        remedy, as `remedy-elevated` does.
      - A backup is long: an unattended run may rather skip its check, or
        fail and leave the backup to the user, than start one. Both are
        the user's choice; by default a hook runs, and `--yes` runs a
        check's remedy once, as before.
      - `--pretend` says what each hook would do under `--yes`.
- [x] **6.6** The environment of the commands run as root (PRIV-5): an
      `[elevation]` list of variables to keep, such as `EDITOR`, so that
      `dispatch-conf` edits with the user's editor. sudo keeps them with
      `--preserve-env=…`, which the sudoers rule must allow (a rule for
      `ALL` does), run0 with `--setenv=…`; doas has no such option, and
      emergup says that `doas.conf` must keep them.
      - `keep-env` is a list of entries, added up across files like `USE`
        (CFG-5), and empty by default: a sudo rule for some commands only,
        without `SETENV`, refuses `--preserve-env`, and every command run
        as root would fail. The example configuration keeps `EDITOR` and
        `VISUAL`. A name that is not a variable name is rejected, since a
        comma would split sudo's list.
      - run0 gets `--setenv=NAME=value` for each variable that is set; as
        root, emergup needs nothing, the environment being its own.
      - With doas, the notice comes once, at the start of the run, when
        there are variables to keep.
      - The `EMERGUP_*` variables of a hook or a remedy run as root (HOOK-4)
        are kept the same way, always: HOOK-4 promises them, and a sudo
        rule for a hook's command alone needs `SETENV` for them.
- [x] **6.7** The live packages listed before their rebuild in the smart mode
      (UPD-16): `smart-live-rebuild --pretend` first, then the question,
      then the rebuild.
      - `smart-live-rebuild --pretend` runs as root, as smart-live-rebuild
        itself did: it updates the clones of the live packages'
        repositories. Its progress is shown; its standard output, one
        package per line (`app-misc/foo:0`), is the list.
      - The packages listed are rebuilt with the step's `command`
        (`emerge --oneshot`), as root, so that the upstreams are not checked
        a second time, as smart-live-rebuild would do. `smart-command` now
        only lists: emergup adds `--pretend` after its program. What it
        gives after `--` still reaches smart-live-rebuild, which reads a
        package name there as a filter; emerge's own options belong in
        `command`.
      - Every mode lists first, then asks, as the preserved-library rebuild
        does: a row per package, then "Rebuild them?" (rebuild, skip,
        abort); with nothing to rebuild, or smart-live-rebuild not
        installed, the step is skipped without a question. The pipeline's
        own question goes, in the interval and always modes too.
      - A live package is never installed from a binary package, which
        would be an old build: the rebuild gets `--usepkg-exclude-live=y`
        in every mode. smart-live-rebuild passes `--getbinpkg=n
        --usepkg-exclude` with the packages instead, but emerge refuses
        the versioned atoms of the interval and always modes there.
      - `emergup run --pretend` runs nothing: it says that the step would
        run `smart-live-rebuild --pretend`, then emerge with the packages
        it lists.
- [x] **6.8** An elevation that fails is not the failure of its command
      (PRIV-6, HOOK-2). Seen in a run: a remedy longer than sudo's cached
      credentials, then the check again, whose password nobody typed in
      time; sudo's exit status 1, which the check lists as one its remedy
      fixes, was taken for the check's, and the remedy offered again.
      - With sudo, `sudo -v` runs before each command run as root, as a
        command of its own. When it fails the command did not run, and
        emergup asks "Type the sudo password again to go on? [Y/n/?]",
        which waits for a user who was away when sudo asked: Enter tries
        again, and sudo asks for the password once more. Otherwise, and
        under `--yes`, the command counts as one that could not start; a
        check does not offer its remedy for it, whatever exit statuses it
        lists, so Enter aborts there.
      - `[elevation] validate`, true by default, turns it off: for sudoers
        rules with `NOPASSWD` for some commands only, besides a rule for
        `ALL` with a password, which `sudo -v` asks for (an unattended run
        would fail), or for `timestamp_timeout=0` (two passwords each
        time).
      - doas and run0 cannot authenticate without running a command:
        nothing changes for them, and PRIV-6 says so.
      - Not done: keeping sudo's credentials alive in the background for
        the whole run, which would leave root without a password for
        hours.
      - Built: `elevation.Runner` runs `sudo -v` and asks its `Retry`,
        failing with `elevation.ErrNotAuthenticated`; the pipeline's check
        withholds its remedy for it; the cli asks whether to type the
        password again, and the end of the input there cancels the
        command's context, as Ctrl-C would.
        `emergup news` now says it is stopped, not failed, when it is
        stopped during the read. In the tests, a sudoers rule that needs a
        password, which no terminal reads. PRIV-6 is done, HOOK-2 done
        again.
- [x] **6.9** After a remedy that succeeded, a check that fails again does
      not offer the remedy as the usual action (HOOK-2): a new action
      checks again without it, and Enter takes that one, so that a long
      remedy, such as a backup just made, is not started a second time by
      Enter. The remedy stays among the keys.
      - After a remedy that succeeded, exit status 0, a check that fails
        again with a failure its remedy is for asks "Check again?
        [C/y/g/a/?]": `c` checks again without the remedy; `y`, `g` and
        `a` are as before. It asks so again while the check fails and the
        last remedy succeeded.
      - After a remedy that failed, the question stays "Run the remedy and
        check again?", Enter running it again. A failure the remedy is not
        for asks, as before, only whether to go on or abort.
      - `--yes` is unchanged: the remedy runs once, and a check that fails
        again after it fails the run.
      - Built: the check's question offers nothing, its remedy, or checking
        again first, as its last remedy went; the remedy says whether it
        succeeded. A test now stops the run during a remedy, which does not
        start the check again. In the integration tests, the remedy that
        does not help checks again on Enter. HOOK-2 is done again.

## Phase 7 — News  `[x]`  (NEWS-*)

- [x] **7.1** Show unread news after the sync and confirm before updating (NEWS-1).
      - A built-in step of its own, `news`, between the sync and the
        update, as UPD-1 lists them: `[steps.news]` with `enabled` and
        `command`, hooks before and after it, a row in the summary. It
        runs whether or not the sync synced anything: the news Portage
        found relevant at an earlier sync are still unread.
      - Portage decides which items are relevant at every sync and lists
        the unread ones in `/var/lib/gentoo/news/news-<repo>.unread`,
        readable by everyone. emergup reads those lists for the
        repositories `portageq repos_config` names, and the title and
        date of each item from the repository's `metadata/news`, in the
        language eselect would choose (`LC_ALL` or `LANG`, then `en`).
        Reading the files rather than eselect's output gives the list as
        data, unit-tested on an in-memory file system, without eselect's
        format or its titles cut to the terminal's width.
      - With no unread item the step is skipped without a question.
        Otherwise a row names each one, and the step asks: read them (the
        usual action), go on leaving them unread, or abort the run.
      - Reading runs `command`, `eselect news read new` by default, which
        shows the items, in the log too, and marks them read. Marking
        writes `/var/lib/gentoo/news`, which root and the `portage` group
        can write: the command runs as the invoking user when they can
        write it, elevated otherwise.
      - After reading, the step asks whether to go on with the run (go
        on, abort): a news item often asks for actions before the update,
        which the user takes at that question; in phase 9 the AI can take
        them (AI-7).
      - With `--yes` the rows are listed and the items left unread, with
        a notice, and the run goes on: nobody would read them. Whether an
        unattended run should rather stop on news belongs to phase 14.
      - `--pretend` lists the unread items, which only reads files, and
        says what it would run, and as whom.
- [x] **7.2** `emergup news` (NEWS-2).
      - The news step on its own, for the news a run left unread, under
        `--yes` above all: the same rows, then "Read them?" with two
        answers, read them (the usual action) or quit leaving them
        unread. There is no run to go on with, so no second question.
        With nothing unread it says so and exits.
      - Reading runs `[steps.news] command`, even when the step is
        disabled for runs, and as the step does: as the invoking user
        when they can write `/var/lib/gentoo/news`, elevated otherwise.
        The elevation method is resolved only then, so that a member of
        the `portage` group without sudo can read them; a user who would
        need one and has none is told so after the rows, without the
        question. Started as root, it says so once, as a run does
        (PRIV-4).
      - `--all` lists every item, those already read marked `(read)`
        after their title, and asks nothing: the history of the news
        without root. Reading an old item again stays with `eselect news
        read`, and so does marking items read without reading them.
      - It reads the configuration as a run does (the elevation method,
        the variables to keep, the colours, the news command), and keeps
        no run directory, no log and no lock, as `config check`: it
        changes only Portage's record of the news read.
      - Exit status 0; 1 when the configuration has a problem or the
        items cannot be listed or read; 130 for Ctrl-C or the end of the
        input at the question (CLI-3).

## Phase 8 — Failure diagnostics  `[x]`  (DIAG-*)

- [x] **8.1** Detect the failed package and collect the failure report (DIAG-1).
      - The report is a directory of the run directory, `failure/`, a
        file each: a summary (the step, its command, how it ended, each
        failed package with its phase and the path of its build log),
        the step's output, and for each failed package its build log,
        `emerge --info '=cpv::repo'` and `emerge -pqv '=cpv::repo'`, the
        separate attachments Portage's own message and a Gentoo bug
        report ask for.
      - Every failed step gets one, built-in or custom: the command and
        its output always, the package parts when emerge names failed
        packages; a sync that cannot reach its mirror has only the
        first. A failed hook gets none: its output is in the log, and it
        is the user's own command. The run stops at the first failure,
        so a run has one report at most.
      - The output of a step is watched as it streams, not kept: the
        report has its last 1000 lines, without colours, and the run log
        everything. In it emerge names each package that failed, `>>>
        Failed to emerge <cpv>, Log file:` and the path of its log on the
        next line, and the phase that failed, `* ERROR: <cpv>::<repo>
        failed (<phase> phase):`; with `--keep-going` there can be
        several. The colours are taken off first: the ebuild's own
        messages keep theirs even with `--color=n`.
      - Portage's build directory is `0700` and `build.log` `0660`, both
        of the portage user: neither the invoking user nor the portage
        group can read the log. It is read by an elevated read-only
        command, through the configured method, whose output goes
        straight to the report's file, written as the invoking user, so
        that a large log is never held in memory. A log that Portage
        compressed is copied as it is.
      - `emerge --info` and `emerge -pqv` run unprivileged: they change
        nothing.
      - What cannot be collected (a log already removed, a missing
        elevation, a query that fails) is said in the summary and as a
        notice; it does not fail the run a second time.
      - `--pretend` writes no report, having no run directory; a run
        under `--yes` writes one, where nobody is there to see the
        failure.
- [x] **8.2** Print where the report is (DIAG-2).
      - The end of a run that failed says where the report is, just
        before where its log is, which stays the last line.

## Phase 9 — AI assistance  `[x]`  (AI-*)

- [x] **9.0** Interaction design, written into docs/FEATURES.md (UPD-17,
      AI-1 to AI-12) and decided with the maintainer on 2026-11-28:
      - The AI actions are keys of the question they belong to, the menu of
        3.3 (AI-8): `e` explains, with one request and no tools, its answer
        streamed, then the same question again; `i` investigates, with a
        read-only agent that ends with a diagnosis and a proposed fix; `c`
        chats, in an interactive Claude Code session started with the
        question's material, after which the question comes back; `d` does
        what the news items ask. Each is offered only where it applies and
        when the backend supports it: explain with every backend,
        investigate with Claude Code and the API, chat with Claude Code
        only. With AI off, as root (PRIV-4) or under `--yes` the questions
        are those of today.
      - What is sent (AI-2): the question's own material and a short system
        profile (architecture, profile, Portage version); the installed
        packages and the full `emerge --info` only when the user adds them on
        the screen that says what will be sent. An investigation's screen
        also says what the agent may do: read the files the user can read,
        and run the read-only commands of the configuration. One
        confirmation covers the investigation; anything else the agent
        tries is refused, not asked (AI-4).
      - One conversation per question, shared by its AI actions (AI-9): with
        Claude Code, `claude -p --session-id <uuid>`, then `--resume <uuid>`,
        so a chat goes on from an explanation. The API backend keeps the
        messages; the command backend is sent the material again.
      - Applying (open question 6): both, one per action. A proposal, such as
        an investigation's fix, the news' commands or a merged config file,
        is the exact command or diff, applied by emergup, elevated when it
        needs root, only after the user confirms it (AI-4, AI-7, AI-5). In a
        chat, Claude Code's own permission prompts and the elevation confirm
        each command, and emergup applies nothing (AI-10).
      - Decision points: the news questions, explained against the installed
        packages if the user adds them, and `d` after reading them (AI-3,
        AI-7); the update's and the depclean's plans (AI-12); a failed step
        (AI-4); each pending config file, in phase 10 (AI-5).
      - A failed step asks what to do with AI on or off (UPD-17): `r` runs it
        again, `s` goes on with the next step, `a` aborts. No usual action,
        so Enter is not an answer; under `--yes` the run ends, as today. A
        run can then have several failures, each with its report (`failure`,
        `failure-2`, …), all listed at the end.
      - Setup (AI-11): AI stays off until the user enables it (AI-1), and
        `emergup config ai` helps: it detects Claude Code for the invoking
        user (`claude` on `PATH`, logged in according to `claude auth
        status`), shows the drop-in it would write in
        `/etc/emergup/config.d/` and writes it through elevation after
        confirmation; `emergup config check` mentions it when Claude Code is
        found and AI is off. The configuration is system-wide while Claude
        Code is per user, so a user without it gets no AI actions. Any other
        AI tool is configured by hand with the generic command backend;
        further backends behind the interface are welcome as contributions,
        Claude Code being the reference one. The ebuild names
        `dev-util/claude-code` with `optfeature`.
      - Claude Code 2.1, measured: `-p` with `--output-format stream-json
        --include-partial-messages` streams the answer; `--session-id` and
        `--resume` name and continue a session, interactive or not;
        `--tools`, `--allowedTools`, `--disallowedTools` and
        `--permission-mode` restrict what it may do; `--append-system-prompt`
        adds emergup's instructions; `claude auth status` says whether it is
        logged in.
- [x] **9.1** The question after a failed step, without AI (UPD-17): a
      question without a usual action in the menu; running the step again
      calls it again, without its question and its hooks before, so a step
      that asks its own question asks it again; the hooks after it run once
      it has ended, and its time is that of all its runs; each failure has
      its own report, and the end of the run lists them (DIAG-2). `a` ends
      the run as a failure, as `--yes` does (exit status 1, the hooks after
      the run run), decided with the maintainer; Ctrl-C and the end of the
      input still stop it (130). HOOK-1 and HOOK-3 say what changes for the
      hooks and the custom steps. `ui.Menu.Choose` asks a question without a
      usual action, and returns `ErrNoUsualAction` under `--yes`; the
      pipeline asks "Run this step again?" after each failure, and the cli
      numbers the reports. The runner tests' child that waits for a signal
      gives up after a minute, so none outlives a test binary that died.
- [x] **9.2** Backend interface and configuration, with the generic command
      backend (9.8, moved here) and `e` at the question after a failed step,
      so that AI works end to end; decided with the maintainer on 2026-11-28
      (AI-1, AI-2, AI-4 in part, AI-6, AI-8):
      - `[ai] backend` chooses (`none` by default, `command`), and each
        backend has a table of its own: `[ai.command] command`.
      - The screen of what will be sent (AI-2): a line for each part with
        its size, then `y` sends, `v` shows all of it, `p` adds the
        installed packages, `i` adds `emerge --info`, `n` sends nothing;
        before every request. The system profile is the line of
        `emerge --version`; the installed packages come from the package
        database, `emerge --info` runs unprivileged.
      - emergup's instructions to the AI are a file of their own, embedded
        in the binary.
      - The command runs as the invoking user, the request on its standard
        input (the runner gets a standard input for a command), its
        standard output the answer, shown and logged as it comes; then the
        question again.
      - No AI action as root (PRIV-4), under `--yes`, or with `none`.
      - Built: `internal/ai` (the request and its parts, the command
        backend, the profile and the extras, the screen), `e` at the
        question after a failed step, its material the summary and the
        output of the report just written, kept in memory as they are
        written; the installed packages through `steps.InstalledPackages`.
        AI-1, AI-4 and AI-8 are partial until the other backends and
        actions; AI-2 and AI-6 hold for every request.
- [x] **9.3** Claude Code backend (AI-1, AI-8, AI-9, AI-10), decided with the
      maintainer on 2026-11-28:
      - `[ai] backend = "claude-code"`, `[ai.claude-code] command`, by
        default `["claude", "--safe-mode"]`: a model or other options go
        among its arguments. Measured on a minimal request: Claude Code's
        system prompt with a user's customizations cached 66,860 tokens
        ($0.53); with `--safe-mode`, 1,649 ($0.013). The maintainer chose
        `--safe-mode` by default; `--resume` gets it too.
      - `e` runs `claude -p --output-format stream-json
        --include-partial-messages --verbose --tools ""`, the request on
        its standard input: one request without tools; each piece of text
        of the answer is shown and logged as it arrives, and the last event
        says whether it failed.
      - One session per question: the first request has `--session-id`, a
        new UUID, the next ones `--resume` it. Claude Code runs in
        emergup's state directory, since it keeps sessions per directory:
        a stable one, trusted once, with the run directories beneath.
      - `c` opens `claude --resume <session>` on the terminal; with nothing
        sent yet, it first sends the material as a turn of the session,
        after the screen of AI-2, and shows that explanation. The material
        never goes on a command line.
      - Built: `ai.ClaudeCode`, whose decoder shows the text of the
        `stream_event` deltas and reads the `result` event, the whole
        `assistant` message left aside; `ai.Conversation`, one for each
        failure; `Env.ChatAboutFailure` offers `c` with a backend that can
        chat. In the tests, a fake `claude` answers with the events of
        Claude Code. AI-9 and AI-10 are done; AI-1 and AI-8 stay partial
        until the API backend and the investigation.
- [x] **9.3b** `emergup config ai`, which detects Claude Code for the
      invoking user, shows the drop-in it would write and writes it through
      elevation, and its mention in `config check` (AI-11), decided with
      the maintainer on 2026-11-28:
      - It writes only when the backend is the default: a backend set in a
        file, `none` too, is said with its file, and nothing changes. So
        the drop-in, `50-ai.toml`, never has to sort after another file.
      - Claude Code is the program of `[ai.claude-code] command` on `PATH`,
        logged in when `claude auth status --json` says `"loggedIn": true`;
        missing or logged out, the command says what to do and exits 1.
      - The drop-in is its own file, embedded, with `backend =
        "claude-code"` alone: the command stays the default. It is written
        to a temporary file as the user, then put in place by an elevated
        `install -D -m 0644`, which makes `config.d` too; nothing goes
        through the elevation tool's standard input.
      - It always writes through elevation, so that the file is root's, even
        for a user who can write `config.d`. As root it refuses, writing
        nothing: a run as root has no AI, and root's Claude Code says
        nothing of the user who will use it.
      - `config check` mentions it when the program is on `PATH` and the
        backend is the default; it runs no command for that.
      - Built: `ai.CheckClaudeCode`; `config ai` in the cli, `config`
        now a dispatcher of its three subcommands; `internal/tempfile` for
        the file `install` copies. In the tests, the fake `claude` answers
        `auth status`, logged out when a marker file exists. AI-11 is
        done.
- [x] **9.4** The news: explain them, and take the actions they ask for
      (AI-3, AI-7), in two items.
- [x] **9.4a** Explain the news (AI-3): `e`, and `c` with Claude Code, at
      the questions about unread news, in a run and in `emergup news`; the
      text of the unread items as the material, the installed packages
      when the user adds them. FEATURES first.
      - Built: `ai.Assistant`, which gives the AI actions of one question
        (`e`, and `c` when the backend chats) in a conversation of its own,
        gathering the request only when it is sent and ending it with the
        profile, and `ai.Offer`, the question that offers them and comes
        back after one; the question after a failed step gets them through
        `pipeline.Env.FailureHelps`, the steps through `steps.Options` and
        `steps.NewsOptions`. `confirm` takes the AI actions of a step's
        question, for the news now and for AI-5 and AI-12 later. The
        instructions are `internal/ai/explain-news.txt`; the material is a
        part for each unread item with a text. `emergup news` asks for the
        assistant only at its question, and with Claude Code makes the
        state directory, checked as a run does (`rundir.Store.StateDir`).
        AI-3 is done; AI-8 stays partial until the investigation.
- [x] **9.4b** The actions the news ask for (AI-7): `d` at the question
      after reading them. Decided with the maintainer on 2026-11-28:
      - `d`, `e` and `c` at "Go on with the run?" after reading (NEWS-1),
        one conversation; not in `emergup news`, which asks nothing after
        reading.
      - The answer is one JSON object, as the instructions ask: a list of
        commands, each its arguments (no shell: what runs is what is
        shown), whether it needs root and why, and notes for what is done
        by hand or after the update. An answer that is not that object is
        shown as it came, and nothing runs.
      - The AI says which command needs root; the confirmation shows it,
        and the command runs through the elevation; the user can skip it,
        not change it.
      - The whole list first, then each command with no usual answer
        (`r` runs, `s` skips, `a` skips the rest); a command that fails is
        said, and the next is asked about; then the run's question again.
      - The backends get a way to return the answer without showing it,
        in the question's conversation; the confirmed commands are run by
        a piece 9.5 reuses for AI-4's fix.
      - Built: `Backend.Answer` (the command backend captures its output;
        Claude Code sends Explain's request and returns the text of its
        result, the pieces shown to nobody); `ai.ParseProposal`, strict:
        one JSON object, alone or in one fence, its fields only, a program
        a name or an absolute path; `internal/ai/propose-news.txt`; the
        `d` action of `ai.Assistant` (`ai.Proposing`), and
        `ai.RunProposal`, which shows the list and the notes and asks about
        each command with `Menu.Choose`; the news step's question after
        reading offers `e`, `c` and `d`, the commands run by the step's
        runner, elevated as its own. `runner.CommandLine` shows a command
        as the log does. AI-7 is done; AI-8 stays partial until the
        investigation.
- [x] **9.5** A failed step: explain and investigate it, and apply the fix
      proposed after confirmation; the investigation's read-only commands in
      the configuration, with generic defaults (AI-4). Decided with the
      maintainer on 2026-11-28, after verifying Claude Code 2.1.325 on a
      synthetic sandbox (refusals without asking, of reads outside the
      allowed directories, writes, redirections, chained commands, `env`):
      - `i` with Claude Code: `-p --tools Read,Grep,Glob,Bash
        --permission-mode dontAsk`, the readable directories through
        `--add-dir`, the read-only commands as `--allowedTools`, the denied
        ones as `--disallowedTools` (which win over the commands Claude
        Code approves by itself, such as `ps`), `--max-budget-usd`, in the
        state directory and the question's session.
      - Readable: the state directory and `directories`, not the home
        directory (narrower than AI-4's "the files the user can read").
      - `[ai.investigation]`: `directories`, `commands` ("x" exact, "x *"
        any arguments; never sudo), `denied-commands` (ps, hostname, who,
        w, last), `budget` (1 dollar, 0 none); generic defaults.
      - Each file read and command run is shown as it happens, refusals
        too; the end is a diagnosis and a proposal, run through
        `ai.RunProposal`; then the failed step's question again.
      - Built: `[ai.investigation]` in the configuration (its lists add up
        across files; commands checked: no shell syntax, `*` only last, no
        elevation); `ai.Investigator`, `ClaudeCode.Investigate` with the
        options above, each tool's use shown once its result comes, "may
        not" for a refusal, control characters shown as `?`, the budget's
        end said; the `i` action of `ai.Assistant` (`ai.Offers`,
        `ai.Investigating`): the limits on the screen before AI-2's, then
        `internal/ai/investigate-failure.txt`, whose answer, a diagnosis
        and a proposal, `ai.ParseFinding` reads strictly; the fix through
        `ai.RunProposal`. The request also says where the failure report
        is. AI-4 and AI-8 are done; AI-1 stays partial until the API
        backend (9.7).
- [x] **9.6** Explain the plans of the update and of the depclean (AI-12).
      Decided with the maintainer on 2026-11-29: `e`, and `c` with Claude
      Code, at "Update these packages?" and "Remove these packages?"; no
      `i` nor `d`. The material is the command line of the `--pretend`
      and its output as captured, without escapes; the instructions are
      files of their own, one for the update and one for the depclean.
      The steps get the assistant as the news step does.
      - Built: `pretended` offers the AI actions of its question, about
        "what emerge would do", with the parts "The command" (the line of
        the `--pretend`, as the log writes it) and "What emerge would do"
        (its output as captured, without escapes);
        `internal/ai/explain-update.txt` and `explain-depclean.txt`
        (`ai.ExplainUpdate`, `ai.ExplainDepclean`). AI-12 is done.
- [x] **9.7** Anthropic API backend (official Go SDK), in two items.
- [x] **9.7a** The API backend for `e` and `d` (AI-1, AI-9, AI-13).
      Decided with the maintainer on 2026-11-29:
      - `[ai] backend = "api"`, `[ai.api]` `model` (`claude-opus-5-5`)
        and `effort` (`medium`, Opus 5.5's default).
      - Credentials only the invoking user's, as the SDK finds them
        (`ANTHROPIC_API_KEY`, the profile of `ant auth login`), never in
        the configuration, which every user can read.
      - Streaming; the reasoning not shown; the conversation of a question
        kept in memory; no chat. Server-side fallbacks on (`"default"`,
        beta); a refusal said with its category; the SDK's errors said
        plainly; Ctrl-C cancels.
      - `github.com/anthropics/anthropic-sdk-go/v2` (Apache-2.0), recorded in
        COPYRIGHT.md and DEPENDENCIES.md.
      - Tests: unit against an httptest server; integration against a fake
        API server in the container, through `ANTHROPIC_BASE_URL`.
      - Built: `[ai.api]` (`model`, `effort`), `ai.API` (the beta Messages
        API streamed, `fallbacks: "default"`, the conversation's messages in
        `ai.Conversation`, a refusal and the API's errors said), the cli's
        `Env.NewAPIClient` (nil: `anthropic.NewClient()`), and
        `test/integration/fakeapi`, a fake API in Go that `make integration`
        builds and every container mounts. The SDK sends the key as
        `Authorization: Bearer`. AI-1, AI-9 and AI-13 are done; AI-8 stays
        partial until 9.7b.
- [x] **9.7b** `i` with the API (AI-4, AI-8, AI-14). Decided with the
      maintainer on 2026-11-29:
      - emergup's own loop on the streamed beta Messages API of 9.7a, not
        the SDK's tool runner: it shows each use, holds the limits, counts
        the tokens, keeps the conversation.
      - Four tools of emergup's, with strict schemas: `read_file` (lines,
        the total said), `list_files`, `search_files` (text or a regular
        expression), `run_command` (argv).
      - A path must be in the state directory or `[ai.investigation]`
        directories (also resolved); it is then opened with `O_PATH`,
        which reads nothing and opens no device or FIFO, and its real
        path, read back from `/proc/self/fd`, must be in them too, before
        the file is opened for reading through that descriptor; a command
        must match `commands` and not `denied-commands`, and runs
        unprivileged, without a shell, for at most two minutes; what a use
        returns is bounded.
      - A refused use is an error result the model reads.
      - `[ai.investigation] tokens` (250000, 0 none), summed from each
        turn's usage as the task budget counts it (input, cache writes and
        output; not the history read again from the cache: decided
        2026-11-29, once the task budget's documentation showed it counts
        so), and at most 50 turns; `task_budget` (beta, 20000 at least)
        tells the model, the same total in every turn; automatic caching
        (top-level `cache_control`) caches the history.
      - The answer is the finding of 9.5.
      - Built: `internal/ai/files.go` (`read_file`, `list_files`,
        `search_files`; the path checks of `open_linux.go`, none read
        elsewhere), `runcommand.go` (`run_command`, the runner's new
        `Quiet` mode: both streams to the caller, nothing shown, the log
        has the command and its end), `tools.go` (the definitions of
        `investigate-tools.json`, the system prompt of
        `investigate-api.txt`, the dispatch, the lines shown, shared with
        Claude Code), `ai.API.Investigate` (the loop, the limits, the
        conversation kept only on an answer), `Investigator.Spending` (what
        the confirmation says each backend may spend), the cli's wiring,
        and the fake API's turns of an investigation. AI-4, AI-8, AI-13 and
        AI-14 are done.
- **9.8** Generic command backend: moved into 9.2.

## Phase 10 — Config-file updates without dispatch-conf  `[x]`  (ETC-*, AI-5)

- [x] **10.0** Design, written into docs/FEATURES.md (ETC-2 to ETC-5,
      AI-5, AI-8's `d`), decided with the maintainer on 2026-12-01:
      - `[steps.config-files] mode`: `"tool"`, the default, runs `command`
        (`dispatch-conf`) as today (ETC-3); `"emergup"` asks about each
        file. The default changes nothing for those who update.
      - Two facts shaped the design. Portage's defaults have
        `config-protect-if-modified`: a file the user never changed is
        replaced by Portage itself, with no `._cfg` file, so a pending
        update almost always belongs to a file the user changed, and
        taking the new one would drop those changes. And a conflict
        exists only against a base, the version the package distributed
        before: dispatch-conf keeps it (`<archive-dir>/<path>.dist`) and
        merges with `diff3 -mE <current> <base> <new>`, offering the
        result, never installing it by itself.
      - The base: emergup's own archive, `archive-dir`
        (`/var/lib/emergup/config-archive/`, root's, 0700), the new
        version stored whenever an update is settled (kept, taken or
        merged: a change the user refused then counts as theirs, and does
        not come back in the next merge); without one, dispatch-conf's
        `.dist`, read only (`dispatch-conf-archive`, `/etc/config-archive`
        by default, `""` for none), so that who comes from dispatch-conf
        has a base at once. `diff3 -mE` (diffutils, in `@system`) gives a
        merge without conflicts or the number of its conflicts; changes on
        adjacent lines are a conflict, as in git.
      - The question of a file: `v` the differences in the terminal
        (`diff-command`, `diff --unified --color=auto`); `k` keeps the
        current file; `t` takes the new one; `m` merges (a merge without
        conflicts as it is, otherwise `merge-command`, `sdiff
        --suppress-common-lines --output={output} {current} {new}`); `p`
        postpones; with a graphical session, `w` and `g` the graphical
        tools (`visual-diff-command`, `visual-merge-command`, unset; the
        example shows VS Code's `code --wait --diff` and `--merge`). A
        merge's result, whatever made it, is shown as its differences from
        the current file and confirmed before it is installed. The usual
        action is `m` when the merge has no conflicts, `p` otherwise.
      - Identical updates are removed without a question; several updates
        of one file: the newest asked about, the older removed with the
        answer, as dispatch-conf does; a symbolic link postponed, saying
        why.
      - Privileges: each change is one elevated command (`cp --archive`,
        `mv`, `rm`, `chown` and `chmod --reference`), shown and logged,
        keeping the owner and mode the package gave. When the invoking
        user can read the current file and its update, every tool runs as
        the user, on the files themselves, so that a diff names them by
        their paths, and a merge writes its output, with a base taken out
        of root's archive, in the run directory (0700), kept with the run;
        otherwise the terminal tools run
        as root, as dispatch-conf's do, and neither the graphical tools
        nor the AI are offered, saying why: a file only root reads may
        hold secrets, and a graphical program never runs as root. What
        the tools show is not copied to the log.
      - Backups: `backup-dir`, `/var/lib/emergup/config-backups/<run>/`,
        root's and 0700, not the run directory, which the invoking user
        reads, nor dispatch-conf's archive, whose layout dispatch-conf
        reads to merge.
      - `--yes` takes the usual action: identical updates removed, merges
        without conflicts installed (the current file backed up), every
        other update postponed; the summary names the files merged and
        those postponed, and the log has them. No option forces the new
        version: with nobody there it would drop the user's changes, and a
        backup does not help a machine nobody can log into any more
        (`sshd_config`, `sudoers`, `fstab`); it can come later if someone
        asks. No AI under `--yes` (AI-8).
      - The AI (AI-5): `e` explains what the package changed and why, what
        can break, which of the user's changes still apply; `i` (Claude
        Code, the API) investigates, reading the ebuild and the package's
        files within `[ai.investigation]`; `d` proposes a merged file
        resolving the conflicts, confirmed as a merge; `c` chats with
        Claude Code. AI-8's `d` now proposes what to do, commands or a
        file, so AI-8 is partial until 10.5.
      - `--pretend` says what the step would do and elevates nothing.
- [x] **10.1** Find pending `._cfg*` files under `CONFIG_PROTECT` (ETC-1):
      done in 4.5, where the config-files step finds them, as root and
      read-only, and lists the files they would replace.
- [x] **10.2** The question of each file (ETC-2): `mode`, `v`, `k`, `t`,
      `p`; the identical, several and symbolic-link updates; the backups;
      the archive of the bases written; the privileges; `--yes` postpones
      all but the identical updates; `--pretend`.
      - `v` runs `diff-command` on the files themselves, not on copies, so
        that the diff names them by their paths; copies come with what is
        written, the merge of 10.3. The backups of a run are named after
        the time the step ran, the path of each said on the terminal and
        in the log.
      - Built: `[steps.config-files]` `mode`, `diff-command`, `backup-dir`,
        `archive-dir` (`config.FileUpdates`; a directory must be absolute
        and not `/`); `pipeline.Env.CanRead` (access(2) as the invoking
        user); the updates gathered by file, the newest last
        (`pendingUpdates`); `settleEach` (`internal/steps/fileupdates.go`):
        the kind of each file from one elevated, read-only `find
        -maxdepth 0 -printf`, the identical updates read as the user or
        compared by `cmp` as root, the rows, the question, and each change
        one elevated command (`mkdir --parents --mode=0700` once, `cp
        --archive --parents`, `install -D --mode=0600` into the archive,
        `mv --no-target-directory`, `rm`); the note of the files
        postponed. In the integration tests, `config-files-emergup` and
        five ETC-2 tests (view, postpone, keep and the archive; take and
        the backup, the mode of the update kept; `--yes`; a file only root
        reads; a symbolic link). ETC-2 is done.
- [x] **10.3** The merge (ETC-4): the base, from the archive or
      dispatch-conf's; `diff3` and the row of each file; `m` and
      `merge-command`; the result confirmed; `--yes` installs the merges
      without conflicts.
      - `diff3` runs as root, which alone reads the archive, and its
        output, the content of files, is kept by emergup (the runner's
        Save mode), never on the terminal or in the log. A merge is
        written to `{output}` as the invoking user, in the run directory,
        when they can read the file and its update, and as root, in the
        run's directory of backups, otherwise; to install it, emergup
        reads a merge of the user's as the user and hands it to root on
        its standard input (`cp -- /dev/stdin <update>`), so root never
        opens a file of the user's, and writes it into the update, which
        keeps the owner and mode the package gave it, then renames the
        update onto the file. `{output}` starts with the merge and its
        conflicts marked, or the current file without a base, for a tool
        that edits it; `{base}` is `/dev/null` without one, and a copy for
        a tool run as the user.
      - Built: `merge-command` (it must name `{output}`) and
        `dispatch-conf-archive` (`""` for none); `steps.Options.RunDir`;
        `internal/steps/filemerge.go` (the bases found by the same
        elevated `find` as the kinds, `diff3 -mE` with the files' paths as
        labels, the rows, `m`, the merge command, "Install this merge in
        place of …?", the note of the files merged). In the integration
        tests, `emergup-test/settings`, whose file has several lines (1.0,
        1.1), the user's changes in `edited-settings`, a merge command
        that keeps the base (`merge-script`, `merge-command`), and four
        ETC-4 tests: a merge from the archive, shown, confirmed and kept
        with the run; dispatch-conf's base under `--yes`; conflicts
        postponed under `--yes`, then merged by the command as the user
        with a copy of the base; a file only root reads, merged as root.
        ETC-4 is done.
- [x] **10.4** The graphical tools (ETC-5).
      - `visual-diff-command` and `visual-merge-command`, unset by default,
        with the placeholders of `merge-command`; the example shows VS
        Code's. Offered in a graphical session (`DISPLAY` or
        `WAYLAND_DISPLAY` set and not empty) for a file whose merge is made
        as the invoking user: `w` after `v`, `g` after `m`
        (`[P/v/w/k/t/m/g/a/?]`, or `[M/g/v/w/k/t/p/a/?]` for a merge
        without conflicts), only the keys of the commands set. In a
        graphical session, a file only root can read gets a notice that
        they are not offered for it, and why.
      - Built: `w` runs the graphical diff as the invoking user, attached
        to the terminal, and comes back to the question; `g` is the merge
        of 10.3 with the graphical command, which runs even when the merge
        has no conflicts (`runTool`, shared with `merge-command`). In the
        integration tests, a graphical tool that records how it runs
        (`visual-script`, `visual-tools`) and three ETC-5 tests. ETC-5 is
        done.
- [x] **10.5** The AI on a config-file update (AI-5, AI-8's `d`).
      - The question of each file offers the AI actions through
        `ai.Offer`, one conversation for each file, only for a file the
        invoking user can read: for one only root can read, the notice
        that withholds the graphical tools names the AI actions too (not
        under `--yes`, where they are never offered). The material,
        gathered once for the file: its path and its package (`portageq
        owners / <file>`, unprivileged), the file and its update read as
        the user, the base read as root, the merge of 10.3.
      - `e` explains, `c` chats (Claude Code), `i` investigates as for a
        failure (the same finding: a diagnosis, the commands the change
        needs, usually none, and notes; the limits of
        `[ai.investigation]`, which the steps now get), and `d` asks for
        the file merged: one JSON object, the whole file and how each
        conflict was resolved, read strictly (a file that still marks a
        conflict is refused); the notes are shown, then the merge goes
        through 10.3's confirmation and installation. A merge installed
        answers the question (`ai.ErrAnswered`, with which `ai.Offer`
        returns the action).
      - Built: `ai.Merging`, `ai.ParseMerge`, `ai.ErrAnswered`,
        `explain-config.txt`, `investigate-config.txt`,
        `merge-config.txt`; the API's system prompt for an investigation
        now speaks of any question of an update;
        `internal/steps/fileai.go`. In the integration tests, the AI of
        the command backend answers a request for a merge with a prepared
        one (`ai-script/merge.json`), and four AI-5 tests: an explanation
        and what it is sent; the AI's merge installed once confirmed;
        Claude Code's investigation within the configured limits; no AI
        action for a file only root reads. AI-5 and AI-8 are done.
- [x] **10.6** Updates that differ only in comments or whitespace
      (dispatch-conf's `replace-wscomments`, `no` by default): asked about
      as any other, decided with the maintainer on 2026-12-01. Nothing to
      build, no option.
      - With a base, changes to comments or blank lines, the user's or the
        package's, merge without conflicts: `m` is the usual action and
        `--yes` installs the merge, which keeps both the user's comments
        and the package's, where `replace-wscomments` takes the new file
        and drops the user's.
      - Without a base, taking the new file would drop the user's
        comments, and a line starting with `#` is not always a comment: in
        `sudoers`, `#include` and `#includedir` are directives and `#1000`
        a user id, so an update "only in comments" could drop the line
        that makes sudo, emergup's elevation, read its drop-ins. A row
        saying "only comments differ" would mislead the same way.

## Phase 11 — Kernel upgrades  `[~]`  (KRN-*)

Asked on 2026-11-29: emergup should take over the maintainer's script that
upgrades a kernel built from sources, as a command of its own with a flow
of its own, made to work on any system. Proposed the same day; its open
points settled with the maintainer on 2026-12-01, as below (11.0).

- **The command:** `emergup kernel`, beside `emergup run` and `emergup
  news`: a run of its own on the same engine, with its run directory and
  log, a question at each step, the summary and the failure report;
  `--pretend` and `--yes` as for `run`. Its hooks are its own
  (`[kernel.hooks]`, apart from `run`'s `[hooks]`), so that a check can
  differ from `run`'s: a backup no older than 3 days rather than 20, or a
  backup every time. It is for kernels built from sources: the
  distribution kernels (`sys-kernel/gentoo-kernel`, `gentoo-kernel-bin`)
  are built and installed by the update itself, through `installkernel`.
- **The steps**, each in `[kernel.steps.<name>]` with `enabled` and its
  commands; each command that needs root elevated, one at a time, as those
  of `run`. What the script printed along the way (the tree's files, the
  configuration it starts from, the options) is an action of the step's
  question, asked for when wanted, not an option that prints it every
  time.
  1. `sources`: updates the package of the kernel sources: by default the
     one that owns the running kernel's tree, which emergup finds
     (`/lib/modules/$(uname -r)/build`, `portageq owners`), and those of
     `packages`, by default `sys-kernel/linux-headers`.
  2. `select`: the running kernel (`uname -r`; not the `eselect kernel`
     link, which a failed upgrade may have moved) against the installed
     trees. The question offers the newest and refuses one that is not
     newer; `l` lists the installed trees. With none newer, the run ends
     here: no other step runs, nor its hooks. The chosen tree becomes
     `eselect kernel`'s.
  3. `backup`, only with a newer kernel, and optional (`enabled`, or
     skipped at its question): saves the running kernel's configuration
     (`/proc/config.gz`, or `/boot/config-<release>`) in `backup-dir`
     (`/var/lib/emergup/kernel-backups/`, root's: `grub.cfg` can hold
     GRUB's password hash), with what the revert needs: a manifest of the
     upgrade (the releases, the trees, the package and its slots). The
     system backup is a hook of this step, such as a check with its
     remedy (HOOK-2), not a command of its own.
  4. `configure`: `make olddefconfig` from the running kernel's
     configuration. A row counts the new options, the removed ones and
     those `olddefconfig` changed (a new default, a dependency); the
     question offers `B` build (Enter), `o` the options with their help
     (`make helpnewconfig`; the removed ones' from the running tree, when
     it is installed), `v` the differences from the running kernel's
     configuration (`diff-command`, `diff --unified --color=auto` by
     default), `w` the same in a graphical tool (`visual-diff-command`,
     unset; in a graphical session), `t` the configuration tool (`tool`,
     `make menuconfig` by default), `l` the tree's files, the AI, `a`
     abort; after `t`, or a proposal of the AI installed, the row and the
     question again. The configurations are the user's to read: the diff
     tools run as the user.
  5. `build`: `make` with Portage's `MAKEOPTS`, in the tree, as root.
     Not out of the tree (`O=`): the external modules of
     `@module-rebuild`, in later updates too, build from
     `/lib/modules/<release>/build`, so the output would have to stay for
     good where Portage reads it (`KBUILD_OUTPUT`); in the tree, another
     attempt goes on from the build already done.
  6. `modules`: `make modules_install`, then `emerge @module-rebuild`, so
     that the external modules (such as `nvidia-drivers`) are built for
     the new kernel before it is installed: one that does not build with
     it fails here, the new kernel not installed yet, and the initramfs
     that `install` makes has them. Then a check: each package that had
     modules for the running kernel has them for the new one, or the step
     fails naming it. Without such packages, `@module-rebuild` is
     skipped. Once they are rebuilt, the running kernel's external
     modules stay in place, as Portage's `UNINSTALL_IGNORE` says by
     default (`/lib/modules/*`), but no package owns them any more: the
     end says so, and the revert rebuilds them so that Portage owns them
     again (found in 11.3, settled with the maintainer on 2026-12-03).
  7. `install`: first, the listing of the files under `listed-dirs`
     (by default `/boot`; an EFI system partition mounted elsewhere, such
     as `/efi`, is added) and a copy of the bootloader's files
     (`check-files`) go into the backup, whose directory `install` makes
     when `backup` did not run; then `make install` (`installkernel`).
  8. `initramfs`: a configured command or, with none, dracut when the new
     kernel needs an image that `installkernel` has not made; then a check
     that the image exists and is not empty. Checked when the run starts:
     a system that needs an image and has nothing to make it is told how
     to set one up.
  9. `bootloader`: `command`, by default `grub-mkconfig -o
     /boot/grub/grub.cfg` (the handbook's), and `check-files`, by default
     `/boot/grub/grub.cfg`, at least one of which must name the new
     release, and its initramfs when there is one. GRUB is the default and
     the only bootloader supported and tested; others by configuration
     (the example shows systemd-boot and rEFInd, commented). Checked when
     the run starts, before anything is built: a system without the
     command or the files is told to configure the step or turn it off.
  10. `clean`: keeps `keep` kernels, 3 by default (the maintainer's
      script ran `eclean-kernel -n 3`), at least 2: the new one, the
      running one, then the newest older ones. The world set by the slots
      Portage recorded for the sources packages
      (`/var/db/pkg/<cat>/<pf>/SLOT`, never computed from the version):
      `emerge --noreplace <pkg>:<slot>` for the kept trees, `--deselect`
      for the other trees older than the new kernel, the bare atom and
      the slots not older than the new kernel left as they are, then a
      depclean of the slots taken out alone, with `--deselect=n`: with
      atoms, `emerge --depclean` otherwise ignores the world set for the
      packages they match, and would remove the kept trees too. A package
      with a single tree installed: nothing to keep, said. What Portage
      does not own (built files in the old trees, old kernels in `/boot`
      and `/lib/modules`) is for a configured cleaner (`cleaner`, such as
      `eclean-kernel --num {keep}`; eclean-kernel never removes the
      running kernel), run as root after the depclean, with its own
      question; without one, emergup lists what is left of each release
      not kept (its modules, its files in the listed directories, its
      tree), and removes nothing itself. Settled with the maintainer on
      2026-12-04.
- **The end:** emergup says to reboot, into which release, and how to go
  back (`emergup kernel revert` from the old kernel); it never reboots,
  not even when asked.
- **A failure from `install` on:** nothing is undone; `clean` does not
  run, and the new kernel must not be the one the bootloader boots.
  `make install` may already have run `grub-mkconfig` (`installkernel`
  with USE=grub), so at the end of such a run the saved bootloader files
  are put back, and the old kernel boots. Settled in 11.4.
- **`--yes`** goes all the way: the newest tree, `olddefconfig` (the
  kernel's defaults for the new options), never the configuration tool;
  the summary and the log list the new options taken with their defaults.
  The old kernel stays installed, and the revert can bring it back. No AI
  under `--yes` (AI-8). `emergup run --yes` never builds a kernel.
- **`emergup kernel revert`**, from the old kernel booted after the new
  one failed: undoes the upgrade of the newest backup whose record names
  a new release (an upgrade stopped before the build is passed over),
  the records read as root, as the backups are root's; refused when the
  running kernel is the new one. The new sources stay installed and in
  the world set, for another attempt, with no question: the `clean` of a
  later upgrade takes them out once a newer kernel is installed. The
  system backup is the backup tool's business. Settled with the
  maintainer on 2026-12-04. Its steps, each asked, with hooks of their
  own (`[kernel.revert.hooks]`) and the upgrade's configuration:
  1. `select`: `eselect kernel` back to the running kernel's tree.
  2. `modules`: the rebuild of `modules` (`@module-rebuild`), which
     builds for the tree `eselect kernel` names, so that Portage owns the
     running kernel's external modules again, then the check that each
     package has modules for the running release; skipped when no
     package owns modules of the release undone.
  3. `uninstall`: `/lib/modules/<new>`, unless a package still owns
     files there, and what was added under the listed directories since
     the listing `install` saved with the release undone in its name;
     the rest added since is listed and left.
  4. `bootloader`: its command again, then the check, which must no
     longer find the release undone, and must find the running release;
     a release is matched alone, so that `<release>-r1` is not it, which
     the upgrade's `bootloader` now does too (KRN-9). The bootloader is
     checked before any hook, as by the upgrade. The saved
     files are not put back:
     the `clean` of the upgrade, which ran before the reboot, may have
     removed kernels they still name.
- **The AI**, one conversation for the whole upgrade, its failed steps
  among its questions (settled with the maintainer on 2026-12-05, as the
  rest of this list):
  - `select`: `e` explains what is new from the running release to the
    chosen one, weighed by what the running configuration uses, the
    breaking changes first; with Claude Code `c` chats, as at the news.
    The material: the two releases, the package of each tree with its
    installed ebuild (which names its patch set, such as genpatches), the
    running configuration; the instructions make it tell what comes from
    the material from what it knows, and say when a release is newer than
    what it knows.
  - The configurations are sent as their set options alone (the lines
    `CONFIG_…=`), less than half of the file.
  - `configure`: `e` explains each new, removed and changed option and
    suggests a value; `d` proposes values, shown as `.config`
    differences with `diff-command` and applied as root, all of them,
    once confirmed with one answer (`scripts/config`), then `olddefconfig`
    again, saying which did not hold; `i` (Claude Code, the API) reads
    both trees (Kconfig, Documentation); `c` chats. The hardware (`lspci
    -k`, `lsmod`) is sent only when the user adds it, with `h` at the
    question before sending.
  - A failed step, of the upgrade or of the revert: `e`, `i`, which may
    read both trees besides `[ai.investigation]`'s directories, and `c`.
    The upgrade's go on in its conversation, so that the explanation of
    a failed build knows the values proposed at `configure`; the
    revert's, which has no other AI action, start one at each question.
  - Not under `--yes`, nor in the hint of `emergup run`.
- **linux-headers** are updated by `emergup kernel` by default (its
  `packages`, decided with the maintainer on 2026-12-02), and the two
  lists are independent: the exclusions of `run`'s update stay empty by
  default, so that a distribution kernel's user, who never runs `emergup
  kernel`, still gets the headers with `@world`; who builds from sources
  excludes them from `run`, as the example does, or updates them with
  both. Headers newer than the running kernel are safe: glibc is built for
  a minimum kernel (`--enable-kernel`, 6.1 in Gentoo's glibc-2.44) and
  checks the headers against that minimum only, and the kernel's
  interface to programs only grows. Holding them back with the kernel
  keeps a `configure` from turning on what the running kernel lacks, but
  blocks glibc when Gentoo raises its minimum; the example says what it
  gains and costs.
- No default encodes one system (rule 10): the sources package, the
  initramfs and bootloader tools, the jobs, how many kernels to keep are
  found or configured; the maintainer's own values go only in the example
  configuration.
- `emergup run`, when its held-back report finds a newer kernel source that
  the update excludes (EXC-2), says that `emergup kernel` builds it.
- Tests: the integration suite gets a synthetic kernel sources package in
  the test repository, whose tree has a small Makefile with the targets the
  steps call, a synthetic package with an external module, and fake
  initramfs and bootloader commands (`grub-mkconfig`): no real kernel is
  built.

- [x] **11.0** Design: settled with the maintainer on 2026-12-01 and
      2026-12-02, as above, and written into docs/FEATURES.md: KRN-1 to
      KRN-15, AI-15 and AI-16, all planned. The example configuration
      gets the keys of `[kernel]` with the step that reads them, as its
      test wants every key it shows to be one the code knows.
- [x] **11.1** `emergup kernel` and its hooks, `sources` and `select`
      (KRN-2, KRN-3 done; KRN-1, KRN-13 partial).
      - `emergup kernel` (`-y`, `-p`) runs on the engine of `run`, with
        its lock and run directories, and its own hooks
        (`[kernel.hooks]`, checked against `[kernel.steps]`). Before any
        hook it finds the running kernel: `uname -r`, the tree of
        `/lib/modules/<release>/build`, its package (`portageq owners`),
        and refuses a distribution kernel (the eclass `kernel-install`)
        with status 1.
      - `sources`: pretend, question, `emerge --update --oneshot` of the
        running kernel's package and `packages`; without that package,
        `packages` alone, saying so.
      - `select`: the trees of `/usr/src/linux-*`, by their packages'
        versions in Portage's order (PMS), or their Makefile's; Enter the
        newest, `o` another newer one, `l` the list, `a` abort; `eselect
        kernel set`, elevated. With none newer the run ends
        (`Outcome.Last`, new in the pipeline: the later steps and their
        hooks do not run).
      - The runner's mode `Query` keeps what `portageq owners` says of the
        files no package owns out of the terminal (in the log only).
      - The integration image installs synthetic kernel sources; a fake
        `uname` and the modules link make them the running kernel.
      - Settled in 11.2: the later steps build the tree `select`
        chose, which the steps of an upgrade share, and `select` cannot be
        turned off.
- [x] **11.2** `backup`, and `configure` with its question. Three PRs:
      `backup`; `configure` and its question; the options with their help
      (`o`).
      - `select` cannot be turned off, decided with the maintainer on
        2026-12-03: the later steps build the tree it chooses, and a
        later step that found no newer tree would run its hooks first,
        the backup of the system before `backup`. `[kernel.steps.select]
        tree` chooses how instead: `ask`, the question, by default, or
        `eselect`, the tree of the link `/usr/src/linux` without a
        question, the run ending there when it is not newer (KRN-3).
      - The steps of an upgrade share its record: the running kernel,
        and the tree `select` chose.
      - `backup` (KRN-4): the running kernel's configuration, from
        `/proc/config.gz` uncompressed or `/boot/config-<release>`, and
        `upgrade.toml`, the record of the upgrade (the running release,
        the two trees, their packages and slots, read from the package
        database without the subslot), in `<backup-dir>/<time>/`, made
        with `mkdir --mode=0700` and `install --mode=0600`, elevated; the
        later steps add the new release once it is built. The example
        configuration shows a backup of the system as a check before it.
        In the integration tests the container sees the host's `/proc`,
        with or without `config.gz`, so the test compares the saved
        configuration with the source the record names.
      - `configure` (KRN-5), settled with the maintainer on 2026-12-03:
        the running kernel's configuration copied into the tree as
        `.config` (`install --mode=0644`, elevated), then `command`,
        `make olddefconfig`, in the tree as root; the commands run with
        the tree as their working directory, which sudo, doas and run0
        keep for root. A tree that already has a `.config`, from an
        earlier attempt, is asked about first: keep it (Enter, `--yes`)
        or start again. The row counts the options new, removed and
        changed against the running configuration; then `B`, `v` and `w`
        (the diff tools, as the user, on a copy of the running
        configuration in the run directory), `t` (`tool`, as root, on the
        terminal, then the row again), `l` (the files of the tree's top
        directory), `a`. Under `--yes` the summary lists the new options
        and their values (KRN-13).
      - `o` (KRN-5), settled with the maintainer on 2026-12-03: the
        options listed in a file of the run directory, the invoking
        user's (`install --mode=0600`), shown in their pager (`PAGER`, or
        `less`; on the terminal), then the question again. The help is
        read only on `o`, each time, so it follows `t` and works on a
        configuration kept: `help-command` (`make helpnewconfig`, a new
        key, so that `make LLVM=1` can be set as for `command`) with
        `KCONFIG_CONFIG=<file>` added as an argument of make (sudo and
        doas would not keep it from the environment), as root, in the new
        tree on the copy of the running configuration that `v` uses, and
        in the running kernel's tree, when it is installed, on the new
        configuration. A help that fails is said, the options listed
        without it. The integration tests stand in for helpnewconfig
        with a script of the image: the options a tree knows are those of
        its own `.config`.
- [x] **11.3** `build`, `modules` with its check, and `install` (KRN-6,
      KRN-7 done; KRN-8 partial). Three PRs, one for each step, decided
      with the maintainer on 2026-12-03:
      - `build` (KRN-6): `command`, `make`, with Portage's `MAKEOPTS`
        after it (`portageq envvar MAKEOPTS`; status 1, not set: none)
        unless `portage-makeopts` is false, for whoever chooses the jobs
        in the command; as root, in the tree. The release built is read
        from the tree (`include/config/kernel.release`) and added to the
        record of the upgrade; the later steps read it there too, so that
        a build skipped, done by an earlier attempt, does not stop them.
      - `modules` (KRN-7): `command`, `make modules_install`, then, when
        packages own files under `/lib/modules/<running release>`
        (`portageq owners`, which matches directories), `rebuild-command`,
        `emerge --oneshot --usepkg=n @module-rebuild` (no entry in the
        world sets, no binary package built for another kernel); then
        each of those packages must own files under `/lib/modules/<new
        release>`. The packages are found once in a run, for the step run
        again. The integration tests publish an external-module package
        that installs a file for the release of `/usr/src/linux`.
      - `install` (KRN-8): `command`, `make install`, as root, in the
        tree, once `find`, as root, has listed the files under
        `listed-dirs` into `files-before-install` in the upgrade's backup,
        for root alone: by default `/boot`, a list that adds up across the
        files, since an EFI system partition on `/efi` is outside it
        (settled with the maintainer on 2026-12-03). When `backup` did not
        run, `install` makes the directory itself and says that the
        upgrade has no record. The listing goes through emergup, not its
        log, and is made once in a run, so that a second attempt does not
        count what the first one added. The steps share the record of the
        upgrade only when `backup` made it.
      - The `[kernel.steps.bootloader]` table moved to 11.4, with its step
        (settled with the maintainer on 2026-12-03): before, its hook
        places (`before-bootloader`) would have been accepted with no step
        to run them.
- [x] **11.4** `initramfs` and `bootloader`, with their checks, the
      check at the start, and a failure after `install`. The
      `[kernel.steps.bootloader]` table (`command`, `check-files`) comes
      with its step, and `install` then saves the files of `check-files`
      into the backup first, copied root to root (`cp`), never through
      emergup or its log: `grub.cfg` can hold GRUB's password hash.
      Three PRs, decided with the maintainer on 2026-12-03: `initramfs`;
      `bootloader`, with the check at the start and the files `install`
      saves; the bootloader's files put back after a failure after
      `install` (KRN-12).
      - `initramfs` (KRN-8): `[kernel.steps.initramfs]` with `command`,
        empty by default, and `image`, `/boot/initramfs-{release}.img`;
        `{release}` stands for a kernel's release in both. The command
        runs as root; then the new kernel's image must be there and not
        be empty when the command ran or the running kernel has an
        image, and otherwise the step says that none is needed. The
        images are looked at as the user (`fs.Stat`), and as root with
        a read-only `find` when the user is refused, as on an EFI system
        partition mounted for root alone.
      - `bootloader` (KRN-9), settled with the maintainer on 2026-12-04:
        `[kernel.steps.bootloader]` with `command`, GRUB's `grub-mkconfig
        -o /boot/grub/grub.cfg` by default and empty to only check, and
        `check-files`, `/boot/grub/grub.cfg`, a list that adds up. One of
        the check files, or of the files under a directory listed, must
        name the new release and the initramfs' file name in the same
        file: two `grep --recursive --files-with-matches
        --fixed-strings` as root, the second on what the first found,
        only the names shown and logged. The example shows systemd-boot
        (an empty command, its entries) and rEFInd (the step off). At the
        start, before any hook, the program must be installed (on `PATH`
        or in `/usr/sbin`, `/sbin`, `/usr/local/sbin`) and one check file
        there, or the run ends with status 1. `install` saves the check
        files that are there into `<backup>/bootloader/`, `cp --archive
        --parents` root to root, once in a run with the listing. The
        integration image has a stand-in of `grub-mkconfig` in
        `/usr/local/sbin` (the stage3 merges `/usr/sbin` into `/usr/bin`,
        which every `PATH` has), and the configuration it makes.
      - The bootloader's files put back (KRN-12), settled with the
        maintainer on 2026-12-04: at the end of the run, before the hooks
        after it, when `install` or a step after it ended failed, passed
        over or not; a step run again that succeeded puts nothing back.
        A new optional interface of the pipeline, `Concluding`, which
        `install` implements, is told how the run went once the steps
        are done. A file is copied back over; a directory is removed and
        its saved copy put back, so that an entry the install added is
        gone; root tells which is which (`find -printf %y`). A stopped run
        puts nothing back and says where the files are.
- [x] **11.5** `clean` (KRN-10), settled with the maintainer on
      2026-12-04: `keep`, 3 by default, as the maintainer's script's
      `eclean-kernel -n 3`, at least 2, counts the new kernel, the running
      one and the newest older ones, and applies to the slots kept in the
      world set, the listing and the cleaner (`{keep}`). The slots of the
      other trees older than the new kernel are taken out of the world
      set and removed by the depclean of those slots alone, with
      `--deselect=n`; a tree not older than the new kernel, such as
      another package's of its version, is left as it is. The cleaner,
      none by default (the example shows `eclean-kernel --num {keep}`),
      runs as root after the depclean, with its own question; without
      one, emergup lists what is left of each release not kept, and
      removes nothing. A new optional interface of the pipeline,
      `MayBeRuledOut`, asked with the run so far before a step's question,
      skips `clean`, saying why, once `install` or a later step failed.
      - Found in Portage: `emerge --depclean <atoms>` with the default
        `--deselect=y` ignores the world set for the packages the atoms
        match; the integration test that removes `--deselect=n` sees the
        kept trees removed.
      - The listing reads the listed directories as the user: one only
        root can read, such as an EFI system partition, is said, not
        listed.
- [x] **11.6** `emergup kernel revert` (KRN-14), settled with the
      maintainer on 2026-12-04: it undoes the upgrade of the newest backup
      whose record names a new release, the records read as root before
      any hook; refused, with status 1, when there is none or when the
      running kernel is the new one. Its steps, with hooks of their own in
      `[kernel.revert.hooks]` and the upgrade's configuration: `select`
      (`eselect kernel` back to the running kernel's tree, which must be in
      `/usr/src`), `modules` (the rebuild, so that Portage owns the
      running kernel's external modules again; it fails unless `eselect
      kernel` names the running tree), `uninstall` (asks itself, then
      `rm --recursive --one-file-system` as root: the modules undone unless
      a package still owns them, and what was added under the listed
      directories since the install's listing with the release in its
      name; the rest is listed and left; without that listing in the
      upgrade's backup nothing there is removed), and `bootloader` (the
      command again, then no check file may name the release undone and
      one must name the running release). The sources undone stay.
      `--pretend` elevates nothing and reads no record.
      - A release is matched alone in the bootloader's files (`grep -E`):
        `<release>-r1` does not name `<release>`; the upgrade's check
        (KRN-9) now matches it so too. Settled on 2026-12-05.
      - The revert refuses a bootloader that is not set up before any
        hook, as the upgrade does.
- [x] **11.6b** The end of `emergup kernel` (KRN-11): reboot into which
      release, the running kernel's external modules left in place
      without a package, and how to go back with `emergup kernel revert`.
      A PR of its own, after 11.6. Settled with the maintainer on
      2026-12-05: said once `install` succeeded and no step from it on
      failed, and, for how to go back, by a run stopped once the kernel
      was installed too; a `bootloader` skipped at its question is said;
      in the summary, after the notes of the steps, so that it is the last
      thing read and is in the log.
      - `Concluding.Conclude` returns notes, kept apart in the step's
        report (`Conclusions`), which the summary writes after the notes
        of every step.
      - The install step's conclusion no longer depends on the
        bootloader's files saved: with `bootloader` off, as for rEFInd,
        the end still says to reboot.
- [x] **11.7** The conversation of the upgrade, and the AI of `select`
      (AI-15). Split with the maintainer on 2026-12-05 into five items, a
      PR each: this one, then `configure`'s `e`, `i` and `c` (11.7b), its
      `d` (11.7c), the failed steps (11.7d) and the hint of `emergup run`
      (11.7e); 11.7a and 11.7a2, added later, come between this one and
      11.7b.
      - The upgrade holds one conversation, which the AI actions of its
        questions share: an assistant's helps can be made in a
        conversation given to them, rather than in a new one.
      - At `select`'s question: `e`, and `c` with Claude Code. The
        material: the running release, its tree and its package; the
        newest tree, its release and its package; each package's
        installed ebuild, from the vdb; the running configuration's set
        options; the profile of the system. Instructions of their own, in
        a file of their own.
      - No question, and so no AI action, with `tree = "eselect"`; none
        under `--yes`.
- [x] **11.7a** The owners of files found with `qfile` (KRN-16).
      Reported by the maintainer on 2026-12-05: nothing is shown for about
      10 s before the first step. `portageq owners` reads the files of
      every installed package, several seconds on a system with many
      packages; the start asks it of the running kernel's tree, `select`
      of every tree in `/usr/src`, `modules` and `clean` of their own
      paths, each in silence. Settled with the maintainer the same day, a
      PR of its own after 11.7's:
      - first settled: a line before each slow query, and one query at the
        start that `select` reuses; but `sources`, between them, installs
        the new tree, which that answer would not know;
      - then settled instead: `qfile` (`app-portage/portage-utils`), when
        it is on the invoking user's `PATH`, answers each of these
        questions in a fraction of a second, and so do they for the AI of
        `config-files` (AI-5); without it, `portageq owners`, a line
        before it saying what it looks for, and that `qfile` is faster;
      - Gentoo's stage3 has portage-utils already, and so has the
        integration image, whose suite runs with `qfile`; a test takes it
        away and sees the line.
- [x] **11.7a2** The initramfs made with dracut by default (KRN-8).
      Reported by the maintainer on 2026-12-05: a run failed at
      `initramfs`, since `installkernel` without USE `dracut` makes no
      image and the step has no command by default. emergup should work
      with a minimal configuration, finding what the system has and needs.
      Settled with the maintainer the same day, a PR of its own after
      11.7a's:
      - the new kernel needs an initramfs when the running kernel has one,
        as before;
      - with `command` empty, the default, emergup makes the image with
        dracut, as root, only when the image is not there after the
        install (`installkernel` with USE `dracut` or `ugrd` makes it). It
        runs `dracut --force --kver <release> <image>`, with the image that
        the step checks, since dracut otherwise picks where to write it.
        Only dracut is run by default: other tools go in `command`, which,
        when set, runs every time, as before;
      - when the run starts, before any hook and with `--pretend` too, as
        the bootloader's check does, the run ends with status 1 when all of
        these hold: an image is needed, `command` is empty, dracut is not
        installed, and `installkernel` has neither USE `dracut` nor
        `ugrd`. It says to install dracut, to turn on one of those USE
        flags, or to set `command`;
      - emergup does not configure dracut. A dracut that fails, its
        configuration incomplete, fails the step, which the AI explains
        (AI-4).
      - the integration image has a stand-in of dracut, as it has of
        `grub-mkconfig`; a test takes it away and sees the run end at the
        start, others put one that fails in its place.
- [x] **11.7b** `configure`'s `e`, `i` and `c` (AI-16), in the upgrade's
      conversation: the new, removed and changed options with their help,
      as `o` lists them, and the two configurations' set options; `i`
      reads both trees besides `[ai.investigation]`'s directories; `h`, at
      the question before sending, adds the hardware (`lspci -k`,
      `lsmod`). Settled with the maintainer on 2026-12-05, a PR of its own
      after 11.7a2's:
      - in the upgrade's conversation, `c` at a question whose material
        the conversation has not had yet sends it first, as an
        explanation, asked about as always, then opens the chat, as it
        does on a new conversation; it no longer resumes the conversation
        sending nothing;
      - `h` runs `lspci -k` and `lsmod` as the invoking user; one that is
        not installed is said and left out;
      - `i` proposes no command that changes the configuration: it says
        the values it finds, which `d` (11.7c) applies;
      - found while writing it: the conversation remembers the
        explanations it has had, so that a question asked again with the
        same material, as `select` run again after a failure, chats
        without sending it again; after `t` the material differs, and is
        sent.
- [x] **11.7c** `configure`'s `d` (AI-16): the values the AI proposes,
      shown as the differences they make to `.config` with
      `diff-command`, applied as root with one answer, saying which do
      not hold; then the row and the question again. Settled with the
      maintainer on 2026-12-05, a PR of its own stacked on #113's:
      - the values are set on a copy of `.config` in the run directory,
        with the tree's `scripts/config` as the invoking user, then
        `command` runs on the copy as root, emergup adding
        `KCONFIG_CONFIG=<copy>`, as it does to `help-command`: before the
        user confirms, the differences show what would be built, the
        options that the values select among them, and the values that
        would not hold are said;
      - found while writing it: kconfig writes a configuration to a new
        file that it renames, leaving a backup, so that the copy would
        become root's, with root's umask; emergup also adds
        `KCONFIG_OVERWRITECONFIG=1`, which writes it in place, the
        invoking user's;
      - once confirmed, root installs the copy in place of `.config`;
        `scripts/config`, a shell script that hands the AI's values to
        `sed`, never runs as root.
      - The kernel trees of the integration tests have stand-ins of
        `scripts/config` and of `olddefconfig`, which honours
        `KCONFIG_CONFIG` and `KCONFIG_OVERWRITECONFIG` as kconfig does.
- [x] **11.7d** The failed steps of the upgrade, in its conversation, and
      of the revert, one at each question (AI-16): an investigation reads
      both trees besides `[ai.investigation]`'s directories.
      - The trees are looked at when a step fails, as `select` chooses the
        new one during the run; one not installed, as the tree of the
        kernel undone once removed, is left out. What the AI is sent stays
        the failure report's (AI-4).
- [x] **11.7e** The hint of `emergup run` (KRN-15).
      - A hint, so what keeps emergup from finding the running kernel's
        package is not said. Its queries run only once an excluded package
        has an update, as `portageq owners` takes several seconds.
- [x] **11.8** The modules that no package installed (KRN-17, KRN-7),
      found in the maintainer's upgrade of 2026-12-05, to do before 11.7d:
      a GPU driver installed with its vendor's installer (NVIDIA's `.run`)
      had modules for the running kernel that no package owns, so
      `modules` found nothing to rebuild and said so; the new kernel
      booted without them, and the desktop did not start. Settled with
      the maintainer on 2026-12-06, generic, for any such module:
      - `modules` finds the running kernel's modules that are not the
        kernel's own (not in `/lib/modules/<release>/modules.order`, the
        compression suffix aside) and that no package owns, such as those
        of a vendor's installer, of DKMS or built by hand, once in a run;
      - after `command` and the packages' rebuild,
        `unpackaged-rebuild-command`, with `{release}`, empty by default,
        runs as root when there are such modules; with none, DKMS's,
        `dkms autoinstall -k {release}`, when DKMS is installed, as dracut
        is for the initramfs. The example shows NVIDIA's installer
        (`--kernel-modules-only --kernel-name={release}`);
      - then each of them must have a module of the same name for the new
        release, or the step fails naming them, before `install`, with a
        hint on how to rebuild them; the user decides: `r` once rebuilt,
        `s` to go on without them;
      - the start says them in a line, with the setting, when nothing
        would rebuild them (no command, no DKMS), and goes on;
        `--pretend` names them and what would run; the end (KRN-11)
        names those rebuilt.
      - Checked on the maintainer's system: a merged-`/usr` system
        (`/lib -> usr/lib`) still records the packages' modules under
        `/lib/modules`, where `linux-mod-r1` installs them, so the owners
        query of the packages stays as it is.
      - Found while writing it: the kernel's `make modules_install`
        removes `/lib/modules/<release>/kernel` first
        (`scripts/Makefile.modinst`), where NVIDIA's installer puts its
        modules, so that `r` after rebuilding them by hand would remove
        them again. Run again, `modules` now goes on from what failed:
        the install of the modules and the packages' rebuild, once they
        succeeded in the run, do not run again, and it says so (KRN-7).
- [x] **11.9** The changes to the boot menu (KRN-9), found in the same
      upgrade: its `grub-mkconfig` was the first since upgrades of GRUB,
      to 2.16, and of os-prober. GRUB's new `31_efi_bootnext` added an
      "(EFI BootNext)" entry for each of the firmware's boot entries, and
      os-prober found Windows' boot files on a second disk, so that
      Windows was in the menu several times, unnoticed until the reboot. The
      maintainer, 2026-12-06: the old and the new kernel must stay
      bootable, and the entries that are not a kernel's must not change.
      emergup cannot keep them as they were while `grub-mkconfig` writes
      the whole menu from `/etc/grub.d`, so it finds the changes and asks.
      Settled with the maintainer on 2026-12-06:
      - after `command`, `bootloader` compares the titles of GRUB's
        `menuentry` and `submenu` in the check files with those of the
        copy that `install` saved (KRN-8), read as root with `grep
        --only-matching`, so that nothing else leaves root (the file can
        hold a password hash); a title counts each time it is there, so
        that a duplicate is an entry added. GRUB alone, as KRN-9 has it
        the bootloader supported and tested: another bootloader's files
        have no such titles, and nothing is said;
      - an entry is a kernel's when its title names a release installed
        (the `.old` builds too, which stay: 11.10), or that of a kernel
        the menu boots before or after the command, by its `linux` lines,
        so that a kernel a cleaner removed is one too; the changes to the
        kernels' entries are said;
      - when entries that are not a kernel's were added or removed, the
        step names them, says where they come from and how to turn them
        off in `/etc/default/grub` (`(EFI BootNext)`:
        `GRUB_DISABLE_BOOTNEXT=true`; os-prober's `(on <device>)`:
        `GRUB_OS_PROBER_SKIP_LIST` or `GRUB_DISABLE_OS_PROBER=true`),
        and asks: run the command again once the configuration is
        changed, keep the menu as it is, or fail, so that the old menu is
        put back at the end (KRN-12); under `--yes` it keeps it and the
        end says so as a warning;
      - the check also wants the running kernel named, besides the new
        one, so that the old kernel stays bootable;
      - a failure to read the titles is said, and the step goes on to the
        check; the end of the run (KRN-11) names the changes again, next
        to the reboot.
- [x] **11.10** The kernels' `.old` files (KRN-8, KRN-14), found in the
      same upgrade: `make install` (`installkernel`) renames the files of
      a release installed again to `<file>.old` (`vmlinuz-<release>.old`,
      `System.map-`, `config-`), which GRUB lists as kernels of their own,
      each with its recovery entry. The maintainer, 2026-12-06: the `.old`
      builds stay, and their entries with them. Settled on 2026-12-07:
      - `install` looks in the listed directories, as the invoking user,
        after the install, and names the `.old` files of the release that
        were not in the listing, saying that a boot menu lists that build
        too; it removes none (those of a kernel `clean` does not keep go with it,
        11.12);
      - the revert's `uninstall` removes every file of the listed
        directories with the release undone in its name, there before the
        install or not: undoing a release installed again, by a second
        attempt, left its image, map and configuration in `/boot` without
        its modules, which the menu still listed.
- [x] **11.12** The kernels the boot menu keeps (KRN-10, KRN-9, KRN-11).
      The maintainer, 2026-12-06: after an upgrade the old kernel can
      always be booted if the new one does not boot; `keep` says how many
      kernels the menu keeps, so that with 5 one can upgrade 5 times
      before the oldest entry goes. Found in the upgrade of 2026-12-05:
      `clean` counted among the kernels kept a tree that was never built,
      with no kernel of it in `/boot`; without a cleaner nothing leaves
      `/boot`, so the menu keeps every kernel; with one, the menu still
      lists the kernels it removed until `grub-mkconfig` runs again.
      Settled with the maintainer on 2026-12-07:
      - the kernels kept are counted among those installed, with their
        modules in `/lib/modules/<release>`: the new one, the running one,
        then the newest others older than the new one, by the version that
        starts the release, then by when the modules were installed; a
        newer one is left and not counted. The world set keeps their
        trees; the other trees older than the new kernel, built or not,
        are taken out, and the depclean asks, as now;
      - without a cleaner, emergup lists what is left of the kernels not
        kept and removes it as root once asked (`--yes` answers): their
        modules, their files with the release in the listed directories,
        `.old` builds too, and their tree once no package owns it; a kernel
        whose modules a package owns stays, as does a tree a package
        owns; a file is removed once, as two kernels can be built from one
        tree. The `.old` builds of the kernels kept stay;
      - once kernels are removed, by emergup or by the cleaner, the
        bootloader's command runs again, how the menu changed is said
        without a question, and the check wants the new, the running and,
        after emergup's removal, the other kept kernels named, and none of
        those removed; what goes wrong is said, at the end too, and does
        not fail the step, whose failure would put back the menu of before
        the install (KRN-12).
- [x] **11.13** A failure after the install, and the boot menu (KRN-12,
      KRN-10, KRN-11). Every failure from `install` on put back the
      bootloader's files saved before the install, so that the old kernel
      boots; a `clean` that failed after `bootloader` succeeded, such as a
      depclean or a cleaner that failed, put back the menu without the new
      kernel, though the new kernel was installed and checked. Settled
      with the maintainer, 2026-12-07:
      - `install` fails: the files are put back, as now;
      - the first step to fail is `initramfs`, `bootloader` or `clean`:
        emergup asks whether to put them back or keep the configuration
        ("maybe one wants to make the initramfs by hand"); the usual
        answer, and `--yes`, puts them back after `initramfs` and
        `bootloader`, and keeps the configuration after `clean`;
      - kept after `clean`, the end says to reboot, as for a run that
        succeeded, and that what `clean` left stays for the next
        upgrade's; kept after the others, it says how to go back;
      - a removal or a cleaner that failed partway runs the bootloader's
        command again and checks, as one that succeeded does.
- [ ] **11.11** The modules of NVIDIA's `.run` rebuilt by emergup itself
      (KRN-18), after 11.8, a PR of its own; the maintainer reviews this
      item again at the end of the plan, before it starts. Settled on
      2026-12-06 as a first design: when the modules that no package
      installed (KRN-17) are NVIDIA's, `nvidia-installer` is installed and
      no `unpackaged-rebuild-command` is set, emergup reads the driver's
      version and type (`modinfo`: its version; its licence, `NVIDIA`
      for the proprietary modules, the open ones otherwise), takes
      `NVIDIA-Linux-<arch>-<version>.run` from a configured directory or
      else downloads it, as the invoking user, from
      `download.nvidia.com/XFree86/Linux-<arch>/<version>/` (the base
      configurable), checked against NVIDIA's `.sha256sum` and kept in
      emergup's cache; then, after a question of its own (`--yes`
      answers it), runs it as root with `--silent --kernel-modules-only
      --kernel-name=<release> --kernel-module-type=<type>`.

## Phase 12 — Documentation, packaging, release  `[~]`

- [x] **12.0** Automatic releases, as redo-backups cuts them; brought
      forward on 2026-11-27, before phases 7 to 10.
      - The release workflow runs on every push to `master` that changes a
        Go file (`**.go`), and on demand (`workflow_dispatch`) for a change
        that should ship without one, such as a dependency or a toolchain
        update: those cut no release by themselves.
      - Nothing is tagged before the CI workflow and the integration suite
        (through `workflow_call`) pass, which answers whether the release
        should run the integration suite.
      - The version comes from the commits since the last tag, read as
        conventional commits (github-tag-action, as in redo-backups):
        `feat` bumps the minor version, anything else the patch. A commit
        marked as breaking (`!`, `BREAKING CHANGE`) would make it 1.0.0, so
        none is until 12.2. The workflow creates the tag itself, since a
        tag pushed with the workflow's token starts no other workflow.
      - Then `make dist` and the GitHub release, as in 4.8; `0.x` stays a
        pre-release. Tagging and publishing are separate jobs: re-running a
        failed publish publishes the tag already created, where tagging
        again would find no new commit. Runs are serialized, so two pushes
        do not bump the same tag.
      - The ebuild is not bumped with every release: the overlay gets, by
        hand, the releases worth packaging.
      - The change itself touched no Go file, so its merge released
        nothing. The first automatic release, `v0.2.0`, was cut on demand
        on 2026-11-27: a pre-release with the two archives, the vendored
        modules and `SHA256SUMS`.
- [ ] **12.1** User docs: configuration, hooks, AI, installation; README overhaul.
- [ ] **12.2** The first stable release, `v1.0.0`, through the release workflow
      of 12.0 (no GoReleaser, see 4.8).
- [ ] **12.3** Ebuild bumped to the first stable release.
- [ ] **12.4** Point the old scripts to emergup and retire them: the update
      script, and the kernel-upgrade script once phase 11 covers it.

## Phase 13 — Ideas from gentup  `[ ]`  (to discuss)

Evaluated on 2026-11-24 from [gentup](https://github.com/jhelliwe/gentup), a
Gentoo updater in Rust (GPL-3.0). Nothing here is decided: each item is
discussed when the phase comes, and may be dropped.

- [ ] **13.1** Update first: a configurable list of packages updated before
      `@world` when they have an update, `sys-apps/portage` by default, as
      Portage itself advises; gentup also updates `sys-devel/gcc` first.
- [ ] **13.2** The elog messages of the packages merged in a run, shown at its
      end and kept in its log (gentup runs elogv).
- [ ] **13.3** Notifications at the end of a run: a mail through `sendmail`,
      or any configured command, with the summary and the news; it goes with
      phase 14 and the hooks of 6.1.
- [ ] **13.4** A clear error when the system is not Gentoo.
- [ ] **13.5** As optional custom steps (6.3), shown in the example
      configuration: `revdep-rebuild`, `eix-update`, `eix-test-obsolete`,
      `eclean-dist` and `eclean-pkg`, `eclean-kernel`. To decide: whether
      cleaning the distfiles deserves a built-in step, with a pretend and a
      question as the depclean; the old kernels are cleaned by the `clean`
      step of `emergup kernel` (phase 11).
- Not proposed: installing emergup's own dependencies (the ebuild's job),
  baseline packages for a new install (provisioning, not updating),
  pre-fetching the sources (Portage's `parallel-fetch` does it; at most a
  `--fetchonly` option), an interactive `--setup` (the configuration files
  and `config check`/`show` serve; perhaps a `config init` later).

## Phase 14 — Unattended runs  `[ ]`  (to discuss)

Asked on 2026-11-24: a silent mode with the logs, and a cron job for
automatic updates.

- [ ] **14.1** A quiet mode: the whole output in the run's log, and on the
      terminal only the failures or the summary, so that cron mails only what
      matters.
- [ ] **14.2** What the interactive or destructive steps do with nobody
      there: config-files is skipped already; the depclean perhaps only
      shown, or as the configuration says.
- [ ] **14.3** `emergup cron install` and its removal: shows the entry, then
      writes it through elevation, as `emergup config ai` does (9.3); finds the
      scheduler (cronie and `/etc/cron.d`, fcron, dcron, a systemd timer).
- [ ] **14.4** Elevation with nobody there: a sudo rule for those commands
      only, or root's crontab (PRIV-4). A root run and a user's run are not
      kept apart by the per-user lock.
- [ ] **14.5** The notifications of 13.3 as the report of an unattended run.
