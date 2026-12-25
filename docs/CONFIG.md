# Configuring kibble

Most repositories need no configuration at all. When the heuristics cannot settle a
call, a `.kibble.yml` at the repository root does. It writes fixtures with real
contents, exports environment, substitutes placeholder text, installs extra packages,
chooses which documents are replayed, and forces a specific line to run, skip, or run in
the background with a readiness probe. Every choice lives in the file, so the run stays
reproducible and the engine stays the thing that decides pass or fail. Set
`disable: true` to turn example checks off for a repository entirely.

The most common use is a scanner or linter whose whole job is to exit nonzero when it
finds something. Point it at real code and it does exactly that, which is the tool
working, not the docs breaking. One `nonzeroOk` line settles it.

```yaml
version: 1
examples:
  packages: [age]
  docs: [walkthrough.md]        # replay a guide the naming convention misses
  skipDocs: [docs/wip.md]       # leave one the convention picks up
  include: [testdata/ci.env]    # with -send-ignored, send a file git ignores
  env:
    TOOL_PROFILE: ci            # exported for every document's session
  substitutions:
    "<api-key>": test-key-1234
  fixtures:
    - path: config.yaml
      contents: |
        setting: value
  steps:
    - binary: mytool              # selects what the line invokes, not its text
      subcommand: serve
      background: true
      readyLog: listening on
    - binary: mytool
      subcommand: scan            # a scanner exits nonzero on findings by design
      nonzeroOk: true
    - match: mytool *.go          # a documented form the clean session cannot run
      skip: file-glob loading is unreliable here
    - binary: mytool
      subcommand: demo            # force a line the planner would skip
      run: true
```

A rule needs `binary` or `match`, and a rule with neither is an error rather than a
rule that quietly selects nothing. Prefer `binary` and `subcommand`: they are compared
against what a line actually invokes, so a rule about `mytool` cannot be triggered by
a line that only mentions the name in a path or an argument. `subcommand` requires
`binary`, since a subcommand name on its own belongs to no particular tool.

`match` is the escape hatch for what those cannot say. It selects lines containing its
text as a run of whole words, so `match: mytool run` does not select
`mytool run-production`. Both sides are read as shell, so quoting resolves the same way
on each and a match written the way the document writes it selects the same line.

A session is not sent the files git ignores, or the untracked ones named like a secret, so
a line that needs one reads `BLOCKED`. `include` asks for a file all the same, and the run has
to allow it with `-send-ignored`, or `send-ignored: true` in the Action. A pull request can
edit this file, so asking here is not enough. Without the flag the report names the file and
says it was not sent, which is not an error. An entry git tracks needs no flag, and the flag
sends nothing that is not named here. Each entry is the exact path of one file under the repository: a pattern, a directory, a path with `..`,
and anything in `.git` are errors, so nobody sends a secret by accident. The report names
every file it sent. An entry that is not in the checkout is reported and stops nothing,
since a fresh clone lacks what git ignores. A session installed by a documented source
build is sent only the commit, so `include` adds nothing to it. Prefer a `fixtures` entry
when the contents can be written down, because it works in CI too.

Documents git ignores are not read, since the reader's clone lacks them. A `docs` entry that
names one needs `-send-ignored` too, and has to name the file and not a link to it. A document
that is only untracked is read. One that leads outside the repository never is.

## Let a model write it

Writing that file by hand means reading every skip reason and deciding which ones you
disagree with. `-suggest` does the reading. It sends the lines the engine could not
settle, and only those, to a model you configure, then prints a `.kibble.yml` with one
entry per disagreement for you to review and commit.

```sh
export ANTHROPIC_API_KEY=...          # or OPENAI_API_KEY, or KIBBLE_ADVISOR=ollama
kibble -suggest ./myrepo > .kibble.yml
```

Claude, ChatGPT, and a local Ollama are supported, chosen in that order from the
environment, and `KIBBLE_ADVISOR` picks one explicitly. A local Ollama keeps the whole
thing on your machine. The model classifies lines once into a file you commit; it never
decides whether anything passed. The reasoning behind that boundary is in
[DESIGN.md](DESIGN.md).

## Preview the plan

Preview without running anything with `-plan`, which prints, per repository, the exact
lines kibble would run, the ones it would skip and why, and the fixtures and packages
the session needs. The preview is the floor, not the ceiling: at run time the session
may downgrade more lines to skips for reasons only execution can see, such as a command
that turns out to need a terminal. Turn the whole layer off with `-examples=false`.

## Drive it from an agent

`kibble -mcp` serves the Model Context Protocol over stdio, so an agent checks a
repository's documentation with the same engine and the same verdicts the command line
gives. Point a client at the binary:

```json
{
  "mcpServers": {
    "kibble": { "command": "kibble", "args": ["-mcp"] }
  }
}
```

Two tools. `plan_docs` answers what kibble would run and why it would leave the rest
alone; it takes milliseconds, needs no Docker, and is the right first call. `check_docs`
runs the documented steps for real, which pulls images and builds the project, so it
costs minutes and belongs in the same place a CI run does.
