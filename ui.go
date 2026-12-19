package main

import (
	"context"
	"fmt"
	"log"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"
)

const appCSS = `
.visibility-badge {
  padding: 1px 8px;
  border-radius: 999px;
  background-color: alpha(@window_fg_color, 0.08);
  font-size: 0.8em;
}
.pending-badge {
  padding: 1px 8px;
  border-radius: 999px;
  background-color: alpha(@accent_bg_color, 0.15);
  color: @accent_color;
  font-size: 0.8em;
}
`

// App owns the GTK widgets, configuration, cache, and API client.
type App struct {
	application *adw.Application
	window      *adw.ApplicationWindow

	db *DB
	mu sync.RWMutex
	// api is nil until valid credentials are available.
	api *apiClient

	toast        *adw.ToastOverlay
	refreshBtn   *gtk.Button
	spinner      *gtk.Spinner
	searchToggle *gtk.ToggleButton
	searchBar    *gtk.SearchBar
	searchEntry  *gtk.SearchEntry
	feedList     *gtk.ListBox
	placeholder  *gtk.Label
	loadMoreBtn  *gtk.Button
	composer     *gtk.TextView
	visibility   *gtk.DropDown
	postBtn      *gtk.Button

	actionGroup *gio.SimpleActionGroup

	// The fields below are only touched on the GTK main thread.
	memos         []Memo
	nextPageToken string
	searchQuery   string
	refreshing    bool
	loadingMore   bool
	posting       bool
}

func newApp() *App {
	a := &App{}

	cfg, err := loadConfig()
	if err != nil {
		log.Printf("config: %v", err)
	}
	if err := validateConfig(cfg); err == nil {
		a.api = newAPIClient(cfg)
	}

	db, err := openDB()
	if err != nil {
		log.Printf("cache: %v", err)
	} else {
		a.db = db
	}

	a.application = adw.NewApplication("io.github.traliran.memossl", gio.ApplicationDefaultFlags)
	a.application.ConnectActivate(func() { a.onActivate() })
	a.application.ConnectShutdown(func() {
		if a.db != nil {
			_ = a.db.Close()
		}
	})
	return a
}

func installCSS() {
	provider := gtk.NewCSSProvider()
	provider.LoadFromData(appCSS)
	gtk.StyleContextAddProviderForDisplay(
		gdk.DisplayGetDefault(),
		provider,
		gtk.STYLE_PROVIDER_PRIORITY_APPLICATION,
	)
}

func (a *App) onActivate() {
	if a.window != nil {
		a.window.Present()
		return
	}
	adw.StyleManagerGetDefault().SetColorScheme(adw.ColorSchemeDefault)

	a.reloadLocal()
	a.buildWindow()
	a.renderFeed()
	a.window.Present()

	if a.currentAPI() == nil {
		a.showSettingsDialog(true)
		return
	}
	a.startRefresh()
}

func (a *App) currentAPI() *apiClient {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.api
}

func (a *App) currentConfig() Config {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.api == nil {
		return Config{}
	}
	return Config{URL: a.api.baseURL, Token: a.api.token}
}

func (a *App) setConfig(cfg Config) {
	a.mu.Lock()
	a.api = newAPIClient(cfg)
	a.mu.Unlock()
}

func (a *App) showToast(text string) {
	if a.toast == nil {
		return
	}
	toast := adw.NewToast(text)
	toast.SetTimeout(3)
	a.toast.AddToast(toast)
}

