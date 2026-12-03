package app

import (
	"fmt"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"
)

// The root Session's Subagent entry carries the Agent Teams panel. Two official
// packages share it: ui-subagent owns the count trigger and the catalog tree,
// ui-agent-team adds the shared task board underneath through the tree menu's
// footer slot (`conversation.session.header.actions.subagent.footer`).
//
// Members are the root's `subagentCatalog` rows — dsh-agent-team's projection
// comment says so explicitly ("Current subagents are supplied separately by the
// existing `subagentCatalog` projection", lib/types/projection.d.ts:36-41), and
// TeamProjection carries no roster at all (only enabled/tasks/failure).
// a.subagentChildren() is the shell's one reader of that projection, so the tree
// reuses it instead of growing a second session list.
//
// Tasks are the root's `agentTeam` projection as the Host pushes it; the panel is
// read-only because the official board is ("Agent 通过工具修改任务；面板不提供修改
// 控件", ui-agent-team README). Enabling Team mode stays in the model menu
// (official_model_picker.go); this file only reads the saved selection.
type teamState struct {
	open bool
	// expanded is the one task whose details are open. ui-agent-team: "所有任务
	// 详情初始关闭，打开一项会关闭上一项".
	expanded string
	// parents is the child -> parent routing map openSession reads to use the
	// runtime's OpenSubagent path (desktop.go), shared with the child header's
	// breadcrumb.
	parents map[string]string
	modes   map[string]string
	leadID  string
	lead    *sessionTeam
	error   string
}

const (
	// teamPanelWidth: every official catalog menu is 360px, constrained by the
	// layout viewport (ui-subagent README; ui-agent-team README).
	teamPanelWidth = float32(360)
	// teamPanelMaxHeight keeps the board inside a short window.
	teamPanelMaxHeight = float32(560)
	// teamTreeIndent is one level of the tree's left offset.
	teamTreeIndent = float32(14)
	// teamTreeDepth bounds how far the panel follows already-folded catalogs.
	// ui-subagent reads the next level only when the user expands a branch; this
	// native panel has no expand affordance, so it shows what the shell holds.
	teamTreeDepth = 3
)

// teamMemberRow is one catalog row of the tree.
type teamMemberRow struct {
	id, parent, label string
	depth             int
}

// teamAction is the root Session's Subagent entry: the count trigger after the
// preset label (ui-subagent: "后代数量触发器渲染在页头操作区中预设标签之后"),
// opening the panel that stacks the member tree above the shared task board.
// A child Session keeps its own subagent navigation and draws neither (official
// rule), so the header only calls this for a root Session.
func (a *desktop) teamAction(c *ui.Context) {
	rows := a.teamMemberRows()
	team := a.sessionMeta.Team
	if !subagentEntryVisible(rows, team) {
		return
	}
	running := 0
	for _, row := range rows {
		if a.subagentActivity(row.id) == "running" {
			running++
		}
	}
	hint := fmt.Sprintf("%d 个子智能体", len(rows))
	if running > 0 {
		hint = fmt.Sprintf("%d 个子智能体，正在运行", len(rows))
	}
	trigger := ui.ButtonBase(c).Row().Height(subagentCrumbHeight).Padding(0, 6).Gap(4).
		Radius(subagentCrumbRadius).AlignItems(ui.Center).
		Label(officialText(c, "查看子智能体")).Description(hint).Tooltip(hint).
		Cursor(ui.CursorPointer)
	if trigger.Hovered() {
		trigger.Background(c.Theme().SurfaceHover)
	}
	trigger.Children(func() {
		glyph(c, "users-outline-regular", 14).TextColor(c.Theme().TextMuted)
		label := fmt.Sprint(len(rows))
		if len(rows) == 0 {
			label = localizedText(c, "子智能体", "Subagents")
		}
		appText(c, label).FontSize(13).FixedLineHeight(18).TextColor(c.Theme().TextMuted)
	})
	if trigger.Clicked() {
		a.team.open = !a.team.open
	}
	viewportWidth, viewportHeight := c.Size()
	ui.PopoverBase(c, trigger, &a.team.open, func(panel ui.Element) {
		panel.AttachTo(trigger, ui.AnchorBottomStart, ui.AnchorTopStart).Margin(0, 0, 8, 0)
		card := settingsMenuCard(c, panel).
			Width(min(teamPanelWidth, viewportWidth-24)).
			MaxHeight(min(teamPanelMaxHeight, viewportHeight-96))
		card.Children(func() {
			ui.Scroll(c).FillWidth().MaxHeight(min(teamPanelMaxHeight, viewportHeight-96)).Children(func() {
				ui.Column(c).FillWidth().Gap(2).Children(func() {
					a.subagentTeamPanel(c, rows, team)
				})
			})
		})
	})
}

