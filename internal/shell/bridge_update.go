package shell

import (
	"context"
	"errors"
)

// The window's calls about a newer version (Updates). The check is the only
// call that reaches beyond the user's databases, so the window makes it only
// where the user has left that on, or asks for it.

// errNoUpdates is the answer in a run without the check, such as the demo
// development server.
var errNoUpdates = errors.New("This run of Troth does not check for a newer version.")

func init() {
	methods["checkForUpdate"] = takes(func(ctx context.Context, b *Bridge, _ noArgs) (any, error) {
		updates := b.updates()
		if updates == nil {
			return nil, errNoUpdates
		}
		return updates.CheckForUpdate(ctx)
	})
	methods["openReleasePage"] = takes(func(ctx context.Context, b *Bridge, _ noArgs) (any, error) {
		updates := b.updates()
		if updates == nil {
			return nil, errNoUpdates
		}
		return nil, updates.OpenReleasePage()
	})
}
