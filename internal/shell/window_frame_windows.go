package shell

import (
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/w32"
	"golang.org/x/sys/windows"
)

// This is the same group icon resource that Wails uses for its initial icon.
const appIcon = 3

var loadIconImage = windows.NewLazySystemDLL("user32.dll").NewProc("LoadImageW")

// windowFrame runs on Wails' UI thread. Windows owns the caption, so its
// standard hit testing, system menu, resize borders and Snap still apply.
type windowFrame struct {
	win                  *application.WebviewWindow
	hwnd                 w32.HWND
	theme                string
	smallIcon, largeIcon w32.HICON
}

func configureWindowFrame(app *application.Options, win *application.WebviewWindowOptions) func(*application.WebviewWindow, *Service) {
	frame := &windowFrame{theme: "system"}
	// Apply live caption changes here so Wails' system theme listener cannot
	// overwrite an explicit Appearance choice or a high contrast reset.
	win.Windows.Theme = application.Light
	app.Windows.WndProcInterceptor = frame.intercept
	return func(win *application.WebviewWindow, service *Service) {
		frame.win = win
		service.setTheme = frame.setTheme
	}
}

func (f *windowFrame) setTheme(theme string) {
	switch theme {
	case "system", "light", "dark":
		application.InvokeAsync(func() {
			f.theme = theme
			if f.hwnd != 0 {
				f.updateCaption(w32.GetForegroundWindow() == f.hwnd)
			}
		})
	}
}

func (f *windowFrame) intercept(hwnd uintptr, msg uint32, wParam, _ uintptr) (uintptr, bool) {
	switch msg {
	case w32.WM_SHOWWINDOW, w32.WM_ACTIVATE, w32.WM_SETTINGCHANGE, w32.WM_SYSCOLORCHANGE, w32.WM_DPICHANGED, w32.WM_NCDESTROY:
	default:
		return 0, false
	}
	// The interceptor also receives messages for Wails' hidden dispatch window.
	if f.hwnd == 0 && f.win != nil && hwnd == uintptr(f.win.NativeWindow()) {
		f.hwnd = hwnd
	}
	if f.hwnd != hwnd {
		return 0, false
	}
	switch msg {
	case w32.WM_SHOWWINDOW:
		if wParam != 0 {
			f.updateCaption(w32.GetForegroundWindow() == hwnd)
			var dpi w32.UINT
			if w32.HasGetDpiForWindowFunc() {
				dpi = w32.GetDpiForWindow(hwnd)
			}
			f.updateIcons(dpi)
		}
	case w32.WM_ACTIVATE:
		f.updateCaption(wParam&0xffff != w32.WA_INACTIVE)
	case w32.WM_SETTINGCHANGE, w32.WM_SYSCOLORCHANGE:
		f.updateCaption(w32.GetForegroundWindow() == hwnd)
	case w32.WM_DPICHANGED:
		f.updateIcons(w32.UINT(wParam & 0xffff))
	case w32.WM_NCDESTROY:
		f.releaseIcon(w32.ICON_SMALL, f.smallIcon)
		f.releaseIcon(w32.ICON_BIG, f.largeIcon)
		f.hwnd = 0
	}
	return 0, false
}

func (f *windowFrame) updateCaption(active bool) {
	if !w32.SupportsThemes() {
		return
	}
	highContrast := w32.IsCurrentlyHighContrastMode()
	dark := !highContrast && (f.theme == "dark" || f.theme == "system" && w32.IsCurrentlyDarkMode())
	attribute := w32.DwmwaUseImmersiveDarkModeBefore20h1
	if w32.SupportsImmersiveDarkMode() {
		attribute = w32.DwmwaUseImmersiveDarkMode
	}
	var immersive int32
	if dark {
		immersive = 1
	}
	w32.DwmSetWindowAttribute(f.hwnd, w32.DWMWINDOWATTRIBUTE(attribute), unsafe.Pointer(&immersive), unsafe.Sizeof(immersive))
	if !w32.IsWindowsVersionAtLeast(10, 0, 22000) {
		return
	}
	background, foreground := captionColours(active, dark, highContrast)
	w32.SetTitleBarColour(f.hwnd, background)
	w32.SetTitleTextColour(f.hwnd, foreground)
}

func captionColours(active, dark, highContrast bool) (background, foreground uint32) {
	// COLORREF values are 0x00BBGGRR. Match theme.css's frame/ink and nav/muted.
	if highContrast {
		const systemColour = 0xffffffff
		return systemColour, systemColour
	}
	if dark {
		if active {
			return 0x0f100c, 0xe7eae4
		}
		return 0x1a1b16, 0xabb0a3
	}
	if active {
		return 0xd8dcd3, 0x1d2013
	}
	return 0xebede8, 0x565a4c
}

func (f *windowFrame) updateIcons(dpi w32.UINT) {
	f.smallIcon = f.loadIcon(w32.ICON_SMALL, w32.SM_CXSMICON, dpi, f.smallIcon)
	f.largeIcon = f.loadIcon(w32.ICON_BIG, w32.SM_CXICON, dpi, f.largeIcon)
}

func (f *windowFrame) loadIcon(kind, metric int, dpi w32.UINT, previous w32.HICON) w32.HICON {
	size := w32.GetSystemMetrics(metric)
	if dpi != 0 && w32.HasGetSystemMetricsForDpiFunc() {
		size = w32.GetSystemMetricsForDpi(metric, dpi)
	}
	module := w32.GetModuleHandle("")
	handle, _, _ := loadIconImage.Call(module, appIcon, w32.IMAGE_ICON, uintptr(size), uintptr(size), 0)
	if handle == 0 {
		return previous
	}
	w32.SendMessage(f.hwnd, w32.WM_SETICON, uintptr(kind), handle)
	if previous != 0 {
		w32.DestroyIcon(previous)
	}
	return w32.HICON(handle)
}

func (f *windowFrame) releaseIcon(kind int, icon w32.HICON) {
	if icon != 0 {
		w32.SendMessage(f.hwnd, w32.WM_SETICON, uintptr(kind), 0)
		w32.DestroyIcon(icon)
	}
}
