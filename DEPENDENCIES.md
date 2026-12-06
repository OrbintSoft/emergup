# Dependencies

Every external dependency of emergup: what is needed to build and test it, and
what it runs on the target system. A new dependency is added here in the same
change that introduces it; licences are in [COPYRIGHT.md](COPYRIGHT.md).

Dependabot ([.github/dependabot.yml](.github/dependabot.yml)) and Renovate
([renovate.json5](renovate.json5)) open the update pull requests; a row says
when a dependency is not updated by them.

## Build and test

| Dependency | Purpose | Version and updates |
| --- | --- | --- |
| **Go** | Compiling and testing. | The `go` line in [go.mod](go.mod) is the minimum (`1.26.0`) and stays one Go release behind the latest: Renovate moves it to the next `X.Y.0` once that release is 200 days old, so its successor is out. The `toolchain` line (`go1.27.4`) is the toolchain builds use; Renovate moves it to the latest release. The [Makefile](Makefile) exports it as `GOTOOLCHAIN`, so the go command downloads it when it is not the installed one; `GOTOOLCHAIN=local` builds with the installed Go instead. |
| **GNU make** | Running the [Makefile](Makefile) targets (`make help` lists them). | Any recent version. |
| **git** | Getting the source; in a git checkout the go command also runs it to record the revision and the version in the binary. | Any recent version. |
| **golangci-lint** | Linting the Go code and formatting it with its bundled gofumpt (`make lint-go`, `make fmt`), configured by [.golangci.yml](.golangci.yml). | Pinned in the [Makefile](Makefile) and run with `go run`, so nothing has to be installed; Renovate bumps the pin. |
| **checkmake** | Linting the Makefile (`make lint-make`). | Pinned in the [Makefile](Makefile) and run with `go run`; Renovate bumps the pin. |
| **actionlint** | Linting the GitHub Actions workflows (`make lint-actions`). | Pinned in the [Makefile](Makefile) and run with `go run`; Renovate bumps the pin. |
| **shellcheck** | Linting the shell scripts (`make lint-shell`); checking the `run:` scripts of the workflows, through actionlint. | For `make lint-shell`, run from its image `koalaman/shellcheck`, pinned by tag and digest in the [Makefile](Makefile); Renovate bumps the pin. actionlint uses the one on `PATH`, when there is one: optional locally, preinstalled on the CI runner. |
| **Node.js** and **npm** | Running markdownlint-cli2 and the Renovate configuration validator through `npx`. | A version both support: markdownlint-cli2 needs Node.js ≥ 22, renovate `^24.11.0` or `^26.13.0`. |
| **markdownlint-cli2** | Linting the Markdown files (`make lint-markdown`), configured by [.markdownlint-cli2.yaml](.markdownlint-cli2.yaml). | Pinned in the [Makefile](Makefile) and run with `npx`, so nothing has to be installed; Renovate bumps the pin. |
| **renovate** (npm) | Validating [renovate.json5](renovate.json5) with `renovate-config-validator --strict` (`make lint-renovate`). | Pinned in the [Makefile](Makefile) and run with `npx`; Renovate bumps the pin. |
| **yamllint** | Linting the YAML files (`make lint-yaml`), configured by [.yamllint.yaml](.yamllint.yaml). | Taken from `PATH` (for example `dev-util/yamllint` or `pip install yamllint`), so the local version is not pinned; CI pins it in [ci.yml](.github/workflows/ci.yml), and Renovate bumps that pin. |
| **sed**, **awk**, **install** | Reading the toolchain from `go.mod`, `make help`, `make install`. | Any POSIX `sed`/`awk` and coreutils `install`. |
| **Docker** | Building the integration image and running the integration tests in its containers (`make integration`); running hadolint and shellcheck (`make lint-docker`, `make lint-shell`). | Any recent version; the legacy builder is enough. Another command that takes the arguments of docker can replace it (`DOCKER=podman`). |
| **hadolint** | Linting the Dockerfile of the integration image (`make lint-docker`). | Run from its image `hadolint/hadolint`, pinned by tag and digest in the [Makefile](Makefile); Renovate bumps the pin. |
| **tar**, **gzip**, **xz**, **sha256sum** | The release archives and their checksums (`make dist`). | GNU tar, for `--sort` and the owner options that make the archives the same on every machine; coreutils `sha256sum`. |

