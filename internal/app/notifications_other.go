//go:build !windows

package app

// platformNotificationsSupported is false here: this window has no notification
// area balloon to speak through, and the settings row says so instead of
// pretending a notice will arrive. The stub keeps every call site free of a
// platform branch — a state change still updates the window.
func platformNotificationsSupported() bool { return false }

func newPlatformNotifier() notifier { return unsupportedNotifier{} }