// subagentEntryVisible reports whether the entry exists at all. ui-subagent:
// an absent or empty catalog hides the count trigger unless the root Session's
// usable Team board has shared tasks or a task-record error; enabling Team mode
// alone never shows an empty entry.
func subagentEntryVisible(rows []teamMemberRow, team *sessionTeam) bool {
	if len(rows) > 0 {
		return true
	}
	if team == nil {
		return false
	}
	if strings.TrimSpace(team.Failure) != "" {
		return true
	}
	return team.Enabled && len(team.Tasks) > 0
}

// teamTasksShown reports whether the shared task area belongs in the panel:
// Team mode saved on, at least one non-deleted task, and the root header that
// owns the footer (ui-subagent README; ui-agent-team README).
func teamTasksShown(team *sessionTeam) bool {
	return team != nil && team.Enabled && len(team.Tasks) > 0
}

// subagentTeamPanel draws the panel body: the task-record error when the
// projection reported one, the member tree, and the shared task board.
func (a *desktop) subagentTeamPanel(c *ui.Context, rows []teamMemberRow, team *sessionTeam) {
	tasks := teamTasksShown(team)
	if team != nil && strings.TrimSpace(team.Failure) != "" {
		appText(c, localizedText(c, "任务记录无效：", "Invalid task record: ")+team.Failure).
			FontSize(12).FixedLineHeight(18).TextColor(c.Theme().Danger).Padding(4, 6).FillWidth()
	}
	if tasks {
		teamHeading(c, "users-outline-regular", localizedText(c, "子智能体", "Subagents"), a.subagentCounts(rows))
	}
	if len(rows) == 0 {
		// "暂无子智能体" only appears while the task area shares the panel
		// (ui-subagent: the empty subagent area is only shown alongside tasks).
		if tasks {
			small(c, localizedText(c, "暂无子智能体", "No subagents")).FontSize(12).Padding(4, 6)
		}
	}
	for _, row := range rows {
		a.teamMember(c, row)
	}
	if !tasks {
		return
	}
	teamHeading(c, "checklist-outline-regular", localizedText(c, "共享任务", "Shared tasks"), teamTaskCounts(team.Tasks))
	for _, task := range team.Tasks {
		a.teamTask(c, task)
	}
}

// teamHeading draws one section title: 14px icon, 7px gap, 13px 500 label and
// the section's counts (ui-agent-team README: both region headings keep the
// icon/text gap and an extra 4px before the counts).
func teamHeading(c *ui.Context, icon, label, counts string) {
	ui.Row(c).FillWidth().Gap(7).Padding(4, 6).AlignItems(ui.Center).Children(func() {
		glyph(c, icon, 14).TextColor(settingsMenuIconColor(c))
		appText(c, label).FontSize(13).FontWeight(500).TextColor(c.Theme().Text)
		if counts != "" {
			small(c, counts).FontSize(12)
		}
	})
}

