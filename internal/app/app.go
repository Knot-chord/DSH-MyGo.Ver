package app

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"dsh-mygo/internal/host/dsh"
	_ "dsh-mygo/packages/mygo-ui"
	_ "dsh-mygo/packages/plugin-default-model"
	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/locales/zh-Hans"
	"github.com/egoist/mygo/ui"
)

// appNameFlag is the -app-name flag: a shortcut cannot set an environment
// variable, so a second copy on the desktop names itself here instead.
var appNameFlag string

// appName is this process's identity: the single-instance lock, the tray entry
// and the window title all use it. A second copy — a bootstrap instance or a
// test build — sets -app-name or DSH_MYGO_APP_NAME to run beside the installed
// app instead of forwarding its command line into it.
func appName() string {
	if name := strings.TrimSpace(appNameFlag); name != "" {
		return name
	}
	if name := strings.TrimSpace(os.Getenv("DSH_MYGO_APP_NAME")); name != "" {
		return name
	}
	return editionName
}

type appFlagValues struct {
	state, project, runtimeDir, node   *string
	providerEnv, readOnly, checkUpdate *bool
	appName                            *string
}

func registerAppFlags(set *flag.FlagSet) appFlagValues {
	return appFlagValues{
		state:       set.String("state", "", "DSH-MyGo data directory"),
		project:     set.String("project", "", "open a project folder"),
		runtimeDir:  set.String("runtime", os.Getenv("DSH_MYGO_RUNTIME"), "DSH runtime install directory"),
		node:        set.String("node", os.Getenv("DSH_MYGO_NODE"), "Node.js executable"),
		providerEnv: set.Bool("use-provider-env", false, "opt in to provider configuration in this process environment"),
		readOnly:    set.Bool("read-only", false, "run DSH with the read-only sandbox policy"),
		checkUpdate: set.Bool("check-update", false, "open the update check after the first window is ready"),
		appName:     set.String("app-name", "", "single-instance identity and window title (default DSH_MYGO_APP_NAME, else DSH-MyGo)"),
	}
}

func secondInstanceRequest(args []string, cwd string) (projectPath string, checkUpdate bool) {
	set := flag.NewFlagSet(editionName, flag.ContinueOnError)
	set.SetOutput(io.Discard)
	values := registerAppFlags(set)
	if err := set.Parse(args); err != nil {
		return "", false
	}
	projectPath = *values.project
	if projectPath != "" && !filepath.IsAbs(projectPath) {
		projectPath = filepath.Join(cwd, projectPath)
	}
	return projectPath, *values.checkUpdate
}

