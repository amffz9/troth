//go:build !windows && !unix

package platform

// On a system that is neither, no file identity is read.
func FileIdentity(path string) (string, error) { return "", ErrNoFileIdentity }

// CanWrite cannot tell without writing, so it says no.
func CanWrite(path string, folder bool) bool { return false }