func (a *App) buildWindow() {
	installCSS()

	a.window = adw.NewApplicationWindow(&a.application.Application)
	a.window.SetTitle("memosSL")
	a.window.SetDefaultSize(760, 820)
	a.window.SetIconName("accessories-text-editor-symbolic")

	a.toast = adw.NewToastOverlay()
	toolbar := adw.NewToolbarView()
	header := adw.NewHeaderBar()

	a.refreshBtn = gtk.NewButtonFromIconName("view-refresh-symbolic")
	a.refreshBtn.SetTooltipText("Refresh")
	a.refreshBtn.AddCSSClass("flat")
	a.refreshBtn.ConnectClicked(func() { a.startRefresh() })
	header.PackStart(a.refreshBtn)

	a.spinner = gtk.NewSpinner()
	a.spinner.SetVisible(false)
	header.PackStart(a.spinner)

	a.searchToggle = gtk.NewToggleButton()
	a.searchToggle.SetIconName("system-search-symbolic")
	a.searchToggle.SetTooltipText("Search")
	a.searchToggle.AddCSSClass("flat")
	a.searchToggle.ConnectToggled(func() {
		active := a.searchToggle.Active()
		a.searchBar.SetSearchMode(active)
		if active {
			a.searchEntry.GrabFocus()
		}
	})
	header.PackEnd(a.searchToggle)

	settingsBtn := gtk.NewButtonFromIconName("emblem-system-symbolic")
	settingsBtn.SetTooltipText("Settings")
	settingsBtn.AddCSSClass("flat")
	settingsBtn.ConnectClicked(func() { a.showSettingsDialog(false) })
	header.PackEnd(settingsBtn)

	toolbar.AddTopBar(header)

	a.searchBar = gtk.NewSearchBar()
	a.searchBar.SetSearchMode(false)
	a.searchEntry = gtk.NewSearchEntry()
	a.searchEntry.SetPlaceholderText("Search notes or #tags")
	a.searchEntry.ConnectSearchChanged(func() {
		a.searchQuery = strings.TrimSpace(a.searchEntry.Text())
		a.renderFeed()
	})
	a.searchEntry.ConnectStopSearch(func() {
		a.searchToggle.SetActive(false)
		a.searchBar.SetSearchMode(false)
		a.searchEntry.SetText("")
		a.searchQuery = ""
		a.renderFeed()
	})
	a.searchBar.SetChild(a.searchEntry)
	a.searchBar.SetKeyCaptureWidget(a.window)

	outer := gtk.NewBox(gtk.OrientationVertical, 0)
	outer.Append(a.searchBar)

	scrolled := gtk.NewScrolledWindow()
	scrolled.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scrolled.SetHExpand(true)
	scrolled.SetVExpand(true)

	clamp := adw.NewClamp()
	clamp.SetMaximumSize(680)
	clamp.SetTighteningThreshold(600)

	feedBox := gtk.NewBox(gtk.OrientationVertical, 12)
	feedBox.SetMarginTop(12)
	feedBox.SetMarginBottom(12)
	feedBox.SetMarginStart(12)
	feedBox.SetMarginEnd(12)

	// Composer card.
	composerCard := gtk.NewBox(gtk.OrientationVertical, 8)
	composerCard.AddCSSClass("card")

	a.composer = gtk.NewTextView()
	a.composer.SetWrapMode(gtk.WrapWordChar)
	a.composer.SetTopMargin(10)
	a.composer.SetBottomMargin(10)
	a.composer.SetLeftMargin(10)
	a.composer.SetRightMargin(10)
	a.composer.SetAcceptsTab(false)
	a.composer.SetTooltipText("Write a note... (Ctrl+Enter to post)")

	composerKey := gtk.NewEventControllerKey()
	composerKey.ConnectKeyPressed(func(keyval, keycode uint, state gdk.ModifierType) bool {
		if keyval == gdk.KEY_Return && state&gdk.ControlMask != 0 {
			a.submitMemo()
			return true
		}
		return false
	})
	a.composer.AddController(composerKey)

	composerScroll := gtk.NewScrolledWindow()
	composerScroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	composerScroll.SetMinContentHeight(72)
	composerScroll.SetMaxContentHeight(180)
	composerScroll.SetChild(a.composer)
	composerCard.Append(composerScroll)

	composerBar := gtk.NewBox(gtk.OrientationHorizontal, 8)
	composerBar.SetMarginStart(10)
	composerBar.SetMarginEnd(10)
	composerBar.SetMarginBottom(10)

	a.visibility = gtk.NewDropDownFromStrings([]string{"Private", "Protected", "Public"})
	a.visibility.SetTooltipText("Visibility")
	a.visibility.SetSelected(0)
	composerBar.Append(a.visibility)

	composerSpacer := gtk.NewBox(gtk.OrientationHorizontal, 0)
	composerSpacer.SetHExpand(true)
	composerBar.Append(composerSpacer)

	a.postBtn = gtk.NewButton()
	a.postBtn.SetLabel("Post")
	a.postBtn.AddCSSClass("suggested-action")
	a.postBtn.ConnectClicked(func() { a.submitMemo() })
	composerBar.Append(a.postBtn)

	composerCard.Append(composerBar)
	feedBox.Append(composerCard)

	// Feed.
	a.feedList = gtk.NewListBox()
	a.feedList.AddCSSClass("boxed-list")
	a.feedList.SetSelectionMode(gtk.SelectionNone)
	a.feedList.SetShowSeparators(false)

	a.placeholder = gtk.NewLabel("No memos yet. Write one above.")
	a.placeholder.AddCSSClass("dim-label")
	a.placeholder.SetMarginTop(24)
	a.placeholder.SetMarginBottom(24)
	a.feedList.SetPlaceholder(a.placeholder)
	feedBox.Append(a.feedList)

	a.loadMoreBtn = gtk.NewButton()
	a.loadMoreBtn.SetLabel("Load More")
	a.loadMoreBtn.SetHAlign(gtk.AlignCenter)
	a.loadMoreBtn.SetVisible(false)
	a.loadMoreBtn.ConnectClicked(func() { a.loadMore() })
	feedBox.Append(a.loadMoreBtn)

	clamp.SetChild(feedBox)
	scrolled.SetChild(clamp)
	outer.Append(scrolled)
	toolbar.SetContent(outer)
	a.toast.SetChild(toolbar)
	a.window.SetContent(a.toast)

	a.installActions()
}