## Integration image

The integration tests run emergup in containers of an image built from
[test/integration/image/Dockerfile](test/integration/image/Dockerfile).

| Dependency | Purpose | Version and updates |
| --- | --- | --- |
| `gentoo/stage3` (`amd64-openrc`) | The system the integration tests run emergup in. | Pinned by its dated tag and digest in the Dockerfile; Dependabot and Renovate bump it, Renovate together with the tree. |
| `gentoo/portage` | The Gentoo tree of the image. | Pinned by its dated tag and digest in the Dockerfile; Dependabot and Renovate bump it, Renovate together with the stage3. |
| `app-admin/sudo` | The elevation of the tests run as an ordinary user. | Installed when the image is built, from the Gentoo binary host when it has the version of the tree, built otherwise; it follows the tree. |

## Continuous integration

[.github/workflows/ci.yml](.github/workflows/ci.yml) and
[.github/workflows/integration.yml](.github/workflows/integration.yml) run the
Makefile targets on GitHub-hosted `ubuntu-latest` runners. The image moves with
GitHub and is not pinned: the tools that decide a result are pinned in the
workflows or in the Makefile, and only helpers such as Docker, pipx and
shellcheck come from the image.

| Dependency | Purpose | Version and updates |
| --- | --- | --- |
| `actions/checkout` | Checking out the repository. | Pinned to a commit SHA in the workflows; Dependabot and Renovate bump it. |
| `actions/setup-go` | Installing the toolchain named in [go.mod](go.mod). | Pinned to a commit SHA in the workflows; Dependabot and Renovate bump it. |
| `mathieudutour/github-tag-action` | Choosing the next version from the commits since the last tag, read as conventional commits, and creating its tag, in the release workflow. | Pinned to a commit SHA; Dependabot and Renovate bump it. |
| **GitHub CLI** (`gh`) | Publishing a release with its archives and notes, in the release workflow. | Preinstalled on the runner. |
| `actions/setup-node` | Installing Node.js for markdownlint-cli2 and the Renovate configuration validator. | Pinned to a commit SHA; Dependabot and Renovate bump it. The Node.js version is the latest LTS. |
| **pipx** | Installing yamllint at the pinned version. | Preinstalled on the runner. |
| **Docker** | Building the integration image and running its containers (`make integration`), and running hadolint and shellcheck (`make lint`). | Preinstalled on the runner. |
| **DCO** GitHub App | Checking that every commit of a pull request is signed off; commits by bots are exempt. | Installed on the repository; maintained by its authors. |
| **Dependabot** | Opening update pull requests for the Go modules, the actions and the images of the integration Dockerfile, one per ecosystem, on Saturday mornings. | Configured by [.github/dependabot.yml](.github/dependabot.yml); part of GitHub. |
| **Renovate** GitHub App (Mend-hosted) | Opening update pull requests for go.mod, the actions, the images of the integration Dockerfile (grouped in one) and the tool pins in the Makefile and the workflow (actions and tool pins grouped in one), on Thursday afternoons. | Configured by [renovate.json5](renovate.json5); installed on the repository, so it needs no token or workflow. |

## Go modules

