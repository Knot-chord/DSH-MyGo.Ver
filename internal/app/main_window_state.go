package app

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"

	"github.com/egoist/mygo"
)

const (
	mainWindowStateKey     = "main"
	mainWindowMaxDimension = 16384
)

// initialMainWindowBounds normalizes the size the main window opens with. A
// tiny, zero or absurd size falls back to 1280x820, so a clipped or corrupt
// configuration can never open a window too small to read.
func initialMainWindowBounds(width, height int) (int, int) {
	if width < nativeMainWindowMinWidth || height < nativeMainWindowMinHeight ||
		width > mainWindowMaxDimension || height > mainWindowMaxDimension {
		return nativeMainWindowWidth, nativeMainWindowHeight
	}
	return width, height
}

// validMainWindowState reports whether saved bounds describe a window a user
// can actually see and resize.
func validMainWindowState(state mygo.WindowState) bool {
	if state.Width < nativeMainWindowMinWidth || state.Height < nativeMainWindowMinHeight {
		return false
	}
	return state.Width <= mainWindowMaxDimension && state.Height <= mainWindowMaxDimension
}

// sanitizeMainWindowStates drops saved states that are too small or out of
// range. The window then opens with its options instead: 1280x820, centered.
// MyGo restores saved bounds verbatim whenever 100x50 DIPs of them touch a
// display, so a stale 314x50 entry would otherwise produce exactly that tiny
// window.
func sanitizeMainWindowStates(states map[string]mygo.WindowState) map[string]mygo.WindowState {
	clean := make(map[string]mygo.WindowState, len(states))
	for key, state := range states {
		if validMainWindowState(state) {
			clean[key] = state
		}
	}
	return clean
}

// mainWindowStateStore is MyGo's window state store on
// <state>/window-state.json. It validates what it reads, so restored bounds
// are always usable; invalid entries are dropped instead of repaired, which
// makes MyGo fall back to the window options (1280x820, centered).
type mainWindowStateStore struct{ path string }

func (s mainWindowStateStore) LoadWindowStates() (map[string]mygo.WindowState, error) {
	data, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var states map[string]mygo.WindowState
	if err := json.Unmarshal(data, &states); err != nil {
		return nil, err
	}
	return sanitizeMainWindowStates(states), nil
}

func (s mainWindowStateStore) SaveWindowStates(states map[string]mygo.WindowState) error {
	data, err := json.MarshalIndent(states, "", "  ")
	if err != nil {
		return err
	}
	return writeStateFile(s.path, data, 0o600)
}
