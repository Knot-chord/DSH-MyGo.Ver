package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func setupItemOfKind(items []setupItem, kind string) *setupItem {
	for index := range items {
		if items[index].Kind == kind {
			return &items[index]
		}
	}
	return nil
}

func newSetupGuideTestDesktop(t *testing.T) *desktop {
	t.Helper()
	return &desktop{
		ctx:      context.Background(),
		stateDir: t.TempDir(),
		expanded: map[string]bool{},
		setupProbes: &setupProbeFuncs{
			discoverNode:    func() string { return "" },
			nodeVersion:     func(string) string { return "v24.24.0" },
			discoverRuntime: func() string { return "" },
			goExecutable:    func() string { return "" },
			goVersion:       func(string) string { return "1.27.3" },
			sourceCheckout:  func() bool { return false },
		},
	}
}

func writeSetupNode(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte("node"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestSetupGuideStates covers the four outcomes required for the guide: missing
// Node.js, missing kernel, a Node.js version outside the supported range, and
// an environment where both required items pass.
func TestSetupGuideStates(t *testing.T) {
	ready := setupProbeData{
		NodePath: `C:\nodejs\node.exe`, NodeExists: true, NodeVersion: "v24.24.0",
		RuntimePath: `C:\dsh`, RuntimeUsable: true, RuntimeVersion: "0.3.0-rc.4",
	}
	cases := []struct {
		name, nodeStatus, runtimeStatus string
		wantReady                       bool
		mutate                          func(*setupProbeData)
	}{
		{"missing node", setupStatusMissing, setupStatusOK, false, func(p *setupProbeData) {
			p.NodePath, p.NodeExists, p.NodeVersion = "", false, ""
		}},
		{"missing kernel", setupStatusOK, setupStatusMissing, false, func(p *setupProbeData) {
			p.RuntimePath, p.RuntimeUsable, p.RuntimeVersion = "", false, ""
		}},
		{"node version mismatch", setupStatusMismatch, setupStatusOK, false, func(p *setupProbeData) {
			p.NodeVersion = "v24.21.0"
		}},
		{"node major excluded", setupStatusMismatch, setupStatusOK, false, func(p *setupProbeData) {
			p.NodeVersion = "v25.9.0"
		}},
		{"kernel directory unusable", setupStatusOK, setupStatusInvalid, false, func(p *setupProbeData) {
			p.RuntimeUsable = false
		}},
		{"all required present", setupStatusOK, setupStatusOK, true, func(*setupProbeData) {}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			probe := ready
			test.mutate(&probe)
			report := evaluateSetupGuide(probe)
			node := setupItemOfKind(report.Items, setupItemNode)
			runtimeItem := setupItemOfKind(report.Items, setupItemRuntime)
			if node == nil || runtimeItem == nil {
				t.Fatalf("required rows missing: %+v", report.Items)
			}
			if node.Status != test.nodeStatus || runtimeItem.Status != test.runtimeStatus {
				t.Fatalf("statuses = %s/%s, want %s/%s", node.Status, runtimeItem.Status, test.nodeStatus, test.runtimeStatus)
			}
			if report.Ready != test.wantReady {
				t.Fatalf("Ready = %v, want %v", report.Ready, test.wantReady)
			}
			if !node.Required || !runtimeItem.Required {
				t.Fatal("Node.js and the kernel must be required")
			}
			if setupItemOfKind(report.Items, setupItemGo) != nil {
				t.Fatal("Go is shown outside a source checkout")
			}
			if test.nodeStatus == setupStatusMismatch {
				if !strings.Contains(node.Detail, probe.NodeVersion) || !strings.Contains(node.Requirement, "^24.22.3") {
					t.Fatalf("mismatch detail does not show current and required version: %q", node.Detail)
				}
			}
			if test.nodeStatus == setupStatusOK && !strings.Contains(node.Detail, probe.NodeVersion) {
				t.Fatalf("found Node.js detail lacks its version: %q", node.Detail)
			}
			if test.runtimeStatus == setupStatusOK && probe.RuntimeVersion != "" && !strings.Contains(runtimeItem.Detail, probe.RuntimeVersion) {
				t.Fatalf("found kernel detail lacks its version: %q", runtimeItem.Detail)
			}
		})
	}

	// The statuses the surface displays map to the four states.
	for status, label := range map[string]string{
		setupStatusOK: "已找到", setupStatusMismatch: "版本不符", setupStatusMissing: "缺失", setupStatusInvalid: "不可用",
	} {
		if got := (setupItem{Status: status}).statusLabel(); got != label {
			t.Errorf("status %s label = %q, want %q", status, got, label)
		}
	}
}

// TestNodeVersionRequirement pins ^24.22.3 || >=26.13.1.
func TestNodeVersionRequirement(t *testing.T) {
	cases := []struct {
		version string
		want    bool
	}{
		{"v24.22.3", true}, {"24.22.3", true}, {"v24.24.0", true}, {"v24.99.9", true},
		{"v24.22.2", false}, {"v24.0.0", false}, {"v25.0.0", false}, {"v25.99.99", false},
		{"v26.13.0", false}, {"v26.13.1", true}, {"v26.14.0", true}, {"v27.0.0", true},
		{"v22.0.0", false}, {"v24.22.3-rc.1", false}, {"", false}, {"not-a-version", false},
	}
	for _, test := range cases {
		if got := nodeVersionSatisfies(test.version); got != test.want {
			t.Errorf("nodeVersionSatisfies(%q) = %v, want %v", test.version, got, test.want)
		}
	}
	for output, want := range map[string]string{
		"go version go1.27.3 windows/amd64": "1.27.3",
		"go version go1.24.0 linux/arm64":   "1.24.0",
		"not go output":                     "",
	} {
		if got := parseGoVersion(output); got != want {
			t.Errorf("parseGoVersion(%q) = %q, want %q", output, got, want)
		}
	}
}

// TestSetupGuidePersistsChosenPaths covers persistence of the chosen Node.js
// and kernel paths, that an invalid choice stays visible instead of passing
// silently, and that a fresh desktop reads the same choices from disk.
func TestSetupGuidePersistsChosenPaths(t *testing.T) {
	a := newSetupGuideTestDesktop(t)
	a.refreshSetupGuide()
	if !a.setupGuideActive() {
		t.Fatal("a fresh desktop without Node.js or a kernel must show the guide")
	}

	nodePath := writeSetupNode(t, "node.exe")
	invalidNode := filepath.Join(t.TempDir(), "missing-node.exe")
	a.setupApplyNodePath(invalidNode)
	if a.node != invalidNode || a.setup.ready || !a.setupGuideActive() {
		t.Fatalf("invalid Node.js choice was silently accepted: node=%q ready=%v", a.node, a.setup.ready)
	}
	if item := setupItemOfKind(a.setup.items, setupItemNode); item == nil || item.Status != setupStatusMissing || item.Path != invalidNode {
		t.Fatalf("invalid Node.js path not shown as missing: %+v", item)
	}

	runtimeDir := t.TempDir()
	writeTestRuntime(t, runtimeDir, runtimeTarget(), "0.3.0-rc.4")
	invalidRuntime := filepath.Join(t.TempDir(), "not-a-runtime")
	if err := os.MkdirAll(invalidRuntime, 0o755); err != nil {
		t.Fatal(err)
	}
	a.setupApplyRuntimePath(invalidRuntime)
	if item := setupItemOfKind(a.setup.items, setupItemRuntime); item == nil || item.Status != setupStatusInvalid || item.Path != invalidRuntime {
		t.Fatalf("invalid kernel path not shown as unusable: %+v", item)
	}
	if a.setup.ready {
		t.Fatal("an unusable kernel passed the required check")
	}

	a.setupApplyNodePath(nodePath)
	a.setupApplyRuntimePath(runtimeDir)
	if !a.setup.ready || a.setupGuideActive() {
		t.Fatalf("guide did not pass after both required items were chosen: %+v", a.setup.items)
	}
	if a.node != nodePath || a.runtimeDir != runtimeDir {
		t.Fatalf("running paths = %q / %q, want the chosen ones", a.node, a.runtimeDir)
	}
	data, err := os.ReadFile(a.preferencesPath())
	if err != nil {
		t.Fatal(err)
	}
	var stored map[string]any
	if err := json.Unmarshal(data, &stored); err != nil {
		t.Fatal(err)
	}
	if stored["nodePath"] != nodePath || stored["runtimeDir"] != runtimeDir {
		t.Fatalf("persisted paths = %v / %v, want the chosen ones", stored["nodePath"], stored["runtimeDir"])
	}

	reopened := &desktop{stateDir: a.stateDir}
	reopened.loadClientPreferences()
	if reopened.settings.nodePathPreference != nodePath || reopened.settings.runtimeDirPreference != runtimeDir {
		t.Fatalf("reloaded preferences = %q / %q", reopened.settings.nodePathPreference, reopened.settings.runtimeDirPreference)
	}
}

// TestSetupGuideSkipsGoOutsideSourceCheckout covers the optional Go row: it is
// absent for an installed build, present in a source checkout, never required,
// and a missing Go toolchain does not keep the required items from passing.
func TestSetupGuideSkipsGoOutsideSourceCheckout(t *testing.T) {
	plain := t.TempDir()
	if sourceCheckoutAt(plain) {
		t.Fatal("a directory without go.mod or .git was detected as a source checkout")
	}
	if err := os.WriteFile(filepath.Join(plain, "go.mod"), []byte("module example\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !sourceCheckoutAt(plain) {
		t.Fatal("go.mod beside the executable was not detected")
	}

	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	child := filepath.Join(root, "build")
	if err := os.MkdirAll(child, 0o755); err != nil {
		t.Fatal(err)
	}
	if !sourceCheckoutAt(child) {
		t.Fatal(".git in the parent directory was not detected")
	}

	a := newSetupGuideTestDesktop(t)
	nodePath := writeSetupNode(t, "node.exe")
	runtimeDir := t.TempDir()
	writeTestRuntime(t, runtimeDir, runtimeTarget(), "0.3.0-rc.4")
	a.node, a.runtimeDir = nodePath, runtimeDir

	a.refreshSetupGuide()
	if setupItemOfKind(a.setup.items, setupItemGo) != nil {
		t.Fatal("Go row shown outside a source checkout")
	}

	a.setupProbes.sourceCheckout = func() bool { return true }
	a.setupProbes.goExecutable = func() string { return "" }
	a.refreshSetupGuide()
	goItem := setupItemOfKind(a.setup.items, setupItemGo)
	if goItem == nil || goItem.Required || goItem.Status != setupStatusMissing {
		t.Fatalf("source checkout Go row = %+v, want optional and missing", goItem)
	}
	if !a.setup.ready {
		t.Fatal("a missing optional Go toolchain blocked the required items")
	}

	goPath := filepath.Join(t.TempDir(), "go.exe")
	if err := os.WriteFile(goPath, []byte("go"), 0o755); err != nil {
		t.Fatal(err)
	}
	a.setupProbes.goExecutable = func() string { return goPath }
	a.refreshSetupGuide()
	if goItem := setupItemOfKind(a.setup.items, setupItemGo); goItem == nil || goItem.Status != setupStatusOK || goItem.Version != "1.27.3" {
		t.Fatalf("found Go row = %+v", goItem)
	}
}

// TestSetupGuideRetryRechecks repairs the environment behind the guide's back
// and presses 重新检测: the versions are read again and both required items
// change from missing to found.
func TestSetupGuideRetryRechecks(t *testing.T) {
	a := newSetupGuideTestDesktop(t)
	nodeReads := 0
	a.setupProbes.nodeVersion = func(string) string { nodeReads++; return "v24.24.0" }

	nodePath := filepath.Join(t.TempDir(), "node.exe")
	runtimeDir := filepath.Join(t.TempDir(), "runtime")
	a.node, a.runtimeDir = nodePath, runtimeDir
	a.refreshSetupGuide()
	if a.setup.ready || !a.setupGuideActive() {
		t.Fatalf("missing files passed: %+v", a.setup.items)
	}
	before := nodeReads

	view := ui.NewTester(a.view, 1280, 820)
	view.Frame()
	if _, ok := view.AccessByRole(ui.RoleButton, "重新检测启动环境"); !ok {
		t.Fatal("the guide shows no retry action")
	}
	if err := os.WriteFile(nodePath, []byte("node"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestRuntime(t, runtimeDir, runtimeTarget(), "0.3.0-rc.4")
	if err := view.Click("重新检测启动环境"); err != nil {
		t.Fatalf("retry click: %v", err)
	}
	view.Frame()
	if !a.setup.ready || a.setupGuideActive() {
		t.Fatalf("retry did not re-check the repaired environment: %+v", a.setup.items)
	}
	if nodeReads <= before {
		t.Fatalf("retry did not read the Node.js version again: %d reads", nodeReads)
	}
}

// TestSetupGuideViewRendersStatusesAndActions checks the surface itself: a
// missing environment shows the per-item statuses and all three actions, and
// the Go row only appears in a source checkout.
func TestSetupGuideViewRendersStatusesAndActions(t *testing.T) {
	a := newSetupGuideTestDesktop(t)
	a.node = ""
	a.runtimeDir = ""
	a.refreshSetupGuide()
	if !a.setupGuideActive() {
		t.Fatal("surface not active without Node.js or a kernel")
	}
	view := ui.NewTester(a.view, 1280, 820)
	view.Frame()
	texts := strings.Join(view.Texts(), "\n")
	for _, want := range []string{"启动环境检查", "Node.js", "DSH 内核", "缺失", "未找到"} {
		if !strings.Contains(texts, want) {
			t.Errorf("guide copy lacks %q:\n%s", want, texts)
		}
	}
	for _, action := range []string{
		"自动查找 Node.js", "选择 Node.js 位置", "下载/安装 Node.js",
		"自动查找 DSH 内核", "选择 DSH 内核 位置", "下载/安装 DSH 内核",
		"重新检测启动环境",
	} {
		if _, ok := view.AccessByRole(ui.RoleButton, action); !ok {
			t.Errorf("guide has no action %q", action)
		}
	}
	if strings.Contains(texts, "Go 工具链") {
		t.Error("Go row rendered outside a source checkout")
	}

	a.setupProbes.sourceCheckout = func() bool { return true }
	a.refreshSetupGuide()
	view = ui.NewTester(a.view, 1280, 820)
	view.Frame()
	if !view.HasText("Go 工具链") || !view.HasText("可选，不阻塞启动") {
		t.Errorf("source checkout Go row missing:\n%s", strings.Join(view.Texts(), "\n"))
	}
	for _, action := range []string{"自动查找 Go 工具链", "选择 Go 工具链 位置", "下载/安装 Go 工具链"} {
		if _, ok := view.AccessByRole(ui.RoleButton, action); !ok {
			t.Errorf("source checkout Go row has no action %q", action)
		}
	}
}
