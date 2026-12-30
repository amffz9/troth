package platform

// BackgroundFlag starts Troth without its window. The entry that starts it
// when the user signs in carries it.
const BackgroundFlag = "--background"

// SignIn is the entry by which the system starts a program when the user
// signs in. Only Windows has one so far.
type SignIn struct {
	name    string // what the entry is called
	program string // the program it starts
	keys    signInKeys
}

// NewSignIn returns the entry called name for a program, whether or not it is
// there. It changes nothing.
func NewSignIn(name, program string) SignIn {
	return SignIn{name: name, program: program, keys: defaultSignInKeys}
}
