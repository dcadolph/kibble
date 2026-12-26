# How kibble judges

This is the design behind the verdicts: what runs, what each status means, and why the
rules are shaped the way they are. The front page says what kibble does. This page says
why it can be trusted to say so.

## What runs

kibble reads a repository's README, finds the install commands, and runs each one in a
fresh container with nothing preinstalled. It smoke-tests the installed binary and
reports which steps a brand-new user could actually complete.

The tool is named for the checkout's origin when that is a GitHub repository, and for
its directory otherwise, and the report says which beside the name. A workflow that
checked pipx out into its own workspace root put it in a directory named for the
workflow's repository, and the run called pipx kibble. A clone of a fork is named for the
fork, which is the reader's own repository. The workflow's own repository variable is
never read for the name, since it names the workflow and not the checkout.

- Extracts install commands from fenced, inline, and indented code, so a step written
  inline in prose is not missed.
- Runs each `go install` in a clean `golang` container from zero.
- Runs documented package installs the same way, verbatim as written:
  `cargo install`, `npm install -g`, `yarn global add`, `pipx install`, and
  `uv tool install`.
- Runs a local `npm install <name>` in a scratch project when a `package.json` in the
  checkout declares that name. The binary comes from the installed package's own `bin`
  field, so a dependency's tool is never tested in the package's name. A package with no
  `bin` is checked as an install only. The rule is narrow on purpose, because the line
  runs for real: the name must be exactly a package name a manifest in the checkout
  declares, a package marked `private` does not count, every argument must be a registry
  name or a plain save or logging flag, and a line naming a registry, a workspace, or a
  prefix is left alone. A local and a global install of the same package are checked as
  two routes and open one example session. Binaries a package provides through
  `directories.bin` are not read.
- Runs each `git clone` recipe too: the clone and the build lines that follow it in the
  same code block, with GitHub SSH remotes rewritten to HTTPS for the keyless container.
- Runs a source build when a block configures the checkout (`./configure` or a cmake
  generate step) and installs it (`make install`, `ninja install`, or `cmake --install`).
  The recipe is the block as written, from its first command through the install and on
  to the first blank line, comment, or teardown, with a leading `sudo` dropped. It runs in
  `buildpack-deps:stable` on the committed tree, restored from a copy
  of `HEAD`'s history and its tags, which is streamed in so submodules resolve. Stashes,
  other branches, the git config, hooks, and reflogs stay on the host, since a stash can
  hold an ignored file and a config can hold a token. The
  installed binary is smoke-tested in its own process. A loader error there, such as a
  library `make install` placed where the loader does not look until `ldconfig` runs, is
  a `FAIL`, because no argument starts that binary. When the document names `ldconfig` or
  `LD_LIBRARY_PATH` outside the block, the same error is `BUILT`: the reader was told, and
  kibble ran only the block. Any other failed smoke test stays `BUILT`. A block that also
  clones, installs system packages, or pipes a remote script is not a source build.
- Runs a release-binary install when a block downloads the checkout's own GitHub release
  asset (`curl` or `wget` of a `releases/download` or `releases/latest/download` URL, or
  `gh release download -R owner/repo`) and extracts it with `tar` or `unzip`. The recipe
  is the download, the extract, and the move or install lines after it, run in
  `buildpack-deps:stable` (the Go image has no xz, bzip2, or unzip) with `sudo` dropped,
  and the binary they put in place is smoke-tested. The checkout's repository comes from
  its origin remote, or from its name when it has none, and another repository's release
  is not a route. An asset built for another platform than the container's runs in the
  container's variant only when the same block names it, and is otherwise a skip naming
  the asset's platform. A URL holding a variable the block never sets is a skip, never a
  guess. When no package, `go install`, or clone install gives the example session a
  binary, the runnable release recipe does, in the same image, and every example result
  names the asset it ran on.
- Runs a release asset built only for amd64 under emulation on an arm64 machine, when
  the documents offer no asset that machine runs natively. shellcheck's only Linux asset
  is an x86_64 tarball, so on an Apple silicon Mac its release route and its examples
  never ran. The run asks Docker for linux/amd64 and uses the amd64 build of
  `buildpack-deps:stable` named by its digest, never by its tag, so on Docker's classic
  image store the pull cannot replace the native image every other step runs in. Every
  result reached that way says "emulated amd64", and the platform in its evidence is
  linux/amd64. A timeout under emulation, of the install or of an example line, reads
  `BLOCKED` with the reason `emulated`, since the emulation is several times slower and
  can be what ran out of time. A failure keeps its verdict.
- Runs the examples on a documented source build when no package, `go install`, clone,
  or release download gives the session a binary. jq documents only `./configure`,
  `make`, and `make install`, and its examples were skipped while its source build passed.
  The session takes the checkout's git history, as the standalone source build does, so
  `git submodule update --init` in the recipe reaches the submodules, and restores the
  committed tree before the build. After the build the repository is replaced with one
  that has no history, so the documents meet the same repository they meet in any other
  session. Every example result says it ran on the tool the documented source build
  installed. A build that fails in the session reads `BLOCKED`. The session builds again
  for itself, so it can get a binary where the source-build row failed its smoke test,
  as jq's once did when the installed binary could not find its library. The examples
  are judged only when that row is `VERIFIED`, and otherwise read `SKIP`, since the
  documents would be charged with the install's fault.
- Builds the tool from the checkout when no documented install, a release download
  included, gives the example session a binary, so one missing install route no longer
  costs every example in the repository. Go uses `go install` of the root or of the
  `cmd/` directory named for the repository or the only one there, Rust uses
  `cargo install --path .` of the one binary or the one named for the repository, `--locked`
  when a lock file exists, and Python uses `pip install .` for the one console script or
  the one named for it, into a virtual environment of its own with the script linked onto
  PATH, so an example that manages packages cannot remove the tool's own dependencies. A
  checkout that offers no such name builds nothing. Every example result says it was
  built from the checkout and the documented install was not tested, and a build that
  fails reads `BLOCKED`.
- Picks the image from the toolchain the step assumes, so a Rust project builds with
  `cargo` and a Node project with `npm`, and finds the installed binary wherever that
  toolchain puts it, even when it is not named after the package.
- Never blames a document for a tool kibble lacks: a missing toolchain is a skip with a
  reason, so a red result means the documented steps are broken, not that kibble was
  short a compiler.
- Checks each documented brew formula against its tap, and with `-brew-install` runs the
  install for real in a Homebrew container and smoke-tests what lands.
- Smoke-tests the binary (`--version`, then `--help`) to confirm it runs, not just builds.
- Checks that every flag and subcommand the README cites still exists in the binary's
  help output, and reports what has drifted.
- Replays the README's quickstart and usage blocks in one clean session after install,
  so a documented example that no longer works fails in CI, not in a user's terminal.

The report is colored when a person is watching and plain the moment it is piped, so a
build log never fills with escape sequences. `NO_COLOR` turns it off everywhere. There
are no prompts. kibble's home is a CI job, and a tool that stops to ask a question there
either hangs on a closed pipe or needs a flag to defeat it.

## Install checks

kibble verifies `go install` steps end to end: the module resolves, it builds from zero,
and the binary runs. Only a step whose binary answered a smoke test is `VERIFIED`. A
recipe that finishes cleanly but leaves no binary to test is `RAN`, not a pass, because
nothing was verified, and kibble cannot tell a recipe that should have produced a tool
from one that legitimately installs none. A `git clone` step runs as the documented
recipe, meaning the clone line plus the lines that follow it in the same code block, such
as `cd` and `make install`, and whatever the recipe produces is smoke-tested. A clone
written as an inline span inside a list takes its recipe from the spans of the outermost
list, from the first span of the clone's own item to the end of the list. A span starting
with a recipe command such as `cd`, `git`, `source`, or `make` joins, and a single other
word is a prose mention and is dropped. Any other span, a code block inside the list, or a
second clone keeps the clone span alone. When the recipe's last line sources a file, its
shell is asked whether the product is a shell function, and if so the install is
`VERIFIED` with the version it reports. A build
that exceeds the timeout is reported as `TIMEOUT`, never as a failure unless `-strict`
promotes it, so a slow network does not fail a build that would otherwise pass.

