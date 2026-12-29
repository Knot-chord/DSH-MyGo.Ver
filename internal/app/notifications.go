package app

import (
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
)

// A Session changes state in exactly three ways a window the user is not looking
// at must report: its turn ends, its run fails, or it pauses on an answer the
// user has to give. Everything else is a line on the sidebar this frame already
// repaints, and a notice for it would be noise.
type notificationKind string

const (
	notificationCompleted notificationKind = "completed"
	notificationFailed    notificationKind = "failed"
	notificationWaiting   notificationKind = "waiting"
)

// notificationDedupeWindow is how long the same Session's same event stays
// reported. A turn end can arrive next to a status frame and an approval next to
// the question it belongs to; within this window they are one state change.
const notificationDedupeWindow = 5 * time.Second

// notificationTitleLimit is the notice title's longest run of characters. The
// Windows balloon's title field holds 64 UTF-16 units, so a long Session title
// is cut with an ellipsis rather than truncated by the shell.
const notificationTitleLimit = 40

// errNotificationUnsupported is what the platform stub reports for a system
// without notification-area balloons. It is not an error the caller acts on:
// every notice is best effort and a missing notifier never breaks a turn.
var errNotificationUnsupported = errors.New("notifications: unsupported on this platform")

// phrase is the word the notice's body shows under the Session title.
func (k notificationKind) phrase() string {
	switch k {
	case notificationCompleted:
		return "已完成"
	case notificationFailed:
		return "运行出错"
	case notificationWaiting:
		return "等待你的输入"
	}
	return string(k)
}

// sessionNotification is one notice: the Session it belongs to, the title the
// window shows for that Session, and the state change it reports.
type sessionNotification struct {
	SessionID string
	Title     string
	Kind      notificationKind
}

// notificationTitle cuts title to notificationTitleLimit characters, with an
// ellipsis when it did not fit. An empty title falls back to id, so a notice
// always names the Session it opens.
func notificationTitle(title, id string) string {
	title = strings.TrimSpace(title)
	if title == "" {
		title = strings.TrimSpace(id)
	}
	if utf8.RuneCountInString(title) <= notificationTitleLimit {
		return title
	}
	runes := []rune(title)
	return string(runes[:notificationTitleLimit-1]) + "…"
}

// notificationThrottle drops a repeat of the same Session's same event inside
// its window. It is a pure function of the key and the clock the caller passes
// in — no timers, no goroutines, no wall clock — so the rule is testable and
// the frame loop cannot make it fire twice.
type notificationThrottle struct {
	window time.Duration
	last   map[string]time.Time
}

// allow reports whether this event should be sent now, and records it when it
// should. The key is the event, not the notice text: a Session that fails and
// then completes a minute later is two state changes.
func (t *notificationThrottle) allow(kind notificationKind, sessionID string, now time.Time) bool {
	window := t.window
	if window <= 0 {
		window = notificationDedupeWindow
	}
	key := string(kind) + "\x00" + sessionID
	if at, seen := t.last[key]; seen && now.Sub(at) < window {
		return false
	}
	if t.last == nil {
		t.last = make(map[string]time.Time)
	}
	t.last[key] = now
	return true
}

// notifier is the platform boundary: it shows one notice on the system's own
// surface and reports a click back with the Session ID. Windows draws it as the
// notification-area balloon of the tray icon that already exists; a platform
// without one returns errNotificationUnsupported and the UI says so.
type notifier interface {
	Supported() bool
	Notify(note sessionNotification, click func(sessionID string)) error
}

// unsupportedNotifier is the stub every platform without native notices uses.
// It is deliberately quiet: the state change still reaches the window, only the
// notice is absent, and the settings row explains why.
type unsupportedNotifier struct{}

func (unsupportedNotifier) Supported() bool { return false }

func (unsupportedNotifier) Notify(sessionNotification, func(string)) error {
	return errNotificationUnsupported
}

// notificationService turns Session state changes into notices. It owns the
// platform notifier, the de-duplication window and the click destination. The
// saved preference, the Session title and the click itself are seams: the
// desktop supplies them in the running window, a test supplies its own, so the
// rules never need a window, a preference file or a real balloon.
type notificationService struct {
	notifier notifier
	throttle notificationThrottle
	// Enabled reports the saved 通知 switch; nil means the preference has not
	// been read yet and notices are on, as the default says.
	Enabled func() bool
	// Title is the display title of the Session a notice names.
	Title func(sessionID string) string
	// Click focuses the window and opens that Session.
	Click func(sessionID string)
}

func newNotificationService(n notifier) *notificationService {
	return &notificationService{notifier: n, throttle: notificationThrottle{window: notificationDedupeWindow}}
}

