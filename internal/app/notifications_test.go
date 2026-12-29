package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dsh-mygo/internal/host/dsh"
	"github.com/egoist/mygo/ui"
)

// recordingNotifier is the test notifier: it records every notice and its click
// instead of posting a real balloon, so a test proves the app's own behavior
// without touching the notification area.
type recordingNotifier struct {
	supported bool
	shown     []sessionNotification
	clicks    []func(string)
}

func (r *recordingNotifier) Supported() bool { return r.supported }

func (r *recordingNotifier) Notify(note sessionNotification, click func(string)) error {
	if !r.supported {
		return errNotificationUnsupported
	}
	r.shown = append(r.shown, note)
	r.clicks = append(r.clicks, click)
	return nil
}

// clickLast is what the platform does when the user clicks the newest notice:
// the callback runs with the Session ID that notice carries.
func (r *recordingNotifier) clickLast() {
	index := len(r.shown) - 1
	if index < 0 || r.clicks[index] == nil {
		return
	}
	r.clicks[index](r.shown[index].SessionID)
}

// notificationsFixture is a desktop with the notice pipeline wired to a
// recording notifier, a title lookup and a click sink. It deliberately has no
// window and no Host connection: every rule under test lives outside both.
func notificationsFixture(t *testing.T) (*desktop, *recordingNotifier, *notificationService) {
	t.Helper()
	a := &desktop{sessionID: "open-session", sessionTitle: "正在看的会话", stateDir: t.TempDir()}
	a.pending = map[string]*interaction{}
	fake := &recordingNotifier{supported: true}
	service := newNotificationService(fake)
	service.Enabled = func() bool { return true }
	service.Title = a.notificationSessionTitle
	service.Click = a.selectSessionFromNotification
	a.notifiers = service
	return a, fake, service
}

func TestNotificationFiresOnCompletion(t *testing.T) {
	a, fake, _ := notificationsFixture(t)
	a.sessions = []dsh.Session{{ID: "s-1", Title: "修复登录跳转"}}
	// The event pump, not the service, is the trigger under test: a turn ending
	// is what a finished Session reports.
	a.applyEvent(dsh.Event{Type: "turn/end", SessionID: "s-1"})
	if len(fake.shown) != 1 {
		t.Fatalf("turn end sent %d notices, want 1", len(fake.shown))
	}
	note := fake.shown[0]
	if note.SessionID != "s-1" || note.Title != "修复登录跳转" || note.Kind != notificationCompleted {
		t.Fatalf("completion notice = %+v", note)
	}
	if note.Kind.phrase() != "已完成" {
		t.Fatalf("completion phrase = %q", note.Kind.phrase())
	}
	// The unread mark still happens: the notice replaces nothing in the window.
	if !a.completedSessions["s-1"] {
		t.Fatalf("turn end did not mark the Session unread: %v", a.completedSessions)
	}
	// A failure is a different state change with its own phrase.
	a.applyEvent(dsh.Event{Type: "error", SessionID: "s-2", Error: &dsh.RuntimeError{Code: "agent/error", Message: "模型不可用"}})
	if len(fake.shown) != 2 || fake.shown[1].Kind != notificationFailed || fake.shown[1].Kind.phrase() != "运行出错" {
		t.Fatalf("failure notice = %+v", fake.shown)
	}
	// A permission request pauses the turn on the user: the third state.
	a.applyEvent(dsh.Event{Type: "approval", SessionID: "s-1", CallID: "call-1", ToolName: "shell", Reason: "运行命令"})
	if len(fake.shown) != 3 || fake.shown[2].Kind != notificationWaiting || fake.shown[2].Kind.phrase() != "等待你的输入" {
		t.Fatalf("waiting notice = %+v", fake.shown)
	}
}

func TestNotificationDedupesWithinWindow(t *testing.T) {
	_, fake, service := notificationsFixture(t)
	now := time.Unix(1_700_000_000, 0)
	if !service.Notify("s-1", notificationCompleted, now) {
		t.Fatal("the first completion was not sent")
	}
	// A status frame next to the turn end repeats the same state change.
	if service.Notify("s-1", notificationCompleted, now.Add(3*time.Second)) {
		t.Fatal("the same Session's completion was sent twice inside the window")
	}
	if len(fake.shown) != 1 {
		t.Fatalf("sent %d notices inside the window, want 1", len(fake.shown))
	}
	// After the window the Session may report the same state again.
	if !service.Notify("s-1", notificationCompleted, now.Add(6*time.Second)) {
		t.Fatal("a later completion was dropped")
	}
	// A different event on the same Session is not a repeat.
	if !service.Notify("s-1", notificationFailed, now.Add(6*time.Second)) {
		t.Fatal("a failure after a completion was dropped")
	}
	// Another Session is always its own state change.
	if !service.Notify("s-2", notificationCompleted, now.Add(6*time.Second)) {
		t.Fatal("another Session's completion was dropped")
	}
	if len(fake.shown) != 4 {
		t.Fatalf("sent %d notices, want 4: %+v", len(fake.shown), fake.shown)
	}
}

func TestNotificationClickTargetsSession(t *testing.T) {
	a, fake, _ := notificationsFixture(t)
	var focused []string
	a.notificationFocus = func(sessionID string) { focused = append(focused, sessionID) }
	a.sessions = []dsh.Session{{ID: "s-7", Title: "部署预览"}}
	a.applyEvent(dsh.Event{Type: "turn/end", SessionID: "s-7"})
	if len(fake.shown) != 1 {
		t.Fatalf("no notice to click: %+v", fake.shown)
	}
	// The platform reports the click with the Session ID the notice carries; the
	// desktop then brings the window forward and opens that Session.
	fake.clickLast()
	if len(focused) != 1 || focused[0] != "s-7" {
		t.Fatalf("notification click focused %v, want [s-7]", focused)
	}
}