func (a *App) installActions() {
	a.actionGroup = gio.NewSimpleActionGroup()

	copyAction := gio.NewSimpleAction("copy", glib.NewVariantType("s"))
	copyAction.ConnectActivate(func(param *glib.Variant) {
		if param == nil {
			return
		}
		memo, ok := a.findMemo(param.String())
		if !ok {
			return
		}
		gdk.DisplayGetDefault().Clipboard().SetText(memo.Content)
		a.showToast("Copied")
	})
	a.actionGroup.Insert(copyAction)

	editAction := gio.NewSimpleAction("edit", glib.NewVariantType("s"))
	editAction.ConnectActivate(func(param *glib.Variant) {
		if param == nil {
			return
		}
		if memo, ok := a.findMemo(param.String()); ok {
			a.showEditDialog(memo)
		}
	})
	a.actionGroup.Insert(editAction)

	archiveAction := gio.NewSimpleAction("archive", glib.NewVariantType("s"))
	archiveAction.ConnectActivate(func(param *glib.Variant) {
		if param == nil {
			return
		}
		if memo, ok := a.findMemo(param.String()); ok {
			a.archiveMemo(memo)
		}
	})
	a.actionGroup.Insert(archiveAction)

	deleteAction := gio.NewSimpleAction("delete", glib.NewVariantType("s"))
	deleteAction.ConnectActivate(func(param *glib.Variant) {
		if param == nil {
			return
		}
		if memo, ok := a.findMemo(param.String()); ok {
			a.confirmDelete(memo)
		}
	})
	a.actionGroup.Insert(deleteAction)

	discardAction := gio.NewSimpleAction("discard", glib.NewVariantType("s"))
	discardAction.ConnectActivate(func(param *glib.Variant) {
		if param == nil {
			return
		}
		if memo, ok := a.findMemo(param.String()); ok && memo.Pending {
			a.discardPending(memo)
		}
	})
	a.actionGroup.Insert(discardAction)

	a.window.InsertActionGroup("win", a.actionGroup)
}

func (a *App) findMemo(id string) (Memo, bool) {
	for _, memo := range a.memos {
		if memo.ID == id {
			return memo, true
		}
	}
	return Memo{}, false
}

func (a *App) reloadLocal() {
	if a.db == nil {
		return
	}
	cached, err := a.db.LoadMemos()
	if err != nil {
		log.Printf("load cache: %v", err)
		return
	}
	pending, err := a.db.ListPending()
	if err != nil {
		log.Printf("load pending: %v", err)
	}

	memos := make([]Memo, 0, len(cached)+len(pending))
	for _, item := range pending {
		memos = append(memos, Memo{
			ID:         fmt.Sprintf("pending-%d", item.ID),
			Content:    item.Content,
			Visibility: item.Visibility,
			State:      "NORMAL",
			CreateTime: item.CreatedAt,
			UpdateTime: item.CreatedAt,
			Pending:    true,
			PendingID:  item.ID,
		})
	}
	memos = append(memos, cached...)
	sort.SliceStable(memos, func(i, j int) bool {
		return memos[i].CreateTime.After(memos[j].CreateTime)
	})
	a.memos = memos
}

func (a *App) renderFeed() {
	if a.feedList == nil {
		return
	}
	a.feedList.RemoveAll()

	query := strings.ToLower(a.searchQuery)
	shown := 0
	for _, memo := range a.memos {
		if memo.State == "ARCHIVED" {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(memo.Content), query) {
			continue
		}
		a.feedList.Append(a.buildMemoRow(memo))
		shown++
	}

	if shown == 0 {
		if query != "" {
			a.placeholder.SetLabel("No matching memos.")
		} else {
			a.placeholder.SetLabel("No memos yet. Write one above.")
		}
	}
	a.loadMoreBtn.SetVisible(a.nextPageToken != "" && query == "")
}