Install steps are read from the README and from the install documents beside it, an
INSTALL file or an installation guide under a docs tree, since instructions move there
once the front page fills up and kibble already reads that tree for flags and examples.
The selection is narrower than the one example replay uses: a tutorial or an FAQ can show
an install command in passing, and running that would spend a container on a line nobody
was told to follow. Two install methods are recorded but never run: a piped shell
installer such as `curl URL | sh`, because executing an arbitrary remote script is a risk
a docs check should not take, and a system package install such as `apt install`, because
it needs root and a distribution whose repository holds the package. Both are reported as
skips with a reason, so a repository whose only install is one of these is answered
honestly rather than as if nothing were documented.

When the documents hold no install of the tool itself that kibble extracts, the install
check is a `SKIP` with the reason `no-install-route`. The detail names the README, how
many install documents were read, and the routes seen, such as brew, apt, or none. It is
not a `GAP`, because the documents may describe routes kibble does not run. When no row
and no example line reached `VERIFIED`, `FAIL`, `GAP`, or `DRIFT`, the run exits 3 and
the summary says nothing was tested and why, so a check that tested nothing does not read
as a pass. A brew formula lookup (`EXISTS`), a recipe with no binary (`RAN`), and a
`TIMEOUT` count as nothing tested: each leaves every documented claim unsettled. So does
a line that only sets up the session, such as a `cd`, an `export`, a `mkdir`, an
assignment, or a file the documents show being written: it passes whatever the tool does.
headscale's documents passed thirteen such lines while every line of headscale itself was
blocked, and the run read as tested. A setup line keeps its `VERIFIED` and carries `setup`
in the JSON, so a later line can still rely on what it made, but it is counted apart from
the lines that ran and never makes a run tested. Before
this rule only an all-skip run exited 3, and a repository whose rows were a formula lookup
and skipped examples exited 0 having tested nothing.

The GitHub Action reads exit 3 differently from a script. A library whose README holds no
install steps or examples kibble can run has nothing broken to report, and failing its CI
for that would fail most libraries for having nothing kibble can test. So the action turns
exit 3 into a warning annotation and a passing job, and the input `fail-on-empty: true`
restores the failure. The CLI keeps exit 3, so a script still tells nothing tested apart
from a pass. Every other exit code passes through the action unchanged.

A package install runs the documented line verbatim, so what kibble verifies is the
command a reader would actually type, flags and all. The bin directory is compared before
and after, so the binary is found even when the package does not name it: a `cargo
install` of ripgrep is checked by running `rg`, and an `npm install -g` of typescript by
running `tsc`. Only a binary the recipe demonstrably produced is smoke-tested, never one
that happened to sit on the image's path already, so a package that installs nothing
cannot borrow a stock tool's success. A local build such as `cargo install --path .` is
left to the clone recipe, which already covers it.

For pip the binary comes from the package itself. `pip show -f` lists the files the
package owns as absolute paths wherever pip wrote them, a `--user` install under the home
directory included. When `pip show` answers, only an owned binary is smoke-tested, the
documented name preferred, and a package that owns none is `RAN`. The directory
comparison remains for managers with no owned-binary lookup and for a `pip show` that
failed.

Only an install of the repository's own tool becomes the tool the examples run against.
The manifests say what that is: the names in `Cargo.toml`, `package.json`,
`pyproject.toml`, `setup.py`, and `setup.cfg`, and the module in `go.mod`. A package
install that matches none of them is dropped as a foreign tool when the repository's own
install in that ecosystem is already in hand, as `uv tool install ruff` is beside `pip
install uv`, or when no manifest of that ecosystem exists, as `pip install black` is in a
Go module. Otherwise it still runs, because a misspelled own package and a foreign one
look alike until the registry answers. `cargo install ripgreppp` in ripgrep's README is
the only cargo route the document offers, so it runs and fails in cargo's own words. A
kept install like this is checked as the line it is and never becomes the tool the
examples run against. With no manifest at all, ownership is unknown and every install is
kept.

A `VERIFIED` install row also carries `version` and `latest` when the version the binary
reported is one of the repository's release tags. The table marks the row `behind` when
that version is older than the newest tag. This changes no verdict, since registries lag
tags by design.

## The brew doctrine

A brew step is looked up in its tap by default: the formula API, the cask index, and the
alias directories, since `brew install rich` resolves through an alias to `rich-cli` and
a name absent from the canonical list can still be exactly what a reader should type. A
name that is found reports `EXISTS`, not a pass, because an index entry proves the
formula is real and says nothing about whether the install works. A name absent from
every namespace, and from every tap the document tells the reader to add with `brew tap`,
reports `FAIL`: a reader running that documented line gets no such formula. The tap check
is what keeps a formula the document does tap from being convicted, so the failure lands
only on a name that genuinely resolves nowhere. `-brew-install` settles the rest: the
line runs in Homebrew's own Linux container, the bin directory is diffed around the
install, and whatever appeared is smoke-tested, turning an `EXISTS` into `VERIFIED` or a
real failure. It costs minutes per formula, so it is opt-in, and a documented cask is
skipped with its reason, since a cask installs a macOS application a Linux container
cannot judge.

## The image follows the step

Commands such as `cargo`, `npm`, and `pip` name the toolchain a project builds with, and
the repository's own manifests settle what a bare `make install` leaves open, so a Rust
or Python project is built with the tools its docs were written for instead of failing in
a Go image. When nothing identifies a toolchain the run falls back to `-image`, and if
the recipe then reaches for a command that is not there, the step is a `SKIP` naming the
missing tool rather than a `FAIL`. A verdict about your docs is never a verdict about
kibble's own gaps. When kibble itself cannot run a step, because the daemon is
unreachable or an image will not pull, that is `ERROR`, kept separate from `FAIL` for the
same reason. A repository too large to stream whole is an `ERROR` too: a file kibble
failed to deliver is indistinguishable from one the docs never create, and guessing
between them is the one mistake this tool must not make. Generated directories such as
`node_modules`, `vendor`, `build`, and `target` are left out of that stream, so the
budget goes to source a document might actually name. The name is only a guess, so a
directory that holds files git tracks is streamed whatever it is called: goreleaser keeps
source in `internal/pipe/dist` and k6 in `internal/build`. The git index says what is
tracked, and a checkout without one falls back to the names alone. A session that builds
the tool from the checkout also takes every tracked file whatever its size, where a file
over 2 MB is otherwise left out: k6 vendors a 4.9 MB table and does not compile without it.
If that pushes the tree past the stream cap, the size limit comes back.

Files git ignores never enter that stream, and neither do untracked files named like a
secret. [SECURITY.md](SECURITY.md) lists the rule. The planner, the archive, and the report
read one answer from git, so a file is never planned for and then missing. A line that needs
one of these files is `BLOCKED` with the reason `missing-fixture`, as in "needs .env, which
git ignores, so it was not sent". It is not the document's gap on that evidence, and it is
not a pass. Leaving the file out is also the more honest test, since a document that depends
on an ignored file depends on something its reader does not have. A prose file git ignores
is not fabricated either, because the checkout shows it is real.

A Python project's image follows the range it states. The newest Python under a stated
upper bound is used, since the default image moves past a supported release and a reader on
a supported Python would install fine. The checkout states the range of the code in it, and
a reader installs a release, whose range can be narrower: aider's checkout allows Python
3.14 while its newest release stops at 3.12, so pip on 3.14 fell back to a release years
old and the install read as broken. So for a pip, pipx, or uv tool install of a plain
package name, kibble asks pypi.org for the range of the release the line would fetch, the
pinned one or the newest. The lower of the two bounds picks the image for the install and
for the examples that run on it, and the detail says when the release's bound did. Two
ranges with no Python in common block the step, with both ranges in the detail.

A bound can name an image that does not exist, as `<3.20` does before that Python is out.
When the registry says it has no such tag, the step runs on `python:3` as long as the Python
in that image is inside the stated range. Outside it, as with a bound older than any image,
the step is `BLOCKED` with the reason `missing-dependency`. Only the registry's answer that
the tag is missing counts. One that is down or rate limiting leaves the step an `ERROR`.

