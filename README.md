# minigit

minigit is a Git implementation written from scratch in Go, using only the
standard library. Repositories it writes are valid for the real git,
it reads repositories that git writes (as long as their objects are
loose), and given the same files, author, committer and timestamps it
produces exactly the same blob, tree, commit and tag hashes as git.

This is version 1: the object model and the local commands. Packfiles,
the smart HTTP protocol, three-way merge and blame are planned for later
versions, and the code is laid out so they can be added without
reworking what exists (see [Design](#design)).

## Commands

| Command | Supported |
|---|---|
| `init` | `-b/--initial-branch`, `-q`; honors `init.defaultBranch` |
| `hash-object` | `-t <type>`, `-w`, `--stdin`; validates non-blob types |
| `cat-file` | `-t`, `-s`, `-p`, `-e`, `<type> <object>` (peels tags) |
| `add` | paths and directories, `-A`, `-u`, `-f`, `-n`, `-v`; stages deletions under the pathspec like git 2.x; honors `.gitignore` |
| `rm` | `-r`, `--cached`, `-f`, `-q`; refuses to lose staged or local changes |
| `commit` | `-m` (repeatable), `-F <file>`/`-F -`, `-a`, `--amend`, `--no-edit`, `--author`, `--allow-empty`, `--allow-empty-message`, `--cleanup=`, `-q` |
| `log` | default (medium), `--oneline`, `--pretty=short/full/raw`, `--format=` (common placeholders), `-n`, `<a>..<b>`, `^<rev>` |
| `branch` | list (with patterns), create (`-f`), delete (`-d`/`-D`), rename (`-m`), `--show-current` |
| `tag` | list (`-l <pattern>`), lightweight, annotated (`-a`, `-m`, `-F`), `-f`, `-d` |
| `checkout` | branch, commit or tag (detached), `-b/-B`, `--detach`, `-f`, `[<tree-ish>] -- <paths>` |
| `status` | long, `-s`, `--porcelain` (v1), `-b`, `-u{no,normal,all}` |
| `diff` | work tree vs index, `--cached [<commit>]`, `<commit>`, `<a> <b>`, `<a>..<b>`, `-U<n>`, `--stat`, `--name-only`, `--name-status`, `--exit-code`, `--quiet`, `-- <paths>` |
| plumbing | `rev-parse`, `ls-files [-s]`, `ls-tree [-r] [-t]`, `write-tree` |

Revisions accept full and abbreviated object names, `HEAD`/`@`, branch,
tag and other ref names (searched in git's order), and the suffixes `^`,
`^N`, `~N`, `^{}`, `^{commit}`, `^{tree}` and so on. `-C <dir>` works as in
git.

Author and committer identities come from `GIT_AUTHOR_NAME`,
`GIT_AUTHOR_EMAIL`, `GIT_AUTHOR_DATE`, `GIT_COMMITTER_NAME`,
`GIT_COMMITTER_EMAIL` and `GIT_COMMITTER_DATE`, falling back to
`user.name` and `user.email` from the repository, `$XDG_CONFIG_HOME/git/config`
or `~/.gitconfig` (or `GIT_CONFIG_GLOBAL`), exactly as git does. Dates
accept git's internal `<unix> <tz>` form (with or without `@`), RFC 2822
and ISO 8601; a date without a zone takes the local zone at that moment,
as git does.

## Build and test

Go 1.22 or later. There are no dependencies beyond the standard library.

```sh
go build -o minigit ./cmd/minigit     # the binary
go vet ./...
go test -race ./...                   # unit, fuzz-seed and interop tests
go test -short ./...                  # fewer random seeds (25 instead of 300)
```

Useful knobs for the interop tests:

* `MINIGIT_SEEDS=1000` runs more random repositories;
  `MINIGIT_FIRST_SEED=5000` starts from another seed.
* `MINIGIT_RACE_BINARY=1` also builds the minigit binary under test with
  `-race`. It is off by default because a race-instrumented binary takes
  about a second to start on macOS, which makes thousands of invocations
  very slow. The library code always runs under `-race` in the unit tests.

Run a fuzz target for longer with, for example:

```sh
go test -run XXX -fuzz FuzzDecodeCommit -fuzztime 1m ./internal/object
```

Fuzz targets: `FuzzDecodeTree`, `FuzzDecodeCommit`, `FuzzDecodeTag`,
`FuzzParseSignature` (object), `FuzzLooseObject` (odb), `FuzzDecode`
(index), `FuzzParsePacked` (refs) and `FuzzUnified` (diff).

## Design

```
cmd/minigit         main: hands argv to internal/cli
internal/object     object IDs and byte-exact blob/tree/commit/tag codecs
internal/odb        loose object store (zlib, SHA-1 verified on read)
internal/refs       HEAD, symbolic refs, loose refs, packed-refs
internal/index      index file v2/v3/v4 reader, v2/v3 writer
internal/config     git-config parser
internal/lockfile   git's "<file>.lock" + rename protocol
internal/diff       linear-space Myers diff and unified output
internal/quote      git's C-style path quoting
internal/repo       repository discovery, revisions, add/rm/commit/checkout/status logic
internal/cli        command-line parsing and output formats
internal/interop    tests that run minigit and git side by side (test-only)
```

**Objects.** `object` encodes and decodes the four object types
exactly as git stores them (`"<type> <size>\0" + content`, SHA-1 over
that). Trees sort entries the way git does, comparing directory names as
if they ended in `/`, and write modes without leading zeros (`40000`).
Commits and tags keep unknown headers such as `gpgsig`, `mergetag` and
`encoding`, multi-line values included, so they are re-encoded
byte for byte.

**Object store.** `odb` writes zlib-compressed loose objects through a
temporary file and a rename, read-only like git's. Every read checks the
declared size and that the content hashes to the object's name, so damage
is reported as "object X is corrupt: …" rather than returned. All access
goes through the `Store` type. The packfile reader planned for v2 will sit
behind it, and so will alternates.

**Packfiles in v1.** minigit does not read packs yet, but it never
mistakes a packed object for a missing one. If a lookup misses and
`objects/pack/*.pack` exists, the error names the packfiles and explains
how to unpack them. `packed-refs` is read fully, and deleting a packed ref
rewrites that file.

**Refs.** `refs` implements git's files backend: `HEAD` as a symbolic ref,
loose refs under `refs/`, `packed-refs` (peeled lines included), ref-name
validation using `check-ref-format`'s rules, file/directory conflict
checks, and lock-file updates.

**Index.** `index` reads versions 2, 3 and 4 and writes version 2, or 3
when an entry carries extended flags such as intent-to-add. A unit test
checks that re-encoding an index git wrote reproduces git's entry bytes
exactly. Stat data uses the same fields as git. Racily-clean entries (a
file modified in the same timestamp tick as the index) are re-hashed
rather than trusted, so a same-size edit made within the same second is
still detected. Optional extensions (cached tree, untracked cache, etc.)
are dropped on write, which git tolerates. Required ones (split index,
sparse index) are refused with an explanation.

**Working tree logic.** `repo` contains the porcelain:

* `add` (git 2.x semantics, with ignore rules and stat-based skipping).
* `rm` (git's safety checks).
* Commit creation, with git's identity sanitizing ("crud" trimming),
  date parsing and `stripspace` message cleanup.
* `checkout`, using git's two-way merge rules. Local changes to paths the
  switch does not touch are carried over. The switch is refused, before
  anything is written, if it would overwrite local or untracked changes.
  Tree paths containing `.git`, `..` or empty components are refused.
* Status, with git's untracked-directory collapsing.
* `.gitignore` matching, ported from git's `wildmatch`.

**Diff.** `diff` interns lines and runs Myers' O(ND) algorithm in its
linear-space, divide-and-conquer form, so memory stays linear even for
large files. The unified formatter follows git: hunk ranges with the
`,1` omitted, merging of hunks whose gaps are ≤ 2×context, the default
function-name heuristic in `@@` headers, and `\ No newline at end of file`.
The `cli` layer adds git's extended headers (`new file mode`, `old mode`,
`index a..b mode`, `Binary files … differ`, tab after names containing a
space).

**Designed for what comes next.** Every command goes through `repo`,
which only sees objects via `odb.Store` and refs via `refs.Store`. A pack
reader and pack writer slot in behind those two types. The smart HTTP
protocol needs object enumeration (`Repo.Walk` plus tree flattening, which
exist) and ref advertisement (`refs.Store.List`). Three-way merge will
build on `Repo.SwitchTrees`, whose structure is unpack-trees' two-way
merge, and on the index's support for stages 1–3, which it already reads,
writes and reports in `status`. Blame will reuse `diff.Diff`, which
returns line-level match information rather than only text.

## How it was verified against real git

Real git (2.54 here) is used only as a test oracle in `internal/interop`;
minigit never runs it. These tests build the minigit binary and run each
step with both tools, in temporary directories. The environment is fixed:
`HOME`, `GIT_CONFIG_GLOBAL`, `GIT_CONFIG_NOSYSTEM`, `TZ`, `LC_ALL`, author
and committer, and dates that advance by a fixed tick. If git is not
installed, they skip with a message saying so.

* **Hashes.** Blobs, trees, commits and tags must match git's hashes for
  awkward inputs: empty and binary files, executables, symlinks, names
  with spaces, quotes, tabs and UTF-8, and `a-b`/`a.b`/`a/`/`a0`, whose
  order differs between naive sorting and git's tree order. The commit
  cases cover every date format, message cleanup mode, multiple `-m`,
  `-F`, `-a`, `--amend` and `--author`, plus a history in which git and
  minigit take turns committing to the same repository.
* **Validity.** `git fsck --full --strict` must pass on every repository
  minigit writes. git must also read minigit's index (`git ls-files -s`,
  `git status`) and see the same thing minigit does.
* **Reading git's repositories.** For every object in repositories git
  made, `cat-file -t/-s/-p` and `rev-parse` must give git's output. So
  must `log` in every format on histories with merges and tied
  timestamps, and `ls-files` and `status` on git's index. Packed and
  corrupt repositories must produce clear errors.
* **Porcelain behavior.** For `add`, `rm`, `branch`, `tag`, `checkout`
  and `status`, the tests compare the index, work tree contents (types,
  executable bits, symlink targets), refs and `status` output with
  git's. That includes the cases where checkout must refuse, or must
  carry local changes over.
* **Diff.** `diff`, `diff --cached`, `diff <commit>` and `diff <a> <b>`
  must match git's output byte for byte (with git's rename detection
  off), including `-U0`/`-U1`, `--stat`, `--name-status`, mode changes,
  type changes, binary, empty and no-newline files. Random edits are
  diffed by minigit and applied with `git apply --index` at context 3, 1
  and 0, and the result must be exactly the target tree.
* **Random repositories.** A generator drives both tools through the
  same random histories. Each history has 6–15 commits of random file
  creations, edits, renames, deletes, executable-bit flips, symlinks,
  file↔directory swaps, binary and empty files in nested directories,
  plus branches, lightweight and annotated tags, and checkouts of
  branches and detached commits. After every step it compares `status`,
  `diff --name-status`, `ls-files -s`, `HEAD`, the work tree and the
  refs. At the end it runs `git fsck`, checks minigit's `log`, `status`,
  `ls-files` and `ls-tree` on git's repository, and applies a minigit diff
  between two random commits with `git apply --cached`, which must give
  the expected tree. The default run uses 300 seeds, and 2,000 seeds
  were also run during development. The generator found five minigit
  bugs, all fixed and all now covered by deterministic tests:
  * `status` listed an untracked directory `d/` that had replaced a
    tracked file `d`. git hides it.
  * `checkout` could not replace a directory that held only empty
    sub-directories with a file. git removes such a directory.
  * minigit followed a symlinked parent directory to a tracked file
    beneath it. git treats any path with a symlink as a leading
    component as deleted.
  * `status` crashed on a tracked path under a symlink loop. git skips
    such a path with a warning.
  * `diff --stat` printed byte sizes for a binary file whose content was
    unchanged (a mode-only change). git prints just `Bin` when both
    object IDs are known.

  It also showed that git's automatic gc can pack objects partway through
  a test, so the sandbox sets `gc.auto=0`.

## Known limits

* **No packfiles.** Repositories whose objects are packed (any clone,
  anything after `git gc`) give a clear error naming the packs. To use
  minigit on one, unpack it: move the pack out of `objects/pack` and run
  `git unpack-objects < pack-….pack`. Alternates are reported the same
  way.
* **SHA-1 only**, repository format 0 or 1 with the files ref backend.
  Repositories using `objectFormat=sha256`, reftable, linked worktrees,
  split or sparse indexes, or bare repositories are refused with a
  message.
* **No rename detection.** `status` and `diff` show a rename as a deletion
  plus an addition. Git detects renames by default, so the tests compare
  against `git … --no-renames`.
* **No binary patches.** `diff` prints `Binary files … differ`, like
  git without `--binary`, so such patches cannot be applied.
* **No merge, rebase, stash, reset, restore, switch, remotes or
  submodules.** Merge commits made by git are read and logged correctly,
  but minigit cannot create them. It refuses to commit while
  `MERGE_HEAD` exists. Unmerged index entries are shown in `status` but
  cannot be resolved. Gitlinks are kept in trees, but minigit refuses to
  check out a submodule.
* **No reflogs.** minigit does not write `logs/`. A detached HEAD is
  therefore always described as "detached at", and `@{…}` revisions are
  not supported.
* **Checkout protects ignored files.** If an ignored file sits where
  checkout needs to write, minigit refuses, as it does for any untracked
  file. git treats ignored files as expendable and overwrites them.
* **No editor.** `commit` and annotated `tag` need `-m` or `-F`.
* **No identity guessing.** If no name and email are configured, minigit
  stops with git's "Please tell me who you are" message instead of
  guessing from the user name and host as git sometimes does.
* **Pathspecs are literal paths** (a file, a directory, or `:/` with
  `add`). Globs and magic pathspecs are not supported, and `log` cannot
  be limited to paths.
* **Output differences.**
  * `log` does not decorate, and supports only the formats listed above.
  * `diff` always abbreviates object names to 7 digits; git lengthens
    them when 7 are ambiguous.
  * `diff --stat` scales long bars more simply than git (identical for
    small changes).
  * Diffs are minimal Myers diffs. Git's indent heuristic sometimes
    places an ambiguous hunk differently, though the result is
    equivalent and applies the same.
  * The hints in long-format `status` name minigit commands, not git's.
* **Only some config is read.** That covers `user.*`, `core.fileMode`,
  `core.ignoreCase`, `core.excludesFile`, `core.bare`, `init.defaultBranch`,
  `core.repositoryFormatVersion` and `extensions.*`. System-wide
  `/etc/gitconfig` and `include` directives are ignored. CRLF conversion
  (`core.autocrlf`, `.gitattributes`) is not applied, which matches git's
  defaults on macOS and Linux.
* **File systems.** Paths are taken as bytes. On macOS, Unicode
  normalization (`core.precomposeUnicode`) and case-insensitive name
  clashes are not handled the way git handles them. Nested repositories
  inside the work tree are skipped rather than shown as untracked.
* **Platform.** minigit is built and tested on macOS (arm64).
  `go vet ./...` passes and the binary builds for Linux, FreeBSD and
  Windows, but the test suite has not been run on those systems.

## License

MIT, see [LICENSE](LICENSE). Copyright (c) 2026 Shahid Ul Islam.