| Module | Purpose | Version and updates |
| --- | --- | --- |
| `github.com/pelletier/go-toml/v2` | Reading the TOML configuration files; compiled into the binary. It has no dependencies of its own. | Pinned in [go.mod](go.mod); Dependabot and Renovate bump it. |
| `golang.org/x/term` | Reading the answer to a question one key at a time, with the terminal in raw mode only while the key is read; compiled into the binary. | Pinned in [go.mod](go.mod); Dependabot and Renovate bump it. |
| `golang.org/x/sys` | Discarding the keys typed before a question, and required by `golang.org/x/term`; compiled into the binary. | Pinned in [go.mod](go.mod); Dependabot and Renovate bump it. |
| `github.com/anthropics/anthropic-sdk-go/v2` | The Anthropic API backend of AI assistance (`[ai] backend = "api"`): the Messages API, streamed, as the invoking user, with the credentials the SDK finds for that user; compiled into the binary, with the modules it needs: `github.com/tidwall/gjson`, `sjson`, `match` and `pretty`, `github.com/buger/jsonparser`, `github.com/invopop/jsonschema`, `github.com/pb33f/ordered-map/v2`, `github.com/bahlo/generic-list-go`, `github.com/standard-webhooks/standard-webhooks/libraries`, `github.com/go-logr/logr` and `stdr`, `go.opentelemetry.io/otel` (with `metric`, `trace` and `auto/sdk`), `go.yaml.in/yaml/v4`, `golang.org/x/sync`. | Pinned in [go.mod](go.mod); Dependabot and Renovate bump it, and the modules it needs follow it. |
| `github.com/stretchr/testify` | Assertions in the unit tests; not compiled into the binary. | Pinned in [go.mod](go.mod); Dependabot and Renovate bump it. |
| `go.yaml.in/yaml/v3` | Required by testify (indirect). | Pinned in [go.mod](go.mod); follows testify. |

## Runtime

The commands emergup runs on the system it updates. They are the system's
own: emergup does not pin or update them.

