package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"dsh-mygo/internal/host/dsh"
	"github.com/egoist/mygo"
)

// First-launch environment guide. The shell cannot start the DSH Host without
// Node.js and a usable DSH kernel, and a user who just unpacked a release has
// neither in the right place. This surface runs before the workspace shell and
// the official onboarding: it names what is missing, lets the user find or
// choose each path, persists the choice, and re-checks until the required
// items pass. Go is only reported when the executable runs from a source
// checkout, and never blocks startup.
const (
	setupItemNode    = "node"
	setupItemRuntime = "runtime"
	setupItemGo      = "go"

	setupStatusOK       = "ok"
	setupStatusMissing  = "missing"
	setupStatusMismatch = "mismatch"
	setupStatusInvalid  = "invalid"

	// Node range required by DSH 0.3/0.4: ^24.22.3 || >=26.13.1.
	nodeVersionRequirement = "^24.22.3 || >=26.13.1"

	nodeDownloadURL    = "https://nodejs.org/en/download"
	goDownloadURL      = "https://go.dev/dl/"
	runtimeDownloadURL = "https://www.npmjs.com/package/@deepseek-ai/dsh"
)

// setupItem is one row of the guide: what was found, where, and why it is or
// is not usable.
type setupItem struct {
	Kind        string
	Title       string
	Required    bool
	Status      string
	Path        string
	Version     string
	Requirement string
	Detail      string
}

// setupProbeData is the raw result detection hands to evaluateSetupGuide. It
// is a plain value so tests never need Node, Go or a real kernel installed.
type setupProbeData struct {
	NodePath    string
	NodeExists  bool
	NodeVersion string

	RuntimePath    string
	RuntimeUsable  bool
	RuntimeVersion string

	SourceTree bool
	GoPath     string
	GoExists   bool
	GoVersion  string
}

type setupGuideReport struct {
	Items []setupItem
	Ready bool
}

// evaluateSetupGuide turns the probe results into the three rows the guide
// draws. A release build has SourceTree false and therefore no Go row.
func evaluateSetupGuide(p setupProbeData) setupGuideReport {
	report := setupGuideReport{}
	node := setupItem{Kind: setupItemNode, Title: "Node.js", Required: true, Path: p.NodePath, Version: p.NodeVersion, Requirement: nodeVersionRequirement}
	switch {
	case p.NodePath == "" || !p.NodeExists:
		node.Status = setupStatusMissing
		if p.NodePath != "" {
			node.Detail = "Node.js 路径不存在；请自动查找、重新选择位置，或下载安装。"
		} else {
			node.Detail = "未找到可用的 Node.js；请自动查找、选择 node.exe，或下载安装。"
		}
	case p.NodeVersion == "":
		node.Status = setupStatusInvalid
		node.Detail = "Node.js 文件存在，但无法读取版本，可能无法运行；请重新选择或下载安装。"
	case !nodeVersionSatisfies(p.NodeVersion):
		node.Status = setupStatusMismatch
		node.Detail = "当前版本 " + p.NodeVersion + "，要求 " + nodeVersionRequirement + "。"
	default:
		node.Status = setupStatusOK
		node.Detail = "版本 " + p.NodeVersion + "（要求 " + nodeVersionRequirement + "）"
	}
	report.Items = append(report.Items, node)

	item := setupItem{Kind: setupItemRuntime, Title: "DSH 内核", Required: true, Path: p.RuntimePath, Version: p.RuntimeVersion}
	switch {
	case p.RuntimePath == "":
		item.Status = setupStatusMissing
		item.Detail = "未找到 DSH 内核；请自动查找、选择内核目录，或下载/安装。"
	case !p.RuntimeUsable:
		item.Status = setupStatusInvalid
		item.Detail = "该目录不是完整可用的 DSH 内核；请重新选择位置，或下载/安装。"
	default:
		item.Status = setupStatusOK
		if p.RuntimeVersion != "" {
			item.Detail = "版本 " + p.RuntimeVersion
		} else {
			item.Detail = "目录完整可用（无法读取版本号）。"
		}
	}
	report.Items = append(report.Items, item)

	if p.SourceTree {
		goItem := setupItem{Kind: setupItemGo, Title: "Go 工具链", Required: false, Path: p.GoPath, Version: p.GoVersion}
		switch {
		case p.GoPath == "" || !p.GoExists:
			goItem.Status = setupStatusMissing
			goItem.Detail = "未找到 Go；仅源码运行与构建需要，不影响进入应用。"
		case p.GoVersion == "":
			goItem.Status = setupStatusInvalid
			goItem.Detail = "Go 文件存在，但无法读取版本；不影响进入应用。"
		default:
			goItem.Status = setupStatusOK
			goItem.Detail = "版本 " + p.GoVersion + "（源码检出模式，不影响进入应用）"
		}
		report.Items = append(report.Items, goItem)
	}

	report.Ready = node.Status == setupStatusOK && item.Status == setupStatusOK
	return report
}