// teamMemberRows flattens the subagent tree the shell already holds. The root's
// direct rows are the `subagentCatalog` projection; a deeper level appears only
// when that child's own projection was folded in this process.
func (a *desktop) teamMemberRows() []teamMemberRow {
	children := a.subagentChildren()
	rows := []teamMemberRow{}
	seen := map[string]bool{}
	var walk func(parentID string, entries []sessionSubagent, depth int)
	walk = func(parentID string, entries []sessionSubagent, depth int) {
		for _, entry := range entries {
			if entry.ID == "" || entry.ID == a.sessionID || seen[entry.ID] {
				continue
			}
			seen[entry.ID] = true
			label := entry.Label
			if label == "" {
				label = children[entry.ID]
			}
			if label == "" {
				label = entry.ID
			}
			rows = append(rows, teamMemberRow{id: entry.ID, parent: parentID, label: label, depth: depth})
			if depth+1 >= teamTreeDepth {
				continue
			}
			if meta := a.sessionMetas[entry.ID]; meta != nil && len(meta.Subagents) > 0 {
				walk(entry.ID, meta.Subagents, depth+1)
			}
		}
	}
	walk(a.sessionID, a.sessionMeta.Subagents, 0)
	// Children only the routing map knows — a child opened from a list whose
	// projection never arrived — still belong to the tree; they are appended in
	// label order so the panel does not reorder itself between frames.
	rest := []sessionSubagent{}
	for id, label := range children {
		if !seen[id] {
			rest = append(rest, sessionSubagent{ID: id, Label: label})
		}
	}
	sort.Slice(rest, func(i, j int) bool {
		left, right := rest[i].Label, rest[j].Label
		if left == "" {
			left = rest[i].ID
		}
		if right == "" {
			right = rest[j].ID
		}
		return left < right
	})
	walk(a.sessionID, rest, 0)
	return rows
}

// subagentActivity is the row's state: a failed historical teammate, a live
// run, a child with a completed Turn, or neither.
func (a *desktop) subagentActivity(id string) string {
	if meta := a.sessionMeta.Team; meta != nil {
		for _, member := range meta.Members {
			if member.ID == id && member.Phase == "failed" {
				return "failed"
			}
		}
	}
	if a.running[id] {
		return "running"
	}
	for _, session := range a.sessions {
		if session.ID == id && session.State == "running" {
			return "running"
		}
	}
	if meta := a.sessionMetas[id]; meta != nil && len(meta.turnEnds) > 0 {
		return "completed"
	}
	return "inactive"
}

// subagentCounts labels the tree's counts the way ui-subagent does: completed,
// then running, then inactive, omitting zero values.
func (a *desktop) subagentCounts(rows []teamMemberRow) string {
	completed, running, inactive, failed := 0, 0, 0, 0
	for _, row := range rows {
		switch a.subagentActivity(row.id) {
		case "completed":
			completed++
		case "running":
			running++
		case "failed":
			failed++
		default:
			inactive++
		}
	}
	parts := []string{}
	if completed > 0 {
		parts = append(parts, fmt.Sprintf("%d 已完成", completed))
	}
	if running > 0 {
		parts = append(parts, fmt.Sprintf("· %d 进行中", running))
	}
	if inactive > 0 {
		parts = append(parts, fmt.Sprintf("· %d 未运行", inactive))
	}
	if failed > 0 {
		parts = append(parts, fmt.Sprintf("· %d 失败", failed))
	}
	return strings.TrimPrefix(strings.Join(parts, " "), "· ")
}

// teamTaskCounts labels the board's counts as the composer task list does:
// completed first, then in progress and pending, omitting zero values.
func teamTaskCounts(tasks []sessionTeamTask) string {
	completed, running, pending := 0, 0, 0
	for _, task := range tasks {
		switch task.Status {
		case "completed":
			completed++
		case "in_progress":
			running++
		default:
			pending++
		}
	}
	parts := []string{}
	if completed > 0 {
		parts = append(parts, fmt.Sprintf("%d 已完成", completed))
	}
	if running > 0 {
		parts = append(parts, fmt.Sprintf("· %d 进行中", running))
	}
	if pending > 0 {
		parts = append(parts, fmt.Sprintf("· %d 待处理", pending))
	}
	return strings.TrimPrefix(strings.Join(parts, " "), "· ")
}