// Notify reports one Session state change and returns whether a notice went
// out. A switched-off preference, an unsupported platform, a missing notifier
// or a repeat inside the window are all silent: none of them is an error, and
// none of them stops the window from showing the new state.
func (s *notificationService) Notify(sessionID string, kind notificationKind, now time.Time) bool {
	if s == nil || s.notifier == nil || strings.TrimSpace(sessionID) == "" {
		return false
	}
	if s.Enabled != nil && !s.Enabled() {
		return false
	}
	if !s.notifier.Supported() {
		return false
	}
	if !s.throttle.allow(kind, sessionID, now) {
		return false
	}
	title := ""
	if s.Title != nil {
		title = s.Title(sessionID)
	}
	note := sessionNotification{SessionID: sessionID, Title: notificationTitle(title, sessionID), Kind: kind}
	click := s.Click
	return s.notifier.Notify(note, func(id string) {
		if click != nil {
			click(id)
		}
	}) == nil
}

// notificationsEnabled reads the saved switch. client-preferences.json's
// missing key means on, and the default is installed before the file is read.
func (a *desktop) notificationsEnabled() bool {
	a.loadClientPreferences()
	return a.settings.notifications
}

// installNotifications wires the platform notifier to the running window. Only
// the live application installs it: tests that drive applyEvent must never post
// a real balloon, so a desktop without this call simply sends nothing.
func (a *desktop) installNotifications() {
	service := newNotificationService(newPlatformNotifier())
	service.Enabled = a.notificationsEnabled
	service.Title = a.notificationSessionTitle
	service.Click = a.selectSessionFromNotification
	a.notifiers = service
}

// notificationsAvailable reports whether this platform can show notices at all,
// for the settings row's explanation. It never needs a window: before the
// notifier is installed the platform's own answer stands.
func (a *desktop) notificationsAvailable() bool {
	if a.notifiers != nil && a.notifiers.notifier != nil {
		return a.notifiers.notifier.Supported()
	}
	return platformNotificationsSupported()
}

// notifySessionEvent reports one state change to the running window. Called
// from the event pump, it is a no-op in a desktop that never installed a
// notifier (tests) and while the preference is off.
func (a *desktop) notifySessionEvent(sessionID string, kind notificationKind) {
	if a.notifiers == nil {
		return
	}
	a.notifiers.Notify(sessionID, kind, time.Now())
}

// notificationSessionTitle is the title a notice shows for one Session: the
// window's own title when it is open, the list's title for any other row, the
// saved rename after that. An unknown ID reports itself, so a notice can still
// offer a click.
func (a *desktop) notificationSessionTitle(sessionID string) string {
	if sessionID == "" {
		return ""
	}
	if sessionID == a.sessionID && a.sessionTitle != "" {
		return sessionTitle(a.sessionTitle)
	}
	for _, session := range a.sessions {
		if session.ID == sessionID {
			return sessionTitle(session.Title)
		}
	}
	a.loadSessionState()
	if name := a.sessionNames[sessionID]; name != "" {
		return name
	}
	return sessionID
}

// selectSessionFromNotification is the click's destination: the window comes
// forward, then that Session opens in it. The Session ID comes back from the
// platform callback, so a notice is always a way back to the conversation it
// reports.
func (a *desktop) selectSessionFromNotification(sessionID string) {
	if strings.TrimSpace(sessionID) == "" {
		return
	}
	if a.notificationFocus != nil {
		a.notificationFocus(sessionID)
		return
	}
	if a.window != nil {
		a.activate()
	}
	a.openSession(sessionID)
}

// settingsNotificationsRow is the 通知 switch: one native notice when a Session
// finishes, fails, or pauses on the user, and a click that returns to it. The
// switch is a client preference, so it saves to client-preferences.json; a
// platform without a notification surface keeps the row and says why it cannot
// send, instead of hiding the choice.
func (a *desktop) settingsNotificationsRow(c *ui.Context) {
	a.loadClientPreferences()
	on := a.settings.notifications
	available := a.notificationsAvailable()
	title := localizedText(c, "通知", "Notifications")
	description := localizedText(c,
		"会话完成、失败或等待你输入时发一条系统通知；点击通知回到那个会话。",
		"Send a system notification when a session finishes, fails, or waits for your input; click it to return to that session.")
	if !available {
		description = localizedText(c,
			"这个平台不支持系统通知，这条开关暂时无效；会话状态变化仍会显示在界面上。",
			"System notifications are unavailable on this platform; this switch has no effect and session state still appears in the window.")
	}
	settingsDesktopRow(c, "general-notifications", title, description, func() {
		next := on
		toggle := ui.Switch(c, &next).Label(title).Disabled(!available)
		if !toggle.Changed() || next == on {
			return
		}
		a.settings.notifications = next
		if err := a.saveClientPreferences(); err != nil {
			a.notice = localizedText(c, "保存通知设置失败："+err.Error(), "Could not save the notification setting: "+err.Error())
			return
		}
		if next {
			a.settings.notice = localizedText(c, "已开启会话通知", "Session notifications enabled")
		} else {
			a.settings.notice = localizedText(c, "已关闭会话通知", "Session notifications disabled")
		}
	})
}