Some lines get no lookup, because the newest release says nothing of what they install: a
path, a URL, a git source, another index, a wildcard, an upper bound, `--pre`, and a line
that picks its own Python. A lookup that fails, or a release that states no range, leaves
the checkout's range to decide. Each package and version is asked for once per run.

## What the container is, and is not

The clean room is one Linux container on the runner's architecture, with a network and
no credentials unless your `.kibble.yml` names the file and you run with `-send-ignored`.
That is deliberately narrower than "a new user's machine", and the difference matters when reading a green run. Documentation that breaks only on macOS or
Windows, only against musl, only behind a corporate proxy or CA bundle, only on another
CPU architecture, or only with a private registry configured, is documentation this
environment cannot speak to either way. kibble answers one question well, whether the
documented steps work from zero in a reproducible environment, and declines the larger
question it cannot settle.

An image already pulled for another architecture, or one built only for another, runs
emulated. Each verdict names the platform its container ran on, read from the image rather than assumed,
and marks an emulated one, since a step that times out there may be meeting the emulation
and not the document.

## SKIP, BLOCKED, GAP, and FAIL

A `SKIP` says kibble decided not to run the line, and decided it beforehand, on
evidence it holds: the line carries a placeholder, its block is scoped to another
platform, the shell itself reported the command missing. The reader can check the
reasoning without trusting a guess about what an error message meant.

A `BLOCKED` says kibble ran the line and could not read the result. The two were once
the same verdict, and collapsing them was the most dangerous thing kibble did. Most of
what earned a skip after execution was a resemblance rather than a fact: `403` is a
missing account or a documented bucket that does not exist, `connection refused` is a
service the container lacks or a port the document got wrong, `is not installed` is a
system package or a plugin step nobody wrote down, and an exit 1 with no output is a
search matching nothing or a command dying without a word. Each pair produces identical
output, so a rule reading that output cannot separate them, and a skip told the reader
the document was never in question. That is a false negative, and for a tool whose
value is "believe my verdict instead of checking yourself" it is the one failure that
costs more than being wrong loudly. `BLOCKED` is what those cases say now: run,
unreadable, claiming neither direction. It counts, it prints, and it fails `-strict`.

The same rule governs the causal downgrades. A failure whose output names a command
that never ran, and a failure following a skipped line of the same subcommand, are both
reasons to stop reporting one root cause as several broken lines. Neither is evidence
of cause: a tool prints its own name in hints unrelated to why it failed. So they
suppress the cascade without clearing the document, which is exactly `BLOCKED`.

