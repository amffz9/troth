package sqltext

import "unicode/utf8"

// The window counts places in a text as JavaScript does, in UTF-16 units. The
// program counts bytes. These two functions are the only place they meet.

// ByteAt returns the byte position of the UTF-16 position at, kept within text.
func ByteAt(text string, at int) int {
	units := 0
	for position, char := range text {
		if units >= at {
			return position
		}
		units += unitsOf(char)
	}
	return len(text)
}

// UnitsAt returns the UTF-16 position of the byte position at, kept within text.
func UnitsAt(text string, at int) int {
	units := 0
	for position, char := range text {
		if position >= at {
			return units
		}
		units += unitsOf(char)
	}
	return units
}

func unitsOf(char rune) int {
	if char > 0xFFFF && char != utf8.RuneError {
		return 2
	}
	return 1
}
