package app

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

// G14 — the web search and fetch provider menus read the Host's registry.
//
// The Host reports its registered providers through the `web/listProviders`
// Remote (dsh-web/src/types.ts: WebProviderList). Its payload is the only source
// of the menus: a provider a plugin registers appears without this page knowing
// it, and a provider that goes away only survives as the user's still-selected
// id. The page keeps no provider table of its own — only the four official ids
// it already edits, which decide whether an entry reads 内置 or 插件 and in which
// order the official ones lead (WebSearchCard.tsx:263-296,
// web-search-card-controller.ts:50-65,351-373).
//
// The bridge exposes the Remote as `remote/invoke` (internal/host/dsh/
// administration.mjs), so the read is one admin call; a failed read is a line on
// the page with a retry, the way the official card reports providersFailed.
type webProviderInfo struct {
	ID          string            `json:"id"`
	Title       string            `json:"title"`
	Description map[string]string `json:"description"`
}

type webProviderList struct {
	Search []webProviderInfo `json:"search"`
	Fetch  []webProviderInfo `json:"fetch"`
}

// webProvider is one menu entry: the registry's id and title, its localized
// picker description, and whether the deployment ships it or a plugin
// contributes it.
type webProvider struct {
	ID          string
	Title       string
	Description map[string]string
}

// title is the provider's display name. The four official ids keep the page's
// own dictionary names (WebSearchCard.tsx:31-49: PROVIDER_LABELS), because the
// deployed providers register no title; any other provider shows the title it
// registered, or its id when it registered none.
func (p webProvider) title(c *ui.Context) string {
	if name := officialProviderTitle(c, p.ID); name != "" {
		return name
	}
	if p.Title != "" {
		return p.Title
	}
	return p.ID
}

// officialProviderTitle is the page's name for one of the official providers; ""
// for a provider a plugin contributes.
func officialProviderTitle(c *ui.Context, id string) string {
	switch id {
	case settingsWebSearchAPID:
		return "DeepSeek Search API"
	case settingsWebSearchLegacy:
		return officialText(c, "DeepSeek 服务端搜索")
	case settingsWebFetchLocal:
		return officialText(c, "本机直接获取")
	case settingsWebFetchAPI:
		return "DeepSeek Fetch API"
	default:
		return ""
	}
}

// plugin reports whether a plugin contributes this provider: the deployment's
// own four (the two search and two fetch providers) are the ones this page
// configures.
func (p webProvider) plugin() bool { return !webProviderIsOfficial(p.ID) }

// webProviderIsOfficial reports whether id belongs to the deployed web
// capability rather than a plugin. The four ids are the page's existing
// constants, not a second provider table.
func webProviderIsOfficial(id string) bool {
	switch id {
	case settingsWebSearchAPID, settingsWebSearchLegacy, settingsWebFetchLocal, settingsWebFetchAPI:
		return true
	default:
		return false
	}
}

// webProviderMenuOrder is the order the official providers lead a menu in while
// the Host registers them (web-search-card-controller.ts:62-65).
func webProviderMenuOrder(search bool) []string {
	if search {
		return []string{settingsWebSearchAPID, settingsWebSearchLegacy}
	}
	return []string{settingsWebFetchLocal, settingsWebFetchAPI}
}

// webProviderDescription resolves the provider's picker description in the
// active language: the registered translation, then English, then Chinese.
func webProviderDescription(c *ui.Context, description map[string]string) string {
	if len(description) == 0 {
		return ""
	}
	language := ""
	if c != nil {
		language = officialLanguageID(c.Locale())
	}
	for _, candidate := range []string{language, "en", "zh"} {
		if candidate == "" {
			continue
		}
		if value := description[candidate]; value != "" {
			return value
		}
	}
	return ""
}

// ensureWebProviders reads the Host registry once. The read is lazy: the page
// asks on its first frame, a failure is retried at most every few seconds (the
// page's retry link forces one), and `web/providers-changed` clears the loaded
// flag for the next frame.
func (a *desktop) ensureWebProviders(force bool) {
	s := &a.settings
	if s.webProvidersLoading || !force && s.webProvidersLoaded {
		return
	}
	if !force && !s.webProvidersTried.IsZero() && time.Since(s.webProvidersTried) < 10*time.Second {
		return
	}
	s.webProvidersTried = time.Now()
	s.webProvidersLoading = true
	a.adminCall("remote", "invoke", []any{map[string]any{
		"namespace": settingsWebLocale, "method": "listProviders", "args": []any{},
	}}, func(raw json.RawMessage, err error) {
		s.webProvidersLoading = false
		if err != nil {
			s.webProvidersFailed = true
			return
		}
		list, decodeErr := decodeWebProviderList(raw)
		if decodeErr != nil {
			s.webProvidersFailed = true
			return
		}
		s.webProviders = list
		s.webProvidersLoaded, s.webProvidersFailed = true, false
	})
}

