#!/bin/bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# Stands in for the installer of a driver that no package installs, as
# NVIDIA's .run is: given the release of a kernel that is not running, it
# installs the driver's module for that kernel where such an installer
# does, under the kernel/ directory of the release's modules.
#
# usage: emergup-test-vendor-installer --kernel-name=<release>

set -euo pipefail

[[ $# -eq 1 && $1 == --kernel-name=?* ]] || {
	echo "usage: ${0##*/} --kernel-name=<release>" >&2
	exit 2
}

release=${1#--kernel-name=}
module=/lib/modules/$release/kernel/drivers/video/emergup-vendor.ko

mkdir -p "${module%/*}"
echo "the vendor's module of $release" >"$module"