A `FAIL` has to show its evidence. A nonzero exit proves only that a line stopped, and
a line stops for reasons that have nothing to do with the document: a lock file that
moved, a prompt nobody answered, a container without a service. So a line or an install
recipe that exits nonzero convicts the document only when its output carries a
signature from a closed catalog, and the verdict detail names the signature and the
line that matched. The catalog covers a flag, subcommand, or value the tool rejects,
arguments it refuses, a module or a program the document never installs, a package the
line installs that the registry or the Go module version Go resolves does not have, a
library the loader cannot find, a 404 on a URL the line writes, a host the line writes
that does not resolve, a download that is not the archive format the line unpacks it
as, a parse error naming a file the line passes, code that does not compile, a tool
version outside the range the project pins, a setting the tool rejects, a sed
expression the line writes that sed rejects, a Go module the line installs that no one
can install because its files have names the module zip refuses, a branch the line
writes that the host lacks, a repository URL the line writes that the host says does
not exist, a path the line names in a release archive that does not hold it, and a crash.
The zip case says in its detail that the cause is files in the module, so the fix is
a rename and a new tag, as miller's three test inputs with `'`, `;`, and a backtick in
their names showed. The same install through the default proxy resolves to miller's old
v5 module, which has no v6 path, so Go says only that the version it found lacks the
package. That detail names the package and the version and guesses no cause, and a typo
in the path reads the same way. The catalog is closed on purpose. Every signature is
tied to a real documentation bug, each one ships with a near miss that must not match,
and a new one needs a case of its own before it goes in. Without a match the line is
`BLOCKED` with the reason `no-evidence`.

A host that did not resolve convicts only when a second look after the run agrees. A busy
resolver and a dead name print the same words, so kibble asks for the name again from this
machine once every session has ended. A name that does not exist is asked for twice, and
one whose servers fail three times. When it has an address, when the answers differ, or
when the resolver cannot find `github.com` either, the line is `BLOCKED` with the reason
`unreachable`. One run asks for at most ten names, all at once, and a name past the tenth
blocks.

A host that stands for the reader's own convicts nothing. `api.example.com`, and a name
whose first label says whose it is, as in `your-app.com`, is `BLOCKED` with the reason
`missing-fixture`.

A page written with `<walkthrough-...>` tags is a tutorial for Google Cloud Shell, the only
reader of those tags, and that machine has programs a container lacks. A missing program
there is `BLOCKED` with the reason `missing-dependency`. On any other page it still
convicts, since a page that calls a program without saying to install it is a real break.

A parser's refusal of the document's own words is read before any excuse. A documented
tool, or a program its install put beside it, that says it has no such flag has answered
the claim, and no account, network, terminal, file, or directory changes the answer, so
a refusal printed above a help screen that mentions a login is still a refusal. It has
to be proven: a tool the document installs says it, and the word it refuses is written
on the line. A refused argument count names no word, so it is proven only when the line
is one command with nothing for the shell to expand. A refusal that is not proven stays
in the catalog and convicts last. Five things outrank a proven one: a crash, the
document showing that very error, a refused subcommand in a directory an earlier section
entered, a refused subcommand that an earlier line which did not pass or an unrun block
names, and the rules below that say a different tool answered. A line that throws the
failure away, as `tool --bogus || true` does, fails all the same, since `|| true` says a
command may fail and not that a flag may not exist. `tool --new || tool --old` passes,
because there the document handles the refusal itself.

Every excuse that reads the output for a resemblance reads it without the help screen. A
help screen says what a tool can do, and an excuse needs something that happened. After
a refusal, everything from the usage line on is help, where the line is one command.
Crashes, the catalog, and the silent exit still read everything the tool printed.

Output kibble did not read is no ground for a verdict. A long output is read at its first
and last hundred lines, since the middle of a build log holds the words of other programs,
and output the step sent to a log is not read at all. Without a signature in what was read,
the line is `BLOCKED` and says which part nobody read. One case keeps the exit code as the
verdict: a code no document calls expected, such as a death by signal or a 126 that printed
something. A 126 that printed nothing is `BLOCKED` with the reason `no-output-nonzero`:
a shell that cannot run a command says so, so the program chose that code and gave no
reason. It still fails when the line hides its own errors, as with `2>/dev/null`, since
the shell's reason may be what was hidden. An example line or an install that exits 128 with a
line starting `fatal: ` is git speaking, and is read like any exit from 1 to 125: git uses
that code for every error it reports, and a tool that wraps git passes it on. A ref git
cannot find convicts only in a clone the document made that holds its whole history,
since kibble's own repository, or a clone of it, has no refs to find. A fault signal
(SIGSEGV, SIGABRT, SIGBUS, SIGILL, SIGFPE) reads as a crash. A scoreboard of hand-judged
verdicts gates every change to the catalog: a change ships only if it loses no real
failure.

A pass has to say what it was a pass against. When a documented line reads a file no
documented step creates, kibble fabricates one, and only for prose extensions, since a
faked `.json` or `.yaml` would change what the example means. Even so the exit that
follows proves the command accepts kibble's invented input, which is a narrower claim
than the documented example working. So the fabricated files are recorded on the line,
named in its detail, counted on the session summary, and carried in the JSON as
`synthetic`. The verdict stays `VERIFIED`, because the command did run and did succeed;
what changes is that it can no longer be read as more than it is.

A `GAP` says kibble did judge the line, and the document is incomplete: the line names
a file, directory, or setting that no documented step creates. `cp skill/SKILL.md ~/.claude/skills/tool/SKILL.md` fails for every reader
when nothing creates that directory first, and a command that exits reporting a setting
the document never mentions is the same kind of hole. Both used to disappear into the
same silent skip as a placeholder the reader is meant to fill in, which is the difference
a gap draws: a placeholder is your reader's job, a gap is yours. Because a document can
also expect a reader to bring their own file, a gap reports and counts but does not fail
a run unless `-strict` is set. A brew name that no index knows lands here too: the
document may be fine and the lookup short, and the difference is settled by installing
it, not by asserting one. A setting is read on the line that says it is missing, and a
line that advises (hint, help, note, tip, info, warning) never names one, so a tool that
mentions how to opt out of something has not said the setting is required. A message that
asks for one of several settings is met by any one of them the documents set. A lowercase
configuration key counts as documented when the documents write it the way a config file
sets it (`auth-file: "/var/lib/ntfy/user.db"`), and a line that fails saying that key is
not set is `SKIP` with the reason `missing-fixture`, since the reader edits that file and
no shell line does. A key the documents never set is left to the line's other rules, and
a flag such as `--auth-file` is never read as a key.

A missing file is the document's gap only when the document points into its own
repository. trivy's docs scan `examples/misconf/mixed`, under a directory the checkout
tracks, and the subdirectory is gone: that is a hole a reader falls into. The same docs
show `--cf-params params.json`, `--helm-set ... ./charts/mySql`, and `/workspace/project`
to illustrate a flag on input the reader brings, and `cd vuln-list-update` in a guide that
spans three repositories. Every gap of that second kind in the 2026-11-11 sweep was false,
and none pointed into its checkout. So a name whose first part is not at the top of the
checkout, and an absolute, home, or `../` path, reads `SKIP` with the reason
`missing-fixture`, naming it as the reader's. A first part one edit off a top-level name
(a swap of two letters counts as one) stays `GAP`, since a typo of the repository's own
file is the most common rot there is. The mutation corpus plants `READMEE.md` for that
reason. A relative name read after the session left the checkout's top keeps `GAP`,
because the top-level names cannot place it.

A line that would otherwise be a plain `FAIL` is `BLOCKED` with the reason
`inherited-state` when it ran in a directory an earlier section entered with `cd`,
`pushd`, or `popd`. Documents change directory once in a setup section and stay there, so
a later section can fail on what that directory holds rather than on what it says.
Crashes and every other excuse keep precedence, and only a would-be plain `FAIL` moves,
with one exception. A tool that reports a file the line passed as missing is read as
`inherited-state` too, since the file's absence from that directory says nothing about the
directory the document meant. Resetting the working directory at every heading was
rejected, because it would break every document that changes directory once in setup and
invent failures. A section is a heading, or the outermost collapsed `<details>` element
under it, since a README offers alternative setups as sibling details under one heading:
glance's template setup enters a directory, and its manual setup's `mkdir config` then met
the template's own `config` there.

A `cd` the planner skips, because its target is a placeholder or a name the reader fills
in, loses the directory for the rest of its section. A document keeps one shell, so every
later line under the same heading would run in the wrong directory, and each is a `SKIP`
with the reason `depends-on-skipped` until a `cd` the session can make runs: home, an
absolute path, or a directory the checkout holds while no earlier `cd` has moved the
session. A relative `cd` inside the skipped line's own block reads from the lost directory
and clears nothing. The next heading ends the loss, since a new section starts a new
procedure, which is the same boundary `inherited-state` reads.

The same holds for the checkout itself. A would-be plain `FAIL` that ran in the
repository's own checkout, and whose output says the target "already exists" or is
"already initialized", is `BLOCKED` with the reason `checkout-state`. The collision is
with the checkout kibble chose, not with anything the document wrote. A Go build that
reports two packages at the top of the checkout is `checkout-state` as well, when a file
block of the document wrote one of the two files Go names and the checkout held the other
before the session started. A tutorial that tells the reader in prose to work in a new
directory has its file written beside the repository's own package instead. A second file
the checkout never held, such as a generator's output, leaves the failure standing, since
that clash is the document's own. A documented tool that reports there is no repository
of its own kind at the top of the checkout, and names its own init command, is
`checkout-state` too. A version control tool's guide is written for a reader standing in
such a repository, and the session stands in a plain clone of the project. The line was
not tested as written, which is not a pass. A line that ran in any other directory or
stepped into one, a report about a directory the line named, a usage error, a crash, and
a document whose earlier passing line made or cloned a repository with the tool all keep
the failure. A project manager,
a documented binary with a known ecosystem such as uv, that fails in the repository's own
checkout is `checkout-state` as well, because it read the checkout's own project. A project
that a scaffold line reported adding to the checkout's workspace, in the tool's own words, is
the checkout's project too, so a project manager failing inside it is `checkout-state`.
The same holds down the chain: a project the tool reports adding to a workspace rooted in
such a member is the checkout's as well. uv's init guide scaffolds a library inside an
app and an extension inside the library, and the extension joins the library's workspace,
which joined the checkout's. Only the tool's words count, so a project scaffolded under a
member that the tool never reports adding stays its own. A
project manager's failure is never read as a query that found no data, since its resolver
says "No solution found" when it fails. The same holds for installers such as pipx and uvx,
whose resolver speaks the same words. Output that is a vocabulary error, an unknown or
unexpected flag, option, argument, or subcommand, stays `FAIL`.

A documented tool that fails on a missing module because it read the checkout's own config
is `checkout-state` too. mkdocs' guides run `mkdocs build` in the reader's project, and at
the top of MkDocs' checkout that builds MkDocs' website, whose `mkdocs.yml` needs extensions
a plain install does not bring. The line must run the tool at the top of the checkout, and a
tracked config there must carry the tool's name, such as `mkdocs.yml`, `eslint.config.js`, or
`.toolrc`. Then one of two proofs is needed: Node's require stack lists that config, or the
config names the module as a whole token or the start of a dotted or slashed one. The failure
stands when the document named the module itself, in the line or in a file it wrote, when it
wrote that config, when it cloned this repository first, and when the missing module is the
tool's own package. With only the config's text as proof it also stands when the project's
own source imports the module, since the tool may have shipped without a dependency:
`mkdocs.yml` lists `yaml` as a language to highlight, and mkdocs imports `yaml`. A missing
plugin or theme has no signature, so it is already `no-evidence`.

A scaffold line the checkout stopped, such as `goreleaser init` refusing because
goreleaser's own configuration is already there, taints the same tool's later lines in
that document: they read the checkout's project, not the one the document creates. Their
failures are `checkout-state`, and so is a nonzero exit the documents bless, since that
exit answered the wrong project. goreleaser's `check` exits 1 on the checkout's GoReleaser
Pro configuration and would otherwise pass as documented behavior. A usage error and a
crash keep the failure, as does a scaffold stopped in another document.

The session asks each documented binary for `--version` once at the start. After a line
that ran one of them exited nonzero, it asks again, but only for a binary that passed the
first time. A crash followed by a failed probe is `BLOCKED` with the reason
`environment-changed`: the session changed the environment the tool runs from, and the
crash shows that change rather than the line. poetry's documents turn off virtualenv
creation, and a later `poetry sync --only dev` then removed poetry's own dependencies from
the environment it ran in, after which every poetry line crashed on a missing module. A
crash the tool survives still convicts, and a plain nonzero exit is never read this way.

A file a line reads that the planner sees no earlier line create no longer skips the line
at plan time. The plan records it as the line's need, and the session checks whether the
file exists just before the line runs. A line that passes without the file is classified
as usual. If the line fails and the file was absent, the verdict is `GAP` only when every
earlier line of the document passed and no earlier block was left out of the plan.
Otherwise it is `BLOCKED` with the reason `depends-on-skipped`, naming the first line or
left-out block that could have created the file. A left-out block is named by its line and
heading, since its first line could be output. A background step keeps the plan-time `GAP`.

A left-out block stands in for a creator only if it could create a file, so a block whose
command lines are all package-manager installs (e.g. `apt-get install`, `brew install`,
`pipx install`, or `pip install` of named distributions) does not, nor does a block of
comments alone. The list is closed and proves the negative: an install with an option that
names where it writes, such as `--prefix` or `--target`, a pip install of a local path or
with an option outside a short index-only set, and other verbs such as `pipx run` or
`brew bundle` keep the block a possible creator.

The same holds when a tool reports a file the line passed as missing. If an earlier line of
the document was to write that file, through a redirect, an output flag such as
`--output-file`, a copy, a download, or a titled fence, and that line did not pass, the
verdict is `BLOCKED` with the reason `depends-on-skipped`, naming that line. Only a file no
earlier line was to write is a `GAP`.

A failing line that names a file-shaped operand, one with a dot or a slash that is not a
flag or a URL, which an earlier line of the same document also named and which was skipped,
blocked, or a gap, is `BLOCKED` with the reason `depends-on-skipped`, naming that earlier
line. A database three queries read after the insert that fills it was blocked is one
break, not four. An earlier `FAIL` does not pair, so one real break repeated on several
lines stays several reports, and an operand ending in a script extension such as `.py` or
`.sh` is the program an interpreter runs rather than data, so two runs of one script never
pair. Like the other causal downgrades it suppresses the cascade without claiming cause.

A request that fails because a URL's host did not resolve is read the same way when an
earlier line of the same document named that host as a word of its own and was skipped,
blocked, or a gap. tailscale's Kubernetes guide runs `curl http://nginx` against a service
its skipped `kubectl` and `make` lines set up, so the name has nothing to resolve to. A
host named only by lines that passed, or by none, keeps the `FAIL`, since a dead domain in
a document is a real break.