// decodeWebProviderList reads one `web/listProviders` payload: registered
// providers only, in registration order.
func decodeWebProviderList(raw json.RawMessage) (webProviderList, error) {
	var payload webProviderList
	if len(raw) == 0 || string(raw) == "null" {
		return webProviderList{}, nil
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return webProviderList{}, err
	}
	return payload, nil
}

// webProviders returns the menu entries for one capability: the official ones
// first in the page's fixed order, then the remaining registered providers in
// registration order. A provider whose id is registered only once appears once.
func (a *desktop) webProviders(search bool) []webProvider {
	registered := a.settings.webProviders.Fetch
	if search {
		registered = a.settings.webProviders.Search
	}
	byID := make(map[string]webProvider, len(registered))
	for _, info := range registered {
		provider := webProvider{ID: info.ID, Title: info.Title, Description: info.Description}
		byID[info.ID] = provider
	}
	ordered := make([]webProvider, 0, len(registered))
	for _, id := range webProviderMenuOrder(search) {
		if provider, ok := byID[id]; ok {
			ordered = append(ordered, provider)
			delete(byID, id)
		}
	}
	for _, provider := range registered {
		if _, ok := byID[provider.ID]; !ok {
			continue
		}
		ordered = append(ordered, webProvider{ID: provider.ID, Title: provider.Title, Description: provider.Description})
		delete(byID, provider.ID)
	}
	return ordered
}

// webProviderByID finds one registered provider for the selected id.
func (a *desktop) webProviderByID(id string, search bool) (webProvider, bool) {
	for _, provider := range a.webProviders(search) {
		if provider.ID == id {
			return provider, true
		}
	}
	return webProvider{}, false
}

// webProviderChoices is the menu: automatic selection when the deployment
// composes no provider, every registered provider with its source, and a
// selected id the Host no longer registers as `{id}（未加载）`.
func (a *desktop) webProviderChoices(c *ui.Context, entry settingsNamespaceView, key string, search bool) []settingsPageChoice {
	a.ensureWebProviders(false)
	var base map[string]any
	_ = json.Unmarshal(entry.Base, &base)
	composed, _ := base[key].(string)
	choices := make([]settingsPageChoice, 0, len(a.settings.webProviders.Search)+1)
	if composed == "" {
		choices = append(choices, settingsPageChoice{Value: "", Label: officialText(c, "自动选择")})
	}
	known := map[string]bool{}
	for _, provider := range a.webProviders(search) {
		source := officialText(c, "内置")
		if provider.plugin() {
			source = officialText(c, "插件")
		}
		choices = append(choices, settingsPageChoice{Value: provider.ID, Label: provider.title(c) + " · " + source})
		known[provider.ID] = true
	}
	selected := settingsPageString(a.settingsPageValue(entry, key))
	if selected != "" && !known[selected] {
		// The template is copy; {id} is the provider id the Host still serves.
		choices = append(choices, settingsPageChoice{
			Value: selected,
			Label: strings.ReplaceAll(officialText(c, "{id}（未加载）"), "{id}", selected),
		})
	}
	return choices
}

// webProviderHint is the line under a provider menu: what the selected provider
// is suited for and what it costs, from the Host's own description. Automatic
// selection has no provider, so it explains how the Host chooses instead; an
// official provider before the list arrives keeps the page's own controls;
// a plugin provider the Host stopped registering keeps the user's choice.
func (a *desktop) webProviderHint(c *ui.Context, selected string, search bool) string {
	if selected == "" {
		if search {
			return settingsPageCopy(c, "", "跟随当前会话的模型：DeepSeek 模型使用 DeepSeek 服务端搜索，搜索不按次收费；其他模型使用 DeepSeek Search API。")
		}
		return ""
	}
	provider, ok := a.webProviderByID(selected, search)
	if ok {
		return webProviderDescription(c, provider.Description)
	}
	if !a.settings.webProvidersLoaded && !a.settings.webProvidersFailed {
		return localizedText(c, "正在读取提供方列表…", "Reading the provider list…")
	}
	if webProviderIsOfficial(selected) {
		return ""
	}
	return settingsPageCopy(c, settingsWebSearchLocale, "请在该插件自己的设置中配置")
}