func TestNotificationRespectsPreference(t *testing.T) {
	a, fake, service := notificationsFixture(t)
	// The default is on, from a state directory without a preference file.
	a.settings.notificationsLoaded = false
	a.settings.theme = ""
	a.loadClientPreferences()
	if !a.settings.notifications {
		t.Fatal("notifications default to off")
	}
	service.Enabled = a.notificationsEnabled
	a.applyEvent(dsh.Event{Type: "turn/end", SessionID: "s-1"})
	if len(fake.shown) != 1 {
		t.Fatalf("the default-on switch sent %d notices, want 1", len(fake.shown))
	}
	// Switched off, the same state change still updates the window's own state.
	a.settings.notifications = false
	a.applyEvent(dsh.Event{Type: "turn/end", SessionID: "s-2"})
	if len(fake.shown) != 1 {
		t.Fatalf("a switched-off preference sent %d notices", len(fake.shown))
	}
	if !a.completedSessions["s-2"] {
		t.Fatalf("a switched-off preference stopped the unread state: %v", a.completedSessions)
	}
}

func TestNotificationUnsupportedPlatformIsQuiet(t *testing.T) {
	// The stub never claims support and never fails a caller.
	var stub unsupportedNotifier
	if stub.Supported() {
		t.Fatal("the unsupported stub claims support")
	}
	if err := stub.Notify(sessionNotification{SessionID: "s-1", Title: "t", Kind: notificationCompleted}, func(string) {}); !errors.Is(err, errNotificationUnsupported) {
		t.Fatalf("stub Notify error = %v", err)
	}
	// A desktop whose platform cannot notify stays silent, and the event still
	// reaches the window: nothing about the turn depends on the notice.
	a := &desktop{sessionID: "open-session", stateDir: t.TempDir()}
	service := newNotificationService(unsupportedNotifier{})
	service.Enabled = func() bool { return true }
	service.Title = a.notificationSessionTitle
	service.Click = a.selectSessionFromNotification
	a.notifiers = service
	if a.notificationsAvailable() {
		t.Fatal("the unsupported platform reports notices as available")
	}
	a.applyEvent(dsh.Event{Type: "turn/end", SessionID: "s-3"})
	if !a.completedSessions["s-3"] {
		t.Fatalf("the unsupported platform lost the state change: %v", a.completedSessions)
	}
}

// TestNotificationTitleTruncates pins the cut the balloon's title field needs.
func TestNotificationTitleTruncates(t *testing.T) {
	long := strings.Repeat("很长的会话标题", 10)
	got := notificationTitle(long, "s-1")
	if utf8Len := len([]rune(got)); utf8Len != notificationTitleLimit {
		t.Fatalf("truncated title has %d characters, want %d", utf8Len, notificationTitleLimit)
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("truncated title %q lost its ellipsis", got)
	}
	if got := notificationTitle("短标题", "s-1"); got != "短标题" {
		t.Fatalf("short title = %q", got)
	}
	if got := notificationTitle("  ", "s-9"); got != "s-9" {
		t.Fatalf("empty title fallback = %q", got)
	}
}

// TestNotificationPreferencePersists pins the key and the default: the switch
// writes client-preferences.json's notifications and a missing key means on.
func TestNotificationPreferencePersists(t *testing.T) {
	dir := t.TempDir()
	a := &desktop{stateDir: dir}
	a.loadClientPreferences()
	if !a.settings.notifications {
		t.Fatal("a state directory without preferences defaulted to off")
	}
	a.settings.notifications = false
	a.saveClientPreferences()
	data, err := os.ReadFile(filepath.Join(dir, "client-preferences.json"))
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]any
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if value, ok := saved["notifications"]; !ok || value != false {
		t.Fatalf("saved preferences = %#v", saved)
	}
	// A fresh desktop reads the switch back.
	fresh := &desktop{stateDir: dir}
	fresh.loadClientPreferences()
	if fresh.settings.notifications {
		t.Fatal("the saved switch was not read back")
	}
}

// TestSettingsNotificationsRowSavesPreference drives the General page's 通知
// row: it renders one switch, and switching it writes the preference file.
func TestSettingsNotificationsRowSavesPreference(t *testing.T) {
	a := settingsSelectsFixture(t)
	a.window = nil
	view := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(workbenchTheme)
		ui.Column(c).FillWidth().Padding(8, 24, 24).Children(func() {
			a.settingsNotificationsRow(c)
		})
	}, 564, 900)
	view.SetLocale("zh-CN")
	view.Frame()
	if !view.HasText("通知") {
		t.Fatalf("应用 section is missing the 通知 row: %v", view.Texts())
	}
	if !view.HasText("会话完成、失败或等待你输入时发一条系统通知") {
		t.Fatalf("通知 row is missing its explanation: %v", view.Texts())
	}
	info, ok := view.AccessByRole(ui.RoleSwitch, "通知")
	if !ok {
		t.Fatalf("通知 row has no switch: %+v", view.AccessAll())
	}
	if info.Disabled {
		t.Fatalf("通知 switch is disabled on a supported platform: %+v", info)
	}
	view.ClickAt(info.Bounds.X+info.Bounds.W/2, info.Bounds.Y+info.Bounds.H/2)
	view.Frame()
	if a.settings.notifications {
		t.Fatal("clicking the switch left notifications on")
	}
	path := filepath.Join(a.stateDir, "client-preferences.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]any
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if value, ok := saved["notifications"]; !ok || value != false {
		t.Fatalf("the switch did not save the preference: %#v", saved)
	}
}
