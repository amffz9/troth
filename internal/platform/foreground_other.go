//go:build !windows

package platform

// LetOthersComeForward does nothing: only Windows needs it.
func LetOthersComeForward() {}
