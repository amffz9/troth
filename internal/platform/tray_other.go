//go:build !windows

package platform

// ShowTraySettings does nothing: only Windows hides a program's icon at first.
func ShowTraySettings() error { return nil }
