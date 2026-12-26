<p align="center">
  <img src="assets/kibble-banner.png" alt="kibble" width="100%">
</p>

<h1 align="center">kibble</h1>

<p align="center"><strong>Dogfood your docs.</strong></p>

<p align="center">
  Verify your documentation in CI. Runs install instructions and examples in a clean
  container, then checks documented commands and flags against the installed tool.
</p>

<p align="center">
  <a href="https://github.com/dcadolph/kibble/releases"><img
    src="https://img.shields.io/github/v/release/dcadolph/kibble" alt="Release"></a>
  <a href="https://pkg.go.dev/github.com/dcadolph/kibble"><img
    src="https://pkg.go.dev/badge/github.com/dcadolph/kibble.svg" alt="Go reference"></a>
  <a href="https://app.codecov.io/gh/dcadolph/kibble"><img
    src="https://codecov.io/gh/dcadolph/kibble/graph/badge.svg" alt="Test coverage"></a>
  <img src="https://img.shields.io/github/go-mod/go-version/dcadolph/kibble" alt="Go version">
  <a href="LICENSE"><img
    src="https://img.shields.io/badge/license-MIT-blue" alt="License"></a>
</p>

<p align="center"><sub><code>VERIFIED · FAIL · GAP · DRIFT · BLOCKED · SKIP</code></sub></p>

## The proof so far

**kibble found 10 documentation bugs, now fixed upstream, in projects with 52k GitHub stars
between them, none of which it had seen before.**

kibble read each project's docs, ran them from zero in a clean container, and these
documented commands failed:

