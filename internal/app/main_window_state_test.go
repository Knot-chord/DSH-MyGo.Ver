package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo"
)

// TestInitialWindowBoundsNotTiny pins the main window's opening size and the
// validation of restored bounds: tiny, zero, negative or absurd bounds never
// become a window size; saved states that carry them are dropped so the window
// opens with the 1280x820 centered default instead.
func TestInitialWindowBoundsNotTiny(t *testing.T) {
	cases := []struct {
		name          string
		width, height int
		wantW, wantH  int
	}{
		{"default", 1280, 820, 1280, 820},
		{"restored 314x50", 314, 50, 1280, 820},
		{"zero", 0, 0, 1280, 820},
		{"negative", -320, -10, 1280, 820},
		{"below minimum width", 519, 820, 1280, 820},
		{"below minimum height", 1280, 599, 1280, 820},
		{"valid below default", 800, 700, 800, 700},
		{"absurd", 20000, 20000, 1280, 820},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			width, height := initialMainWindowBounds(test.width, test.height)
			if width != test.wantW || height != test.wantH {
				t.Fatalf("initialMainWindowBounds(%d, %d) = %dx%d, want %dx%d",
					test.width, test.height, width, height, test.wantW, test.wantH)
			}
		})
	}

	options := nativeMainWindowOptions(&desktop{}, false, mygo.Vibrancy(""))
	if options.Width != 1280 || options.Height != 820 {
		t.Fatalf("main window opens at %dx%d, want 1280x820", options.Width, options.Height)
	}
	if options.MinWidth != 520 || options.MinHeight != 600 {
		t.Fatalf("main window minimum = %dx%d, want 520x600", options.MinWidth, options.MinHeight)
	}
	if options.X != 0 || options.Y != 0 {
		t.Fatalf("main window default position = %d,%d, want centered (0,0)", options.X, options.Y)
	}
	if options.StateKey != mainWindowStateKey {
		t.Fatalf("main window StateKey = %q, want %q", options.StateKey, mainWindowStateKey)
	}

	states := map[string]mygo.WindowState{
		"main": {X: 20, Y: 20, Width: 314, Height: 50},
	}
	if _, ok := sanitizeMainWindowStates(states)["main"]; ok {
		t.Fatal("tiny restored bounds were kept")
	}
	states["main"] = mygo.WindowState{X: 100, Y: 80, Width: 1100, Height: 760}
	if got := sanitizeMainWindowStates(states)["main"]; got.Width != 1100 || got.Height != 760 {
		t.Fatalf("valid saved bounds were dropped or changed: %+v", got)
	}

	path := filepath.Join(t.TempDir(), "window-state.json")
	if err := os.WriteFile(path, []byte(`{"main":{"x":20,"y":20,"width":314,"height":50}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store := mainWindowStateStore{path: path}
	loaded, err := store.LoadWindowStates()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := loaded["main"]; ok {
		t.Fatal("the store restored tiny saved bounds")
	}
	valid := map[string]mygo.WindowState{"main": {X: 10, Y: 20, Width: 1280, Height: 820}}
	if err := store.SaveWindowStates(valid); err != nil {
		t.Fatal(err)
	}
	reloaded, err := store.LoadWindowStates()
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded["main"]; got.Width != 1280 || got.Height != 820 || got.X != 10 || got.Y != 20 {
		t.Fatalf("round-tripped bounds = %+v", got)
	}
}