func (i setupItem) statusLabel() string {
	switch i.Status {
	case setupStatusOK:
		return "已找到"
	case setupStatusMismatch:
		return "版本不符"
	case setupStatusMissing:
		return "缺失"
	default:
		return "不可用"
	}
}

func (i setupItem) downloadLabel() string {
	switch i.Kind {
	case setupItemNode:
		return "下载 Node.js"
	case setupItemGo:
		return "下载 Go"
	default:
		return "下载/安装内核"
	}
}

// parseNodeVersion reads a Node.js version ("v24.24.0") into its numeric parts
// and whether it is a prerelease. It accepts a missing leading "v" and missing
// patch/minor components, which Node never prints but hand-written fixtures do.
func parseNodeVersion(version string) (major, minor, patch int, prerelease, ok bool) {
	value := strings.TrimSpace(version)
	value = strings.TrimPrefix(value, "v")
	if index := strings.IndexByte(value, '+'); index >= 0 {
		value = value[:index]
	}
	if index := strings.IndexByte(value, '-'); index >= 0 {
		prerelease = true
		value = value[:index]
	}
	if value == "" {
		return 0, 0, 0, prerelease, false
	}
	parts := strings.Split(value, ".")
	if len(parts) > 3 {
		return 0, 0, 0, prerelease, false
	}
	numbers := []int{0, 0, 0}
	for index, part := range parts {
		if part == "" {
			return 0, 0, 0, prerelease, false
		}
		parsed, err := strconv.Atoi(part)
		if err != nil || parsed < 0 {
			return 0, 0, 0, prerelease, false
		}
		numbers[index] = parsed
	}
	return numbers[0], numbers[1], numbers[2], prerelease, true
}

// nodeVersionSatisfies applies the requirement ^24.22.3 || >=26.13.1 with npm's
// semantics: 24.x from 24.22.3 on, 25.x excluded, 26.13.1 and everything above
// included. Prereleases do not satisfy the range.
func nodeVersionSatisfies(version string) bool {
	major, minor, patch, prerelease, ok := parseNodeVersion(version)
	if !ok || prerelease {
		return false
	}
	if major == 24 && (minor > 22 || minor == 22 && patch >= 3) {
		return true
	}
	if major > 26 {
		return true
	}
	return major == 26 && (minor > 13 || minor == 13 && patch >= 1)
}

// readNodeVersionAt runs "<node> --version" with a short bound. It returns ""
// when the file cannot be executed or prints no version.
func readNodeVersionAt(path string) string {
	if strings.TrimSpace(path) == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, path, "--version")
	command.SysProcAttr = hiddenCommandAttr()
	output, err := command.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(output))
}

// readGoVersionAt runs "<go> version" and extracts the go1.x.y token.
func readGoVersionAt(path string) string {
	if strings.TrimSpace(path) == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, path, "version")
	command.SysProcAttr = hiddenCommandAttr()
	output, err := command.Output()
	if err != nil {
		return ""
	}
	return parseGoVersion(string(output))
}

// parseGoVersion extracts the version from "go version go1.27.3 windows/amd64":
// the version token starts with "go" followed by a digit, unlike the literal
// words "go version".
func parseGoVersion(output string) string {
	fields := strings.Fields(output)
	for _, field := range fields {
		if len(field) > 2 && strings.HasPrefix(field, "go") && field[2] >= '0' && field[2] <= '9' {
			return field[2:]
		}
	}
	return ""
}

// discoverGo finds the Go toolchain for the optional source-checkout row.
func discoverGo() string {
	if path, err := exec.LookPath("go"); err == nil && path != "" {
		return path
	}
	name := "go"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	var candidates []string
	if goroot := strings.TrimSpace(os.Getenv("GOROOT")); goroot != "" {
		candidates = append(candidates, filepath.Join(goroot, "bin", name))
	}
	if runtime.GOOS == "windows" {
		for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)", "LOCALAPPDATA"} {
			if dir := os.Getenv(env); dir != "" {
				candidates = append(candidates, filepath.Join(dir, "Go", "bin", name))
				candidates = append(candidates, filepath.Join(dir, "Programs", "Go", "bin", name))
			}
		}
	}
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	return ""
}