func (a *App) buildMemoRow(memo Memo) *gtk.ListBoxRow {
	row := gtk.NewListBoxRow()
	row.SetSelectable(false)
	row.SetActivatable(false)

	box := gtk.NewBox(gtk.OrientationVertical, 6)
	box.SetHExpand(true)
	box.SetMarginTop(12)
	box.SetMarginBottom(12)
	box.SetMarginStart(12)
	box.SetMarginEnd(12)

	header := gtk.NewBox(gtk.OrientationHorizontal, 8)

	timestamp := gtk.NewLabel(formatTimestamp(memo.CreateTime))
	timestamp.AddCSSClass("dim-label")
	timestamp.AddCSSClass("caption")
	header.Append(timestamp)

	badge := gtk.NewLabel(visibilityLabel(memo.Visibility))
	badge.AddCSSClass("visibility-badge")
	header.Append(badge)

	if memo.Pending {
		pendingBadge := gtk.NewLabel("Pending sync")
		pendingBadge.AddCSSClass("pending-badge")
		header.Append(pendingBadge)
	}

	spacer := gtk.NewBox(gtk.OrientationHorizontal, 0)
	spacer.SetHExpand(true)
	header.Append(spacer)

	if menuBtn := a.newMemoMenuButton(memo); menuBtn != nil {
		header.Append(menuBtn)
	}
	box.Append(header)

	body := gtk.NewLabel("")
	body.SetUseMarkup(true)
	body.SetMarkup(markdownToPango(memo.Content))
	body.SetWrap(true)
	body.SetWrapMode(pango.WrapWordChar)
	body.SetSelectable(true)
	body.SetXAlign(0)
	body.SetHAlign(gtk.AlignFill)
	body.SetHExpand(true)
	body.ConnectActivateLink(func(uri string) bool {
		if strings.HasPrefix(uri, "tag:") {
			tag := "#" + strings.TrimPrefix(uri, "tag:")
			a.searchToggle.SetActive(true)
			a.searchBar.SetSearchMode(true)
			a.searchEntry.SetText(tag)
			a.searchEntry.GrabFocus()
			return true
		}
		if strings.HasPrefix(uri, "http://") || strings.HasPrefix(uri, "https://") || strings.HasPrefix(uri, "mailto:") {
			gtk.ShowURI(&a.window.Window, uri, 0)
			return true
		}
		return false
	})
	box.Append(body)

	row.SetChild(box)
	return row
}

func (a *App) newMemoMenuButton(memo Memo) *gtk.MenuButton {
	menu := gio.NewMenu()
	appendMenuItem(menu, "Copy Content", "win.copy", memo.ID)
	if memo.Pending {
		appendMenuItem(menu, "Discard", "win.discard", memo.ID)
	} else {
		appendMenuItem(menu, "Edit", "win.edit", memo.ID)
		appendMenuItem(menu, "Archive", "win.archive", memo.ID)
		appendMenuItem(menu, "Delete", "win.delete", memo.ID)
	}

	popover := gtk.NewPopoverMenuFromModel(menu)
	button := gtk.NewMenuButton()
	button.SetIconName("view-more-symbolic")
	button.SetTooltipText("Note actions")
	button.AddCSSClass("flat")
	button.SetPopover(&popover.Popover)
	return button
}

func appendMenuItem(menu *gio.Menu, label, action, target string) {
	item := gio.NewMenuItem(label, "")
	item.SetActionAndTargetValue(action, glib.NewVariantString(target))
	menu.AppendItem(item)
}

func (a *App) startRefresh() {
	if a.refreshing {
		return
	}
	api := a.currentAPI()
	if api == nil {
		a.showSettingsDialog(true)
		return
	}
	a.refreshing = true
	a.refreshBtn.SetSensitive(false)
	a.spinner.SetVisible(true)
	a.spinner.Start()
	go a.refreshAsync(api)
}

func (a *App) finishRefresh() {
	a.refreshing = false
	a.refreshBtn.SetSensitive(true)
	a.spinner.Stop()
	a.spinner.SetVisible(false)
}

