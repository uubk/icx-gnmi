"""A program built for the Linux platforms it ships on: static, and stamped with the commit."""

# The platforms a program ships on, and the platform rules_go defines for each.
RELEASE_PLATFORMS = {
    "linux_amd64": "@rules_go//go/toolchain:linux_amd64",
    "linux_arm64": "@rules_go//go/toolchain:linux_arm64",
}

def _release_transition_impl(_settings, attr):
    return {
        "//command_line_option:platforms": [str(Label(RELEASE_PLATFORMS[attr.platform]))],
        "//command_line_option:stamp": True,
        "@rules_go//go/config:pure": True,
    }

_release_transition = transition(
    implementation = _release_transition_impl,
    inputs = [],
    outputs = [
        "//command_line_option:platforms",
        "//command_line_option:stamp",
        "@rules_go//go/config:pure",
    ],
)

def _release_binary_impl(ctx):
    binary = ctx.attr.binary[0][DefaultInfo].files_to_run.executable
    out = ctx.actions.declare_file(ctx.label.name + "/" + ctx.attr.program)
    ctx.actions.symlink(output = out, target_file = binary, is_executable = True)
    return [DefaultInfo(files = depset([out]))]

release_binary = rule(
    implementation = _release_binary_impl,
    doc = """The Go program binary built for platform as <name>/<program>.

    The release build is static and stamped with the commit
    (bazel/workspace_status.sh), whatever the command line says.""",
    attrs = {
        "binary": attr.label(
            mandatory = True,
            executable = True,
            cfg = _release_transition,
        ),
        "platform": attr.string(
            mandatory = True,
            values = RELEASE_PLATFORMS.keys(),
        ),
        "program": attr.string(mandatory = True),
    },
)