// sourceCheckoutAt reports whether dir (or its parent) carries the markers of
// a source checkout: go.mod or .git. A release installation has neither, so
// the Go row stays hidden there.
func sourceCheckoutAt(dir string) bool {
	if dir == "" {
		return false
	}
	for _, candidate := range []string{dir, filepath.Dir(dir)} {
		if candidate == "" || candidate == dir && dir == filepath.Dir(dir) {
			continue
		}
		if info, err := os.Stat(filepath.Join(candidate, "go.mod")); err == nil && !info.IsDir() {
			return true
		}
		if _, err := os.Stat(filepath.Join(candidate, ".git")); err == nil {
			return true
		}
	}
	return false
}

// setupSourceCheckout checks the directory holding this executable.
func setupSourceCheckout() bool {
	executable, err := os.Executable()
	if err != nil {
		return false
	}
	return sourceCheckoutAt(filepath.Dir(executable))
}

// setupRuntimeVersionAt reads the kernel version without the desktop's cached
// runtimeVersion, so "重新检测" sees a directory that has just been completed.
func setupRuntimeVersionAt(dir string) string {
	if dir == "" {
		return ""
	}
	for _, path := range []string{
		filepath.Join(dir, "node_modules", "@deepseek-ai", "dsh", "package.json"),
		filepath.Join(dir, "package.json"),
	} {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var manifest struct {
			Version string `json:"version"`
		}
		if json.Unmarshal(data, &manifest) == nil && manifest.Version != "" {
			return manifest.Version
		}
	}
	if metadata, err := readRuntimeMetadata(dir); err == nil && metadata.RuntimeVersion != "" {
		return metadata.RuntimeVersion
	}
	return ""
}

// forgetRuntimeVerification drops the cached dependency verdict for dir so a
// re-check after a repair inspects the files again.
func forgetRuntimeVerification(dir string) {
	if dir != "" {
		runtimeDependencyVerdict.Delete(dir)
	}
}

// setupProbeFuncs are the detection entry points the guide uses. Tests replace
// them to avoid depending on the machine's real Node.js or Go installation.
type setupProbeFuncs struct {
	discoverNode    func() string
	nodeVersion     func(path string) string
	discoverRuntime func() string
	goExecutable    func() string
	goVersion       func(path string) string
	sourceCheckout  func() bool
}

// setupGuideState is everything the guide remembers between frames.
type setupGuideState struct {
	initialized bool
	ready       bool
	items       []setupItem
	sourceTree  bool
	// runtimeChoice keeps a saved kernel preference the launcher could not use,
	// so the guide shows that path instead of reporting nothing was configured.
	runtimeChoice string
	// goPath is the toolchain chosen in the guide; it is optional and never
	// persisted.
	goPath string
	// message is the last failure or progress line shown under the cards.
	message    string
	picking    bool
	installing bool
	continued  bool
	// pick replaces the native picker in tests.
	pick func(kind, defaultPath string) (string, error)
}

// setupProbeFuncs returns the configured probes merged over real detection.
func (a *desktop) setupProbeFuncs() setupProbeFuncs {
	fns := setupProbeFuncs{
		discoverNode:    discoverNode,
		nodeVersion:     readNodeVersionAt,
		discoverRuntime: discoverRuntime,
		goExecutable:    discoverGo,
		goVersion:       readGoVersionAt,
		sourceCheckout:  setupSourceCheckout,
	}
	if probes := a.setupProbes; probes != nil {
		if probes.discoverNode != nil {
			fns.discoverNode = probes.discoverNode
		}
		if probes.nodeVersion != nil {
			fns.nodeVersion = probes.nodeVersion
		}
		if probes.discoverRuntime != nil {
			fns.discoverRuntime = probes.discoverRuntime
		}
		if probes.goExecutable != nil {
			fns.goExecutable = probes.goExecutable
		}
		if probes.goVersion != nil {
			fns.goVersion = probes.goVersion
		}
		if probes.sourceCheckout != nil {
			fns.sourceCheckout = probes.sourceCheckout
		}
	}
	return fns
}

