# SPDX-License-Identifier: GPL-3.0-or-later
#
# The image the integration tests run emergup in: a Gentoo stage3 with the
# Gentoo tree, sudo, an ordinary user who may use it, and the test
# repository emergup-test. The repository syncs from an upstream copy in
# the image, so a test needs no network. The emergup binary is not in the
# image: each test mounts the one under test.
#
# Both images are pinned by digest; Renovate and Dependabot update them.
# What changes least comes first, so that a change to the test repository
# rebuilds only the last layers.

FROM docker.io/gentoo/portage:20261208@sha256:2883e196566d0636b4d5550f4ed2c299d58760635c43ac974b896d1b871f0179 AS tree

FROM docker.io/gentoo/stage3:amd64-openrc-20261207@sha256:9870cc1050c99bfd39b9fc83f8526b6956e1f72a8cb30cabea10cfdb4975ce25

COPY --from=tree /var/db/repos/gentoo /var/db/repos/gentoo
COPY etc/portage/make.conf /etc/portage/make.conf

# sudo comes from the Gentoo binary host when it has the version of the
# tree, and is built otherwise. Then every package installed goes into the
# world set, so that the depclean removes only what a test leaves behind.
RUN emerge --quiet --getbinpkg --noreplace app-admin/sudo \
    && rm -rf /var/cache/binpkgs/* /var/cache/distfiles/* \
    && qlist --installed --slots > /var/lib/portage/world

# tester is the ordinary user who starts emergup.
RUN useradd --create-home tester
COPY tester.sudoers /etc/sudoers.d/tester
RUN chmod 0440 /etc/sudoers.d/tester \
    && visudo --check --strict

# The tests give a command its input through this script, inside the
# container, rather than through the standard input of docker exec; it is
# executable in the repository, and COPY keeps its mode.
COPY emergup-test-input.sh /usr/local/bin/emergup-test-input

# The stand-ins of make helpnewconfig and make olddefconfig in the kernel
# trees of the tests, which their Makefile runs.
COPY emergup-test-helpnewconfig.sh /usr/local/bin/emergup-test-helpnewconfig
COPY emergup-test-olddefconfig.sh /usr/local/bin/emergup-test-olddefconfig

# The system boots with GRUB: a stand-in of grub-mkconfig, and the
# configuration it makes, as the bootloader step of emergup kernel expects
# by default. The image merges /usr/sbin into /usr/bin, which every PATH
# has; the stand-in goes in /usr/local/sbin instead, a directory of the
# programs root runs that an ordinary user's PATH lacks, as /usr/sbin is
# on a system that keeps it apart.
COPY grub-mkconfig.sh /usr/local/sbin/grub-mkconfig
RUN mkdir --parents /boot/grub \
    && grub-mkconfig -o /boot/grub/grub.cfg

# dracut is installed: the initramfs step of emergup kernel makes with it
# the new kernel's initramfs when the install has made none. A stand-in,
# in /usr/local/sbin as grub-mkconfig's is.
COPY dracut.sh /usr/local/sbin/dracut

COPY etc/ /etc/

# The test repository: its upstream, then the synced copy Portage uses,
# with the package installed that the update tests upgrade, and the kernel
# sources that the running kernel of the kernel tests is built from. Last,
# the news items emerge marked unread, those of the Gentoo tree, are read,
# so that a run finds none unread: a test publishes the news it needs.
COPY repo/ /srv/emergup-test/
RUN emerge --sync emergup-test \
    && emerge --quiet emergup-test/upgrade emergup-test/kernel-sources \
    && eselect news read --quiet all
