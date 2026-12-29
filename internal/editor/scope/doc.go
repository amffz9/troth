// Package scope decides which logical target applies to one file of a
// workspace, and says why. It reads no files and makes no network or database
// calls: the caller passes the bytes of .troth/scope.toml and its own local
// settings.
//
// A file is bound by, in order: a local override for that file, the local choice
// for the nearest folder above it, an exact shared rule, the last matching shared
// glob, the local choice for the whole root, then the local folder default. If the
// winning alias has no binding on this machine the answer is "unbound alias" and
// no lower candidate is tried, so a missing binding can never quietly send a
// file's queries to another database.
//
// Files, in reading order:
//
//	rule.go      a shared rule, the error type and alias names
//	parse.go     the strict reader for the small TOML subset of scope.toml
//	value.go     strings and arrays of strings inside that reader
//	path.go      root-relative paths: validating rule paths, normalizing files
//	glob.go      matching a glob against a normalized path
//	resolve.go   Resolve, its candidates and the explanation
//	change.go    Fingerprint and Diff, so only affected grants are suspended
//	root.go      workspace root identity, local or inside one WSL distribution
package scope