// setupProbeData gathers what the guide displays from the current paths.
func (a *desktop) setupProbeData() setupProbeData {
	fns := a.setupProbeFuncs()
	data := setupProbeData{SourceTree: fns.sourceCheckout()}
	node := a.node
	if node == "" {
		node = runtimeNodeFor(a.runtimeDir)
	}
	data.NodePath = node
	if node != "" {
		if info, err := os.Stat(node); err == nil && !info.IsDir() {
			data.NodeExists = true
			data.NodeVersion = fns.nodeVersion(node)
		}
	}
	data.RuntimePath = a.runtimeDir
	if data.RuntimePath == "" {
		data.RuntimePath = a.setup.runtimeChoice
	}
	if data.RuntimePath != "" {
		data.RuntimeUsable = usableRuntimeDir(data.RuntimePath, runtimeTarget())
		if data.RuntimeUsable {
			data.RuntimeVersion = setupRuntimeVersionAt(data.RuntimePath)
		}
	}
	if data.SourceTree {
		goPath := a.setup.goPath
		if goPath == "" {
			goPath = fns.goExecutable()
		}
		data.GoPath = goPath
		if goPath != "" {
			if info, err := os.Stat(goPath); err == nil && !info.IsDir() {
				data.GoExists = true
				data.GoVersion = fns.goVersion(goPath)
			}
		}
	}
	return data
}

// refreshSetupGuide re-runs detection and stores the rows the view draws.
func (a *desktop) refreshSetupGuide() {
	forgetRuntimeVerification(a.runtimeDir)
	forgetRuntimeVerification(a.setup.runtimeChoice)
	report := evaluateSetupGuide(a.setupProbeData())
	a.setup.items = report.Items
	a.setup.ready = report.Ready
	a.setup.sourceTree = false
	for _, item := range report.Items {
		if item.Kind == setupItemGo {
			a.setup.sourceTree = true
		}
	}
	a.setup.initialized = true
}

// setupGuideActive reports whether the shell must show the guide instead of the
// workspace or the official onboarding.
func (a *desktop) setupGuideActive() bool {
	if !a.setup.initialized || a.setup.ready {
		return false
	}
	return !automationBuild || automationFirstRun()
}

// continueAfterSetup enters the workspace shell once the required items pass.
// It is idempotent: the guide calls it again after the user repairs an item.
func (a *desktop) continueAfterSetup() {
	if a.setupGuideActive() || a.setup.continued {
		return
	}
	a.setup.continued = true
	if a.store != nil {
		switch {
		case a.launchProject != "":
			a.selectProject(a.launchProject)
		case len(a.projects) > 0:
			if selected := a.store.Snapshot().SelectedPath; selected != "" {
				a.selectProject(selected)
			}
		default:
			// First launch: own a default workspace and connect immediately, the
			// way the installed desktop opens into its default workspace instead
			// of leaving the window without a kernel.
			if dir, err := ensureDefaultWorkspace(a.stateDir); err == nil {
				a.selectProject(dir)
			}
		}
	}
	// A second instance may have selected a workspace while the guide was still
	// blocking; selectProject then skipped the connection, so open it now.
	if a.project.Path != "" && a.client == nil {
		a.reconnect()
	}
	if a.startupCheckUpdate {
		a.startupCheckUpdate = false
		go a.checkAppUpdate(true)
	}
}

// setupSetRuntimeDir applies and persists the chosen kernel directory.
func (a *desktop) setupSetRuntimeDir(path string) error {
	path = strings.TrimSpace(strings.Trim(path, `"`))
	if path != "" {
		path = dsh.InstalledRuntimeRoot(path)
	}
	a.runtimeDir = path
	a.setup.runtimeChoice = ""
	a.loadClientPreferences()
	a.settings.runtimeDirPreference = path
	if path != "" && a.node == "" {
		if bundled := runtimeNodeFor(path); bundled != "" {
			a.node = bundled
			a.settings.nodePathPreference = bundled
		}
	}
	return a.saveClientPreferences()
}

func (a *desktop) setupApplyRuntimePath(path string) {
	a.setup.message = ""
	if err := a.setupSetRuntimeDir(path); err != nil {
		a.setup.message = "保存 DSH 内核路径失败：" + err.Error()
	}
	a.refreshSetupGuide()
	a.setupAdvance()
}

func (a *desktop) setupApplyNodePath(path string) {
	path = strings.TrimSpace(strings.Trim(path, `"`))
	a.setup.message = ""
	a.node = path
	a.loadClientPreferences()
	a.settings.nodePathPreference = path
	if err := a.saveClientPreferences(); err != nil {
		a.setup.message = "保存 Node.js 路径失败：" + err.Error()
	}
	a.refreshSetupGuide()
	a.setupAdvance()
}

