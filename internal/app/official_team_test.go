package app

import (
	"testing"

	"dsh-mygo/internal/core/workspace"
	"dsh-mygo/internal/host/dsh"
	"github.com/egoist/mygo/ui"
)

// teamBoardFixture is a root Session with two catalog children and a shared
// task board, the state the Host serves once Team mode is on and the agents
// wrote tasks. Nothing here comes from a second session list: the children are
// `subagentCatalog` rows and the board is the `agentTeam` projection.
func teamBoardFixture(t *testing.T) *desktop {
	t.Helper()
	a := &desktop{
		project:      workspace.Project{Path: t.TempDir(), Name: "demo"},
		sessionID:    "root",
		sessionTitle: "主任务",
	}
	a.transcript.rows = []transcriptMessage{{ID: "u1", Role: "user", Kind: "text", Text: "你好"}}
	a.settings.presetsLoaded = true
	a.sessionMeta = sessionMeta{
		Subagents: []sessionSubagent{{ID: "c1", Label: "子任务 A"}, {ID: "c2", Label: "子任务 B"}},
		Team: &sessionTeam{Enabled: true, Tasks: []sessionTeamTask{
			{ID: "task-1", Subject: "核对接口", Status: "in_progress", OwnerName: "reviewer"},
			{ID: "task-2", Subject: "补测试", Status: "pending", Ready: true},
		}},
	}
	a.sessionMetas = map[string]*sessionMeta{"root": &a.sessionMeta}
	return a
}

// renderTeamHeader draws the conversation header, where the root Session's
// Subagent entry lives.
func renderTeamHeader(t *testing.T, a *desktop) *ui.Tester {
	t.Helper()
	view := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(workbenchTheme)
		ui.Column(c).Fill().Children(func() { a.conversationHeader(c) })
	}, 1200, 700)
	view.SetLocale("zh-CN")
	view.Frame()
	return view
}

// TestTeamBoardEntryAppearsOnlyInRootSession pins the official gate: only a
// root Session has the Subagent entry. A child Session keeps its own subagent
// navigation and shows neither the entry nor the task board.
func TestTeamBoardEntryAppearsOnlyInRootSession(t *testing.T) {
	root := teamBoardFixture(t)
	if _, ok := renderTeamHeader(t, root).Find("查看子智能体"); !ok {
		t.Fatalf("the root header has no Subagent entry: %q", renderTeamHeader(t, root).Texts())
	}

	child := &desktop{
		project:      workspace.Project{Path: t.TempDir(), Name: "demo"},
		sessionID:    "c1",
		sessionTitle: "子任务 A",
		sessions:     []dsh.Session{{ID: "root", Title: "主任务"}},
	}
	child.transcript.rows = []transcriptMessage{{ID: "u1", Role: "user", Kind: "text", Text: "你好"}}
	child.sessionMeta = sessionMeta{
		Origin:        subagentOrigin,
		ParentSession: "root",
		Siblings:      []sessionSubagent{{ID: "c1", Label: "子任务 A"}},
		Team:          root.sessionMeta.Team,
	}
	child.settings.presetsLoaded = true
	view := renderTeamHeader(t, child)
	if _, ok := view.Find("查看子智能体"); ok {
		t.Fatalf("the child header grew a Subagent entry: %q", view.Texts())
	}
}

// TestTeamBoardHiddenWhenEmpty pins the empty rule: enabling Team mode alone
// never shows an entry, an empty catalog plus an empty board hides it, and a
// task-record error keeps the entry so the user can read the failure.
func TestTeamBoardHiddenWhenEmpty(t *testing.T) {
	empty := func(team *sessionTeam) *desktop {
		a := &desktop{
			project:      workspace.Project{Path: t.TempDir(), Name: "demo"},
			sessionID:    "root",
			sessionTitle: "主任务",
		}
		a.transcript.rows = []transcriptMessage{{ID: "u1", Role: "user", Kind: "text", Text: "你好"}}
		a.settings.presetsLoaded = true
		a.sessionMeta = sessionMeta{Team: team}
		return a
	}
	if _, ok := renderTeamHeader(t, empty(&sessionTeam{Enabled: true})).Find("查看子智能体"); ok {
		t.Fatal("an empty Team session shows the Subagent entry")
	}
	if _, ok := renderTeamHeader(t, empty(nil)).Find("查看子智能体"); ok {
		t.Fatal("a Session with no Team data shows the Subagent entry")
	}
	tasksOnly := empty(&sessionTeam{Enabled: true, Tasks: []sessionTeamTask{{ID: "t", Subject: "核对", Status: "pending"}}})
	if _, ok := renderTeamHeader(t, tasksOnly).Find("查看子智能体"); !ok {
		t.Fatal("a task board with no catalog rows is not reachable")
	}
	failed := empty(&sessionTeam{Enabled: true, Failure: "record 12 is corrupt"})
	if _, ok := renderTeamHeader(t, failed).Find("查看子智能体"); !ok {
		t.Fatal("a task-record error does not keep the entry")
	}
}

