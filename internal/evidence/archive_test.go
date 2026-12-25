package evidence

import (
	"fmt"
	"testing"
)

// TestMissingFromArchive checks that a release recipe convicts on a path its archive does not
// hold, and only where the archive is what should have held it.
func TestMissingFromArchive(t *testing.T) {
	t.Parallel()
	const (
		fetch = "curl -LO https://example.com/tool.tar.gz"
		gone  = "mv: cannot stat '/tmp/tool-linux/tool': No such file or directory"
	)
	tests := []struct {
		Recipe []string
		Output []string
		WantOK bool
	}{{ // Test 0: wait4x's recipe, which names a directory the archive does not have.
		Recipe: []string{fetch, "tar -xf tool.tar.gz -C /tmp", "sudo mv /tmp/tool-linux/tool /usr/local/bin/"},
		Output: []string{gone}, WantOK: true,
	}, { // Test 1: A relative path under the directory the recipe stands in.
		Recipe: []string{fetch, "tar xzf tool.tar.gz", "chmod +x tool-linux/tool"},
		Output: []string{"chmod: cannot access 'tool-linux/tool': No such file or directory"}, WantOK: true,
	}, { // Test 2: The shell's own cd says it another way.
		Recipe: []string{fetch, "unzip tool.zip -d out", "cd out/tool"},
		Output: []string{"bash: line 3: cd: out/tool: No such file or directory"}, WantOK: true,
	}, { // Test 3: A path holding a variable is not one the document wrote.
		Recipe: []string{fetch, "tar -xf tool.tar.gz -C /tmp", "mv /tmp/tool-$OS/tool /usr/local/bin/"},
		Output: []string{gone},
	}, { // Test 4: An unpack that complained may have left the path out.
		Recipe: []string{fetch, "tar -xf tool.tar.gz -C /tmp || true", "mv /tmp/tool-linux/tool /usr/local/bin/"},
		Output: []string{"tar: Unexpected EOF in archive", gone},
	}, { // Test 5: A path outside the directory it unpacked into.
		Recipe: []string{fetch, "tar -xf tool.tar.gz -C /opt", "mv /tmp/tool-linux/tool /usr/local/bin/"},
		Output: []string{gone},
	}, { // Test 6: Nothing was unpacked.
		Recipe: []string{fetch, "tar -tf tool.tar.gz", "mv /tmp/tool-linux/tool /usr/local/bin/"},
		Output: []string{gone},
	}, { // Test 7: An earlier command took the path away.
		Recipe: []string{fetch, "tar -xf tool.tar.gz -C /tmp", "mv /tmp/tool-linux/tool /opt",
			"cp /tmp/tool-linux/tool /usr/local/bin/"},
		Output: []string{"cp: cannot stat '/tmp/tool-linux/tool': No such file or directory"},
	}, { // Test 8: Outside a release recipe the words prove nothing.
		Output: []string{gone},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if line, ok := missingFromArchive(test.Output, "", Context{Recipe: test.Recipe}); ok != test.WantOK {
				t.Errorf("got %v (%q), want %v", ok, line, test.WantOK)
			}
		})
	}
}