| Project                                                         | What the docs promised                   | What happened in a clean container                                 | Merged fix                                                                                                         |
|-----------------------------------------------------------------|------------------------------------------|--------------------------------------------------------------------|--------------------------------------------------------------------------------------------------------------------|
| [pypa/pipx](https://github.com/pypa/pipx)                       | A pinned install example                 | Failed to build on Python 3.15                                     | [pipx#2181](https://github.com/pypa/pipx/pull/2181)                                                                |
| [johnkerl/miller](https://github.com/johnkerl/miller)           | Library setup steps and prepipe examples | A doubled directory change, and examples broken by their own flags | [miller#2276](https://github.com/johnkerl/miller/pull/2276), [#2275](https://github.com/johnkerl/miller/pull/2275) |
| [ducaale/xh](https://github.com/ducaale/xh)                     | A request example in the man page        | DNS error from a stray letter in the host                          | [xh#497](https://github.com/ducaale/xh/pull/497)                                                                   |
| [mufeedvh/code2prompt](https://github.com/mufeedvh/code2prompt) | A filter tutorial in seven languages     | Rejected a flag the tool had already removed                       | [code2prompt#346](https://github.com/mufeedvh/code2prompt/pull/346)                                                |
| [dundee/gdu](https://github.com/dundee/gdu)                     | The contributor setup target             | Failed with and without the documented environment                 | [gdu#704](https://github.com/dundee/gdu/pull/704)                                                                  |
| [tach-org/tach](https://github.com/tach-org/tach)               | The getting started install command      | Used a flag where a required target belongs                        | [tach#961](https://github.com/tach-org/tach/pull/961)                                                              |
| [nosarthur/gita](https://github.com/nosarthur/gita)             | A context command on a fresh install     | Crashed, and the fix went into the code                            | [gita#316](https://github.com/nosarthur/gita/pull/316)                                                             |
| [wait4x/wait4x](https://github.com/wait4x/wait4x)               | DNS check examples                       | Flags that do not exist                                            | [wait4x#577](https://github.com/wait4x/wait4x/pull/577)                                                            |
| [ehmicky/nve](https://github.com/ehmicky/nve)                   | Running tests on an old Node version     | A module error from a stale compatibility note                     | [nve#82](https://github.com/ehmicky/nve/pull/82)                                                                   |

kibble also keeps score of what it misses. A hand check of pyenv, ShellCheck, jq, and
GoReleaser found four more bugs that kibble walked past, and each one became a row in kibble's
recall corpus, run in CI. kibble now catches the jq bug on its own, and the job fails if it ever
stops. [docs/FINDS.md](docs/FINDS.md) lists all 14 merged fixes, kibble's ten and the four hand
finds, with the exact line, the exit code, and the merged pull request.

<p align="center">
  <img src="assets/kibble-demo.gif" width="100%"
    alt="kibble runs two READMEs. The first documents a brew formula that does not exist and fails with the line number and the reason. The second documents a flag prettier does not have, and kibble fails the example and reports the flag as drift. Then the same failure as JSON, and exit code 1">
</p>

```
myrepo
  – doc-coverage     0s  SKIP  no command list in the help output to check against
  ✗ example          2s  FAIL  README.md b1 "prettier --frobnicate" exited 2: [error] No par…  (node:22)
      README.md:9
      $ prettier --frobnicate
        exited 2: [error] No parser and no file path given, couldn't infer
        a parser.
  ! flag-check       0s  DRIFT  missing --frobnicate
  ✓ npm-install      2s  3.10.1  (node:22)

FAILED  a documented line ran and did not work
1 passed  1 failed  2 other  4 checks in 4s
established on linux/arm64, network enabled, no credentials
```

kibble does not check whether your documentation exists. It checks whether the interface
your documentation promises still exists. It reads your README, everything in `docs/`, and
the instructional documents beside them, runs what they tell a reader to run in a clean
Linux container from zero, and puts the flags and subcommands they cite to the binary it
just installed. A page still teaching a flag the tool dropped is caught as drift, even
though nothing failed to run.

What comes back is a verdict, not a pass. kibble separates documentation that is wrong from
documentation it could not check, so a green run means something specific rather than
nothing went visibly bang. That distinction is pinned in both directions: a corpus of real
repositories proves correct documentation passes, and deliberate one-line corruptions of
those same documents prove rot gets caught. A verifier that only ever agrees with you is
worse than no verifier, so kibble is tested against its own willingness to say yes.

## Contents

- [What rots, and who reads it](#what-rots-and-who-reads-it)
- [Install](#install)
- [Usage](#usage)
- [Use it in CI](#use-it-in-ci)
- [Flags](#flags)
- [What the verdicts mean](#what-the-verdicts-mean)
- [Why believe any of it](#why-believe-any-of-it)
- [What kibble does not check](#what-kibble-does-not-check)
- [Security](#security)
- [Configuration](#configuration)
- [Roadmap](#roadmap)
- [Why "kibble"](#why-kibble)
- [License](#license)

## What rots, and who reads it

The stranger is not always a person now. Coding agents install tools by doing what the
README says, and they fail differently than people do. Someone who follows a broken
instruction knows they followed it correctly, reads the error, and works around the
document. An agent cannot tell a stale command from its own mistake, so it retries,
invents variants, and reports success it did not have. A line that has been wrong for six
months gets run all day by something that will never complain about it. Stale
documentation used to cost a reader ten minutes. Now it is instructions a machine
executes without ever telling you they were wrong.

Your README tells people to run `go install ...`, then some setup, then a quickstart.
Every one of those rots the moment the code moves, and you are the last to know. kibble
reads those steps from the README and from everything instructional beside it: a docs
tree, a getting-started, an install guide, a tutorial, a cookbook, an FAQ. Those rot
faster than the front page, because they are where instructions go once it fills up and
nobody reads them on the way past. Documents that describe the project rather than
instruct a reader are left alone, since running a contributing guide's test commands
proves nothing about the docs a user follows. A download of the repository's own GitHub
release that the block then extracts runs as written, in the container's own platform
variant when the block lists one. A piped shell installer and a system
package install are recorded but not run, and reported as skips with a reason, so an
install kibble declines to execute is still visible rather than silently missed.

Commands are not the only thing that rots. kibble takes the flags and subcommands your
documents cite and puts them to the binary it just installed, so a page still teaching a
flag the tool dropped is caught as drift rather than passing because nobody happened to
run that line. It also reads the binary's own help and reports the documented surface
against the real one.

That container is one environment, not every environment. kibble answers whether your
documentation works from zero in a reproducible Linux container, which is a narrower
claim than whether it works for every reader: a macOS path, an ARM host, musl, a
corporate proxy, and a private registry are all outside what it sees. The narrow claim
is the one worth making, because it is the one kibble can actually settle.

## Install

```sh
brew install dcadolph/tap/kibble
```

Or, with a Go toolchain:

```sh
go install github.com/dcadolph/kibble@latest
```

Requires Docker on the host. A drop-in replacement that speaks docker's command line,
such as Podman, works through `KIBBLE_DOCKER=podman`. kibble warns when an image it is
about to run is already pulled for another architecture than Docker's and
`DOCKER_DEFAULT_PLATFORM` is unset, since Docker then runs it emulated and a slow source
build can time out for that reason alone.

## Usage

Point it at one or more repository directories, or none at all:

```sh
kibble
kibble ./myrepo
kibble ./repo-a ./repo-b
```

With no path it checks the directory you are standing in, so `cd` into a project and run
it. There are no prompts. kibble's home is a CI job, and a tool that stops to ask a
question there either hangs on a closed pipe or needs a flag to defeat it.

A run that finds something says where it is:

```
myrepo
  ! brew             0s  GAP  no formula, cask, or alias named "acme/tap/nope" in the c…
  – doc-coverage     0s  SKIP  no command list in the help output to check against
  ✗ example         22s  FAIL  b1 "mytool --nosuchflag" exited 2: flag provided but not d…
      myrepo/README.md:17
      $ mytool --nosuchflag
        exited 2: flag provided but not defined: -nosuchflag
  ✓ flag-check       0s  2 cited flags ok, 0 subcommands cited
  ✓ go-install      22s  v1.4.0

FAILED  a documented line ran and did not work
2 passed  1 failed  1 gap  1 other  5 checks in 45s
```

The file and line under a failure are the point. A verdict a reader has to go hunting for
in a log costs them the search, so the broken line, where it is written, and what the tool
said are printed together. In CI the same three become an annotation on that README line.

A session the container ends early is an `ERROR` with no verdict on its examples, and the
lines it never reached are `BLOCKED`. A file a document reads that no earlier line is
seen to create is checked at run time, just before the line that reads it.

## Use it in CI

Add a workflow that fails a pull request when a documented install breaks:

```yaml
name: docs
on: pull_request
jobs:
  kibble:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: dcadolph/kibble@v1.11.0
        with:
          repo: .
          # args: -strict        # fail on timeouts, smoke failures, drift, and gaps too
          # fail-on-empty: true  # fail when the documents hold nothing kibble can test
          # send-ignored: true   # allow the ignored files .kibble.yml asks for
```

The runner already has Docker. A failed install or example is annotated on the exact
README line that broke, so it shows up inline in the pull request the way a failing test
does; doc drift becomes a warning annotation, and the job summary gets the full results
table. kibble runs on its own README this way on every commit.

Pin an exact release tag so a run stays reproducible a year from now: the action
downloads the released binary for that version and verifies its checksum before running
it, so a CI log can always say which kibble produced its verdict.
Pinning by commit works too, the way lock tools such as `gh actions-lock` pin actions: a
commit resolves to the release tag on it, and a commit no release tag names fails the
run, so the pin always chooses the binary that runs.

The exit code tells a script what happened:

- `0` means at least one documented claim was tested and none failed.
- `1` means the run failed. `-strict` widens what counts as a failure.
- `2` means a usage error, such as no path and no README in the current directory,
  Docker unavailable, or less than 2 GiB free in Docker.
- `3` means nothing was tested: no row and no example line reached `VERIFIED`, `FAIL`,
  `GAP`, or `DRIFT`. A brew formula lookup, a recipe with no binary to smoke-test, a
  timeout, and a skip all leave the documents unchecked, and so does a line that only sets
  up the session: a `cd`, an `export`, a `mkdir`, or a file the documents show being
  written. Such a line is marked `setup` in the JSON. The summary names up to three of
  those causes. The action passes the job with a warning annotation in this case, since
  a repository with no install steps or examples has nothing broken to report. Set
  `fail-on-empty: true` to fail the job instead.
- `130` means the run was interrupted.

## Flags

| Flag        | Default       | What                                     &nbsp; |
| ----------- | ------------- | ----------------------------------------------- |
| `-image`    | `golang:1.26` | Fallback image when no toolchain is detected.   |
| `-timeout`  | `240s`        | Per-step build timeout.                         |
| `-workers`  | `3`           | Max concurrent installs.                        |
| `-json`     | `false`       | Emit results as JSON to stdout.                 |
| `-triage`   | `false`       | After the table, list every non-working result in full. |
| `-version`  | `false`       | Print the version and exit.                     |
| `-strict`   | `false`       | Also fail on timeouts, smoke failures, drift, and gaps. |
| `-examples` | `true`        | Replay each document's example blocks in the container. |
| `-plan`     | `false`       | Print the example plans as JSON and exit.       |
| `-suggest`  | `false`       | Propose a `.kibble.yml` using a model and exit. |
| `-send-ignored` | `false`   | Allow the ignored and secret-named files `.kibble.yml` asks for. Alone it sends nothing. |
| `-mcp`      | `false`       | Serve the Model Context Protocol over stdio.    |
| `-brew-install` | `false`   | Run documented brew installs for real instead of checking the formula exists. |

One dash or two, either works: `-strict` and `--strict` name the same flag.

## What the verdicts mean

kibble runs installs from zero, smoke-tests what lands, replays quickstarts in one
session, and checks cited flags and subcommands against the binary's own help. Every
result is one verdict, and the boundaries between them are the product. Only one
verdict claims the documented step works:

- `VERIFIED` built or installed and the binary answered a smoke test. It is the only
  green verdict.
- `BUILT`, `RAN`, `EXISTS`, and `CROSS-ARCH` all mean a step ran or a package exists
  but nothing proved it works: `BUILT` compiled but the smoke test failed, `RAN`
  finished but produced no binary to test, `EXISTS` confirms a package is in its index
  without installing it, and `CROSS-ARCH` installed a binary for another architecture
  this host cannot run. None of them is a pass, and none is an accusation.
- `FAIL` ran and did not work, and its output shows the document is at fault: a flag,
  subcommand, or value the tool rejects, a module or program the docs never install, a
  URL that answers 404, a host that does not resolve in the container or in a second
  look after the run, code that does not compile, or a crash. `FAIL` also covers a
  package name that does not exist. A nonzero exit on its own proves only that the line
  stopped, so a line whose output shows none of these reads `BLOCKED` with the reason
  `no-evidence`. So does output kibble did not read: a step sent it to a log, or it
  stood in the middle of a long output. One case keeps the exit as the verdict: a code
  no document calls expected, such as a death by signal or a 126 that printed something.
  A 126 that printed nothing reads `BLOCKED` with the reason `no-output-nonzero`, unless
  the line hides its own errors.
- `SKIP` means kibble chose not to run the line, before running it, on evidence it
  holds: a placeholder to fill in, a block scoped to another platform, a command the
  shell reported missing. A machine-readable reason says which.
- `BLOCKED` means kibble ran the line and could not establish whether it works. The
  output resembled a condition kibble excuses, and resembling is all it did: a 403 is
  a missing account or a wrong argument, a refused connection is an absent service or a
  misnamed port, an exit 1 with no output is a search finding nothing or a command
  dying quietly. A skip would claim the document is fine. `BLOCKED` claims nothing.
- `SKIP` with the reason `no-install-route` means the documents hold no install of the
  tool itself that kibble extracts. The detail names the README, how many install
  documents were read, and the routes seen. It is not a `GAP`, since the documents may
  describe routes kibble does not run, such as apt or brew.
- An example row whose detail opens with "built from the checkout, the documented
  install was not tested" ran against the tool kibble built itself, because no
  documented install gave the session a binary. kibble builds only a tool it can name:
  a Go main package at the root or under `cmd/`, a Rust package's one binary, or a
  Python project's one console script, or whichever of these is named for the
  repository. The examples' verdicts stand, but a release can differ from the checkout,
  and the install rows keep their own verdicts. A checkout that does not build reads
  `BLOCKED`, since the failure is kibble's stand-in and not the document.
- An example row whose detail opens with "ran on the release binary the docs name" ran
  against the release archive a documented download put in place, because no package,
  `go install`, or clone install did. The detail names the asset, which is the one built
  for the container's platform. A release block for another platform, or one whose URL
  holds a variable the block never sets, is never the session's install. The one
  exception is an asset built only for amd64 on an arm64 machine, such as shellcheck's
  only Linux tarball on an Apple silicon Mac: it runs under emulation, and every result
  from that run says "emulated amd64". A timeout there reads `BLOCKED` with the reason
  `emulated`, since the emulation can be what ran out of time. A hosted runner is amd64
  and runs the asset natively.
- An example row whose detail opens with "ran on the tool the documented source build
  installed" ran against what a documented `./configure` or cmake build put on PATH,
  because no package, `go install`, clone, or release download did. jq documents only
  this route. The session restores the committed tree from the checkout's git history,
  as the source-build row does, runs the recipe, and then gives every document a
  repository with no history, as any other session does. The examples count only when
  the source-build row is `VERIFIED`: otherwise the row reads `SKIP`, since the
  documents would be judged on an install that did not pass. Only when no source build
  runs does kibble build from the checkout.
- `BLOCKED` with the reason `inherited-state` means a line that would have been a plain
  `FAIL` ran in a directory an earlier section entered with `cd`, `pushd`, or `popd`.
  Documents `cd` once in setup and stay there, so the failure may come from what that
  directory holds rather than from what the line says. Each collapsed `<details>` element
  is a section of its own, since a README offers alternative setups that way under one
  heading and a reader opens only one.
- `BLOCKED` with the reason `checkout-state` means a line that would have been a plain
  `FAIL` ran in the repository's own checkout and its output says the target already
  exists or is already initialized. The collision is with the checkout kibble chose, so
  the document may be fine. A Go build that finds two packages at the top of the checkout
  reads the same way when the document wrote one of the two files and the repository
  already held the other. So does a documented tool saying the top of the checkout is not
  a repository of its own kind and naming its own init command, when no earlier line of
  the document that passed made or cloned one. So does a documented tool that fails on a
  missing module only the checkout's own config needs: `mkdocs build` at the top of MkDocs'
  checkout builds MkDocs' website, whose `mkdocs.yml` needs extensions your project does not.
  That line was not tested, and it is not counted as passing. When a scaffold line such as `goreleaser init` is stopped this way,
  the same tool's later lines in that document read the checkout's project and not the
  one the document creates, so their failures and their documented nonzero exits read
  `checkout-state` as well. A usage error or a crash still stands.
- `BLOCKED` with the reason `depends-on-unrun` means a line that would have been a plain
  `FAIL` failed on a name a block kibble did not run writes or creates: the module of a
  project an unrun `uv init` makes, or a package an unrun `uv add` installs. The failure
  is that block not running. Only a failure whose evidence names something can tie to an
  unrun block, so any other failure after unrun blocks still stands.
  The same reason covers a subcommand the page's own code defines, such as flask's
  `@app.cli.command("create-user")`, since the reader puts that code in their app.
- `BLOCKED` with the reason `no-install-route` means kibble built the tool from the checkout
  while the docs install it from another repository, and that build rejected a subcommand or
  flag. The detail names the repository the docs install from.
- A document whose first runnable block creates a project, such as `uv init`,
  `go mod init`, `cargo new`, or `npm create`, runs in an empty directory instead of the
  checkout, as its reader would, with the tools still installed. Its results say
  "fresh project".
- `BLOCKED` with the reason `unrendered-include` means a missing module, or a file no
  step creates, in a document that pulls code into its page through an include directive
  such as `{* path *}` or `--8<--`. The site renders those for the reader and kibble does
  not, so the reader has what kibble lacked. A file block that holds such a directive is
  never written. Every other failure in such a document stands,
  and the example result counts the documents that use includes.
- `BLOCKED` with a detail such as "needs .env, which git ignores, so it was not sent" means
  the line reads a file of your checkout that kibble keeps out of the container. A reader's
  clone lacks it too. The end of the report counts the files left out.
- `BLOCKED` with the reason `needs-credentials` also covers a `git clone` the host refused
  without a sign-in, when the docs introduce it as limited to some readers, such as
  sponsors, or when it is the repository being checked. Any other refused clone is `FAIL`,
  since a reader finds a repository that is private or gone.
- `BLOCKED` with the reason `missing-dependency` means a build could not find a system
  library, and the same page installs that library with a package command the failing step
  did not run. The detail names the library and the heading it is installed under. A
  library the page never installs leaves the verdict as it was.
- A detail that says "ran on python:3.12, the newest Python aider-chat 0.86.2 supports"
  means the release on PyPI supports an older Python than the checkout does. A reader
  installs the release, so kibble runs the install and its examples on that Python.
- A line that only opens an editor or file browser on one path or `.`, such as `code ./`,
  is skipped with the reason "opens an editor", and the rest of its block runs.
- A prompted block shows commands after `$`. One unprompted line also runs: a bare `cd`
  into a directory an earlier line of the block just created, right after a `//` or `#`
  comment telling the reader to go there. Its report carries the note "cd shown without a
  prompt; kibble ran it because the comment tells the reader to".
- When a document calls `uv` or `uvx`, the session installs a pinned uv first, checked
  against the release's published checksum, and the evidence records its version.
- `BLOCKED` with the reason `environment-changed` means a line crashed and afterwards
  the documented tool failed `--version`, though it passed when the session began.
  Something the session ran changed the environment the tool runs from, as a project
  command can remove the tool's own dependencies, so the crash says nothing about the
  line. A crash the tool survives stays `FAIL`. A tool whose `--version` fails from the
  start is never probed.
- A passing line that writes a titled fence to its file reads `VERIFIED` "wrote X as the
  document shows it". The document supplied the content, so only the write is claimed.
- An install whose product is a shell function the documented sourcing defines is
  `VERIFIED` with the version it reports, since a function leaves no binary to find.
- `GAP` means the document is incomplete: a file, directory, or setting nothing creates.
  A skipped block of package-manager installs alone cannot have made the missing file.
- `DRIFT` means the docs cite a flag or subcommand the binary no longer has.
- `TIMEOUT` and `ERROR` keep slow networks and kibble's own trouble out of your verdict.

When a tool reports a missing file, program, git history, preset, or configuration,
kibble reads that as evidence. If the document named the file and the path points into
the repository, the verdict is `GAP`. A path that starts nowhere in the checkout, such as
the chart a flag example scans or an absolute path, is the reader's own input and the
verdict is `SKIP`, unless its first part is one letter off a name at the top of the
checkout, which is a typo and stays `GAP`.
If the tool reached for something the document never mentions, the verdict is
`BLOCKED`, since the document may be incomplete or the tool may have a bug and kibble
cannot tell which. If the container lacks a program, the verdict is `SKIP`. An operand
written as a stand-in name, such as `my-project` or `repo1`, is a placeholder the reader
fills in, so that line is a `SKIP`. The extras in `pipx install "pipx[uv]"` and a setting
the tool's own source names, such as `PIPX_HOME` for pipx, are typed as written, so those
lines run. So does paired console markup, as in `rich "Hello [b]World[/b]!"`. An install
that warns the package lacks an extra the line names is `BLOCKED`, since the exit of 0
hides that part of the line did nothing. Documents under directories named for an older
version are not replayed, so a project's current docs are tested and its archived ones
are not. A reStructuredText document, a `README.rst` or a page in a `docs/` tree, is read
by the same rules: a `code-block` in a shell language runs like a fenced block, and a
literal block after `::` runs when its first line is a `$` prompt. Each document after the
first starts from the tree and the tool the install left. What a document writes in the home directory still carries over to the next.

Every verdict also carries a coarse `bucket` (`works`, `unverified`, `broken`,
`doc-drift`, `not-attempted`, `inconclusive`) so a consumer can condense the fine
verdicts without hard-coding them. By default only `FAIL` and `ERROR` fail a run;
`-strict` also fails everything outside the works and not-attempted buckets, so an
unverified step, a drift, or a gap all count when you demand proof. The full reasoning,
including why a check that cries wolf is worse than no check, is in
[docs/DESIGN.md](docs/DESIGN.md).

A `VERIFIED` install row also carries `version` and `latest` in the JSON when the
version the binary reported is one of the repository's release tags. The table marks
the row `behind` when that version is older than the newest tag. This changes no
verdict, since registries lag tags by design.

## Why believe any of it

A verifier is worth exactly what its false positives and false negatives are worth, so
both are pinned and enforced weekly against real repositories.

`corpus/repos.tsv` holds ripgrep, fd, glow, nodemon, httpie, rich-cli, and typer, each at a
fixed commit with the verdict counts a person read the documentation and verified by
hand. A scheduled run fails when any count moves, because a moved count means kibble's
judgment changed and the repository did not.

`corpus/mutations.tsv` runs the other direction. Each row corrupts exactly one documented
line of a pinned repository, a crate name typo, a brew formula that no longer resolves, a
file name no step creates, and requires kibble to reach a named verdict on the damage in a
finding that quotes the mutated token. A count alone would not do, since a coincidence can
produce a count.

What the weekly job prints, with each repository's counts in VERIFIED, FAIL, GAP order:

```
ripgrep: 3,0,0 as expected
nodemon: 3,0,0 as expected
fd: 5,0,0 as expected
glow: 5,0,0 as expected
httpie: 0,0,0 as expected
rich-cli: 3,0,0 as expected
typer: 3,0,0 as expected
ripgrep: FAIL=1 naming ripgreppp as expected
rich-cli: FAIL=1 naming richhh as expected
ripgrep: GAP=1 naming READMEE.md as expected
```

Correct documentation passes and one edit of rot flips it. Both halves are the claim; a
tool that only holds one of them is either a rubber stamp or a nuisance. The same
property is pinned below the integration layer by a unit suite that mutates a healthy
document one edit at a time and requires the untouched copy to come back clean first.
Reasoning in [docs/DESIGN.md](docs/DESIGN.md).

## What kibble does not check

The container is Linux, x86 or ARM depending on the runner, with a network, none of the
files git ignores, and no credentials of yours, unless your `.kibble.yml` names the file and
you run with `-send-ignored`.
Documentation that only breaks on macOS or Windows, only under musl, only
behind a proxy or a corporate CA, or only with a private registry configured, is
documentation kibble cannot speak to. A block whose own prose scopes it to another
operating system is skipped and said so, rather than run and blamed. Nothing here is a
verdict about your reader's laptop; it is a verdict about a clean machine.

kibble itself looks up two kinds of name outside the container: a documented Homebrew
formula or cask, on formulae.brew.sh and in its tap on GitHub, and a documented pip,
pipx, or uv tool install on pypi.org, for the Python range its release states. Only the
package name and a pinned version are sent to pypi.org. If that lookup fails, the
checkout's own range decides.

## Security

kibble executes commands it read out of documentation, which means **a README is
untrusted input**: anyone who can change the docs can change what runs. Every command
runs in a fresh container with nothing mounted from the host, no file git ignores sent
unless your `.kibble.yml` names it, most Linux capabilities dropped, and `no-new-privileges` set. It is not an unprivileged container: the session
is root inside it, because installing the packages a document depends on needs to be.
The network stays open too, because verifying an install is fetching it. Treat
a kibble run the way you treat a build script, and read [docs/SECURITY.md](docs/SECURITY.md)
before pointing it at a repository you do not trust.


## Configuration

Most repositories need none. When a heuristic cannot settle a call, a `.kibble.yml` at
the repository root does: fixtures, environment, substitutions, background services with
readiness probes, and per-line run or skip rules, so the run stays reproducible and the
engine stays the thing that decides pass or fail. `-suggest` has a model draft the file
for you to review; `-mcp` serves the same engine to an agent. All of it is in
[docs/CONFIG.md](docs/CONFIG.md).
## Roadmap

- JUnit XML output for CI systems that are not GitHub.

## Why "kibble"

Eating your own dog food means using what you ship the way a stranger would. Nobody does
it for documentation. Your machine already has everything installed, and you stopped
reading your own docs the day the workflow became muscle memory. kibble is the bowl: it
feeds your docs back to a fresh machine and tells you whether they still go down.

## License

MIT. See [LICENSE](LICENSE).