A titled fence whose title is a plain relative file path is a file the document writes. The
planner turns it into a line that writes the block's content, so a later line reading that
file does not need it, and a path the checkout already holds is never overwritten. A caption
title such as "Terminal" is not a file. A prompted block that opens with `$ cat <file>` and
the file's lines under it is the same thing told another way: trivy's filtering guide shows
`.trivyignore` like that and then scans with it. The planner writes the file as shown and
runs the rest of the block, unless the checkout holds the file or an earlier line made it.
Only the block's first command counts, since a cat after another command shows what that
command made. For the same reason a cat block right after a block that ran the tool, under
the same paragraph, is left to run: katana's README runs `katana -store-response` and then
shows `$ cat katana_response/index.txt`, a file katana writes.

A session that ends before it finishes, with time left on the clock, is an `ERROR` and
the examples get no verdict. The lines it never reached are `BLOCKED`, never `TIMEOUT`.
A session that outlives its budget keeps `TIMEOUT`.

A tool that says it could not find a remote or a configuration section, as rclone does
with "didn't find section in config file", is `BLOCKED` with the reason `missing-fixture`,
since the reader configures that remote first. The rule reads the tool's own words after
the run and does not inspect `name:` operands beforehand, because `image:tag`,
`host:path`, and `user@host:file` share that shape.

`FAIL` is reserved for a documented line that was executed and did not work. Nothing
kibble merely looked up can produce one. That rule exists because it was broken once, in
public: an index that knew only canonical formula names called `brew install rich` broken
when the line works, and the check had never run it.

Execution must also reproduce the reader's context before it convicts. A block whose
introducing sentence scopes it to another operating system, the FAQ that says "if you
are using BSD sed, the default on macOS, use the following", is skipped rather than run
on Linux and blamed. So is a block the paragraph above sends to another repository,
as trivy's compliance guide does with `make command-id` "on [trivy-checks
project](...)": it reads `SKIP` naming that repository, since trivy's own Makefile has no
such target and never claimed one. A block written for readers who installed by another
route reads `SKIP` with the reason `route-conditional`, naming the route the document gave
and the route the session took. pyenv's README says "If you've installed Pyenv with
Pyenv-installer, you likely have the Pyenv-Update plugin" above `pyenv update`, and a
session that cloned pyenv has no such plugin, so the line said the subcommand was unknown
when the document was right. The condition is read from the sentence or paragraph right
above the block, or else its heading, and the nearer one wins: pyenv's heading "Upgrading
with Installer or Git checkout" names the session's route, but the sentence names only the
installer. Only explicit route words count, the install kinds kibble extracts plus brew,
apt, and an installer script, and an instruction such as "Install with pip" is for every
reader, not a condition. The sentence covers only the block it introduces. So that a
document cannot pass by addressing everything to another route, the summary names any
document with more such lines than lines that ran. A failing line whose error names a file the command itself asked
for reads as a gap, the document assuming a file the reader brings, never as the tool
breaking. And a pipeline whose search fed it nothing in the fresh session settles
nothing about the document, because the same recipe on a reader's tree finds its
matches.

A tool that names what was missing is evidence, and the verdict follows what it names.
Output saying "File not found: X" names the file, and settles like "No such file or
directory". So does a bundler saying "Cannot resolve entry module index.html" or "Could
not resolve entry module", where the name must carry an extension. A line whose operand
starts with `../` is skipped at plan time as `missing-fixture`, since that path lies
outside the checkout and only the reader has it.
A missing file or directory the document itself mentioned is a `GAP`, the same as a
file the planner sees no step creating. A missing path the document never mentions is
`BLOCKED`, because the tool may have a bug or the document may have skipped a step, and
the classifier cannot tell which. A program the tool tried to run, or one the shell
could not find, is a `SKIP` for a missing dependency. Git's own report that the
repository has no history is `BLOCKED`, since the session's repository is one kibble
made with none. A preset, plugin, or other name the reader is meant to define first, and
a configuration the tool could not load, use, parse, import, find, or open, are `BLOCKED`
as well. Both are resemblances rather than names, so neither can ever be a `SKIP` or a
pass. The list of nouns is fixed on purpose: an unknown flag, argument, option, or command
is the tool's own complaint and still fails. The refusal counts when the tool names the
kind and not the name, as in `unknown registry` with nothing after it, and that is
`BLOCKED` too. The wordings are `unknown <noun>`, `no such <noun>` with or without a name
after it, `for this <noun>` as in "no dotfile to install for this profile", and `no
<noun>s are currently installed`. A name the tool reports that the command never passed
is `BLOCKED` as well, with a detail that says the command never named it, since a name
the command did not pass came from the tool's default, its environment, or the reader's
configuration, none of which is the document's claim. The nouns are the same: preset,
profile, alias, plugin, group, context, workspace, project, remote, registry, template,
and theme. A tool that tells the reader to define, add, or specify something in or under
their configuration, as in "define one in your config" or "add a `client` block under an
`apis:` entry", is pointing at a configuration entry the reader writes first, and is
`BLOCKED` with the reason `missing-fixture`. So is a tool that asked for a valid path when
the command passed it a bare word after its subcommand, with no dot and no slash, since a
name written where a path goes is an alias from the reader's configuration. The same
message with a file-shaped operand, or with none, still fails. An unquoted path followed
by "does not exist", as in "generators/php/index.ts does not exist", names a missing file
the way a quoted one does. A traceback that ends in a missing-file error naming a thing
is read this way, and one that ends any other way still fails, with two readings of the
traceback itself: its header counts when other text precedes it on the same line, as a
progress line without a newline leaves it, and a traceback ending in `EOFError` is a tool
that waited for an answer on a closed stdin, which is a `SKIP` as interactive.

An operand written as a stand-in name is a placeholder the reader fills in, and the line
is a `SKIP`. The class is a `my`-prefixed name such as `my-project` or `my_package`, and a
noun followed by a number: `repo`, `file`, `dir`, `group`, `project`, `plugin`, `package`,
or `app`, as in `repo1`. Both are a naming convention that says "yours goes here". The
published names `mypy`, `mysql`, and `myst` are not stand-ins, and neither are their own
programs and packages, such as `mysqldump`, `mypy-extensions`, and `myst-parser`. Words
such as `foo` are not in the class, because docs use them as real example values and the
line runs and does what the document says. A reserved example host is a placeholder too:
`example.com`, `example.net`, `example.org`, or a name under `.example`, `.test`, or
`.invalid`, written as a URL, as `user@host`, or as `host:port`. A token with an extension
is left to the file rule. A name the repository or an earlier line provides is real, and so
is a value given to an output flag, since the line writes it. A value written after a
space cannot be told from an operand without the flag's arity, so it is read as an operand.
The stand-in class is read on the documented binary's operands and on those of the
file-reading commands `cd`, `ls`, `tree`, and `cat`, whatever reads the name, and not on
every command: `git commit -m my-message` is not reading a path. A numbered slot such as
`{0}` or `{1}` written as its own shell word is a tool's template left for the reader to
fill, and a placeholder. The same slot inside a quoted argument is the tool's own, as in
fzf's field bindings, and the line runs.