func (a *App) refreshAsync(api *apiClient) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	synced := 0
	if a.db != nil {
		pending, err := a.db.ListPending()
		if err != nil {
			log.Printf("list pending: %v", err)
		}
		for _, item := range pending {
			memo, err := api.CreateMemo(ctx, item.Content, item.Visibility)
			if err != nil {
				log.Printf("sync pending #%d: %v", item.ID, err)
				if isOffline(err) {
					break
				}
				continue
			}
			if err := a.db.DeletePending(item.ID); err != nil {
				log.Printf("delete pending #%d: %v", item.ID, err)
			}
			if err := a.db.UpsertMemo(memo); err != nil {
				log.Printf("cache synced memo: %v", err)
			}
			synced++
		}
	}

	memos, nextToken, err := api.ListMemos(ctx, "")
	if err != nil {
		log.Printf("refresh: %v", err)
		msg := "Offline - showing cached notes"
		if !isOffline(err) {
			msg = "Refresh failed: " + err.Error()
		}
		glib.IdleAdd(func() {
			a.reloadLocal()
			a.renderFeed()
			a.finishRefresh()
			a.showToast(msg)
		})
		return
	}

	if a.db != nil {
		if err := a.db.ReplaceMemos(memos); err != nil {
			log.Printf("cache memos: %v", err)
		}
	}

	glib.IdleAdd(func() {
		a.nextPageToken = nextToken
		a.reloadLocal()
		a.renderFeed()
		a.finishRefresh()
		if synced > 0 {
			a.showToast(fmt.Sprintf("Synced %d pending note(s)", synced))
		}
	})
}

func (a *App) loadMore() {
	if a.loadingMore || a.nextPageToken == "" {
		return
	}
	api := a.currentAPI()
	if api == nil {
		return
	}
	a.loadingMore = true
	a.loadMoreBtn.SetSensitive(false)
	token := a.nextPageToken

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()

		memos, nextToken, err := api.ListMemos(ctx, token)
		if err != nil {
			log.Printf("load more: %v", err)
			glib.IdleAdd(func() {
				a.loadingMore = false
				a.loadMoreBtn.SetSensitive(true)
				a.showToast("Load more failed: " + err.Error())
			})
			return
		}
		if a.db != nil {
			if err := a.db.UpsertMemos(memos); err != nil {
				log.Printf("cache memos: %v", err)
			}
		}
		glib.IdleAdd(func() {
			a.loadingMore = false
			a.loadMoreBtn.SetSensitive(true)
			a.nextPageToken = nextToken
			a.reloadLocal()
			a.renderFeed()
		})
	}()
}

func (a *App) submitMemo() {
	if a.posting {
		return
	}
	buf := a.composer.Buffer()
	content := strings.TrimSpace(buf.Text(buf.StartIter(), buf.EndIter(), true))
	if content == "" {
		a.showToast("Write something first")
		return
	}

	visibility := "PRIVATE"
	switch a.visibility.Selected() {
	case 1:
		visibility = "PROTECTED"
	case 2:
		visibility = "PUBLIC"
	}

	api := a.currentAPI()
	if api == nil {
		a.showSettingsDialog(true)
		return
	}

	a.posting = true
	a.postBtn.SetSensitive(false)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()

		memo, err := api.CreateMemo(ctx, content, visibility)
		if err != nil {
			if isOffline(err) {
				if a.db != nil {
					if _, dbErr := a.db.AddPending(content, visibility, time.Now()); dbErr != nil {
						log.Printf("queue offline memo: %v", dbErr)
						glib.IdleAdd(func() {
							a.finishPost()
							a.showToast("Offline and could not queue note")
						})
						return
					}
					glib.IdleAdd(func() {
						a.finishPost()
						a.composer.Buffer().SetText("")
						a.reloadLocal()
						a.renderFeed()
						a.showToast("Offline - queued for sync")
					})
					return
				}
				glib.IdleAdd(func() {
					a.finishPost()
					a.showToast("Offline - note was not saved")
				})
				return
			}
			log.Printf("create memo: %v", err)
			glib.IdleAdd(func() {
				a.finishPost()
				a.showToast("Could not post: " + err.Error())
			})
			return
		}

		if a.db != nil {
			if err := a.db.UpsertMemo(memo); err != nil {
				log.Printf("cache memo: %v", err)
			}
		}
		glib.IdleAdd(func() {
			a.finishPost()
			a.composer.Buffer().SetText("")
			a.reloadLocal()
			a.renderFeed()
			a.showToast("Saved")
		})
	}()
}

func (a *App) finishPost() {
	a.posting = false
	a.postBtn.SetSensitive(true)
}