// TestTeamBoardListsMembersAndTasks pins the panel's content: the member tree
// above and the read-only shared tasks below, with their statuses and owners.
func TestTeamBoardListsMembersAndTasks(t *testing.T) {
	a := teamBoardFixture(t)
	view := renderTeamHeader(t, a)
	if err := view.Click("查看子智能体"); err != nil {
		t.Fatalf("the Subagent entry does not open: %v; %q", err, view.Texts())
	}
	view.Frame()
	for _, want := range []string{"子任务 A", "子任务 B", "核对接口", "补测试", "共享任务"} {
		if !view.HasText(want) {
			t.Fatalf("the panel is missing %q: %q", want, view.Texts())
		}
	}
	for _, unwanted := range []string{"暂无子智能体", "暂无共享任务，可以通过对话创建"} {
		if view.HasText(unwanted) {
			t.Fatalf("the populated panel shows the empty state %q: %q", unwanted, view.Texts())
		}
	}
	// The board is read-only: no create/edit affordance, as the official board
	// has none (agents change tasks through their tools).
	for _, unwanted := range []string{"新建任务", "编辑任务", "删除任务"} {
		if view.HasText(unwanted) {
			t.Fatalf("the read-only board offers %q: %q", unwanted, view.Texts())
		}
	}
	// Details start closed; opening one shows the full description beside the
	// owner, and the collapsed state keeps them off.
	if view.HasText("reviewer") {
		t.Fatalf("a closed task row already shows its owner: %q", view.Texts())
	}
	if err := view.Click("核对接口"); err != nil {
		t.Fatalf("the task row does not expand: %v; %q", err, view.Texts())
	}
	view.Frame()
	if a.team.expanded != "task-1" {
		t.Fatalf("the expanded task is %q; want task-1", a.team.expanded)
	}
	if !view.HasText("reviewer") || !view.HasText("负责人") {
		t.Fatalf("the opened task lost its owner: %q", view.Texts())
	}
	// Opening another task closes the first, as the official board does.
	if err := view.Click("补测试"); err != nil {
		t.Fatalf("the second task row does not expand: %v; %q", err, view.Texts())
	}
	view.Frame()
	if a.team.expanded != "task-2" {
		t.Fatalf("the expanded task is %q; want task-2", a.team.expanded)
	}
	if view.HasText("reviewer") {
		t.Fatalf("opening a second task left the first one open: %q", view.Texts())
	}
	if !view.HasText("未分配") {
		t.Fatalf("an unowned task does not say so: %q", view.Texts())
	}
}

// TestTeamToggleOpensPanel pins the entry as a toggle: one click opens the
// panel, the next closes it, and the board's data stays where the Host put it.
func TestTeamToggleOpensPanel(t *testing.T) {
	a := teamBoardFixture(t)
	view := renderTeamHeader(t, a)
	if err := view.Click("查看子智能体"); err != nil {
		t.Fatalf("the Subagent entry does not open: %v; %q", err, view.Texts())
	}
	view.Frame()
	if !a.team.open {
		t.Fatal("the first click did not open the panel")
	}
	if !view.HasText("共享任务") {
		t.Fatalf("the open panel has no task board: %q", view.Texts())
	}
	if err := view.Click("查看子智能体"); err != nil {
		t.Fatalf("the Subagent entry does not close: %v; %q", err, view.Texts())
	}
	view.Frame()
	if a.team.open {
		t.Fatal("the second click did not close the panel")
	}
	if view.HasText("共享任务") {
		t.Fatalf("the closed panel still draws the task board: %q", view.Texts())
	}
}
