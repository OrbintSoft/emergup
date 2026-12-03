# SPDX-License-Identifier: GPL-3.0-or-later

# @ECLASS: kernel-install.eclass
# @MAINTAINER:
# emergup's integration tests
# @SUPPORTED_EAPIS: 8
# @BLURB: A stand-in for Gentoo's kernel-install eclass
# @DESCRIPTION:
# Every distribution kernel of Gentoo inherits kernel-install, which
# installs the kernel, its initramfs and its boot entry. This stand-in, in
# the test repository alone, does nothing: it gives the distribution kernel
# of the tests the eclass Portage records for one, and installs nothing.