func (a *App) showEditDialog(memo Memo) {
	if memo.Pending {
		a.showToast("Pending notes sync before editing")
		return
	}

	dialog := adw.NewDialog()
	dialog.SetTitle("Edit Memo")
	dialog.SetContentWidth(520)
	dialog.SetContentHeight(360)

	toolbar := adw.NewToolbarView()
	header := adw.NewHeaderBar()
	header.SetShowTitle(true)
	title := gtk.NewLabel("Edit Memo")
	header.SetTitleWidget(title)

	cancelBtn := gtk.NewButton()
	cancelBtn.SetLabel("Cancel")
	cancelBtn.AddCSSClass("flat")
	cancelBtn.ConnectClicked(func() { dialog.Close() })
	header.PackStart(cancelBtn)

	saveBtn := gtk.NewButton()
	saveBtn.SetLabel("Save")
	saveBtn.AddCSSClass("suggested-action")
	header.PackEnd(saveBtn)

	body := gtk.NewBox(gtk.OrientationVertical, 0)
	body.SetVExpand(true)
	body.SetMarginTop(12)
	body.SetMarginBottom(12)
	body.SetMarginStart(12)
	body.SetMarginEnd(12)

	editView := gtk.NewTextView()
	editView.SetWrapMode(gtk.WrapWordChar)
	editView.SetTopMargin(10)
	editView.SetBottomMargin(10)
	editView.SetLeftMargin(10)
	editView.SetRightMargin(10)
	editView.SetAcceptsTab(false)
	editView.Buffer().SetText(memo.Content)

	scrolled := gtk.NewScrolledWindow()
	scrolled.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scrolled.SetVExpand(true)
	scrolled.AddCSSClass("card")
	scrolled.SetChild(editView)
	body.Append(scrolled)

	toolbar.AddTopBar(header)
	toolbar.SetContent(body)
	dialog.SetChild(toolbar)

	saveBtn.ConnectClicked(func() {
		buf := editView.Buffer()
		content := strings.TrimSpace(buf.Text(buf.StartIter(), buf.EndIter(), true))
		if content == "" {
			a.showToast("Memo cannot be empty")
			return
		}
		api := a.currentAPI()
		if api == nil {
			a.showSettingsDialog(true)
			return
		}
		saveBtn.SetSensitive(false)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()

			if err := api.UpdateMemo(ctx, memo.ID, content); err != nil {
				log.Printf("update memo %s: %v", memo.ID, err)
				glib.IdleAdd(func() {
					saveBtn.SetSensitive(true)
					a.showToast("Update failed: " + err.Error())
				})
				return
			}
			updated := memo
			updated.Content = content
			updated.UpdateTime = time.Now()
			if a.db != nil {
				if err := a.db.UpsertMemo(updated); err != nil {
					log.Printf("cache memo: %v", err)
				}
			}
			glib.IdleAdd(func() {
				dialog.Close()
				a.reloadLocal()
				a.renderFeed()
				a.showToast("Saved")
			})
		}()
	})

	dialog.Present(a.window)
}

func (a *App) archiveMemo(memo Memo) {
	if memo.Pending {
		return
	}
	api := a.currentAPI()
	if api == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()

		if err := api.ArchiveMemo(ctx, memo.ID); err != nil {
			log.Printf("archive memo %s: %v", memo.ID, err)
			glib.IdleAdd(func() { a.showToast("Archive failed: " + err.Error()) })
			return
		}
		updated := memo
		updated.State = "ARCHIVED"
		if a.db != nil {
			if err := a.db.UpsertMemo(updated); err != nil {
				log.Printf("cache archived memo: %v", err)
			}
		}
		glib.IdleAdd(func() {
			a.reloadLocal()
			a.renderFeed()
			a.showToast("Archived")
		})
	}()
}

func (a *App) confirmDelete(memo Memo) {
	dialog := adw.NewAlertDialog("Delete memo?", "This action cannot be undone.")
	dialog.AddResponse("cancel", "Cancel")
	dialog.AddResponse("delete", "Delete")
	dialog.SetResponseAppearance("delete", adw.ResponseDestructive)
	dialog.SetDefaultResponse("cancel")
	dialog.SetCloseResponse("cancel")

	dialog.Choose(context.Background(), a.window, func(result gio.AsyncResulter) {
		if dialog.ChooseFinish(result) != "delete" {
			return
		}
		api := a.currentAPI()
		if api == nil {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()

			if err := api.DeleteMemo(ctx, memo.ID); err != nil {
				log.Printf("delete memo %s: %v", memo.ID, err)
				glib.IdleAdd(func() { a.showToast("Delete failed: " + err.Error()) })
				return
			}
			if a.db != nil {
				if err := a.db.DeleteMemo(memo.ID); err != nil {
					log.Printf("cache delete: %v", err)
				}
			}
			glib.IdleAdd(func() {
				a.reloadLocal()
				a.renderFeed()
				a.showToast("Deleted")
			})
		}()
	})
}