// webProviderPluginLink is the trailing action of a plugin provider: it opens
// the plugin page, where that plugin is configured. A built-in provider has no
// link because this page configures it.
func (a *desktop) webProviderPluginLink(c *ui.Context, selected string, search bool) {
	provider, ok := a.webProviderByID(selected, search)
	if !ok || !provider.plugin() {
		return
	}
	ui.Row(c).FillWidth().Children(func() {
		link := ui.ButtonBase(c.Key("web-provider-plugin/" + provider.ID)).Row().Height(20).Gap(2).
			AlignItems(ui.Center).Label(localizedText(c, "在插件页配置该提供方", "Configure this provider on the Plugins page")).
			Cursor(ui.CursorPointer).TextColor(c.Theme().Accent)
		link.Children(func() {
			appText(c, localizedText(c, "在插件页配置", "Configure in Plugins")).FontSize(12).FixedLineHeight(18).
				TextColor(c.Theme().Accent).Underline().UnderlineOffset(2)
			glyph(c, "chevron-right-outline-regular", 12).TextColor(c.Theme().Accent)
		})
		if link.Clicked() {
			a.openWebProviderPlugin(provider.ID)
		}
	})
}

// webProviderRetry is the line a failed registry read owes the page: what
// happened and one retry, never the Host's internal error text
// (WebSearchCard.tsx:104-120; locales.ts:37-38,85-86).
func (a *desktop) webProviderRetry(c *ui.Context) {
	ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
		appText(c, localizedText(c, "无法读取提供方列表，此菜单可能不完整", "Could not read the provider list; this menu may be incomplete")).
			FontSize(12).FixedLineHeight(18).
			TextColor(c.Theme().TextMuted).Grow(1).MinWidth(0)
		retry := ui.ButtonBase(c.Key("web-provider-retry")).Row().Height(20).Padding(0, 4).
			AlignItems(ui.Center).Label(settingsPageCopy(c, settingsWebSearchLocale, "重试")).Cursor(ui.CursorPointer)
		if retry.Hovered() {
			retry.Background(c.Theme().SurfaceHover)
		}
		retry.Children(func() {
			appText(c, settingsPageCopy(c, settingsWebSearchLocale, "重试")).FontSize(12).FixedLineHeight(18)
		})
		if retry.Clicked() {
			a.ensureWebProviders(true)
		}
	})
}

// openWebProviderPlugin opens the plugin page at the plugin that contributes a
// provider: its installed bundle's page when the installed list names it, the
// plugin page's list otherwise. The provider is configured by that plugin, so
// the page it lands on is the plugin entry, not this form.
func (a *desktop) openWebProviderPlugin(id string) {
	if id == "" {
		return
	}
	a.closeSettings()
	a.panel = "plugins"
	p := &a.plugins
	p.Tab = "installed"
	p.SettingsPage = ""
	p.Scroll.Y = 0
	if bundle, ok := pluginBundleForWebProvider(id, p.Bundles); ok {
		p.Detail = bundle
	} else {
		p.Detail = ""
	}
}

// pluginBundleForWebProvider maps a provider id to the installed bundle that
// names it: the bundle's own package name or one of its component modules
// carries the id (dsh-free-search contributes free-search's providers). No
// plugin tables are involved; the installed list is the source.
func pluginBundleForWebProvider(id string, bundles []pluginBundle) (string, bool) {
	want := strings.ToLower(strings.TrimSpace(id))
	if want == "" {
		return "", false
	}
	for _, bundle := range bundles {
		if webProviderModuleNames(bundle.Name, want) {
			return bundle.Name, true
		}
		for _, row := range bundle.Rows {
			if webProviderModuleNames(row.ModuleName, want) {
				return bundle.Name, true
			}
		}
	}
	return "", false
}

// webProviderModuleNames reports whether one module name names the provider: its
// last path segment carries the provider id ("@scope/dsh-free-search" carries
// "free-search").
func webProviderModuleNames(module, provider string) bool {
	module = strings.ToLower(module)
	if module == "" {
		return false
	}
	last := module
	if index := strings.LastIndex(last, "/"); index >= 0 {
		last = last[index+1:]
	}
	return last == provider || strings.Contains(last, provider)
}
