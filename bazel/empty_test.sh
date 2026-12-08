#!/bin/sh
# Fails when the file named holds anything, and prints it.
if [ -s "$1" ]; then
	cat "$1"
	exit 1
fi