// setupFeedback invalidates the window after a state-only change.
func (a *desktop) setupFeedback() {
	if a.window != nil {
		a.window.Invalidate()
	}
}

// setupAdvance leaves the guide automatically once both required items pass.
func (a *desktop) setupAdvance() {
	if a.setup.ready && !a.setup.continued {
		a.continueAfterSetup()
	}
	a.setupFeedback()
}

// setupFindRuntime looks where startupRuntimeDir looks, for "自动查找".
func (a *desktop) setupFindRuntime(fns setupProbeFuncs) string {
	if executable, err := os.Executable(); err == nil {
		if dir := packagedRuntimeFor(filepath.Dir(executable)); dir != "" {
			return dir
		}
	}
	if dir := newestInstalledRuntimeSlot(a.stateDir, runtimeTarget()); dir != "" {
		return dir
	}
	if fns.discoverRuntime != nil {
		return strings.TrimSpace(fns.discoverRuntime())
	}
	return ""
}

// setupDiscovery re-runs discovery for one item. When always is false an
// existing choice is left alone (the retry path only fills gaps).
func (a *desktop) setupDiscovery(kind string, always bool) bool {
	fns := a.setupProbeFuncs()
	switch kind {
	case setupItemNode:
		if !always && a.node != "" {
			return false
		}
		path := ""
		// Startup prefers the Node the chosen kernel ships; auto-find follows the
		// same order before falling back to the machine's Node.js.
		if a.runtimeDir != "" {
			path = runtimeNodeFor(a.runtimeDir)
		}
		if path == "" && fns.discoverNode != nil {
			path = strings.TrimSpace(fns.discoverNode())
		}
		if path == "" {
			return false
		}
		a.setupApplyNodePath(path)
		return true
	case setupItemRuntime:
		if !always && (a.runtimeDir != "" || a.setup.runtimeChoice != "") {
			return false
		}
		path := a.setupFindRuntime(fns)
		if path == "" {
			return false
		}
		a.setupApplyRuntimePath(path)
		return true
	}
	return false
}

// setupAutoFind is the "自动查找" action: discovery runs again and replaces the
// current path with whatever it finds, persisting the result.
func (a *desktop) setupAutoFind(kind string) {
	if a.setup.installing || a.setup.picking {
		return
	}
	a.setup.message = ""
	if a.setupDiscovery(kind, true) {
		return
	}
	if kind == setupItemGo {
		fns := a.setupProbeFuncs()
		path := ""
		if fns.goExecutable != nil {
			path = strings.TrimSpace(fns.goExecutable())
		}
		if path != "" {
			a.setup.goPath = path
			a.refreshSetupGuide()
			a.setupAdvance()
			return
		}
		a.setup.message = "没有自动找到 Go 工具链（可选，不影响进入应用）。"
	} else if kind == setupItemNode {
		a.setup.message = "没有自动找到 Node.js，请选择位置或下载安装后重试。"
	} else {
		a.setup.message = "没有自动找到 DSH 内核，请选择位置或下载/安装后重试。"
	}
	a.refreshSetupGuide()
	a.setupFeedback()
}

// setupRetry is the "重新检测" action: it fills items that are still unset by
// discovery again and re-reads every path, version and availability.
func (a *desktop) setupRetry() {
	if a.setup.installing || a.setup.picking {
		return
	}
	a.setup.message = ""
	a.setupDiscovery(setupItemNode, false)
	a.setupDiscovery(setupItemRuntime, false)
	a.refreshSetupGuide()
	a.setupAdvance()
}

// setupChooseLocation opens the native file/directory picker. Tests replace the
// picker through setup.pick, which then runs synchronously.
func (a *desktop) setupChooseLocation(kind string) {
	if a.setup.picking || a.setup.installing {
		return
	}
	defaultPath := ""
	switch kind {
	case setupItemNode:
		defaultPath = a.node
	case setupItemRuntime:
		defaultPath = a.runtimeDir
		if defaultPath == "" {
			defaultPath = a.setup.runtimeChoice
		}
		if defaultPath == "" {
			if executable, err := os.Executable(); err == nil {
				defaultPath = filepath.Dir(executable)
			}
		}
	case setupItemGo:
		defaultPath = a.setup.goPath
	}
	if a.setup.pick != nil {
		path, err := a.setup.pick(kind, defaultPath)
		a.setupApplyPicked(kind, path, err)
		return
	}
	a.setup.picking = true
	go func() {
		path, err := a.setupNativePick(kind, defaultPath)
		a.updateRuntimeUI(func() {
			a.setup.picking = false
			a.setupApplyPicked(kind, path, err)
		})
	}()
}

