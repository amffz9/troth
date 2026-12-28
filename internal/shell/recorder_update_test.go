package shell

import (
	"context"

	"troth/internal/update"
)

// The recorder's update methods (bridge_update.go). See recorder_test.go.

var _ Updates = (*recorder)(nil)

func (r *recorder) CheckForUpdate(context.Context) (update.Status, error) {
	return update.Status{Latest: "CheckForUpdate"}, r.note("CheckForUpdate")
}

func (r *recorder) OpenReleasePage() error {
	return r.note("OpenReleasePage")
}
