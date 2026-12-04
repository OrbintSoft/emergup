#!/bin/bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# Stands in for GRUB's grub-mkconfig in the integration tests, whose
# containers boot no kernel. Given -o and a file, it writes into the file,
# for root alone, a password line, as a GRUB configuration can hold, then
# a menu entry for each kernel image in /boot, with the initramfs of its
# release when /boot has one: paths relative to the partition, as GRUB
# writes them.
#
# usage: grub-mkconfig -o <file>

set -euo pipefail

if [[ $# -ne 2 || "$1" != -o ]]; then
	echo "usage: ${0##*/} -o <file>" >&2
	exit 2
fi

umask 077

{
	printf 'set superusers="root"\npassword_pbkdf2 root grub.pbkdf2.sha512.10000.EMERGUP-TEST-HASH\n'

	for kernel in /boot/vmlinuz-*; do
		[[ -e $kernel ]] || continue

		release=${kernel#/boot/vmlinuz-}
		printf "menuentry 'Gentoo GNU/Linux, with Linux %s' {\n\tlinux /vmlinuz-%s\n" "$release" "$release"

		if [[ -e /boot/initramfs-$release.img ]]; then
			printf '\tinitrd /initramfs-%s.img\n' "$release"
		fi

		printf '}\n'
	done
} >"$2"