Square brackets and capitals usually mark a slot, and three uses of them do not. The first
is a Python package request with extras, as in `pipx install "pipx[uv]"`. Its brackets are
typed as written when the word is a package argument of an install or run command of pip,
pipx, uv, or uvx, or the value of a flag that takes a package, such as `--spec`, `--from`,
or `--with`. The name must be a real one, or `.` or a path in the checkout, and so must
every extra: `mytool[feature]`, `name[extra]`, and `black[EXTRA]` stay placeholders, and so
does `black[d]==VERSION`. Only the brackets of such a word are cleared, and the rest of the
line is still searched, so a stand-in owner in the URL after it still skips the line. The
second is the tool's own setting, as in `pipx environment --value PIPX_HOME`. An all-caps
word is literal when it starts with the tool's name in capitals and an underscore, and the
project's source, outside its docs and tests, spells the same word. The prefix alone would
run a synopsis such as `pipx install PIPX_PACKAGE`, and the source alone would run
`PACKAGE`. A name the source builds at run time is not found and stays a placeholder.

The third is console markup, as in `rich "Hello [b]World[/b]!"`. The closing tag is what
tells a style from a slot, so the rule is not tied to one tool. Both tags must sit inside
the quotes of one shell word, and the closing tag must repeat the style or be `[/]`, which
closes the latest open tag. A style written in capitals, or as `style`, `color`, `tag`, or
`name`, is a slot. Only the brackets of a matched pair are cleared, so
`"[b]Hello [name][/b]"` still skips.

An install can exit 0 without the extra it was asked for. pip and `uv add` install the
package and print a warning that it does not provide the extra. When the warning names a
package and an extra the line itself wrote, the line is `BLOCKED` with the reason
`no-evidence` and the warning as its detail. A warning about a dependency's own extras says
nothing about the line and changes nothing. `uv pip install`, `uvx --from`, `pipx install`,
and `pipx run --spec` print no warning, so a missing extra cannot be seen there.

Git answers a private repository and one that does not exist in the same words, `could not
read Username`, so a refused `git clone` cannot tell a reader without access from a dead
link. The document has to give the reason. The clone is `BLOCKED` with the reason
`needs-credentials` when the text that introduces it says access is limited, in a closed
list of words such as "insiders", "sponsors", "private", and "request access". The nearest
introduction that holds a listed word decides, looking first at the comment above the line
in its block, then at the paragraph or list item above the block, then at the heading. A
sponsors badge or section elsewhere on the page says nothing of the clone. A word the text
negates does not count, as in "if you are not in the insiders program" or "for
non-sponsors", because that clone is offered to everyone. The negation has to be of a form
of "to be", at most three words back with no punctuation between, so "this repository isn't
public, it's private" still says access is limited. The clone is `BLOCKED` as well when it
names the checkout's own GitHub origin, since that is someone checking their own private
repository. Every other refused clone is a `FAIL`: the repository is private or gone, and
the docs do not say access is needed.

A submodule's refusal is not read this way. Its address is in the other repository's
`.gitmodules` and not in the document, so an install that stopped on one is `BLOCKED` with the
reason `needs-credentials`, whatever its exit, and the detail names the submodule.

A build that cannot find a system library is `BLOCKED` with the reason `missing-dependency`
when the same document installs that library with a system package command somewhere else.
hurl's Cargo section never mentions libclang, and its list of packages for building from
source does. The page holds the answer, so the document is not wrong, and the detail names
the library and the heading above the command that installs it, since a reader of the failing
section alone still meets the error. Names are compared without a leading `lib`, a trailing
`-dev` or `-devel`, and version digits, so `libclang-dev` provides `libclang`. Every library
the output names must be installed by the page. One it never mentions leaves the verdict as it
was, and so does a recipe that ran the package command itself and failed anyway.

A tool can reject a subcommand for three reasons that are not the document's error, and each
needs its own proof. A framework's tool takes commands from the reader's app: flask's guide
shows `@app.cli.command("create-user")` and then runs `flask create-user admin`. That line is
`BLOCKED` with the reason `depends-on-unrun` when an earlier code block of the same document
passes the rejected name, as a whole string, to a call, and that block or an earlier one
imports the tool. A tool that says it could not import the app the line names has none of
that app's commands, so the line is `BLOCKED` with the reason `missing-fixture`, unless the
document itself wrote the app. And a session can run a different program than the document
installs: infracost's README installs infracost/cli, whose commands the infracost/infracost
checkout does not have. When the session's tool was built from the checkout and the document
installs the tool from another GitHub repository, a rejected
subcommand or flag is `BLOCKED` with the reason `no-install-route`. The other repository has to provide the tool: it is named
for it, the install step's own binary is the tool, or an owner named for the tool calls it
`cli`, `<tool>-cli`, or `<tool>cli`. Without an origin to
compare, or when the document installs from the checkout's own repository, the `FAIL` stands.

Check mode is documented behavior. A subcommand such as `check`, `lint`, or `audit`
exits nonzero when it finds something, and so does a documented tool given a flag that
says report only: `--fix=false`, `--no-fix`, `--check`, `--dry-run`, or `--diff`. The
subcommands are `check`, `lint`, `audit`, `vet`, `diff`, `format`, and `fmt`, and a
subcommand the page itself introduces as linting, checking, or validating for problems,
as in "The `recheck` command lints Markdown files for structure and prose problems", is
check mode for that document. The inference is by subcommand, never by binary, since a
linter run over a bad configuration exits nonzero too and blessing the binary would turn
that into a hollow pass. A flag the page says implies one of the check-mode flags, as in
"`--format sarif` implies `--fix=false`", is a check-mode flag for that document, read with
its value as written, and an explicit `--fix` beside it turns fixing back on. A flag that
sets the exit code for a finding, written `--exit-` and a name with a nonzero number as
its value, as in trivy's `--exit-code 1` and `--exit-on-eol 1`, asks for that exit in so
many words and is read the same way. A nonzero
exit from any of these is the tool working. A crash stays a
failure, and the classifier now enforces it: a check-mode line whose output holds a
traceback or a panic falls through to the crash rules. A crash is read only from lines the
tool printed bare. A runtime writes its panic or traceback straight to the terminal, so a
crash word on a line that opens with a vertical bar, a table row or a quoted block, is the
tool showing something it read: a vulnerability table whose cell says "Segmentation fault
in SSL_check_chain", or a package manager quoting the traceback of a build it ran before
reporting the failure in its own words. Output the document shows under a
command as a comment, which the tool then printed, is documented behavior as well: a
nonzero ordinary exit whose output contains a shown line of at least twelve characters,
with or without its leading program prefix, is `VERIFIED`, and the match needs the tool to
have said it, not a resemblance. Shown output does not cover a crash
unless it shows the crash. An install that crashes and says it needs a terminal, as genact
does when it cannot read the width, is `BLOCKED` with the reason `interactive`. Nor does check mode bless a refusal: a tool that rejected its
own flag never ran the check. Only a nonzero exit stated for that very line does, by a note
on it, an error shown under it, or the owner's `.kibble.yml`. A check-mode flag applies
to its own line, while a documented note such as "exits non-zero if it finds any"
describes the command, so the note reaches every line with the same binary and subcommand
and the flag does not.

Documents under a directory named for an older version, such as `@v1`, `v1.x`, or `1.0`,
are not replayed. When a sibling at the same level is not versioned, the unversioned
tree is the current docs. When every sibling is versioned, only the highest is kept. An
unversioned directory with no `.md` beneath it does not count as a sibling, and a bare
integer such as `2024` is not a version.

## Documents beyond the README

