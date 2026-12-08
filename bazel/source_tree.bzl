"""A repository of links to every Go file of the main repository, for the test that reads all of them."""

# The directories that hold no sources: these names, and names starting with
# bazel-.
_SKIPPED = [".claude", ".git", ".idea", ".superpowers", "bin"]

def _skipped(entry):
    return entry.basename in _SKIPPED or entry.basename.startswith("bazel-")

def _source_tree_impl(rctx):
    root = rctx.workspace_root
    prefix = len(str(root)) + 1
    files = []
    dirs = [root]

    # Starlark has no while loop; the bound is never reached.
    for _ in range(1000000):
        if not dirs:
            break
        d = dirs.pop()

        # A watched listing makes Bazel fetch the repository again when a
        # file or directory is added or removed, a watched file when it
        # changes.
        for e in d.readdir(watch = "yes"):
            if e.is_dir:
                if not _skipped(e):
                    dirs.append(e)
            elif e.basename.endswith(".go") or e.basename == "go.mod":
                rel = str(e)[prefix:]
                rctx.watch(e)
                rctx.symlink(e, rel)
                files.append(rel)
    rctx.file("BUILD.bazel", """\
filegroup(
    name = "go",
    srcs = {go},
    visibility = ["//visibility:public"],
)

exports_files(["go.mod"])
""".format(go = repr(sorted(files))))

source_tree = repository_rule(
    implementation = _source_tree_impl,
    local = True,
    doc = "Links every Go file of the main repository, and fetches again when one is added, removed or changed.",
)
