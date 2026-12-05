#!/bin/bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# Stands in for a dracut that fails, as one whose configuration lacks what
# it needs does: it makes nothing, says so, and exits with status 1.

echo "${0##*/}: the stand-in of a dracut that fails makes no initramfs" >&2
exit 1
