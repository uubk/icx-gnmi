#!/bin/sh
# Prints what stamped builds carry as the gateway's build: the commit as the
# revision, and as the version the nearest tag or else the short commit, with
# -dirty when the tree differs from it.
rev=$(git rev-parse HEAD 2>/dev/null) || exit 0
echo "STABLE_ICX_GNMI_REVISION $rev"
echo "STABLE_ICX_GNMI_VERSION $(git describe --tags --always --dirty --abbrev=12)"
