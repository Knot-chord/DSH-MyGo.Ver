package app

import (
	"encoding/json"
	"testing"

	"github.com/egoist/mygo/ui"
)

// settingsWebProviders is the registry one test deployment reports: the four
// official providers plus two a plugin contributes. The page must never know
// these ids ahead of time; only the payload names them.
func settingsWebProviders() webProviderList {
	return webProviderList{
		Search: []webProviderInfo{
			{ID: "deepseek-official", Title: "DeepSeek 服务端搜索", Description: map[string]string{"zh": "DeepSeek 模型自带的服务端搜索，不按次收费。", "en": "Server-side search for DeepSeek models."}},
			{ID: "deepseek-search-api", Title: "DeepSeek Search API", Description: map[string]string{"zh": "按次计费的搜索 API。", "en": "Per-search Search API."}},
			{ID: "free-search", Title: "Free Search", Description: map[string]string{"zh": "插件提供的多引擎搜索，失败自动回退。", "en": "A plugin's multi-engine search with fallback."}},
		},
		Fetch: []webProviderInfo{
			{ID: "http", Title: "本机直接获取", Description: map[string]string{"zh": "免费，可访问内网和本机。", "en": "Free; reaches intranet and local addresses."}},
			{ID: "deepseek-fetch-api", Title: "DeepSeek Fetch API", Description: map[string]string{"zh": "按次计费的获取 API。", "en": "Per-fetch Fetch API."}},
		},
	}
}

// settingsWebProvidersFixture serves the four plugin pages plus a registry the
// Host reports, with no pending admin read.
func settingsWebProvidersFixture(t *testing.T, searchProvider, fetchProvider string) *desktop {
	t.Helper()
	a := settingsPagesFixture(t)
	a.settings.namespaces = []settingsNamespaceView{
		settingsPagesShellNamespace(),
		settingsPagesAgentLoopNamespace(),
		settingsPagesSubagentNamespace(),
		settingsPagesSubagentModelsNamespace(`[]`),
		settingsPagesWebNamespace(searchProvider, fetchProvider),
		settingsPagesWebAPINamespace(),
		settingsPagesWebLegacyNamespace(),
	}
	a.settings.webProviders = settingsWebProviders()
	a.settings.webProvidersLoaded = true
	a.plugins.Bundles = []pluginBundle{{
		Name: "@example/dsh-free-search", Installed: true, Enabled: true,
		Meta: pluginMeta{Title: pluginText(`"Free Search"`), Description: pluginText(`"多引擎网页搜索。"`)},
	}}
	return a
}

