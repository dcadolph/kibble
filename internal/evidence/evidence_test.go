package evidence

import (
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

func TestFind(t *testing.T) {
	t.Parallel()
	gitaTrace := "Traceback (most recent call last):\n" +
		"  File \"/usr/local/bin/gita\", line 6, in <module>\n" +
		"    sys.exit(main())\n" +
		"  File \"/usr/local/lib/python3.15/site-packages/gita/utils.py\", line 154, in replace_context\n" +
		"    Path(auto.with_name(f\"{new}.context\")).write_text(\"\")\n" +
		"FileNotFoundError: [Errno 2] No such file or directory: '/root/.config/gita/auto.context'\n"
	tests := []struct {
		Output   string
		Cmd      string
		Doc      Context
		WantSig  Signature
		WantLine string
		WantOK   bool
	}{{ // Test 0: asdf passes -version to a subcommand that defines no such flag.
		Output:  "Incorrect Usage: flag provided but not defined: -version\n",
		Cmd:     "asdf cmd nodejs nodebuild --version",
		WantSig: UnknownFlag, WantLine: "Incorrect Usage: flag provided but not defined: -version", WantOK: true,
	}, { // Test 1: wait4x's dns examples use a flag cobra does not know.
		Output:  "Error: unknown flag: --expected-ip\nUsage:\n  wait4x dns A ADDRESS [flags]\n",
		Cmd:     "wait4x dns A example.com --expected-ip 93.184.216.34",
		WantSig: UnknownFlag, WantLine: "Error: unknown flag: --expected-ip", WantOK: true,
	}, { // Test 2: code2prompt's tutorial passes a flag clap rejects.
		Output:  "error: unexpected argument '--include-priority' found\n",
		Cmd:     "code2prompt path --include-priority=true",
		WantSig: UnknownFlag, WantLine: "error: unexpected argument '--include-priority' found", WantOK: true,
	}, { // Test 3: miller reads an unquoted xz -cd as its own option.
		Output:  "mlr: option \"-d\" not recognized.\n",
		Cmd:     "mlr --csv --prepipe xz -cd cat x.csv.xz",
		WantSig: UnknownFlag, WantLine: "mlr: option \"-d\" not recognized.", WantOK: true,
	}, { // Test 4: lighthouse's pointer to its help names no rejected flag.
		Output: "Specify --help for available options\n",
		Cmd:    "lighthouse https://example.com --view",
	}, { // Test 5: pyenv's README runs --install as a command.
		Output:  "pyenv: no such command `--install'\n",
		Cmd:     "~/.pyenv/bin/pyenv --install bash",
		WantSig: UnknownCommand, WantLine: "pyenv: no such command `--install'", WantOK: true,
	}, { // Test 6: asdf's plugin the reader has not installed is not an unknown command.
		Output: "error running extension command: Plugin named foo does not have a extension command named\n",
		Cmd:    "asdf cmd foo bar",
	}, { // Test 7: usql's backlog names a meta command that does not exist yet.
		Output: "Invalid command \\chart. Try \\? for help.\n",
		Cmd:    "\\chart",
	}, { // Test 8: katana's -kf takes all, not a list of files.
		Output: "invalid value \"robotstxt,sitemapxml\" for flag -kf: allowed values are , all, " +
			"robotstxt, sitemapxml\n",
		Cmd:     "katana -u https://tesla.com -kf robotstxt,sitemapxml",
		WantSig: InvalidValue,
		WantLine: "invalid value \"robotstxt,sitemapxml\" for flag -kf: allowed values are , all, " +
			"robotstxt, sitemapxml",
		WantOK: true,
	}, { // Test 9: coreutils' ls rejects a width the shell split, which no flag parser names.
		Output: "ls: invalid line width: '=80'\n",
		Cmd:    "ls -w =80",
	}, { // Test 10: gobuster's -s collides with the blacklist default.
		Output: "Error: status-codes (\"200,301,302\") and status-codes-blacklist (\"404\") are both set " +
			"- please set only one.\n",
		Cmd:     "gobuster dir -u https://example.com -w words.txt -s 200,301,302",
		WantSig: ConflictingFlags,
		WantLine: "Error: status-codes (\"200,301,302\") and status-codes-blacklist (\"404\") are both set " +
			"- please set only one.",
		WantOK: true,
	}, { // Test 11: gemini-cli's flags that do not apply to a local source are not a conflict.
		Output: "--ref and --auto-update are not applicable for local extensions.\n",
		Cmd:    "gemini extensions install ./ext --ref main",
	}, { // Test 12: tach's install wants its target as a positional.
		Output: "usage: tach install [-h] {pre-commit}\n" +
			"tach install: error: the following arguments are required: target\n",
		Cmd:      "tach install --pre-commit",
		WantSig:  UsageRejected,
		WantLine: "tach install: error: the following arguments are required: target",
		WantOK:   true,
	}, { // Test 13: miller's setup doubles the cd.
		Output:  "bash: cd: too many arguments\n",
		Cmd:     "cd cd use-mlr",
		WantSig: UsageRejected, WantLine: "bash: cd: too many arguments", WantOK: true,
	}, { // Test 14: terminalizer's pointer to its help is not a refusal of the arguments.
		Output: "Use the --help option to get help about the usage\n",
		Cmd:    "terminalizer record demo",
	}, { // Test 15: shell_gpt's install leaves out click, and the traceback reads as the module.
		Output: "Traceback (most recent call last):\n  File \"/usr/local/bin/sgpt\", line 5, in <module>\n" +
			"ModuleNotFoundError: No module named 'click'\n",
		Cmd:      "sgpt --help",
		WantSig:  MissingModule,
		WantLine: "ModuleNotFoundError: No module named 'click'",
		WantOK:   true,
	}, { // Test 16: nve's documented Node version predates node: imports.
		Output:   "Error: Cannot find module 'node:path'\nRequire stack:\n- /usr/local/lib/node_modules/nve/x.js\n}\n",
		Cmd:      "nve 8 node --version",
		WantSig:  MissingModule,
		WantLine: "Error: Cannot find module 'node:path'",
		WantOK:   true,
	}, { // Test 17: textual's app attribute lookup is not a missing module.
		Output: "Unable to import 'app' from module 'music.play'\n",
		Cmd:    "textual run music.play:app",
	}, { // Test 18: jq's documented make install leaves the loader cache stale.
		Output: "jq: error while loading shared libraries: libjq.so.1: cannot open shared object file: " +
			"No such file or directory\n",
		Cmd:     "jq --version",
		WantSig: Loader,
		WantLine: "jq: error while loading shared libraries: libjq.so.1: cannot open shared object file: " +
			"No such file or directory",
		WantOK: true,
	}, { // Test 19: libtool's install notice names libraries without the loader refusing any.
		Output: "Libraries have been installed in:\n   /usr/local/lib\n",
		Cmd:    "make install",
	}, { // Test 20: vercel's build needs cargo, which its README never installs.
		Output:   "  x failed to run `cargo metadata`: No such file or directory (os error 2)\n ELIFECYCLE  Command failed with exit code 1.\n",
		Cmd:      "pnpm build",
		Doc:      Context{Tools: []string{"pnpm"}},
		WantSig:  MissingTool,
		WantLine: "x failed to run `cargo metadata`: No such file or directory (os error 2)",
		WantOK:   true,
	}, { // Test 21: with cargo present, vercel's build stops on uv.
		Output:   "  x The `uv` binary is not available for native task resolution\n",
		Cmd:      "pnpm build",
		Doc:      Context{Tools: []string{"pnpm"}},
		WantSig:  MissingTool,
		WantLine: "x The `uv` binary is not available for native task resolution",
		WantOK:   true,
	}, { // Test 22: hurl's libxml build script failing is a missing system library, not a missing program.
		Output: "error: failed to run custom build command for `libxml v0.3.22`\n",
		Cmd:    "cargo build --release",
		Doc:    Context{Tools: []string{"cargo"}},
	}, { // Test 23: the documented tool itself missing is the container, not the document.
		Output: "bash: line 1: posting: command not found\n",
		Cmd:    "posting --env staging",
		Doc:    Context{Tools: []string{"posting"}},
	}, { // Test 24: d2's prefix assignment leaves the release URL empty, which 404s.
		Output:   "curl: (22) The requested URL returned error: 404\n",
		Cmd:      "VERSION=v0.0.13 curl -fsSLO \"https://github.com/terrastruct/d2/releases/download/$VERSION/d2.tar.gz\"",
		Doc:      Context{URLs: []string{"https://github.com/terrastruct/d2/releases/download/$VERSION/d2.tar.gz"}},
		WantSig:  NotFoundURL,
		WantLine: "curl: (22) The requested URL returned error: 404",
		WantOK:   true,
	}, { // Test 25: a 404 from a URL the line never wrote is not the document's.
		Output: "curl: (22) The requested URL returned error: 404\n",
		Cmd:    "./install.sh",
	}, { // Test 26: a 403 may be a missing account, so it convicts nothing.
		Output: "curl: (22) The requested URL returned error: 403\n",
		Cmd:    "curl -fsSL https://example.com/private.tar.gz",
		Doc:    Context{URLs: []string{"https://example.com/private.tar.gz"}},
	}, { // Test 27: xh's example misspells httpbin.org.
		Output:   "xh: error: error sending request for url (http://Ihttpbin.org/json)\n\n3: failed to lookup address information: Name or service not known\n",
		Cmd:      "xh get Ihttpbin.org/json x-api-key:12345",
		Doc:      Context{Hosts: []string{"Ihttpbin.org"}},
		WantSig:  DNSTypo,
		WantLine: "3: failed to lookup address information: Name or service not known",
		WantOK:   true,
	}, { // Test 28: skaffold's EXTERNAL_IP is a placeholder with no dot.
		Output: "curl: (6) Could not resolve host: EXTERNAL_IP\n",
		Cmd:    "curl http://EXTERNAL_IP:8080",
		Doc:    Context{Hosts: []string{"EXTERNAL_IP"}},
	}, { // Test 29: a resolver that cannot be reached says nothing about the name.
		Output: "curl: (6) Could not resolve host: github.com\ncurl: Temporary failure in name resolution\n",
		Cmd:    "curl -fsSL https://github.com/x/y",
		Doc:    Context{Hosts: []string{"github.com"}},
	}, { // Test 30: a host the line never wrote failing to resolve is not the document's typo.
		Output: "curl: (6) Could not resolve host: mirror.internal.example\n",
		Cmd:    "curl -fsSL https://github.com/x/y/install.sh | sh",
		Doc:    Context{Hosts: []string{"github.com"}},
	}, { // Test 31: lighthouse pipes a zip into tar -xz.
		Output: "gzip: stdin has more than one entry--rest ignored\ntar: Child died with signal 13\n" +
			"tar: Error is not recoverable: exiting now\ncurl: (23) Failure writing output to destination\n",
		Cmd:      "curl -L https://github.com/GoogleChrome/lighthouse/archive/main.zip | tar -xzv",
		WantSig:  WrongArchiveFormat,
		WantLine: "gzip: stdin has more than one entry--rest ignored",
		WantOK:   true,
	}, { // Test 32: a cut-off download is not the wrong format.
		Output: "gzip: stdin: unexpected end of file\ntar: Error is not recoverable: exiting now\n",
		Cmd:    "curl -L https://example.com/x.tar.gz | tar -xz",
	}, { // Test 33: go-zero's goctl rejects the greet.api the docs had the reader make.
		Output:   "Error: greet.api 5:6 syntax error: expected ')' | 'IDENT', got ':'\n",
		Cmd:      "goctl api go -api greet.api -dir greet",
		WantSig:  DocumentedInputRejected,
		WantLine: "Error: greet.api 5:6 syntax error: expected ')' | 'IDENT', got ':'",
		WantOK:   true,
	}, { // Test 34: the shell's own parse error names no file the line passed.
		Output: "bash: -c: line 2: unexpected EOF while looking for matching ``'\n" +
			"bash: -c: line 3: syntax error: unexpected end of file\n",
		Cmd: "echo `date",
	}, { // Test 35: a parse error in the checkout's own config is not a file the line passed.
		Output: "Error: mkdocs.yml:3: parse error\n",
		Cmd:    "mkdocs build",
	}, { // Test 36: pipx's pinned black needs typed-ast, which does not compile on Python 3.15.
		Output: "ast27/Custom/../Include/compile.h:12:12: error: unknown type name 'PyFutureFeatures'\n" +
			"error: command '/usr/bin/gcc' failed with exit code 1\n",
		Cmd:      "pipx install https://github.com/ambv/black/archive/18.9b0.zip",
		WantSig:  BuildError,
		WantLine: "ast27/Custom/../Include/compile.h:12:12: error: unknown type name 'PyFutureFeatures'",
		WantOK:   true,
	}, { // Test 37: gdu's dev dependencies pin a gotraceui that no longer compiles.
		Output: "# gioui.org/cpu\n" +
			"/root/go/pkg/mod/gioui.org/cpu@v0.0.0/cpu.go:9:6: cannot define new methods on non-local type DispatchContext\n",
		Cmd:      "go install honnef.co/go/gotraceui/cmd/gotraceui@latest",
		WantSig:  BuildError,
		WantLine: "/root/go/pkg/mod/gioui.org/cpu@v0.0.0/cpu.go:9:6: cannot define new methods on non-local type DispatchContext",
		WantOK:   true,
	}, { // Test 38: a header the container lacks is a missing system package.
		Output: "src/xml.c:1:10: fatal error: libxml/parser.h: No such file or directory\n" +
			"src/other.c:4:2: error: unknown type name 'xmlDocPtr'\n",
		Cmd: "cargo build --release",
	}, { // Test 39: a linter's finding carries a position but no compiler package line.
		Output: "main.go:12:2: Error return value of `f.Close` is not checked (errcheck)\n",
		Cmd:    "golangci-lint run",
	}, { // Test 40: gita's context command crashes on a directory it never made.
		Output:   gitaTrace,
		Cmd:      "gita context auto",
		WantSig:  Crash,
		WantLine: "FileNotFoundError: [Errno 2] No such file or directory: '/root/.config/gita/auto.context'",
		WantOK:   true,
	}, { // Test 41: genact piped into head dies on the closed pipe, which is not the document.
		Output: "thread 'main' panicked at library/std/src/io/stdio.rs:1165:9:\n" +
			"failed printing to stdout: Broken pipe (os error 32)\n",
		Cmd: "genact | head",
	}, { // Test 42: a crash kibble's own timeout caused is not the document's.
		Output: gitaTrace,
		Cmd:    "gita context auto",
		Doc:    Context{TimedOut: true},
	}, { // Test 43: dufs serving a path the reader brings carries no signature.
		Output: "Error: Path `Downloads` doesn't exist\n",
		Cmd:    "dufs Downloads",
	}, { // Test 44: no output convicts nothing.
		Cmd: "true",
	}, { // Test 45: a lookup failure that names no host convicts only beside a dotted host.
		Output: "3: failed to lookup address information: Name or service not known\n",
		Cmd:    "xh get EXTERNAL_IP:8080/health",
		Doc:    Context{Hosts: []string{"EXTERNAL_IP"}},
	}, { // Test 46: an archive the checkout holds was not downloaded by the line.
		Output: "gzip: stdin: not in gzip format\ntar: Error is not recoverable: exiting now\n",
		Cmd:    "tar -xzf testdata/fixture.tgz",
	}, { // Test 47: redocly's yargs rejects an argument it does not define.
		Output:   "Unknown argument: --config\n",
		Cmd:      "redocly lint --config redocly.yaml",
		WantSig:  UnknownFlag,
		WantLine: "Unknown argument: --config", WantOK: true,
	}, { // Test 48: a tool that only mentions unknown arguments rejected none.
		Output: "  --strict  Fail on Unknown argument: entries      [boolean]\n",
		Cmd:    "redocly lint --help",
	}, { // Test 49: yargs names the value it was given beside the choices it accepts.
		Output:   "Invalid values:\n  Argument: format, Given: \"xml\", Choices: \"json\", \"yaml\"\n",
		Cmd:      "redocly bundle --format xml",
		WantSig:  InvalidValue,
		WantLine: "Argument: format, Given: \"xml\", Choices: \"json\", \"yaml\"", WantOK: true,
	}, { // Test 50: the choices in yargs help text reject nothing.
		Output: "  --format  Output format  [choices: \"json\", \"yaml\"] [default: \"json\"]\n",
		Cmd:    "redocly bundle --format xml",
	}, { // Test 51: trivy rejects a subcommand the docs run.
		Output:   "Error: subcommand \"k9s\" does not exist\n",
		Cmd:      "trivy k9s --report summary cluster",
		WantSig:  UnknownCommand,
		WantLine: "Error: subcommand \"k9s\" does not exist", WantOK: true,
	}, { // Test 52: a subcommand that exists but is deprecated is not unknown.
		Output: "WARN subcommand \"k8s\" is deprecated\n",
		Cmd:    "trivy k8s cluster",
	}, { // Test 53: Node's ESM loader names a package the tool's own code imports.
		Output: "Error [ERR_MODULE_NOT_FOUND]: Cannot find package 'chalk' imported from " +
			"/usr/lib/node_modules/tool/cli.mjs\n",
		Cmd:     "tool build",
		WantSig: MissingModule,
		WantLine: "Error [ERR_MODULE_NOT_FOUND]: Cannot find package 'chalk' imported from " +
			"/usr/lib/node_modules/tool/cli.mjs",
		WantOK: true,
	}, { // Test 54: npm not finding a package.json names no module.
		Output: "npm ERR! Cannot find package.json in /work/repo\n",
		Cmd:    "npm run build",
	}, { // Test 55: a current Node reports an uncaught error above its version line.
		Output: "file:///work/repo/opt.mjs:3\n  cfg.port\n      ^\n\n" +
			"TypeError: Cannot read properties of undefined (reading 'port')\n" +
			"    at file:///work/repo/opt.mjs:3:7\n\nNode.js v26.13.0\n",
		Cmd:      "node opt.mjs",
		WantSig:  Crash,
		WantLine: "TypeError: Cannot read properties of undefined (reading 'port')", WantOK: true,
	}, { // Test 56: an error a tool prints and handles is not a crash without Node's version line.
		Output: "TypeError: config must be an object\n",
		Cmd:    "tool check",
	}, { // Test 57: Node dying on a closed pipe is not the document.
		Output: "Error: write EPIPE\n    at afterWriteDispatched (node:internal/stream_base_commons:161:15)\n" +
			"\nNode.js v26.13.0\n",
		Cmd: "tool list | head",
	}, { // Test 58: a segfault with no output is a crash.
		Cmd: "tool check", Doc: Context{Code: 139},
		WantSig: Crash, WantLine: "killed by SIGSEGV", WantOK: true,
	}, { // Test 59: an abort with no output is a crash.
		Cmd: "tool check", Doc: Context{Code: 134},
		WantSig: Crash, WantLine: "killed by SIGABRT", WantOK: true,
	}, { // Test 60: a kill from outside, such as SIGKILL, is not a crash.
		Cmd: "tool check", Doc: Context{Code: 137},
	}, { // Test 61: a segfault kibble's own timeout caused is not the document's.
		Cmd: "tool check", Doc: Context{Code: 139, TimedOut: true},
	}, { // Test 62: repren's uv.toml pins a uv range the current uv is outside.
		Output: "error: Required uv version `>=0.12.0, <0.13` does not match the running version " +
			"`0.13.15`\nmake: *** [Makefile:12: install] Error 2\n",
		Cmd:     "make install",
		WantSig: UnsatisfiablePin,
		WantLine: "error: Required uv version `>=0.12.0, <0.13` does not match the running version " +
			"`0.13.15`",
		WantOK: true,
	}, { // Test 63: a version notice that is only a warning refuses nothing.
		Output: "warning: Required uv version `>=0.12.0` does not match the running version `0.13.15`\n",
		Cmd:    "make install",
	}, { // Test 64: gdu's Makefile sets GOBIN to a relative directory and Go rejects it.
		Output:   "go: cannot install, GOBIN must be an absolute path\nmake: *** Error 1\n",
		Cmd:      "make install-dev-dependencies",
		WantSig:  RejectedSetting,
		WantLine: "go: cannot install, GOBIN must be an absolute path", WantOK: true,
	}, { // Test 65: a tool's own lowercase argument check names no setting.
		Output: "error: path must be an absolute path\n",
		Cmd:    "tool scan ./src",
	}, { // Test 66: the ripgrep mutation installs a crate crates.io does not have.
		Output: "    Updating crates.io index\n" +
			"error: could not find `ripgreppp` in registry `crates-io` with version `*`\n",
		Cmd:      "cargo install ripgreppp",
		WantSig:  UnknownPackage,
		WantLine: "error: could not find `ripgreppp` in registry `crates-io` with version `*`",
		WantOK:   true,
	}, { // Test 67: a crate the line never names is the project's, not the document's.
		Output: "error: could not find `ripgreppp` in registry `crates-io` with version `*`\n",
		Cmd:    "cargo install --path .",
	}, { // Test 68: a crate name only inside a word the line writes is not that word.
		Output: "error: could not find `rip` in registry `crates-io` with version `*`\n",
		Cmd:    "cargo install ripgrep",
	}, { // Test 69: Click 8.5 quotes the option it does not have.
		Output:   "Usage: tool [OPTIONS]\n\nError: No such option '--nope'. Did you mean '--name'?\n",
		Cmd:      "tool --nope",
		WantSig:  UnknownFlag,
		WantLine: "Error: No such option '--nope'. Did you mean '--name'?", WantOK: true,
	}, { // Test 70: Click 8.1 writes it after a colon.
		Output:   "Error: No such option: --nope Did you mean --name?\n",
		Cmd:      "tool --nope",
		WantSig:  UnknownFlag,
		WantLine: "Error: No such option: --nope Did you mean --name?", WantOK: true,
	}, { // Test 71: a rich front end draws the message in a box without the word Error.
		Output:   "╭─ Error ─────────────────╮\n│ No such option: --nope  │\n╰─────────────────────────╯\n",
		Cmd:      "tool --nope",
		WantSig:  UnknownFlag,
		WantLine: "│ No such option: --nope  │", WantOK: true,
	}, { // Test 72: a capital sentence that names no option rejects none.
		Output: "No such option exists for this account\n",
		Cmd:    "tool plan",
	}, { // Test 73: a menu choice that starts with no dash is not a flag.
		Output: "No such option: 7\n",
		Cmd:    "tool menu 7",
	}, { // Test 74: git log names the flag it does not have.
		Output: "fatal: unrecognized argument: --bogus\n", Cmd: "git log --bogus", Doc: Context{Code: 128},
		WantSig: UnknownFlag, WantLine: "fatal: unrecognized argument: --bogus", WantOK: true,
	}, { // Test 75: git status writes the name between a backtick and a quote.
		Output: "error: unknown option `bogus'\nusage: git status [<options>]\n", Cmd: "git status --bogus",
		WantSig: UnknownFlag, WantLine: "error: unknown option `bogus'", WantOK: true,
	}, { // Test 76: a one-letter flag is a switch to git.
		Output: "error: unknown switch `Z'\n", Cmd: "git status -Z",
		WantSig: UnknownFlag, WantLine: "error: unknown switch `Z'", WantOK: true,
	}, { // Test 77: a sentence about options names none.
		Output: "error: unknown option in the settings page\n", Cmd: "tool sync",
	}, { // Test 78: an argument that starts with no dash is not a flag.
		Output: "unrecognized argument: seven\n", Cmd: "tool seven",
	}, { // Test 79: a clone of a branch the line writes and the host lacks.
		Output: "fatal: Remote branch v9 not found in upstream origin\n", Cmd: "tool clone -b v9 https://example.com/x",
		WantSig: MissingRef, WantLine: "fatal: Remote branch v9 not found in upstream origin", WantOK: true,
	}, { // Test 80: the same in the warning's words, with the branch attached.
		Output: "warning: Could not find remote branch v9 to clone.\n", Cmd: "tool clone --branch=v9 https://example.com/x",
		WantSig: MissingRef, WantLine: "warning: Could not find remote branch v9 to clone.", WantOK: true,
	}, { // Test 81: a branch out of a variable is not one the line writes.
		Output: "fatal: Remote branch v9 not found in upstream origin\n", Cmd: "tool clone -b $TAG https://example.com/x",
	}, { // Test 82: a stand-in branch is the reader's to replace.
		Output: "fatal: Remote branch my-branch not found in upstream origin\n",
		Cmd:    "tool clone -b my-branch https://example.com/x",
	}, { // Test 83: a branch at the end of a pip URL keeps its own rule.
		Output: "warning: Could not find remote branch v9 to clone.\n", Cmd: "pipx install git+https://example.com/x@v9",
	}, { // Test 84: a host without the repository the line clones, with git's slash.
		Output:  "remote: Not found.\nfatal: repository 'https://example.com/a/x.git/' not found\n",
		Cmd:     "tool clone https://example.com/a/x.git",
		Doc:     Context{URLs: []string{"https://example.com/a/x.git"}},
		WantSig: MissingRepository, WantLine: "fatal: repository 'https://example.com/a/x.git/' not found", WantOK: true,
	}, { // Test 85: a repository the line never names is out of the document's sight.
		Output: "fatal: repository 'https://example.com/a/part/' not found\n",
		Cmd:    "tool clone https://example.com/a/x",
		Doc:    Context{URLs: []string{"https://example.com/a/x"}},
	}, { // Test 86: a ref missing from a clone with its whole history.
		Output: "fatal: invalid upstream 'v9'\n", Cmd: "tool git rebase v9", Doc: Context{FullHistory: true},
		WantSig: MissingRef, WantLine: "fatal: invalid upstream 'v9'", WantOK: true,
	}, { // Test 87: the same words anywhere else prove nothing.
		Output: "fatal: invalid upstream 'v9'\n", Cmd: "tool git rebase v9",
	}, { // Test 88: a tag git could not tell from a path.
		Output: "fatal: ambiguous argument 'v1.2.0': unknown revision or path not in the working tree.\n",
		Cmd:    "tool git diff v1.2.0", Doc: Context{FullHistory: true}, WantSig: MissingRef,
		WantLine: "fatal: ambiguous argument 'v1.2.0': unknown revision or path not in the working tree.", WantOK: true,
	}, { // Test 89: a name that may be a path is not read as a ref.
		Output: "fatal: ambiguous argument 'notes': unknown revision or path not in the working tree.\n",
		Cmd:    "tool git diff notes", Doc: Context{FullHistory: true},
	}, { // Test 90: a short hash cannot be told from a made-up one.
		Output: "fatal: bad revision 'abc123'\n", Cmd: "tool git cherry-pick abc123", Doc: Context{FullHistory: true},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			sig, line, ok := Find(test.Output, test.Cmd, test.Doc)
			got := []any{sig, line, ok}
			want := []any{test.WantSig, test.WantLine, test.WantOK}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("Find mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestMeaning(t *testing.T) {
	t.Parallel()
	for _, c := range catalog {
		if c.Sig.Meaning() == "" {
			t.Errorf("signature %s has no meaning", c.Sig)
		}
	}
	if got := Signature("documented-target-missing").Meaning(); got != "" {
		t.Errorf("Meaning outside the catalog = %q, want empty", got)
	}
}

func TestLiterals(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Cmd       string
		WantURLs  []string
		WantHosts []string
	}{{ // Test 0: A URL gives its host.
		Cmd:       "curl -fsSL https://github.com/x/y/install.sh | sh",
		WantURLs:  []string{"https://github.com/x/y/install.sh"},
		WantHosts: []string{"github.com"},
	}, { // Test 1: A bare host with a path, as an HTTP client takes it.
		Cmd:       "xh get Ihttpbin.org/json x-api-key:12345",
		WantHosts: []string{"Ihttpbin.org"},
	}, { // Test 2: A quoted URL with a port and a user.
		Cmd:       `git clone "ssh://git@git.example.com:2222/repo.git"`,
		WantHosts: []string{"git.example.com"},
	}, { // Test 3: A placeholder with no dot and a flag are not hosts.
		Cmd:      "curl http://EXTERNAL_IP:8080 -v",
		WantURLs: []string{"http://EXTERNAL_IP:8080"},
	}, { // Test 4: Each host appears once.
		Cmd:       "curl https://a.example.org/x https://a.example.org/y",
		WantURLs:  []string{"https://a.example.org/x", "https://a.example.org/y"},
		WantHosts: []string{"a.example.org"},
	}, { // Test 5: A line with no URL or host.
		Cmd: "make test",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			urls, hosts := Literals(test.Cmd)
			if diff := cmp.Diff(test.WantURLs, urls, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("urls mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantHosts, hosts, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("hosts mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestSubject checks the name each signature's matched line says is missing.
func TestSubject(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Sig         Signature
		Line        string
		WantSubject string
	}{{ // Test 0: a Python module, named by its top-level package.
		Sig: MissingModule, Line: "ModuleNotFoundError: No module named 'rick_portal_gun.main'",
		WantSubject: "rick_portal_gun",
	}, { // Test 1: a Node package.
		Sig: MissingModule, Line: "Error: Cannot find module 'express/lib/router'", WantSubject: "express",
	}, { // Test 2: a scoped Node package.
		Sig: MissingModule, Line: "Error: Cannot find package '@scope/pkg/x'", WantSubject: "@scope/pkg",
	}, { // Test 3: a Node path names a file, not a package.
		Sig: MissingModule, Line: "Error: Cannot find module './build/index.js'", WantSubject: "",
	}, { // Test 4: a program a step could not run.
		Sig: MissingTool, Line: "bash: protoc: command not found", WantSubject: "protoc",
	}, { // Test 5: a crate the registry does not have.
		Sig: UnknownPackage, Line: "error: could not find `ripgrepp` in registry `crates-io`",
		WantSubject: "ripgrepp",
	}, { // Test 6: a signature that names nothing.
		Sig: Crash, Line: "panic: runtime error", WantSubject: "",
	}, { // Test 7: a line the signature's wording does not carry.
		Sig: MissingModule, Line: "ImportError: cannot import name 'x'", WantSubject: "",
	}, { // Test 8: a Go package the module version Go resolves does not contain.
		Sig: UnknownPackage, Line: "module github.com/acme/tool@latest found (v1.2.0), " +
			"but does not contain package github.com/acme/tool/cmd/tooll",
		WantSubject: "github.com/acme/tool/cmd/tooll",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantSubject, Subject(test.Sig, test.Line)); diff != "" {
				t.Errorf("subject mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestFindExpressionAndModule checks the expression-syntax and
// uninstallable-module signatures against their stored cases and near misses.
func TestFindExpressionAndModule(t *testing.T) {
	t.Parallel()
	sed := "sed: -e expression #1, char 7: unterminated `s' command\n"
	zip := "go: downloading github.com/johnkerl/miller/v6 v6.24.0\n" +
		"go: github.com/johnkerl/miller/v6/cmd/mlr@latest: create zip: test/input/prepipe-quoting/a'b.dkvp: " +
		"malformed file path \"test/input/prepipe-quoting/a'b.dkvp\": invalid char '\\''\n"
	proxy := "go: github.com/johnkerl/miller/v6/cmd/mlr@latest: module github.com/johnkerl/miller@latest " +
		"found (v5.10.4+incompatible), but does not contain package github.com/johnkerl/miller/v6/cmd/mlr\n"
	tests := []struct {
		Output  string
		Cmd     string
		WantSig Signature
		WantOK  bool
	}{{ // Test 0: sed rejects the expression the line writes.
		Output: sed, Cmd: "rg foo | xargs sed -i 's/foo/'", WantSig: ExpressionSyntax, WantOK: true,
	}, { // Test 1: the same through -e.
		Output: sed, Cmd: "sed -n -e 's/foo/' file.txt", WantSig: ExpressionSyntax, WantOK: true,
	}, { // Test 2: an expression assembled from a variable is not one the line writes.
		Output: sed, Cmd: "sed -i \"s/$FROM/\" file.txt",
	}, { // Test 3: a script read from a file is not on the line.
		Output: sed, Cmd: "sed -f fix.sed file.txt",
	}, { // Test 4: no sed on the line, so a script the line runs called it.
		Output: sed, Cmd: "./scripts/rename.sh",
	}, { // Test 5: miller's documented go install, the module the line names.
		Output: zip, Cmd: "go install github.com/johnkerl/miller/v6/cmd/mlr@latest",
		WantSig: UninstallableModule, WantOK: true,
	}, { // Test 6: a dependency's bad file names are out of the document's sight.
		Output: zip, Cmd: "go install github.com/acme/tool@latest",
	}, { // Test 7: through the proxy, miller's v6 install resolves to v5, which lacks the package.
		Output: proxy, Cmd: "go install github.com/johnkerl/miller/v6/cmd/mlr@latest",
		WantSig: UnknownPackage, WantOK: true,
	}, { // Test 8: a typo in the package path reads the same and is the document's too.
		Output: "go: github.com/acme/tool/cmd/tooll@latest: module github.com/acme/tool@latest found " +
			"(v1.2.0), but does not contain package github.com/acme/tool/cmd/tooll\n",
		Cmd: "go install github.com/acme/tool/cmd/tooll@latest", WantSig: UnknownPackage, WantOK: true,
	}, { // Test 9: a package the line does not install is a dependency's, out of sight.
		Output: proxy, Cmd: "go install github.com/acme/tool@latest",
	}, { // Test 10: a package that only starts with the line's path is not that path.
		Output: proxy, Cmd: "go install github.com/johnkerl/miller/v6/cmd@latest",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			sig, _, ok := Find(test.Output, test.Cmd, Context{})
			if ok != test.WantOK || sig != test.WantSig {
				t.Errorf("Find = %q %v, want %q %v", sig, ok, test.WantSig, test.WantOK)
			}
		})
	}
}

// TestReading checks the plain words a matched line gives its verdict detail.
func TestReading(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Sig         Signature
		Line        string
		WantReading string
	}{{ // Test 0: a signature reads as its meaning.
		Sig: UnknownPackage, Line: "error: could not find `ripgrepp` in registry `crates-io`",
		WantReading: "the docs install a package the registry does not have",
	}, { // Test 1: a Go module version without the package names both, and no cause.
		Sig: UnknownPackage,
		Line: "go: github.com/johnkerl/miller/v6/cmd/mlr@latest: module github.com/johnkerl/miller@latest " +
			"found (v5.10.4+incompatible), but does not contain package github.com/johnkerl/miller/v6/cmd/mlr",
		WantReading: "the docs install github.com/johnkerl/miller/v6/cmd/mlr, but the module version " +
			"Go resolves (v5.10.4+incompatible) does not contain it",
	}, { // Test 2: another signature's line with that wording still reads as its own meaning.
		Sig: Crash, Line: "module m found (v1), but does not contain package p",
		WantReading: "the program crashed",
	}, { // Test 3: a name outside the catalog reads as nothing.
		Sig: Signature("documented-target-missing"), Line: "x", WantReading: "",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantReading, test.Sig.Reading(test.Line)); diff != "" {
				t.Errorf("reading mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
