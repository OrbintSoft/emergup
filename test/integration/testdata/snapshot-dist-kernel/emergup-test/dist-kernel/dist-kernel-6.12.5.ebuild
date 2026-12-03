# SPDX-License-Identifier: GPL-3.0-or-later

EAPI=8

inherit kernel-install

DESCRIPTION="A distribution kernel, which emergup kernel refuses to upgrade"
HOMEPAGE="https://github.com/OrbintSoft/emergup"
S="${WORKDIR}"

LICENSE="GPL-3+"
SLOT="${PV}"
KEYWORDS="amd64"

# The kernel's tree, as a distribution kernel installs one for the external
# modules: here an empty one.
src_install() {
	keepdir "/usr/src/linux-${PV}-dist"
}
