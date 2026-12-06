#!/bin/bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# Stands in for DKMS: dkms autoinstall -k <release> builds the module
# registered with it for that kernel, and installs it where DKMS does,
# under updates/dkms in the directory of the release's modules.
#
# usage: dkms autoinstall -k <release>

set -euo pipefail

[[ $# -eq 3 && $1 == autoinstall && $2 == -k ]] || {
	echo "usage: ${0##*/} autoinstall -k <release>" >&2
	exit 2
}

module=/lib/modules/$3/updates/dkms/emergup-vendor.ko

mkdir -p "${module%/*}"
echo "the module DKMS built for $3" >"$module"
