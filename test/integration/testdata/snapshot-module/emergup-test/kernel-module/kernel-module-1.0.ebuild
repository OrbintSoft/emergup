# SPDX-License-Identifier: GPL-3.0-or-later

EAPI=8

DESCRIPTION="An external kernel module the integration tests of emergup rebuild"
HOMEPAGE="https://github.com/OrbintSoft/emergup"
S="${WORKDIR}"

LICENSE="GPL-3+"
SLOT="0"
KEYWORDS="amd64"

# The module of the kernel of /usr/src/linux, where the external modules of
# that kernel's release go, as linux-mod-r1 installs one: so @module-rebuild
# has this package, and installing it again builds the module for the
# kernel that eselect kernel has chosen.
src_install() {
	local release
	release=$(</usr/src/linux/include/config/kernel.release) || die
	insinto "/lib/modules/${release}/extra"
	newins - emergup-test.ko <<<"the module of ${release}"
}
