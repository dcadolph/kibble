package plan

import (
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// TestShellRCLines checks which startup-file lines a document sets the
// environment with.
func TestShellRCLines(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In   string
		Want []string
	}{{ // Test 0: pyenv's three lines, each once, and not its unset line.
		In: "```bash\necho 'export PYENV_ROOT=\"$HOME/.pyenv\"' >> ~/.bashrc\n" +
			"echo '[[ -d $PYENV_ROOT/bin ]] && export PATH=\"$PYENV_ROOT/bin:$PATH\"' >> ~/.bashrc\n" +
			"echo 'eval \"$(pyenv init - bash)\"' >> ~/.bashrc\n" +
			"echo 'export PYENV_ROOT=\"$HOME/.pyenv\"' >> ~/.profile\n```\n\n" +
			"```bash\necho '[[ -n $JUPYTER_SERVER_ROOT ]] && unset PYENV_VERSION' >> ~/.bashrc\n```\n",
		Want: []string{
			`'export PYENV_ROOT="$HOME/.pyenv"'`,
			`'[[ -d $PYENV_ROOT/bin ]] && export PATH="$PYENV_ROOT/bin:$PATH"'`,
			`'eval "$(pyenv init - bash)"'`,
		},
	}, { // Test 1: a double-quoted line with escapes, to $HOME, with a prompt.
		In:   "```console\n$ echo \"export PATH=\\\"\\$HOME/.tool/bin:\\$PATH\\\"\" >> $HOME/.zshrc\n```\n",
		Want: []string{`"export PATH=\"\$HOME/.tool/bin:\$PATH\""`},
	}, { // Test 2: a file outside the home directory is not a startup file.
		In: "```sh\necho 'export PATH=\"/opt/x:$PATH\"' >> ./bashrc\n```\n",
	}, { // Test 3: a line that sets nothing in the environment is left out.
		In: "```sh\necho 'alias ll=\"ls -l\"' >> ~/.bashrc\n```\n",
	}, { // Test 4: a line overwriting the file is not an append.
		In: "```sh\necho 'export PATH=\"/opt/x:$PATH\"' > ~/.bashrc\n```\n",
	}, { // Test 5: a Python block is not a shell block.
		In: "```python\necho 'export PATH=\"/opt/x:$PATH\"' >> ~/.bashrc\n```\n",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.Want, shellRCLines(test.In), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("lines mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
