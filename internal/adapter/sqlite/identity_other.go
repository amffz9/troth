//go:build !windows && !unix

package sqlite

// On a system that is neither, no file identity is read; the time the
// connection first saw the file stands in for it (identity.go).
func systemIdentity(path string) (string, error) { return "", errNoIdentity }

// canWrite cannot tell without writing, so it says no.
func canWrite(path string, folder bool) bool { return false }
