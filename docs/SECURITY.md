# Security model

kibble executes commands it read out of a repository's documentation. That is the
product, and it means **a README is untrusted input**: anyone who can change the docs can
change what runs. Treat a kibble run the way you treat a build script.

Every command runs inside a fresh container that is removed afterward, with bounded
memory and process counts, `no-new-privileges`, and every Linux capability dropped except
the handful `apt` needs to install the packages the docs depend on. Nothing from the host
is mounted in. The repository is streamed in as a tar.

## What leaves your machine

kibble sends no ignored files and no credentials of yours, unless your `.kibble.yml` names
the file and you run with `-send-ignored`. The session receives what git tracks, and the
untracked files git does not ignore, so work in progress is still tested. `git ls-files`
answers that, so nested ignore files, `.git/info/exclude`, and your global excludes all
count. A submodule is asked the same way.

- A tracked file is always sent, even one named `.env`. It is in the repository already.
- An untracked file named like a secret is left out although git does not ignore it: `.env`
  and `.env.*` other than `example`, `sample`, and `template`, `*.pem`, `*.key`, SSH private
  keys such as `id_rsa`, `.netrc`, `.npmrc`, and `credentials` or `.credentials`, bare or as
  a data file such as `credentials.json`. The report names each one.
  A secret under another name that git does not ignore is sent, so ignore it.
- A link is never followed, so nothing outside the checkout is read through one.
- `include` in `.kibble.yml` asks for one file by its exact path, and never one in `.git`.
  A file git ignores, or an untracked one named like a secret, is sent only when the run also
  has `-send-ignored`, since a pull request can edit `.kibble.yml`. The flag alone sends
  nothing, the Action's `send-ignored` input is off by default, and `-mcp` never turns it on.
  The report names each file sent and each one refused. See [CONFIG.md](CONFIG.md). In a
  checkout you did not write, read its `.kibble.yml` before you use the flag.
- A directory that is not a git checkout is sent without the files named like a secret, and
  the report says git could not be asked. In a git checkout where git will not answer, only
  the files its index tracks are sent, and nothing is when the index cannot be read.

kibble reads documents on your machine to plan the run, and the commands in them are what the
container executes. A document kept from the session by the rules above is not read either, so
a private page git ignores stays private. The report says how many were left unread.

A document, `.kibble.yml`, a manifest, and a source file are each read through the checkout's
own directory, so a link that leads outside it is refused. So is an absolute link, a link that
leaves and comes back, a `docs` entry with `..`, and anything in a `.git` directory. A named
pipe, a socket, and a device are not opened. A document
or `.kibble.yml` that is a link to a file kept from the session is refused too, and
`-send-ignored` allows it only when `docs` names the file itself and not the link. The report
names the documents it refused, up to five, and counts the rest. When git will not list a checkout and its index cannot be
read, nothing says which documents are ignored, so none is read and the repository reads
`ERROR`.

A documented source build (`./configure`, `make`, `make install`) is the one case that
receives something else. It is sent the history of `HEAD` and the tags on that history, so
the container can restore the committed tree and resolve submodules the way a fresh clone
does. Commits on that branch that were never pushed are part of it, and so is a file that
was committed and later deleted. kibble makes the copy with a single-branch `git clone` in a
temporary directory and removes it after the run, so stashes, other branches, and dropped
commits stay on your machine. Nothing else in `.git` is sent: not `config`, where a CI
checkout stores the token it fetched with and a remote URL can carry a password, not
hooks, not reflogs, and not a submodule's git directory. If git cannot make the copy,
nothing is sent and the step reads `ERROR`.

The boundary that stays open is the network, because verifying an install *is* fetching
it: `go install`, `cargo install`, and `npm install -g` are network operations. A
malicious documented command can therefore reach out from inside the container.

The container is disposable, and it is not unprivileged. The session runs as root
inside it, since installing documented packages requires that, and `SETUID` and
`SETGID` are among the capabilities kept for `apt`. What is left is a root process
with a reduced capability set that cannot gain new ones, on a network with no
outbound restriction, behind the Docker boundary. That boundary is a wall, not a
guarantee. So:

- Running kibble on your own repository in CI is the designed case: anyone who can edit
  your README can already edit your workflows.
- Running kibble against a repository you do not trust is running that repository's
  chosen commands on your Docker daemon. Do it the way you would run their Makefile:
  in a sandbox you are prepared to lose.
- kibble itself makes four kinds of lookup from your machine, outside the container. The
  release tags of the repository being checked are read with `git ls-remote` from the
  checkout's own `origin`, once per run, when that is an HTTPS address or a GitHub SSH one,
  which is read over HTTPS. It never prompts and runs no credential helper. A page a
  document links to is never fetched from your machine. When a host a document writes does not
  resolve in the container, kibble asks your machine's DNS resolver for that name again, at
  most ten names a run, and never connects to it. A
  documented brew step is looked up on `formulae.brew.sh` and in its tap on
  `raw.githubusercontent.com`. A documented pip, pipx, or uv tool install is looked up on
  `pypi.org`, which is sent the package name and a pinned version.
- Default kibble never contacts a model provider. Only `-suggest` does, it sends only
  the documented lines the engine could not settle, and the Ollama route keeps even
  that on your own machine.

In CI, the GitHub Action downloads the released binary for the version you pinned and
verifies its checksum against the release's `checksums.txt` before running it, so a CI
log can say which kibble produced its verdict.

## Cloud metadata, and what is not blocked

A CI runner is usually a cloud instance, and cloud instances answer on a metadata
address that hands out credentials to anything that asks from inside. A documented line
kibble runs is untrusted input running inside that instance, so the well-known metadata
hostnames, `metadata.google.internal` and friends, are pointed at an address that answers
nothing.

That closes the named path and not the numbered one. `169.254.169.254` and the other
literal addresses stay reachable, because Docker offers no portable way to drop a route
to a single address, and both alternatives are worse: an internal network breaks every
install kibble exists to run, and host firewall rules are not kibble's to install.

So this is a speed bump, not a wall. If you run kibble against documentation you do not
control, on a runner whose instance role can reach anything you care about, scope that
role down. The container boundary is the thing protecting you, and it was never a
guarantee.
