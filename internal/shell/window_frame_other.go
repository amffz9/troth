//go:build !windows

package shell

import "github.com/wailsapp/wails/v3/pkg/application"

func configureWindowFrame(*application.Options, *application.WebviewWindowOptions) func(*application.WebviewWindow, *Service) {
	return func(*application.WebviewWindow, *Service) {}
}
