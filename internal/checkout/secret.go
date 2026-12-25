package checkout

import (
	"path"
	"regexp"
	"strings"
)

// rePrivateKeyName matches the names ssh-keygen gives a private key, with or
// without a suffix of the reader's own. An ordinary name that only starts with
// "id_", such as id_map.go, is not one.
var rePrivateKeyName = regexp.MustCompile(`^id_(rsa|dsa|ecdsa|ed25519)(_sk)?([._-].*)?$`)

// reCredentialsName matches a credentials file by its bare name or with the
// suffix of a data file. Source such as credentials.go is not one, and leaving
// it out would break a build.
var reCredentialsName = regexp.MustCompile(`^\.?credentials(\.(json|ya?ml|toml|ini|csv|txt|xml|cfg|conf|bak))?$`)

// exampleEnv holds the suffixes that mark an env file as one written to be
// shared.
var exampleEnv = map[string]bool{"example": true, "sample": true, "template": true}

// SecretName reports whether a file is named the way files that hold
// credentials are. Only the last part of the path is read, in any case.
func SecretName(name string) bool {
	base := strings.ToLower(path.Base(name))
	if suffix, ok := strings.CutPrefix(base, ".env."); ok {
		return !exampleEnv[suffix]
	}
	switch {
	case base == ".env", base == ".netrc", base == ".npmrc":
		return true
	case strings.HasSuffix(base, ".pem"), strings.HasSuffix(base, ".key"):
		return true
	case reCredentialsName.MatchString(base):
		return true
	}
	return rePrivateKeyName.MatchString(base) && !strings.HasSuffix(base, ".pub")
}
