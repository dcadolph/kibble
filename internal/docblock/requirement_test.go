package docblock

import (
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// TestHasPlaceholderExtras checks that the square brackets of a Python package
// request read as written, and that every other bracket stays a slot.
func TestHasPlaceholderExtras(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Line       string
		WantResult bool
	}{ // Test 0: Extras on real packages are typed as written.
		{Line: `pipx install "pipx[uv]"`},
		{Line: `pipx install 'black[d]'`},
		{Line: `pipx install "nox[tox_to_nox]" --include-resources-from tox`},
		{Line: `pipx install "black[jupyter] @ git+https://github.com/psf/black.git"`},
		{Line: `$ pip install 'httpie[socks]'`},
		// Test 5: Several extras, versions, and unquoted or escaped brackets.
		{Line: `pip install 'pydantic[email,timezone]'`},
		{Line: `pip install "black[d, jupyter]>=24.1,<26"`},
		{Line: `pip3 install black[d]==24.1.0`},
		{Line: `pip install black\[d\]`},
		{Line: `python3.13 -m pip install --upgrade black[d]`},
		// Test 10: Every command that takes a package, and wrappers around it.
		{Line: `sudo pip install black[d]`},
		{Line: `uv add "fastapi[standard]" pydantic`},
		{Line: `uv pip install black[d]`},
		{Line: `uv tool install "black[d]"`},
		{Line: `uv tool run "black[d]" --check .`},
		// Test 15: Run commands and the flags that take a package.
		{Line: `uvx 'black[d]@latest' --version`},
		{Line: `uvx --python 3.13 --from 'black[d]' black --version`},
		{Line: `uv run --with 'black[d]' script.py`},
		{Line: `pipx run --spec='black[d]' black --version`},
		{Line: `pipx inject ipython 'black[d]'`},
		// Test 20: The current project's own extras.
		{Line: `pip install -e ".[dev]"`},
		{Line: `pip install .[dev]`},
		{Line: `mkdir x && pip install black[d] && black --version`},
		// Test 23: A stand-in name keeps the brackets a slot.
		{Line: `pipx inject mytool 'mytool[feature]'`, WantResult: true},
		{Line: `pipx inject mytool 'mytool[d]'`, WantResult: true},
		{Line: `pip install "MY_PACKAGE[d]"`, WantResult: true},
		{Line: `pip install "path[d]"`, WantResult: true},
		// Test 27: A stand-in extra does too, numbered or in any position.
		{Line: `pip install "name[extra]"`, WantResult: true},
		{Line: `pip install "black[EXTRA]"`, WantResult: true},
		{Line: `pip install "black[extra1,extra2]"`, WantResult: true},
		{Line: `pip install "black[d,options]"`, WantResult: true},
		{Line: `pip install "black[feature]"`, WantResult: true},
		// Test 32: A version or URL the reader fills in is not typed as written.
		{Line: `pip install "black[d]==VERSION"`, WantResult: true},
		{Line: `pip install "black[d]==X.Y.Z"`, WantResult: true},
		{Line: `pip install "black[d]==<version>"`, WantResult: true},
		{Line: `pip install "black[d] @ URL"`, WantResult: true},
		{Line: `pip install "black[d] @ git+https://github.com/example/black.git"`, WantResult: true},
		// Test 37: Brackets that are not extras stay slots.
		{Line: `pip install [options] black`, WantResult: true},
		{Line: `pip install black [options]`, WantResult: true},
		{Line: `pip install black[d] [options]`, WantResult: true},
		{Line: `pip install "black [d]"`, WantResult: true},
		// Test 41: The same word outside a package operand stays a slot.
		{Line: `tool build black[d]`, WantResult: true},
		{Line: `pipx run black black[d]`, WantResult: true},
		{Line: `pip install black[d] && tool build black[d]`, WantResult: true},
		{Line: `pip uninstall black[d]`, WantResult: true},
		{Line: `npm install -g black[d]`, WantResult: true},
		// Test 46: A local path needs the checkout to hold it.
		{Line: `pip install "./plugin[dev]"`, WantResult: true},
		{Line: `pipx install "tool-1.0-py3-none-any.whl[d]"`, WantResult: true},
		// Test 48: A line no parser accepts keeps the plain reading.
		{Line: `pip install "black[d]`, WantResult: true},
		{Line: `pip install`, WantResult: false},
		// Test 50: A real name that starts with my is not a stand-in.
		{Line: `pip install "mypy[dmypy]"`},
		{Line: `pip install "mytool[d]"`, WantResult: true},
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantResult, HasPlaceholder(test.Line)); diff != "" {
				t.Errorf("HasPlaceholder(%q) mismatch (-want +got):\n%s", test.Line, diff)
			}
		})
	}
}

// TestHasPlaceholderInCheckout checks that a local project's extras read as
// written only when the checkout holds the path.
func TestHasPlaceholderInCheckout(t *testing.T) {
	t.Parallel()
	exists := func(p string) bool { return p == "plugin" || p == "dist/tool.whl" }
	tests := []struct {
		Line       string
		WantResult bool
	}{{ // Test 0: A directory in the checkout.
		Line: `pip install -e "./plugin[dev]"`,
	}, { // Test 1: An archive in the checkout.
		Line: `pipx install "dist/tool.whl[d]"`,
	}, { // Test 2: A path the checkout lacks.
		Line: `pip install -e "./other[dev]"`, WantResult: true,
	}, { // Test 3: A stand-in extra on a real path.
		Line: `pip install -e "./plugin[extra]"`, WantResult: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantResult, HasPlaceholderIn(test.Line, exists)); diff != "" {
				t.Errorf("HasPlaceholderIn(%q) mismatch (-want +got):\n%s", test.Line, diff)
			}
		})
	}
}

// TestIsReaderNamed checks that published names starting with my read as real
// and that every other my name stays a stand-in.
func TestIsReaderNamed(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Names      []string
		WantResult bool
	}{{ // Test 0: Published names.
		Names: []string{
			"mypy", "mypyc", "mysql", "mysqld", "mysqldump", "mysqladmin", "mysqlimport",
			"mysqlcheck", "mysqlsh", "mysqlclient", "myst",
		},
	}, { // Test 1: Names in a published family.
		Names: []string{"mypy-extensions", "mypy_boto3_s3", "mysql-connector-python", "myst-parser"},
	}, { // Test 2: Stand-ins, with and without a separator.
		Names: []string{
			"my-project", "my_project", "myapp", "mytool", "mysite", "mypackage", "my-mypy",
			"mysqlthing", "mystyle", "mystery",
		},
		WantResult: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			for _, name := range test.Names {
				if diff := cmp.Diff(test.WantResult, IsReaderNamed(name)); diff != "" {
					t.Errorf("IsReaderNamed(%q) mismatch (-want +got):\n%s", name, diff)
				}
			}
		})
	}
}
