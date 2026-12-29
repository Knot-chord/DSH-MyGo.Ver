//go:build windows

package app

import "github.com/egoist/mygo"

// trayNotifier shows notices as the notification-area balloon of the tray icon
// this window already keeps (Shell_NotifyIcon through mygo, which reuses the
// visible tray and only falls back to a temporary icon when a second notice is
// still on screen). No extra dependency and no second notification surface.
type trayNotifier struct{}

func platformNotificationsSupported() bool { return true }

func newPlatformNotifier() notifier { return trayNotifier{} }

func (trayNotifier) Supported() bool { return true }

// Notify shows one notice. The ID is the Session and the kind, so the shell
// replaces a notice still on screen instead of stacking a second one. The click
// carries the Session ID back to the window.
func (trayNotifier) Notify(note sessionNotification, click func(sessionID string)) error {
	n := mygo.NewNotification(mygo.NotificationOptions{
		ID:    "dsh-mygo:" + string(note.Kind) + ":" + note.SessionID,
		Title: note.Title,
		Body:  note.Kind.phrase(),
	})
	n.OnClick(func() {
		if click != nil {
			click(note.SessionID)
		}
	})
	return n.Show()
}
