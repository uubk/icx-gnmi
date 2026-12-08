# icx-gnmi

A gNMI gateway (with gNOI and gNSI) for Brocade/Ruckus ICX 6xxx switches running FastIron 08.0.30. These
switches only have a CLI, so the gateway presents their configuration and operational state as YANG-modelled
trees and turns gNMI Set requests into CLI commands over SSH. The FastIron grammar and the configuration
engine work without a switch and can be used as a library.

Build with `bazel build //:icx-gnmi`, or use `ghcr.io/uubk/icx-gnmi`. Run `icx-gnmi -h` for its flags.

Status: pre-alpha. Not affiliated with Ruckus or CommScope. FastIron is a registered trademark of the two companies.