| Command | Purpose | Package |
| --- | --- | --- |
| `emerge` | Running the steps of the update; the command line of each step can be changed in the configuration. In the modules step of `emergup kernel`, elevated, rebuilding the external modules for the new kernel (`emerge --oneshot --usepkg=n @module-rebuild`, the default `rebuild-command`); in the modules step of `emergup kernel revert`, the same rebuild, for the running kernel. In its clean step, elevated, keeping the kept trees' slots in the world set (`--noreplace`), taking out the older ones (`--deselect`) and removing them (`--depclean --deselect=n`), after the depclean's `--pretend`, unprivileged. For the failure report, `emerge --info` and `emerge -pqv` for each package that failed, unprivileged. For a request to an AI backend, `emerge --version`, the profile of the system, and `emerge --info` when the user adds it, unprivileged. | `sys-apps/portage` |
| `portageq` | Asking Portage about the system, read-only: unprivileged for the repositories (`repos_config`), the package database (`vdb_path`), where `emergup kernel` also reads the slots of the kernel trees' packages and, when it starts without `dracut`, the USE flags of `sys-kernel/installkernel`, the protected configuration paths (`envvar`), Portage's `MAKEOPTS` for the build of `emergup kernel` (`envvar`) and, when `qfile` is not installed, the packages that own files (`owners`): the package a configuration file belongs to, for the AI, and, for `emergup kernel`, the packages of the running kernel's tree and of the installed trees, those with modules for the running and the new kernel, and, for `emergup kernel revert`, for the kernel undone, and those of the trees of the kernels that clean does not keep; elevated for the preserved libraries (`list_preserved_libs`), since only root and the portage group can read their registry. | `sys-apps/portage` |
| `qfile` | Optional: finding the packages that own files, unprivileged and read-only, where `portageq owners` would otherwise be asked (see above), reading the package database itself in a fraction of a second where `portageq owners` takes several seconds; used when it is on the invoking user's `PATH`. | `app-portage/portage-utils` |
| `smart-live-rebuild` | Listing the live packages whose upstream changed (`--pretend`), elevated, in the smart mode of the live-package rebuild; optional: without it the rebuild goes by the time of the last build. | `app-portage/smart-live-rebuild` |
| `dispatch-conf` | Merging the pending configuration-file updates, the default tool of the config-files step; `etc-update` can be configured instead. | `sys-apps/portage` |
| `find` | Looking for the pending configuration-file updates, and in the emergup mode of the config-files step for the kind of each file they would replace, elevated since some protected directories can be read by root alone; in the install step of `emergup kernel`, listing the files under the listed directories, by default `/boot`, before the install, elevated since an EFI system partition is often root's alone; in its initramfs step, the size of the initramfs of a kernel, elevated when the invoking user cannot look into its directory; in its install step, the kind of each of the bootloader's saved files before they are put back, elevated; in `emergup kernel revert`, listing the backups of the upgrades that have a record or the listing of the install (`find -H`), and the files under the listed directories again, in its uninstall step, elevated since the backups and an EFI system partition are often root's alone; read-only. | `sys-apps/findutils` |
| `diff`, `cmp` | In the emergup mode of the config-files step: showing the differences between a file and its update or its merge (`diff`, the default `diff-command`), and comparing them (`cmp`), as the invoking user when they can read both files, elevated otherwise; read-only. In the configure step of `emergup kernel`, showing the differences between the running kernel's configuration and the new one (`diff`, the default `diff-command`), as the invoking user. | `sys-apps/diffutils` |
| `diff3` | In the emergup mode of the config-files step, merging a file and its update from their base, elevated since only root can read the archive of the bases; read-only, its output kept by emergup. | `sys-apps/diffutils` |
| `sdiff` | In the emergup mode of the config-files step, the default `merge-command`, which merges a file and its update line by line, attached to the terminal, as the invoking user when they can read both files, elevated otherwise. | `sys-apps/diffutils` |
| `mkdir`, `cp`, `mv`, `rm` | In the emergup mode of the config-files step, elevated: making the backup and archive directories, backing a file up before it is replaced, writing a merge into its update and replacing the file with it, and removing the updates settled. In the backup step of `emergup kernel`, elevated: making the directory of an upgrade's backup (`mkdir`), which its install step makes when the backup step did not run; in its install step, saving the bootloader's files into the backup (`cp --archive --parents`, root to root), and, when it or a later step failed, putting them back at the end of the run (`cp --archive`, after `rm --recursive` for a directory). In the uninstall step of `emergup kernel revert`, elevated, once asked: removing the modules and the files of the kernel undone (`rm --recursive --one-file-system`). | `sys-apps/coreutils` |
| `eselect` | Showing the unread news items and marking them read (`eselect news read new`), the default command of the news step and of `emergup news`: as the invoking user when they can write Portage's record of the news read, elevated otherwise. Making the tree chosen by `emergup kernel` the one of `/usr/src/linux` (`eselect kernel set`), elevated, and, in `emergup kernel revert`, the running kernel's tree again. | `app-admin/eselect` |
| `cat` | Copying the build log of a package that failed into the failure report, elevated and read-only, since only Portage's own user can read it; in the emergup mode of the config-files step, reading a base out of the archive, elevated, and a merge the invoking user made, as that user; in `emergup kernel revert`, reading the records of the upgrades and the listing of the files that the install saved, elevated and read-only, since the backups are root's alone. | `sys-apps/coreutils` |
| `claude` | The Claude Code backend of AI assistance, when the configuration chooses it: explaining a question's material (`claude -p`, the answer streamed), chatting about it (`claude --resume`) and investigating a failed step (`claude -p` with `--tools`, `--permission-mode dontAsk`, `--add-dir`, `--allowedTools`, `--disallowedTools` and `--max-budget-usd`, checked with Claude Code 2.1.325), as the invoking user, in emergup's state directory. `emergup config ai` asks it whether the invoking user is logged in (`claude auth status`). Optional. | `dev-util/claude-code` |
| `install` | Putting the drop-in of `emergup config ai` in `/etc/emergup/config.d/`, elevated, from a temporary file of the invoking user; in the emergup mode of the config-files step, keeping a file's update in the archive, elevated, and writing a merge, as the invoking user or elevated; in the backup step of `emergup kernel`, writing the running kernel's configuration and the record of the upgrade into its backup, elevated; in its install step, writing the listing of the files under the listed directories into the upgrade's backup, elevated; in its configure step, copying the running kernel's configuration into the new tree, elevated, and into the run directory for the differences and the help of the new options, as the invoking user, and writing the listing of the options there, as that user; with AI assistance, copying the configuration made into the run directory, as that user, for the values an AI proposed, and installing that copy in the new tree once the user confirms it, elevated. | `sys-apps/coreutils` |
| `uname` | Finding the release of the running kernel (`uname -r`), for `emergup kernel` and its revert, unprivileged. | `sys-apps/coreutils` |
| `grep` | In the bootloader step of `emergup kernel`, elevated and read-only: finding the files of the bootloader's configuration that name the new kernel, its release matched alone (`grep --recursive --files-with-matches --extended-regexp`), and its initramfs (`--fixed-strings`), which prints only their names; in the bootloader step of `emergup kernel revert`, likewise, those that name the release undone and the running release. | `sys-apps/grep` |
| `grub-mkconfig` | In the bootloader step of `emergup kernel`, elevated: making GRUB's configuration for the new kernel, the default `command`, and, in `emergup kernel revert`, again without the kernel undone; another bootloader's command, or none, can be configured. | `sys-boot/grub` |
| `dracut` | In the initramfs step of `emergup kernel`, elevated: making the new kernel's initramfs when it needs one, as the running kernel has one, no `command` is configured and the install has not made it (`dracut --force --kver <release> <image>`); `installkernel` with USE `dracut` makes it itself. Without `dracut`, a `command` or `installkernel` with USE `dracut` or `ugrd`, a system that needs an initramfs is told at the start how to set one up. | `sys-kernel/dracut` |
| `eclean-kernel` | Optional, and only when configured: the cleaner of the clean step of `emergup kernel`, as the example configuration shows it, elevated, once asked, removing what Portage does not own of the kernels not kept; none runs by default. | `app-admin/eclean-kernel` |
| `make` | In the build step of `emergup kernel`, elevated: building the kernel in the new tree (`make`, the default `command`, with Portage's `MAKEOPTS`). In its modules step, elevated: installing the new kernel's modules (`make modules_install`, the default `command`). In its install step, elevated: installing the new kernel (`make install`, the default `command`), which runs `installkernel` (`sys-kernel/installkernel`) when it is installed, and that may also make an initramfs and update the bootloader's configuration. In its configure step, elevated: in the new tree, giving the new options of its configuration their defaults (`make olddefconfig`, the default `command`) and the configuration tool (`make menuconfig`, the default `tool`); in the new tree and in the running kernel's, writing the help of the new and the removed options (`make helpnewconfig`, the default `help-command`), read-only; with AI assistance, in the new tree, giving the copy of the configuration with the values an AI proposed the defaults of its other options (`command`, with `KCONFIG_CONFIG=<copy>` and `KCONFIG_OVERWRITECONFIG=1`). | `dev-build/make` |
| `scripts/config` | In the configure step of `emergup kernel`, with AI assistance, as the invoking user: setting the values an AI proposed on a copy of the configuration made, in the run directory, with the script of the new tree, once the user sends the request with `d`. | the kernel sources, such as `sys-kernel/gentoo-sources` |
| `less` | In the configure step of `emergup kernel`, showing the listing of the new, removed and changed options, attached to the terminal, as the invoking user, when `PAGER` names no other pager. | `sys-apps/less` |
| `lspci` | Optional: at the question of the configure step of `emergup kernel`, with AI assistance, adding the PCI devices and their drivers (`lspci -k`) to a request, when the user asks for the hardware (`h`), as the invoking user; without it, the hardware is added without them. | `sys-apps/pciutils` |
| `lsmod` | At the question of the configure step of `emergup kernel`, with AI assistance, adding the loaded modules to a request, when the user asks for the hardware (`h`), as the invoking user, found on their `PATH` or in `/usr/sbin`, `/sbin` or `/usr/local/sbin`. | `sys-apps/kmod` |
| `sudo`, `doas` or `run0` | Running the commands that need root, when emergup is not root; the first one installed, or the one the configuration names. With sudo, `sudo -v` first authenticates the invoking user before each of them, unless `[elevation] validate` is false. | `app-admin/sudo`, `app-admin/doas`, `sys-apps/systemd` |

With the API backend of AI assistance, emergup also connects to the Anthropic
API, `https://api.anthropic.com`, or the address of `ANTHROPIC_BASE_URL`, as
the invoking user, with that user's credentials.
