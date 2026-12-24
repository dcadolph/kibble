package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// TestLibraryName checks that a library and the packages that hold it reduce
// to one name, and that different libraries do not.
func TestLibraryName(t *testing.T) {
	t.Parallel()
	tests := []struct{ In, WantName string }{
		{In: "libclang", WantName: "clang"},                     // Test 0: Bindgen's word.
		{In: "libclang-dev", WantName: "clang"},                 // Test 1: Debian.
		{In: "clang-devel", WantName: "clang"},                  // Test 2: Fedora.
		{In: "clang", WantName: "clang"},                        // Test 3: Arch.
		{In: "libclang-14-dev", WantName: "clang"},              // Test 4: A version before the suffix.
		{In: "libxml-2.0", WantName: "xml"},                     // Test 5: Pkg-config's version.
		{In: "libxml2-dev", WantName: "xml"},                    // Test 6: Its package.
		{In: "ssl", WantName: "openssl"},                        // Test 7: The linker's OpenSSL.
		{In: "libcrypto", WantName: "openssl"},                  // Test 8: Its other library.
		{In: "openssl@3", WantName: "openssl"},                  // Test 9: Homebrew.
		{In: "LibSSL-dev", WantName: "openssl"},                 // Test 10: Any case.
		{In: "libcurl4-openssl-dev", WantName: "curl4-openssl"}, // Test 11: No alias without a case.
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantName, libraryName(test.In)); diff != "" {
				t.Errorf("name mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestPackagesInstalled checks which packages a documented line installs.
func TestPackagesInstalled(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Line         string
		WantPackages []string
	}{{ // Test 0: hurl's Debian line.
		Line:         "$ apt install build-essential pkg-config libssl-dev libclang-dev",
		WantPackages: []string{"build-essential", "pkg-config", "libssl-dev", "libclang-dev"},
	}, { // Test 1: flags on both sides of the verb, a pin, and a second command.
		Line:         "sudo apt-get update && sudo apt-get -y install --no-install-recommends clang=1:14 && make",
		WantPackages: []string{"clang"},
	}, { // Test 2: pacman spells the verb as a flag.
		Line: "pacman -Syu --noconfirm clang", WantPackages: []string{"clang"},
	}, { // Test 3: apk adds.
		Line: "apk --no-cache add clang-dev # headers", WantPackages: []string{"clang-dev"},
	}, { // Test 4: a language package manager installs no system library.
		Line: "pip install libclang",
	}, { // Test 5: a removal installs nothing.
		Line: "apt remove libclang-dev",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantPackages, packagesInstalled(test.Line), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("packages mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestListedLibrary checks that a build stopped by a library its own page
// installs is blocked, saying where, and that each guard keeps the verdict.
func TestListedLibrary(t *testing.T) {
	t.Parallel()
	const (
		cargo   = "### Cargo\n\n```shell\n$ cargo install --locked hurl\n```\n\n"
		debian  = "#### Debian based distributions\n\n```shell\n$ apt install pkg-config libssl-dev libclang-dev\n```\n\n"
		clone   = "```shell\n$ git clone https://github.com/Orange-OpenSource/hurl\n$ cd hurl\n$ cargo build --release\n```\n"
		bindgen = "  thread 'main' (1743) panicked at /usr/local/cargo/registry/src/bindgen-0.73.2/lib.rs:618:27:\n" +
			"  Unable to find libclang: \"couldn't find any valid shared libraries matching: ['libclang.so']\"\n" +
			"error: failed to compile `hurl v8.1.0`\n"
		panicked = "the program crashed: thread 'main' (1743) panicked at " +
			"/usr/local/cargo/registry/src/bindgen-0.73.2/lib.rs:618:27:"
		linker = "/usr/bin/ld: cannot find -lssl: No such file or directory\n"
	)
	tests := []struct {
		Markdown   string
		Kind       string
		Output     string
		WantStatus Status
		WantReason Reason
		WantDetail string
	}{{ // Test 0: hurl's Cargo section never mentions the libclang its source section installs.
		Markdown: cargo + debian, Kind: "cargo-install", Output: bindgen,
		WantStatus: StatusBlocked, WantReason: ReasonMissingDependency,
		WantDetail: `needs libclang, which these docs install under "Debian based distributions" ` +
			"and not beside this command: " + panicked,
	}, { // Test 1: a clone build in the package command's own section.
		Markdown: debian + clone, Kind: "git-clone", Output: bindgen,
		WantStatus: StatusBlocked, WantReason: ReasonMissingDependency,
		WantDetail: `needs libclang, which these docs install under "Debian based distributions": ` + panicked,
	}, { // Test 2: a page that never installs the library has a hole.
		Markdown: cargo + "### Source\n\n```shell\n$ apt install libssl-dev\n```\n", Kind: "cargo-install",
		Output: bindgen, WantStatus: StatusFail, WantDetail: panicked,
	}, { // Test 3: prose alone does not count.
		Markdown: cargo + "### Source\n\nYou need libclang-dev, so apt install libclang-dev first.\n",
		Kind:     "cargo-install", Output: bindgen, WantStatus: StatusFail, WantDetail: panicked,
	}, { // Test 4: inline code does.
		Markdown: cargo + "### Source\n\nRun `sudo dnf install clang-devel` first.\n", Kind: "cargo-install",
		Output: bindgen, WantStatus: StatusBlocked, WantReason: ReasonMissingDependency,
		WantDetail: `needs libclang, which these docs install under "Source" and not beside this command: ` + panicked,
	}, { // Test 5: the recipe ran the package command itself, so the package did not cure it.
		Markdown: "### Source\n\n```shell\napt install -y libclang-dev\n" +
			"git clone https://github.com/Orange-OpenSource/hurl\ncd hurl\napt-get install -y libclang-dev\n" +
			"cargo build --release\n```\n",
		Kind: "git-clone", Output: bindgen, WantStatus: StatusFail, WantDetail: panicked,
	}, { // Test 6: the linker's OpenSSL is the package's.
		Markdown: cargo + debian, Kind: "cargo-install", Output: linker,
		WantStatus: StatusBlocked, WantReason: ReasonMissingDependency,
		WantDetail: `needs libssl, which these docs install under "Debian based distributions" ` +
			"and not beside this command: ",
	}, { // Test 7: one library of two the page never mentions is still a hole.
		Markdown: cargo + debian, Kind: "cargo-install", Output: bindgen + "ld: cannot find -lfoo\n",
		WantStatus: StatusFail, WantDetail: panicked,
	}, { // Test 8: a crash that names no library stands.
		Markdown: cargo + debian, Kind: "cargo-install",
		Output:     "thread 'main' (1) panicked at src/main.rs:1:1:\n",
		WantStatus: StatusFail, WantDetail: "the program crashed: thread 'main' (1) panicked at src/main.rs:1:1:",
	}, { // Test 9: two sections that share a heading's text are two sections.
		Markdown: "### Install\n\n```shell\n$ cargo install hurl\n```\n\n### Install\n\n" +
			"```shell\n$ brew install llvm clang@19\n```\n",
		Kind: "cargo-install", Output: bindgen, WantStatus: StatusBlocked, WantReason: ReasonMissingDependency,
		WantDetail: `needs libclang, which these docs install under "Install" and not beside this command: ` + panicked,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var step InstallStep
			for _, s := range ExtractorWith(repoNames{}).Extract("hurl", test.Markdown) {
				if s.Kind == test.Kind {
					step = s
				}
			}
			if step.Kind == "" {
				t.Fatalf("no %s step extracted", test.Kind)
			}
			got := classify(step, "BUILDCODE=101\n"+test.Output, time.Second)
			if diff := cmp.Diff([]string{string(test.WantStatus), string(test.WantReason)},
				[]string{string(got.Status), string(got.Reason)}); diff != "" {
				t.Errorf("verdict mismatch (-want +got):\n%s", diff)
			}
			if !strings.HasPrefix(got.Detail, test.WantDetail) {
				t.Errorf("detail = %q, want prefix %q", got.Detail, test.WantDetail)
			}
		})
	}
}

// TestMissingLibraries checks the wordings that name a library a build lacks.
func TestMissingLibraries(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Output        string
		WantLibraries []string
	}{{ // Test 0: GNU ld, once however often it says it.
		Output: "ld: cannot find -lssl\nld: cannot find -lssl\n", WantLibraries: []string{"libssl"},
	}, { // Test 1: lld.
		Output: "ld.lld: error: unable to find library -lxml2\n", WantLibraries: []string{"libxml2"},
	}, { // Test 2: pkg-config's two lines name one package.
		Output:        "Package openssl was not found in the pkg-config search path.\nNo package 'openssl' found\n",
		WantLibraries: []string{"openssl"},
	}, { // Test 3: a missing source file is no library.
		Output: "cannot find main.c\n",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantLibraries, missingLibraries(test.Output), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("libraries mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