func (a *App) discardPending(memo Memo) {
	if a.db == nil {
		return
	}
	if err := a.db.DeletePending(memo.PendingID); err != nil {
		log.Printf("discard pending #%d: %v", memo.PendingID, err)
		a.showToast("Could not discard pending note")
		return
	}
	a.reloadLocal()
	a.renderFeed()
	a.showToast("Discarded")
}

func (a *App) showSettingsDialog(firstRun bool) {
	cfg := a.currentConfig()

	dialog := adw.NewDialog()
	dialog.SetContentWidth(460)
	dialog.SetContentHeight(370)
	titleText := "Settings"
	if firstRun {
		titleText = "Connect to Memos"
	}
	dialog.SetTitle(titleText)

	toolbar := adw.NewToolbarView()
	header := adw.NewHeaderBar()
	header.SetShowTitle(true)
	header.SetTitleWidget(gtk.NewLabel(titleText))
	toolbar.AddTopBar(header)

	body := gtk.NewBox(gtk.OrientationVertical, 10)
	body.SetVExpand(true)
	body.SetMarginTop(18)
	body.SetMarginBottom(18)
	body.SetMarginStart(18)
	body.SetMarginEnd(18)

	urlLabel := gtk.NewLabel("Server URL")
	urlLabel.SetXAlign(0)
	urlLabel.AddCSSClass("dim-label")
	body.Append(urlLabel)

	urlEntry := gtk.NewEntry()
	urlEntry.SetPlaceholderText("https://memos.example.com")
	urlEntry.SetText(cfg.URL)
	urlEntry.SetHExpand(true)
	body.Append(urlEntry)

	tokenLabel := gtk.NewLabel("Personal access token")
	tokenLabel.SetXAlign(0)
	tokenLabel.AddCSSClass("dim-label")
	body.Append(tokenLabel)

	tokenEntry := gtk.NewPasswordEntry()
	tokenEntry.SetShowPeekIcon(true)
	tokenEntry.SetText(cfg.Token)
	tokenEntry.SetHExpand(true)
	body.Append(tokenEntry)

	hint := gtk.NewLabel("Stored in ~/.config/gtk-memos/config.json with mode 600.")
	hint.SetXAlign(0)
	hint.SetWrap(true)
	hint.AddCSSClass("caption")
	hint.AddCSSClass("dim-label")
	body.Append(hint)

	status := gtk.NewLabel("")
	status.SetXAlign(0)
	status.SetWrap(true)
	status.SetHExpand(true)
	body.Append(status)

	buttons := gtk.NewBox(gtk.OrientationHorizontal, 8)
	buttonSpacer := gtk.NewBox(gtk.OrientationHorizontal, 0)
	buttonSpacer.SetHExpand(true)
	buttons.Append(buttonSpacer)

	testBtn := gtk.NewButton()
	testBtn.SetLabel("Test Connection")
	buttons.Append(testBtn)

	saveBtn := gtk.NewButton()
	saveBtn.SetLabel("Save")
	saveBtn.AddCSSClass("suggested-action")
	buttons.Append(saveBtn)
	body.Append(buttons)

	toolbar.SetContent(body)
	dialog.SetChild(toolbar)

	closed := false
	dialog.ConnectClosed(func() { closed = true })

	enteredConfig := func() Config {
		return Config{
			URL:   strings.TrimRight(strings.TrimSpace(urlEntry.Text()), "/"),
			Token: strings.TrimSpace(tokenEntry.Text()),
		}
	}

	testBtn.ConnectClicked(func() {
		testCfg := enteredConfig()
		if err := validateConfig(testCfg); err != nil {
			status.SetLabel(err.Error())
			return
		}
		testBtn.SetSensitive(false)
		status.SetLabel("Testing connection...")
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			err := newAPIClient(testCfg).Test(ctx)
			glib.IdleAdd(func() {
				if closed {
					return
				}
				testBtn.SetSensitive(true)
				if err != nil {
					status.SetLabel("Connection failed: " + err.Error())
					return
				}
				status.SetLabel("Connection successful")
			})
		}()
	})

	saveBtn.ConnectClicked(func() {
		newCfg := enteredConfig()
		if err := validateConfig(newCfg); err != nil {
			status.SetLabel(err.Error())
			return
		}
		if err := saveConfig(newCfg); err != nil {
			log.Printf("save config: %v", err)
			status.SetLabel("Could not save settings")
			return
		}
		a.setConfig(newCfg)
		dialog.Close()
		a.showToast("Settings saved")
		a.startRefresh()
	})

	dialog.Present(a.window)
}

