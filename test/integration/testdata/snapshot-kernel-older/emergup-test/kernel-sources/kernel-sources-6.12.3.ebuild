# SPDX-License-Identifier: GPL-3.0-or-later

EAPI=8

DESCRIPTION="Kernel sources the integration tests of emergup upgrade"
HOMEPAGE="https://github.com/OrbintSoft/emergup"
S="${WORKDIR}"

LICENSE="GPL-3+"
# Each version in a slot of its own, as the kernel sources of Gentoo.
SLOT="${PV}"
KEYWORDS="amd64"

# The tree, /usr/src/linux-${PV}-emergup, with a Makefile that sets its
# version as a kernel's does, and the stand-in of scripts/config.
src_install() {
	sed -e "s/@VERSION@/$(ver_cut 1)/" -e "s/@PATCHLEVEL@/$(ver_cut 2)/" -e "s/@SUBLEVEL@/$(ver_cut 3)/" \
		"${FILESDIR}"/Makefile.in >Makefile || die
	insinto "/usr/src/linux-${PV}-emergup"
	doins Makefile
	exeinto "/usr/src/linux-${PV}-emergup/scripts"
	newexe "${FILESDIR}"/config.sh config
}