// Main runs the native desktop application and its update-helper mode.
func Main() {
	if handled, err := runAppBundleUpdateHelper(os.Args[1:]); handled {
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if err := run(); err != nil {
		reportStartupError(err)
		os.Exit(1)
	}
}

func run() error {
	signalUpdatedApp := captureAppUpdateReady()
	recoveryNotice := os.Getenv(appUpdateRecoveryEnv)
	_ = os.Unsetenv(appUpdateRecoveryEnv)
	values := registerAppFlags(flag.CommandLine)
	stateDir, project, runtimeDir, node := values.state, values.project, values.runtimeDir, values.node
	providerEnv, readOnly, checkUpdate, appNameOpt := values.providerEnv, values.readOnly, values.checkUpdate, values.appName
	flag.Parse()
	appNameFlag = strings.TrimSpace(*appNameOpt)

	// Built-in plugin packages register their slot contributions from init; the
	// kernel only stores and renders what was registered.

	// A packaging bug that ends startup before the first window would otherwise
	// look like "nothing happens": resolve a writable directory, keep the exact
	// reason, and surface it in a dialog instead of exiting silently.
	absoluteState, err := resolveStateDir(*stateDir)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	app := &desktop{ctx: ctx, runtimeDir: *runtimeDir, stateDir: absoluteState, providerEnv: *providerEnv, permissionMode: "workspace-write", launchedWithProject: *project != "", launchProject: *project, startupCheckUpdate: *checkUpdate, onboardingPreview: os.Getenv("DSH_MYGO_ONBOARDING") != ""}
	if *readOnly {
		app.permissionMode = "read-only"
	}
	// An explicit -node or DSH_MYGO_NODE wins; otherwise a Node saved by the
	// setup guide is kept even when it is no longer usable, so the guide can show
	// the broken choice instead of silently replacing it.
	app.loadClientPreferences()
	explicitNode := strings.TrimSpace(*node) != ""
	if explicitNode {
		app.node = *node
	} else if chosen := strings.TrimSpace(app.settings.nodePathPreference); chosen != "" {
		app.node = chosen
	} else {
		app.node = discoverNode()
	}
	if mygoExtras {
		installBundledNativePlugins(absoluteState)
		app.isolateWorkspaces, err = workspaceIsolationEnabled(filepath.Join(nativePluginStateDir(absoluteState), isolationPluginDir))
		if err != nil {
			return fmt.Errorf("读取工作区隔离设置失败: %w", err)
		}
	}
	app.store, err = app.openWorkspaceStore()
	if err != nil {
		app.storageError = err.Error()
	} else {
		app.projects = app.store.Snapshot().Projects
	}
	if !app.isolateWorkspaces {
		prepareSharedRuntimeHome(absoluteState)
	}

	mygo.App.SetName(appName())
	mygo.App.SetLanguages("zh-CN", "en", "ja", "es", "fr", "de", "ru", "pt")
	mygo.Theme.SetSource(mygo.ThemeDark)
	mygo.App.SetPath(mygo.PathUserData, absoluteState)
	mygo.App.SetWindowStateStore(mainWindowStateStore{path: filepath.Join(absoluteState, "window-state.json")})
	if !mygo.App.RequestSingleInstanceLock() {
		return nil
	}
	if app.runtimeDir == "" {
		exeDir := ""
		if exe, err := os.Executable(); err == nil {
			exeDir = filepath.Dir(exe)
		}
		app.runtimeDir = app.startupRuntimeDir(exeDir)
		if app.runtimeDir == "" {
			// Nothing usable was found; a saved kernel choice is still shown as an
			// invalid path in the setup guide instead of being reported as missing.
			app.setup.runtimeChoice = strings.TrimSpace(app.settings.runtimeDirPreference)
		}
	} else {
		// A user may name the @deepseek-ai/dsh package or its node_modules.
		app.runtimeDir = dsh.InstalledRuntimeRoot(app.runtimeDir)
	}
	if !explicitNode && strings.TrimSpace(app.settings.nodePathPreference) == "" {
		if bundled := runtimeNodeFor(app.runtimeDir); bundled != "" {
			app.node = bundled
		} else if replacement := runtimeReplacementNode(app.node, app.runtimeDir); replacement != "" {
			app.node = replacement
		}
	}
	// Required environment (Node.js and the DSH kernel) is checked before the
	// first frame. Missing items put the main window into the setup guide; the
	// workspace or the official onboarding start only once they pass.
	app.refreshSetupGuide()
	transparent, material := app.prepareHostDisplayWindow(runtime.GOOS)
	mygo.App.WhenReady(func() {
		app.window = mygo.NewWindow(nativeMainWindowOptions(app, transparent, material))
		// Closing hides into the tray and an ordinary quit asks the Host first;
		// both belong to the window chrome (official_window.go, official_tray.go).
		app.installWindowChrome()
		if mygoExtras {
			app.installShelf()
		}
		// Native plugins load from their own goroutine once the window exists:
		// binding the official primitives, reading <stateDir>/native-plugins and
		// starting each logic module never sits between the user and the first
		// frame, and a broken plugin reports itself in the plugin page instead of
		// stopping startup.
		app.startNativePlugins()
		mygo.App.OnSecondInstance(func(args []string, cwd string) {
			app.activate()
			projectPath, check := secondInstanceRequest(args, cwd)
			if projectPath != "" {
				if app.setupGuideActive() {
					// The guide owns startup until it passes; remember the request
					// and open it after the environment is fixed.
					app.launchProject = projectPath
				} else {
					app.window.Update(func() { app.selectProject(projectPath) })
				}
			}
			if check {
				app.window.Update(func() { app.checkAppUpdate(true) })
			}
		})
		if recoveryNotice != "" {
			app.notice = nativeDesktopText(app.nativeLocale(), "updateRolledBack") + "\n" + recoveryNotice
		}
		app.startDesktopLifecycle()
		signalUpdatedApp(ctx, app.window)
		app.continueAfterSetup()
		app.activate()
	})
	startUploadProbe(app)
	err = mygo.App.Run()
	cancel()
	app.closeRuntime()
	return err
}

// Main window defaults. The setup guide draws inside this same window, so both
// the workspace shell and the guide open at a readable size with a real minimum.
const (
	nativeMainWindowWidth     = 1280
	nativeMainWindowHeight    = 820
	nativeMainWindowMinWidth  = 520
	nativeMainWindowMinHeight = 600
)

// apps/desktop/src/main.ts:264-276 configures whole-window DIP dimensions and
// the Windows caption overlay. Native UI is the counterpart here, never a URL.
func nativeMainWindowOptions(app *desktop, transparent bool, material mygo.Vibrancy) mygo.WindowOptions {
	width, height := initialMainWindowBounds(nativeMainWindowWidth, nativeMainWindowHeight)
	return mygo.WindowOptions{
		Title: appName(), Width: width, Height: height,
		MinWidth: nativeMainWindowMinWidth, MinHeight: nativeMainWindowMinHeight,
		// The bounds persist between launches. mainWindowStateStore rejects tiny
		// or invalid saved bounds, so a stale state (for example 314x50) falls
		// back to the 1280x820 centered default instead of being restored.
		StateKey:      mainWindowStateKey,
		TitleBarStyle: mygo.TitleBarHidden, TitleBarHeight: 40,
		Transparent: transparent, Vibrancy: material,
		BackgroundColor: "#1b1b1c", Content: ui.View(app.view).DeferGPU(),
		// The official desktop keeps DevTools available in packaged builds:
		// F12 and Ctrl+Shift+I toggle the native UI inspector.
		Page: mygo.PageOptions{DevTools: mygo.DevToolsEnabled},
	}
}