Instructions outlive the README they started in. A docs tree is where install and usage
steps go once the front page fills up, and it rots faster because nobody reads it on the
way past, so every document that walks a reader through commands is replayed in its own
session and reported under its own name. Kibble picks the README, the `docs/` tree, and
top-level guides named for the job they do, such as `GETTING_STARTED.md` or
`UPGRADING.md`. It leaves alone the documents that describe a project rather than
instruct a reader: contributing guides, changelogs, security policies, decision records,
and anything written for an agent. A document with no runnable recipe is skipped before
a container is spent on it. Settle the rest in [.kibble.yml](CONFIG.md) with `docs` to
add one and `skipDocs` to drop one. Code inside a MkDocs admonition body, `!!!` or `???`,
is read as markdown, so a fenced example in one runs at its real source line and the prose
around it yields nothing.

A reStructuredText document is converted to Markdown before it is read, so one set of
rules decides what runs. Many Python projects keep `README.rst` and a Sphinx `docs/` tree,
and sqlalchemy's README returned nothing at all. A `code-block`, `code`, or `sourcecode`
directive becomes a fence in its language, so a `console` or `bash` block runs as a fenced
one would and a `python` block does not. A literal block, the indented text after a
paragraph ending in `::`, becomes a console block only when its first line is a `$`
prompt, since a literal block with no prompt is as often output or a file as a command.
Section titles become headings, a tab's label stays as text above its block, and comments
are dropped. Any other indented text is dedented into prose, because Markdown would read
it as a code block that reStructuredText never meant. Lines keep their numbers, so a
result points at the line a reader sees, except after a block with no blank line below it,
where the inserted closing fence moves the rest of the page down one line. pipx's docs are 39 reStructuredText pages: before
the change five example lines ran, all from its one Markdown page, and after it 103 did.

After the installs, the session reads PATH from a new interactive shell, so an installer
that adds its directory from `~/.bashrc` is seen. The lines the documents tell the reader
to append to a startup file with `echo '...' >> ~/.bashrc` (or `.profile`, `.zshrc`, and
the like) are applied in that shell too, when they export a variable or run `eval`.
pyenv installs into `~/.pyenv` and puts it on PATH only that way, so before this rule its
examples never ran. kibble collects those lines in a file of its own rather than the
session's startup files, so a document that reads or edits `~/.bashrc` finds it as it
would have. Only PATH is taken from that shell.

Each document after the first gets its own shell and a new repository, and it also gets
the tool the install produced. A document can replace the tool under test: lla's
getting-started page runs `lla upgrade --version v0.5.1`, and every document after it
used to test 0.5.1 instead of the build the install made. So the session keeps a copy of
each documented binary that is a plain file rather than a link into a package, and at
every document boundary it puts back any binary a document changed. The working tree is
restored the same way. cspell's configuration keeps a cache inside the repository, so its
first document left a cache the next one read, and that document never loaded its
configuration. The session archives the tree as the install and the fixtures left it, and
at every document boundary it clears the tree and unpacks the archive. Nothing in the home
directory is restored. A plugin one document installs, or a configuration it writes
there, is still present for the next.

Some documents name a file the reader is meant to supply, such as a calendar export or a
profile they write themselves. That reads as a gap because kibble cannot tell it from a
step somebody forgot. Settle it in `.kibble.yml`: give the session a fixture when a
small valid file makes the line run for real, or a step rule with a `skip` reason when
only the reader can supply the thing.

## Example replay

An install that builds is only half the promise. The other half is the quickstart: the
lines a new user actually types next. kibble replays them. After running the documented
install, whichever ecosystem it belongs to, it copies the repository into the container
and runs the README's example blocks in one session, in document order, so files and
environment carry between blocks the way they do in a real terminal. The session
verifies the documented tool actually landed on PATH before replaying anything, and a
line that calls a documented tool the install does not provide, such as a conda
alternative next to a cargo install, is skipped rather than failed. A block that no
longer works, a flag that changed, a command that prints an error where the docs
promised output, all fail as `example` in CI.

The session sets `GOBIN` for itself and does not export it. make passes a Makefile's own
variable on to its programs only when the name came from the environment, so an exported
one broke gdu's `GOBIN := go` for kibble and for no reader.

The judgment of which lines to run is deterministic and conservative, because a check
that cries wolf is worse than no check. A line is skipped, never failed, when it needs
something a clean container cannot honestly provide: a placeholder the reader must fill
in (`<api-key>`, `age1bob...`), an interactive sign-in, a terminal, an API key, a local
server, a file the docs reference but never create, a variable such as `$HISTFILE` that
only an interactive shell sets, or a subcommand that opens a shell or serves forever.
Skips are reported with their reason, so the coverage is honest about what it did and
did not run. A command the docs say exits nonzero, such as a linter that fails when it
finds something, is recognized and passes on that exit. A block whose line joins a call
to its result with a bare `=>`, as ntfy lists its template function `seq 5 => 1 2 3 4 5`,
is notation and is not run at all, since bash would read the arrow as an argument and a
redirect. An arrow inside quotes, or joined to other text, is an ordinary argument.

A tool that watches or serves is read from how its documentation introduces it. A README
opening with "nodemon is a tool that helps develop Node.js based applications by
automatically restarting the node application when file changes are detected" has said
that every invocation runs until something stops it, so kibble skips them rather than
waiting out the timeout on each one and learning nothing. Only prose counts: a code
block containing `tool serve` says the tool has a serve subcommand, which is a different
fact. Questions about the tool itself, `--version` and `--help`, still run. To have a
watcher actually verified rather than skipped, give it `background: true` and a
`readyLog`, which is the one thing kibble cannot infer.

Some documents start a project rather than work in one. A document whose first runnable
block runs a scaffold, `uv init`, `go mod init`, `cargo new` or `cargo init`, `poetry new`
or `poetry init`, an `init` or `create` from npm, pnpm, yarn, or bun, or an `npx create-`
package, runs in an empty directory instead of the checkout. Run in the checkout, typer's
packaging tutorial and goreleaser's quick start each met the repository's own project
instead of the one they create, and the result said nothing about either document. Only
the working directory changes: the installed tools stay, the directory is not a git
repository, as a reader's new directory is not, and the planner reads the document as if
the checkout held nothing, so a file it names is checked for at run time rather than
assumed. A block that only installs is passed over in finding the first runnable one.
Every result from such a document says "fresh project".

A fresh project starts as a repository only when its document assumes the reader is
already in one: it runs a command that reads git history, a `goreleaser build` or
`release`, `git tag`, `git describe`, or `git log`, and no block runs `git init`. Then the
directory is made a repository, and right before the first such command kibble commits
whatever the earlier blocks wrote, once, as the reader's existing work. That commit is a
setup line with the note "the document assumes an existing repository", never counted as
verified and never credited to the document. goreleaser's quick start had stopped on
"needs git history" at its build and both releases, and now each reaches what it reaches
next. kibble never invents a remote, so in such a project a git line that talks to one is
skipped as needing a remote the reader owns, and a tool that asks for one says so in its
own words. A document that runs `git init` itself gets nothing added.

A document that calls `uv` or `uvx` gets a pinned uv, installed before anything runs from
the release's static archive and checked against its published checksum, and the evidence
records the version. Without it the planner knew no `uv` command and left every uv block
out, so typer's tutorial lost `uv init`, `uv add`, and `uv sync` and then failed on the
package they make. The same pinned uv bootstraps a documented `uv tool install`. A session
whose uv install fails has no verdict.

A block the plan leaves out can still be why a later line fails. When a convicted line's
evidence names something, the module a program could not import, the program a step could
not run, or the package a registry does not have, and an unrun line names it too, the
verdict is `BLOCKED` with the reason `depends-on-unrun`. Names compare as whole words with
hyphens and underscores alike, since `uv init --package rick-portal-gun` makes the module
`rick_portal_gun`, and a path or module path gives each part as a word, so the project a
scaffold names, the package an add installs, and the directory a line enters all count.
A failure whose evidence names nothing, or names something no unrun line does, still
convicts: an unrelated failure after a long tutorial's skipped blocks is evidence like any
other.

A prompted block runs its `$` lines and nothing else, with one exception. typer's
packaging tutorial shows `$ uv init --package rick-portal-gun`, then the comment "// Enter
the new project directory" and `cd ./rick-portal-gun` with no prompt, so the page renders
the cd as output and every later line ran one directory too high. An unprompted line runs
when it is a bare `cd` into a relative directory an earlier line of the same block just
created, by `mkdir` or by the project a scaffold names, and the line right before it is a
`//` or `#` comment. The line carries a note saying it was shown without a prompt, so the
report is honest about what it ran that the page does not mark as a command. Nothing else
unprompted runs.