func visibilityLabel(visibility string) string {
	switch strings.ToUpper(visibility) {
	case "PUBLIC":
		return "Public"
	case "PROTECTED":
		return "Protected"
	default:
		return "Private"
	}
}

func formatTimestamp(t time.Time) string {
	if t.IsZero() {
		return "Unknown time"
	}
	now := time.Now()
	delta := now.Sub(t)
	if delta < 0 {
		delta = 0
	}
	switch {
	case delta < time.Minute:
		return "just now"
	case delta < time.Hour:
		return fmt.Sprintf("%d min ago", int(delta.Minutes()))
	case delta < 24*time.Hour:
		return fmt.Sprintf("%d h ago", int(delta.Hours()))
	case delta < 7*24*time.Hour:
		return fmt.Sprintf("%d d ago", int(delta.Hours()/24))
	default:
		local := t.Local()
		if local.Year() == now.Year() {
			return local.Format("Jan 2, 15:04")
		}
		return local.Format("Jan 2, 2006")
	}
}

var (
	reCode   = regexp.MustCompile("`([^`]+)`")
	reLink   = regexp.MustCompile(`\[([^\]]+)\]\(([^)\s]+)\)`)
	reURL    = regexp.MustCompile(`https?://[^\s<]+`)
	reStrike = regexp.MustCompile(`~~([^~]+)~~`)
	reBold   = regexp.MustCompile(`\*\*([^*]+)\*\*|__([^_]+)__`)
	reItalic = regexp.MustCompile(`\*([^*\n]+)\*|_([^_\n]+)_`)
	reTag    = regexp.MustCompile(`(^|[^A-Za-z0-9_#])#([A-Za-z0-9_/-]+)`)
)

func pangoEscape(text string) string {
	replacer := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
	)
	return replacer.Replace(text)
}

func safeURL(url string) string {
	lower := strings.ToLower(url)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "mailto:") {
		return url
	}
	return "#"
}

// markdownToPango converts basic Markdown (bold, italic, code, links, tags) to Pango markup.
func markdownToPango(source string) string {
	escaped := pangoEscape(source)

	tokens := make([]string, 0)
	addToken := func(value string) string {
		tokens = append(tokens, value)
		return fmt.Sprintf("\x00%d\x00", len(tokens)-1)
	}

	escaped = reCode.ReplaceAllStringFunc(escaped, func(match string) string {
		inner := match[1 : len(match)-1]
		return addToken("<tt>" + inner + "</tt>")
	})

	escaped = reLink.ReplaceAllStringFunc(escaped, func(match string) string {
		parts := reLink.FindStringSubmatch(match)
		if parts == nil {
			return match
		}
		label := parts[1]
		href := safeURL(parts[2])
		return addToken(`<a href="` + href + `">` + label + `</a>`)
	})

	escaped = reURL.ReplaceAllStringFunc(escaped, func(match string) string {
		url := match
		trail := ""
		for len(url) > 0 {
			last := url[len(url)-1]
			if last == '.' || last == ',' || last == ';' || last == ':' || last == ')' || last == ']' || last == '}' {
				trail = string(last) + trail
				url = url[:len(url)-1]
				continue
			}
			break
		}
		if url == "" {
			return match
		}
		return addToken(`<a href="`+safeURL(url)+`">`+url+`</a>`) + trail
	})

	escaped = reStrike.ReplaceAllString(escaped, "<s>$1</s>")
	escaped = reBold.ReplaceAllString(escaped, "<b>$1$2</b>")
	escaped = reItalic.ReplaceAllString(escaped, "<i>$1$2</i>")

	escaped = reTag.ReplaceAllStringFunc(escaped, func(match string) string {
		parts := reTag.FindStringSubmatch(match)
		if parts == nil {
			return match
		}
		prefix := parts[1]
		tag := parts[2]
		return prefix + `<a href="tag:` + tag + `">#` + tag + `</a>`
	})

	for i := len(tokens) - 1; i >= 0; i-- {
		escaped = strings.ReplaceAll(escaped, fmt.Sprintf("\x00%d\x00", i), tokens[i])
	}
	return escaped
}