func (a *desktop) setupNativePick(kind, defaultPath string) (string, error) {
	options := mygo.OpenDialogOptions{Parent: a.window, DefaultPath: defaultPath}
	switch kind {
	case setupItemNode:
		options.Title = "选择 Node.js 可执行文件"
		if runtime.GOOS == "windows" {
			options.Filters = []mygo.FileFilter{{Name: "Node.js (node.exe)", Extensions: []string{"exe"}}}
		}
	case setupItemRuntime:
		options.Title = "选择 DSH 内核目录"
		options.Directory = true
	case setupItemGo:
		options.Title = "选择 Go 可执行文件"
		if runtime.GOOS == "windows" {
			options.Filters = []mygo.FileFilter{{Name: "Go (go.exe)", Extensions: []string{"exe"}}}
		}
	}
	paths, err := mygo.Dialog.Open(options)
	if err != nil {
		return "", err
	}
	if len(paths) == 0 {
		return "", nil
	}
	return paths[0], nil
}

// setupApplyPicked applies a path returned by the picker. A cancelled picker
// changes nothing; a failed or invalid pick stays visible in the guide.
func (a *desktop) setupApplyPicked(kind, path string, err error) {
	if err != nil {
		a.setup.message = "选择位置失败：" + err.Error()
		a.setupFeedback()
		return
	}
	path = strings.TrimSpace(strings.Trim(path, `"`))
	if path == "" {
		return
	}
	switch kind {
	case setupItemNode:
		a.setupApplyNodePath(path)
	case setupItemRuntime:
		a.setupApplyRuntimePath(path)
	case setupItemGo:
		a.setup.message = ""
		a.setup.goPath = path
		a.refreshSetupGuide()
		a.setupAdvance()
	}
}

// setupDownload is the "下载/安装" action. Node and Go open their official
// download pages in the system browser, only after this user click. The kernel
// first uses the existing update channel (runtime feed plus installRuntimeEntry),
// and opens the official package page when the build has no feed.
func (a *desktop) setupDownload(kind string) {
	if a.setup.installing {
		return
	}
	target := ""
	switch kind {
	case setupItemNode:
		target = nodeDownloadURL
	case setupItemGo:
		target = goDownloadURL
	case setupItemRuntime:
		if a.setupInstallRuntime() {
			return
		}
		target = runtimeDownloadURL
	default:
		return
	}
	a.setup.message = ""
	if err := openExternalURL(target); err != nil {
		a.setup.message = "无法打开下载页面：" + err.Error()
		a.setupFeedback()
	}
}

// setupInstallRuntime downloads the kernel the channel publishes through the
// same feed, validation and archive installer the updater uses. It reports
// false when this build has no feed, so the caller can open the download page.
func (a *desktop) setupInstallRuntime() bool {
	if a.setup.installing {
		return true
	}
	endpoint := a.runtimeIndexURL()
	if endpoint == "" {
		return false
	}
	a.setup.installing = true
	a.setup.message = "正在下载 DSH 内核…"
	go func() {
		ctx, cancel := context.WithTimeout(a.appContext(), 45*time.Minute)
		defer cancel()
		fail := func(err error) {
			a.updateRuntimeUI(func() {
				a.setup.installing = false
				a.setup.message = "安装 DSH 内核失败：" + err.Error()
			})
		}
		index, err := fetchRuntimeIndex(ctx, endpoint)
		if err != nil {
			fail(err)
			return
		}
		entry, err := selectRuntimeEntry(index, runtimeTarget(), appVersion)
		if err != nil {
			fail(err)
			return
		}
		var lastUpdate time.Time
		dir, err := a.installRuntimeEntry(ctx, entry, func(written int64) {
			if ctx.Err() != nil || time.Since(lastUpdate) < 2*time.Second {
				return
			}
			lastUpdate = time.Now()
			percent := ""
			if entry.Size > 0 {
				percent = fmt.Sprintf(" %.0f%%", min(float64(written)*100/float64(entry.Size), 100))
			}
			a.updateRuntimeUI(func() {
				if a.setup.installing {
					a.setup.message = "正在下载 DSH 内核…" + percent
				}
			})
		})
		if err != nil {
			fail(err)
			return
		}
		a.updateRuntimeUI(func() {
			a.setup.installing = false
			a.setup.message = ""
			a.setupApplyRuntimePath(dir)
		})
	}()
	return true
}