A line that only opens an editor or file browser, `code`, `subl`, `vim`, `nvim`, `nano`,
`emacs`, `idea`, `zed`, `$EDITOR`, `open`, or `xdg-open`, on one path or `.`, is skipped on
its own as "opens an editor", and the rest of its block runs. typer's setup block ends with
`code ./`, and with that line unknown the block was left out, `uv add typer` and the
virtual environment's activation with it. An editor given anything else stays unknown.

Some documents give their code through include directives the site renders, mkdocs'
`{* path *}` or the snippets extension's `--8<--`. kibble does not render them, so a module
or file such a document hands the reader is missing in the session. In such a document a
missing-module failure, or a gap for a file no step creates, reads `BLOCKED` with the
reason `unrendered-include`. A titled file block that holds a directive line is never
written, since the file would carry the directive and not the text the reader sees:
textual's worker guide gives `weather04.py` that way. The check is per document, and every
other failure there convicts as usual. The example result counts the documents that give code this way, so
the gap in coverage is visible.

## Drift, in both directions

After a successful install, kibble compares the documentation against the binary itself.
Every flag cited on a line that invokes the binary, every flag documented in a markdown
flag table, and every subcommand those lines call, is checked against the collected
`--help` output. A flag the binary no longer has, or a subcommand it rejects, is
reported as `DRIFT`.

Flags and subcommands are read from the whole documentation set, since a reference page
cites more of a tool than its front page does and drifts faster. Two things keep that
from inventing failures. A flag is judged against the screen of the subcommand it was
cited on, so one cited on a subcommand whose help never arrived is reported as
unverified rather than missing. And a rejection has to be a parser naming that
subcommand as the one it does not have. The exit code is not enough on its own: a
subcommand that takes arguments rather than flags answers `--help` by complaining about
the argument and exiting nonzero, while plainly existing. So the name in the message is
what decides, and a probe that settles nothing leaves the subcommand alone.

The comparison needs a name to attribute cited flags to, so it covers the installs that
name their binary up front: every `go install`, whose binary follows from the module
path, and every package install whose package names the binary it provides. The two
cases it does not cover are honest gaps rather than silent ones. A `git clone` recipe
names no binary in advance, and a package that installs a differently named binary, as
ripgrep provides `rg`, gives the docs nothing to key on; both are still installed and
smoke-tested, they are just not compared against the README. The check is conservative
in the other direction too: command lines only count when they invoke the binary by
name, so flags shown for other tools do not count, and `DRIFT` fails the run only under
`-strict`. kibble runs this check on its own README, so its flag table rots loudly, not
silently.

A flag is attributed to the binary only while the line is still speaking to it. A bare
`--` ends the binary's flags, since what follows belongs to another program. Under a
runner subcommand such as `run`, `exec`, or `x`, the flags end at the first operand shaped
like a program name, so `k6 run script.js --vus 10` still cites `--vus`.

When the first word after the binary is a flag, the binary's own flags end at the first word
that is not a flag, because a flag's value cannot be told from a subcommand. Flags written
after that point are listed in the check's unverified clause and never probed, and no
subcommand is recorded for the line. A later bare `--` in that tail ends it, since what
follows belongs to a child program. Cited flags and help flags are read one
whitespace-separated token at a time, so every flag in a run of consecutive flags is found.

The reverse question, whether every command the binary advertises appears in the docs,
is `doc-coverage`, and it catches the more common rot: a feature ships and nobody writes
it down. The public surface is whatever `--help` prints, so a command a parser hides is
deliberately private and never counted, and no allowlist is needed to say so. A command
missing from every document is a `GAP`. A command documented somewhere but not in the
README is reported as a count beside the total, never as a failure, because which
commands earn README space is an editorial call and one finding per command would bury
the one worth reading.

A repository kibble cannot read is a failure, not a quiet skip. A path with no README, a
path that does not exist, and a malformed `.kibble.yml` each report `ERROR` and exit
non-zero, so a typo in a workflow cannot pass as a green check that verified nothing.

## Where the model sits

Default kibble never consults a model. `-suggest` is the one place a model appears: it
sends the lines the engine could not settle, and only those, to a model you configure,
then prints a `.kibble.yml` for you to review and commit. The model never decides
whether anything passed. It classifies documented lines, once, into a file you read and
commit; after that the run is deterministic again and no model is consulted. kibble with
no key configured verifies exactly as much as kibble with one.

The MCP server follows the same line. `plan_docs` answers what kibble would run and why
it would leave the rest alone, takes milliseconds, and needs no Docker. `check_docs`
runs the documented steps for real, which costs minutes and belongs where a CI run does.
There is deliberately no tool for writing a `.kibble.yml`: `plan_docs` returns every
skip with its reason, and the caller is already a model, so it can write a better config
than kibble's own prompt would. Wrapping a model call inside a tool call for a model is
a layer that only adds cost.

## The corpus and the mutations

`corpus/repos.tsv` pins real repositories, ripgrep and nodemon and friends, each to a
commit and to the verdict counts a person verified by hand. A scheduled workflow runs
kibble against all of them and fails when any count moves, because a moved count means
kibble's judgment changed, not the repository. This is the regression suite for the part
unit tests cannot reach: the rules can all do exactly what they say and still be wrong
about a repository nobody anticipated. Adding an entry means reading that repository's
documentation and verifying the expected counts first.

The corpus proves kibble does not cry wolf. `corpus/mutations.tsv` proves the opposite
half: rot cannot pass silently. Each row corrupts one documented line of a pinned
repository, a typo in a crate name, a brew formula that no longer resolves, and asserts
kibble reaches the named verdict on the damage, in a finding that names the mutated
token. The same property holds below the integration layer: a unit suite corrupts a
healthy document one edit at a time, a flag typo, a renamed subcommand, a command whose
only mention was deleted, and checks that the untouched tree is green and every single
edit flips it. A verifier is only worth trusting when both directions are pinned:
correct documentation passes, and one edit of rot is caught.

## Mutations that try to fool the rules

The mutation corpus above corrupts documentation in ways that look like damage. That
is only half the risk, and not the dangerous half. The failure a verifier cannot
afford is the opposite one: a documented line that is genuinely broken, whose output
happens to resemble a condition kibble excuses, reported as though the document was
never in question. A false positive is an argument with the reader. A false negative
is the tool quietly lying to them.

So a second suite corrupts in the other direction. Each case is a broken line worded
so a pattern match alone would call it fine: a migration that dies silently, exiting 1
with nothing to say, which is also how a search reports no match. A tool's own lookup
failure worded exactly as a shell reports a missing program. A 403 earned by a
documented argument that is wrong rather than by a missing account. A crash that
printed an empty-result line before it died. A pipeline whose failure only looks
dependent on an earlier skipped command because a hint mentioned its name.

When that suite was first written, eight of its ten cases came back SKIP. Every one of
those was kibble telling a reader their documentation was fine when it had established
nothing of the kind. That measurement is what the `BLOCKED` split above was built to
answer, and the suite is what keeps the answer honest: two of the cases are controls
that must stay a skip and a pass, so the rules cannot be made safe by convicting
everything.

## How the code is laid out

Reading a document and executing it are different jobs, and the files say so. The
planner is split by the question each part answers: what a fence even is and how its
lines become commands, why a line does not run, what a line needs that the session
lacks, and what the repository owner's rules override. The executor is split the same
way: the script the container runs, the probes that ask a binary what it supports, the
verdict one line's exit earns, and the failures that only look dependent on each other.

Three things are their own packages because they are their own concerns. `internal/shell`
parses documented commands with a real bash parser and is the only place that decides
what a line's words are. `internal/verdict` holds the outcome vocabulary, so the
executor, the report, the JSON, and strict mode cannot drift into disagreeing about
what a word means. `internal/sandbox` holds the container boundary: the hardening flags,
the metadata hostnames it closes, and the plumbing that names and tears down containers.
That one is separate on purpose. It is the security surface, and a security surface
buried in a thousand lines of result classification is one nobody reviews.