// teamMember draws one catalog row: a 14px state column, the label, and the
// activity text, indented by its depth. Clicking enters the child through the
// shared navigation path (openSubagentSession), which is also what the child's
// breadcrumb uses.
func (a *desktop) teamMember(c *ui.Context, row teamMemberRow) {
	state := a.subagentActivity(row.id)
	color, label := c.Theme().TextMuted, localizedText(c, "当前未运行", "Not running")
	switch state {
	case "running":
		color, label = c.Theme().Accent, localizedText(c, "正在运行", "Running")
	case "completed":
		color, label = c.Theme().Success, localizedText(c, "已完成", "Completed")
	case "failed":
		color, label = c.Theme().Danger, localizedText(c, "失败", "Failed")
	}
	if row.id == a.sessionID {
		return
	}
	button := ui.ButtonBase(c).Row().FillWidth().MinHeight(settingsMenuRowMinHeight).Gap(7).
		Padding(4, 6, 4, 6+float32(row.depth)*teamTreeIndent).Radius(settingsMenuRowRadius).
		AlignItems(ui.Center).Label(row.label).Description(label).
		Tooltip(localizedText(c, "打开成员会话", "Open the member session")).Cursor(ui.CursorPointer)
	if button.Hovered() {
		button.Background(c.Theme().SurfaceHover)
	}
	button.Children(func() {
		ui.Row(c).Width(14).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(6, 6).Radius(3).Background(color)
		})
		appText(c, row.label).FontSize(13).FixedLineHeight(20).Grow(1).MinWidth(0).SingleLine()
		small(c, label).FontSize(12)
	})
	if button.Clicked() {
		a.team.open = false
		a.openSubagentSession(row.parent, row.id)
	}
}

// teamTask draws one read-only shared task: a status dot, the subject, and an
// expand arrow; the details below show the full description and the owner
// (ui-agent-team: the board has no mutation controls of its own).
func (a *desktop) teamTask(c *ui.Context, task sessionTeamTask) {
	label, color := teamTaskAppearance(c, task)
	open := a.team.expanded == task.ID
	row := ui.ButtonBase(c).Row().FillWidth().MinHeight(settingsMenuRowMinHeight).Gap(7).
		Padding(7, 6).Radius(settingsMenuRowRadius).AlignItems(ui.Center).
		Label(task.Subject).Description(label).Tooltip(task.Subject).Cursor(ui.CursorPointer)
	if row.Hovered() {
		row.Background(c.Theme().SurfaceHover)
	}
	row.Children(func() {
		ui.Row(c).Width(14).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(6, 6).Radius(3).Background(color)
		})
		appText(c, task.Subject).FontSize(13).FixedLineHeight(20).Grow(1).MinWidth(0).SingleLine()
		if open {
			glyph(c, "chevron-down-outline-regular", 14).TextColor(c.Theme().TextMuted)
		} else {
			glyph(c, "chevron-right-outline-regular", 14).TextColor(c.Theme().TextMuted)
		}
	})
	if row.Clicked() {
		if open {
			a.team.expanded = ""
		} else {
			a.team.expanded = task.ID
		}
	}
	if !open {
		return
	}
	ui.Column(c).FillWidth().Padding(0, 6, 8, 27).Gap(4).Children(func() {
		if description := strings.TrimSpace(task.Description); description != "" {
			appText(c, description).FontSize(12).FixedLineHeight(18).
				TextColor(c.Theme().TextMuted).FillWidth().Wrap()
		}
		owner := teamTaskOwner(c, task)
		ui.Row(c).Gap(4).AlignItems(ui.Center).FillWidth().Children(func() {
			small(c, localizedText(c, "负责人", "Owner")).FontSize(12).TextColor(c.Theme().TextMuted)
			small(c, owner).FontSize(12).TextColor(c.Theme().TextMuted).SingleLine().Shrink(1)
		})
	})
}

// teamTaskAppearance is one task's status label and dot color: a blocked
// pending task is the warning state, a ready one the idle dot, in-progress the
// active one and completed the success dot.
func teamTaskAppearance(c *ui.Context, task sessionTeamTask) (string, ui.Color) {
	switch task.Status {
	case "completed":
		return localizedText(c, "已完成", "Completed"), c.Theme().Success
	case "in_progress":
		return localizedText(c, "进行中", "In progress"), c.Theme().Accent
	default:
		if len(task.BlockedBy) > 0 {
			return localizedText(c, "待处理", "Pending"), c.Theme().Warning
		}
		return localizedText(c, "待处理", "Pending"), c.Theme().TextMuted
	}
}

// teamTaskOwner is the task's owner as the board saves it: the captured agent
// path, else the owner id, else the localized unassigned label.
func teamTaskOwner(c *ui.Context, task sessionTeamTask) string {
	if task.OwnerName != "" {
		return task.OwnerName
	}
	if task.OwnerID != "" {
		return task.OwnerID
	}
	return localizedText(c, "未分配", "Unassigned")
}
