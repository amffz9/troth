package shell

import (
	"context"
	"errors"
)

// The window's calls about how Troth goes on without it: whether it does, and
// whether it starts when the user signs in. The program holds both, since it
// acts on them when no window is open.

// BackgroundSettings keeps whether Troth goes on when its window closes.
type BackgroundSettings interface {
	// StaysRunning also reports whether the user has chosen that.
	StaysRunning() (stays, chosen bool)
	SetStaysRunning(stays bool) error
}

// SignIn is the entry that starts Troth when the user signs in.
type SignIn interface {
	Possible() bool // whether this system has such entries
	On() bool
	Set(on bool) error
}

// backgroundView is what the settings page shows.
type backgroundView struct {
	StaysRunning bool `json:"staysRunning"`
	// StaysRunningChosen is false until the user has chosen. The window then
	// hands over what an older Troth had it keep.
	StaysRunningChosen bool `json:"staysRunningChosen"`
	StartsAtSignIn     bool `json:"startsAtSignIn"`
	// CanStartAtSignIn is false where nothing can be turned on.
	CanStartAtSignIn bool `json:"canStartAtSignIn"`
}

type backgroundChoiceArgs struct {
	On bool `json:"on"`
}

var errNoBackground = errors.New("this run of Troth keeps no choice about the background")

func init() {
	methods["background"] = takes(func(_ context.Context, b *Bridge, _ noArgs) (any, error) {
		return b.background(), nil
	})
	methods["setStaysRunning"] = takes(func(_ context.Context, b *Bridge, args backgroundChoiceArgs) (any, error) {
		settings, _ := b.backgroundServices()
		if settings == nil {
			return nil, errNoBackground
		}
		err := settings.SetStaysRunning(args.On)
		return b.background(), err
	})
	methods["setStartsAtSignIn"] = takes(func(_ context.Context, b *Bridge, args backgroundChoiceArgs) (any, error) {
		_, signIn := b.backgroundServices()
		if signIn == nil {
			return nil, errNoBackground
		}
		err := signIn.Set(args.On)
		return b.background(), err
	})
}

func (b *Bridge) background() backgroundView {
	settings, signIn := b.backgroundServices()
	view := backgroundView{StaysRunning: true}
	if settings != nil {
		view.StaysRunning, view.StaysRunningChosen = settings.StaysRunning()
	}
	if signIn != nil && signIn.Possible() {
		view.CanStartAtSignIn, view.StartsAtSignIn = true, signIn.On()
	}
	return view
}

func (b *Bridge) backgroundServices() (BackgroundSettings, SignIn) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.services.Background, b.services.SignIn
}