func openSettingsWebProvidersPage(t *testing.T, a *desktop) *ui.Tester {
	t.Helper()
	view := settingsFallbackView(a)
	view.SetLocale("zh-CN")
	if err := view.Click("网页搜索与获取"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	return view
}

// settingsWebMenu opens one provider menu. The select draws its own popup, so
// its entries are texts of the next frame.
func settingsWebMenu(t *testing.T, view *ui.Tester, label string) {
	t.Helper()
	popup, ok := view.AccessByRole(ui.RolePopUpButton, label)
	if !ok {
		t.Fatalf("no %q menu: %v", label, view.Texts())
	}
	view.ClickAt(popup.Bounds.X+popup.Bounds.W/2, popup.Bounds.Y+popup.Bounds.H/2)
	view.Frame()
}

// TestWebSearchProvidersComeFromHostRegistry is G14's main gate: the menus are
// the Host's `web/listProviders` payload, with official providers first and a
// plugin provider the page has no table entry for behind them.
func TestWebSearchProvidersComeFromHostRegistry(t *testing.T) {
	// The payload shape the Host's Remote publishes (dsh-web/src/types.ts).
	raw := `{"search":[{"id":"deepseek-search-api","title":"DeepSeek Search API","description":{"en":"Per-search API.","zh":"按次计费的搜索 API。"}},` +
		`{"id":"free-search","title":"Free Search","description":{"zh":"插件提供的多引擎搜索。"}}],` +
		`"fetch":[{"id":"http","title":"本机直接获取","description":{"zh":"免费。"}}]}`
	list, err := decodeWebProviderList(json.RawMessage(raw))
	if err != nil {
		t.Fatalf("decode web/listProviders: %v", err)
	}
	if len(list.Search) != 2 || list.Search[0].ID != "deepseek-search-api" || list.Search[1].ID != "free-search" {
		t.Fatalf("search list = %+v, want the payload's registration order", list.Search)
	}

	a := settingsWebProvidersFixture(t, "deepseek-search-api", "deepseek-fetch-api")
	view := openSettingsWebProvidersPage(t, a)

	settingsWebMenu(t, view, "网页搜索提供方")
	// Official first in the page's order, then the plugin's provider.
	for _, label := range []string{"DeepSeek Search API · 内置", "DeepSeek 服务端搜索 · 内置", "Free Search · 插件"} {
		if !view.HasText(label) {
			t.Fatalf("the search menu lost %q: %v", label, view.Texts())
		}
	}
	view.Key(0, ui.KeyEscape)
	view.Frame()

	settingsWebMenu(t, view, "网页获取提供方")
	for _, label := range []string{"本机直接获取 · 内置", "DeepSeek Fetch API · 内置"} {
		if !view.HasText(label) {
			t.Fatalf("the fetch menu lost %q: %v", label, view.Texts())
		}
	}

	// The selected plugin provider shows the Host's description and the plugin
	// page link.
	view.Key(0, ui.KeyEscape)
	a.settings.namespaces[4] = settingsPagesWebNamespace("free-search", "http")
	delete(a.settings.drafts, "web")
	view.Frame()
	if !view.HasText("插件提供的多引擎搜索，失败自动回退。") {
		t.Fatalf("the plugin provider's registered description is not on the page: %v", view.Texts())
	}
	if !view.HasText("在插件页配置") {
		t.Fatalf("a plugin provider lost its 在插件页配置 action: %v", view.Texts())
	}
}

// TestWebSearchProviderDefaultIsAuto: a deployment that composes no provider
// offers 自动选择 first, and the menu reads it as the current choice instead of
// silently picking the first concrete provider.
func TestWebSearchProviderDefaultIsAuto(t *testing.T) {
	a := settingsWebProvidersFixture(t, "", "")
	view := openSettingsWebProvidersPage(t, a)

	// The composed value is the automatic empty id, so choosing it writes no
	// override.
	entry := a.settings.namespaces[4]
	if got := settingsPageString(a.settingsPageValue(entry, "searchProvider")); got != "" {
		t.Fatalf("the fixture's search provider is %q, want the automatic empty value", got)
	}
	settingsWebMenu(t, view, "网页搜索提供方")
	if !view.HasText("自动选择") {
		t.Fatalf("the search menu does not offer 自动选择: %v", view.Texts())
	}
	view.Key(0, ui.KeyEscape)
	view.Frame()
	settingsWebMenu(t, view, "网页获取提供方")
	if !view.HasText("自动选择") {
		t.Fatalf("the fetch menu does not offer 自动选择: %v", view.Texts())
	}
}

// TestPluginProviderLinksToPluginPage: a plugin provider is configured by its
// plugin, so its trailing action opens the plugin page at that plugin's entry
// (the installed bundle here), not a second copy of the plugin's form.
func TestPluginProviderLinksToPluginPage(t *testing.T) {
	a := settingsWebProvidersFixture(t, "free-search", "http")
	view := openSettingsWebProvidersPage(t, a)

	link, ok := view.AccessByRole(ui.RoleButton, "在插件页配置该提供方")
	if !ok {
		t.Fatalf("the plugin provider has no link to its plugin page: %v", view.Texts())
	}
	view.ClickAt(link.Bounds.X+link.Bounds.W/2, link.Bounds.Y+link.Bounds.H/2)
	if a.panel != "plugins" {
		t.Fatalf("the link opened panel %q, want the plugin page", a.panel)
	}
	if a.plugins.SettingsPage != "" {
		t.Fatalf("the link kept the item page %q open", a.plugins.SettingsPage)
	}
	if a.plugins.Detail != "@example/dsh-free-search" {
		t.Fatalf("the link opened plugin %q, want the installed bundle that provides free-search", a.plugins.Detail)
	}
	pluginView := pluginTestView(a, 1168, 900)
	pluginView.SetLocale("zh-CN")
	pluginView.Frame()
	if !pluginView.HasText("@example/dsh-free-search") {
		t.Fatalf("the plugin page did not open the providing plugin: %v", pluginView.Texts())
	}
}

// A built-in provider keeps no 在插件页配置 action: this page configures it.
func TestBuiltinProviderHasNoPluginLink(t *testing.T) {
	a := settingsWebProvidersFixture(t, "deepseek-search-api", "http")
	view := openSettingsWebProvidersPage(t, a)
	if _, ok := view.AccessByRole(ui.RoleButton, "在插件页配置该提供方"); ok {
		t.Fatal("a built-in provider offered the plugin page link")
	}
}

// The unloaded-selection rule survives the registry move: a selected id the
// Host no longer registers stays on the menu as {id}（未加载）.
func TestWebProviderKeepsUnloadedSelection(t *testing.T) {
	a := settingsWebProvidersFixture(t, "gone-search", "http")
	view := openSettingsWebProvidersPage(t, a)
	settingsWebMenu(t, view, "网页搜索提供方")
	if !view.HasText("gone-search（未加载）") {
		t.Fatalf("the unregistered selection is not kept on the menu: %v", view.Texts())
	}
}
