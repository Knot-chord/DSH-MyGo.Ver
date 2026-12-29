package app

import (
	"github.com/egoist/mygo/ui"
)

// setupGuideView draws the first-launch environment guide as a full-window
// surface inside the main window: the same 1280x820 / minimum 520x600 window
// the shell uses, never a separate tiny window. The rows come from
// setupGuideState.items, filled by refreshSetupGuide.
func (a *desktop) setupGuideView(c *ui.Context) {
	a.syncTitleButtons(surfaceIsDark(railChromeBackground))
	width, _ := c.Size()
	if root := c.Root().Bounds().W; root > 0 {
		width = root
	}
	content := min(float32(760), max(float32(320), width-64))
	ui.Column(c).Fill().Background(railChromeBackground).TextColor(c.Theme().Text).Children(func() {
		// Keep the caption area draggable while the shell's title strip is absent.
		ui.Box(c).FillWidth().Height(40).Shrink(0).DragWindow()
		ui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(24, 32, 40).AlignItems(ui.Center).Gap(14).Children(func() {
				ui.Column(c).Width(content).Gap(6).Children(func() {
					appText(c, "启动环境检查").FontSize(24).FontWeight(600).FixedLineHeight(34)
					appText(c, "开始使用前，请先完成以下必需环境。可以选择已有路径，也可以下载安装；两项必需环境就绪后会自动进入应用。").
						FontSize(13).FixedLineHeight(20).TextColor(c.Theme().TextMuted).Wrap()
				})
				for _, item := range a.setup.items {
					a.setupGuideItem(c, content, item)
				}
				ui.Row(c).Width(content).MinHeight(36).AlignItems(ui.Center).Gap(12).Children(func() {
					a.setupGuideButton(c, "重新检测", "重新检测启动环境", a.setup.installing || a.setup.picking, func() { a.setupRetry() })
					if a.setup.message != "" {
						appText(c, a.setup.message).FontSize(13).FixedLineHeight(20).TextColor(c.Theme().Warning).
							Grow(1).MinWidth(0).Wrap()
					} else if a.setup.installing {
						appText(c, "正在通过更新通道安装 DSH 内核，请稍候…").FontSize(12).FixedLineHeight(20).
							TextColor(c.Theme().TextMuted).Grow(1).MinWidth(0).Wrap()
					} else {
						appText(c, "修复问题后点击「重新检测」刷新状态。").FontSize(12).FixedLineHeight(20).
							TextColor(c.Theme().TextMuted).Grow(1).MinWidth(0).Wrap()
					}
				})
			})
		})
	})
}

func (a *desktop) setupGuideItem(c *ui.Context, width float32, item setupItem) {
	card := ui.Column(c).Width(width).Padding(16, 18).Gap(8).Radius(12).
		Background(c.Theme().Surface).Border(1, c.Theme().Border)
	card.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			appText(c, item.Title).FontSize(15).FontWeight(600).FixedLineHeight(22)
			appText(c, item.statusLabel()).FontSize(12).FontWeight(500).FixedLineHeight(18).
				TextColor(setupStatusColor(c, item.Status))
			tag := "必需"
			if !item.Required {
				tag = "可选，不阻塞启动"
			}
			appText(c, tag).FontSize(11).FixedLineHeight(18).TextColor(c.Theme().TextMuted)
		})
		if item.Detail != "" {
			appText(c, item.Detail).FontSize(13).FixedLineHeight(20).TextColor(c.Theme().Text).Wrap()
		}
		path := item.Path
		if path == "" {
			path = "未找到"
		}
		appText(c, "路径："+path).FontSize(12).FixedLineHeight(18).TextColor(c.Theme().TextMuted).Selectable().Wrap()
		ui.Row(c).Gap(8).Children(func() {
			a.setupGuideButton(c, "自动查找", "自动查找 "+item.Title, a.setup.picking || a.setup.installing, func() { a.setupAutoFind(item.Kind) })
			a.setupGuideButton(c, "选择位置", "选择 "+item.Title+" 位置", a.setup.picking || a.setup.installing, func() { a.setupChooseLocation(item.Kind) })
			a.setupGuideButton(c, item.downloadLabel(), "下载/安装 "+item.Title, a.setup.installing, func() { a.setupDownload(item.Kind) })
		})
	})
}

// setupGuideButton is an outlined action with a unique accessible label so the
// per-item "自动查找" and "选择位置" buttons stay distinguishable.
func (a *desktop) setupGuideButton(c *ui.Context, label, accessible string, disabled bool, action func()) {
	button := ui.ButtonBase(c).Row().Height(32).Padding(0, 12).Radius(8).Border(1, c.Theme().Border).
		Label(accessible).Disabled(disabled).Cursor(ui.CursorPointer)
	if !disabled && button.Hovered() {
		button.Background(c.Theme().SurfaceHover)
	}
	button.Children(func() {
		appText(c, label).FontSize(13).FontWeight(500).FixedLineHeight(20).TextColor(c.Theme().Text)
	})
	if button.Clicked() && !disabled {
		action()
	}
}

func setupStatusColor(c *ui.Context, status string) ui.Color {
	switch status {
	case setupStatusOK:
		return c.Theme().Success
	case setupStatusMismatch:
		return c.Theme().Warning
	default:
		return c.Theme().Danger
	}
}
