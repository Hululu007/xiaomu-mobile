// The dock is four icon tabs in a glass capsule plus a detached search
// circle. A finger tracks the page directly. The release is SwiftUI's
// smooth spring, shared by the page, thumb and icon color. A press
// compresses to 0.96 and deepens, then releases with a small overshoot.
package main

import (
	"math"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	dockPressScale = 0.96
	// dockRubber is UIKit's rubber-band coefficient. A pull of x pages
	// shows (1 − 1/(x·c + 1)) pages and never reaches a full page.
	dockRubber = 0.55
	// dockDecel is UIScrollView's fast rate, the one paging uses: the
	// fraction of speed kept each millisecond.
	dockDecel = 0.99
	// pageMountSlop keeps a settled spring, which stops within 0.001 of
	// its page, from leaving the neighbor mounted.
	pageMountSlop = 0.02
	// smoothPeriod is SwiftUI's smooth spring: undamped period 0.5s, no bounce.
	smoothPeriod = 0.5
)

var (
	// Page, thumb and icon color share SwiftUI's smooth spring: mass 1,
	// stiffness ω², damping 2ω, ω = 2π/0.5. A flick keeps its speed and
	// settles without sliding past the page.
	dockSpring     = smoothSpring(smoothPeriod)
	pressInSpring  = ui.SpringOptions{Stiffness: 700, Damping: 50}
	pressOutSpring = ui.SpringOptions{Stiffness: 380, Damping: 12}
)

func smoothSpring(period float64) ui.SpringOptions {
	w := 2 * math.Pi / period
	return ui.SpringOptions{Stiffness: w * w, Damping: 2 * w}
}

// prepareDockMotion makes the page and press springs for this view.
// view re-runs on a language change and disposes the previous ones, so
// they are made again rather than reused.
func (s *shell) prepareDockMotion() {
	idx := s.dockIndex(s.tab)
	if idx < 0 {
		idx = s.dockIndex(s.returnTab)
	}
	if idx < 0 {
		idx = 0
	}
	s.pageGoal = ui.NewSignal(idx)
	s.pageAt = ui.NewAnimated(float32(idx), ui.Animation{Spring: dockSpring})
	for i := range s.pressScale {
		s.pressScale[i] = ui.NewAnimated(1, ui.Animation{Spring: pressOutSpring})
	}
	over := len(s.private.servers) > 0 && s.tab == tabSettings
	s.settingsOver = ui.NewSignal(over)
	if over && s.dockIndex(s.returnTab) < 0 {
		s.returnTab = tabHome
	}
}

// reconcileDock follows a tab changed outside a gesture, such as a data
// refresh. A drag in progress is left alone. It runs from refresh, not
// from a build, because it writes signals.
func (s *shell) reconcileDock() {
	if s.pageAt == nil || s.dragOn {
		return
	}
	over := len(s.private.servers) > 0 && s.tab == tabSettings
	if over && !s.settingsOver.Peek() {
		if s.dockIndex(s.returnTab) < 0 {
			s.returnTab = tabHome
		}
		s.settingsOver.Set(true)
		if i := s.dockIndex(s.returnTab); i >= 0 {
			s.pageGoal.Set(i)
			s.pageAt.Jump(float32(i))
		}
		return
	}
	if s.settingsOver.Peek() != over {
		s.settingsOver.Set(over)
	}
	idx := s.dockIndex(s.tab)
	if idx < 0 || s.pageGoal.Peek() == idx {
		return
	}
	s.pageGoal.Set(idx)
	s.pageAt.Jump(float32(idx))
}

// dockTabs is the capsule's four destinations. Search is never one of
// them. With a media server, settings leaves the capsule for the header.
func (s *shell) dockTabs() []int {
	if len(s.private.servers) > 0 {
		return []int{tabHome, tabLibrary, tabLive, tabPrivate}
	}
	return []int{tabHome, tabLibrary, tabLive, tabSettings}
}

func (s *shell) dockIndex(tab int) int {
	for i, t := range s.dockTabs() {
		if t == tab {
			return i
		}
	}
	return -1
}

// selectTab moves the dock to tab. It does not refresh: rebuilding the
// pressed button would drop the pointer and leave the press spring at 0.96.
func (s *shell) selectTab(tab int) {
	if s.pageAt == nil {
		s.tab = tab
		s.dragOn = false
		return
	}
	if s.tab == tabHome && tab != tabHome {
		s.home.resumeRequest++
	}
	s.dragOn = false
	if s.settingsOver != nil && tab != tabSettings {
		s.settingsOver.Set(false)
	}
	s.tab = tab
	idx := s.dockIndex(tab)
	if idx < 0 {
		return
	}
	if s.pageGoal.Peek() == idx && abs32(s.pageAt.Peek()-float32(idx)) < 0.001 {
		return
	}
	s.pageGoal.Set(idx)
	s.pageAt.Set(float32(idx))
}

func (s *shell) openSettingsFromGear() {
	if s.tab != tabSettings {
		if s.tab == tabHome {
			s.home.resumeRequest++
		}
		s.returnTab = s.tab
	}
	s.tab = tabSettings
	if s.settingsOver != nil {
		s.settingsOver.Set(true)
	}
}

func (s *shell) pagingLocked() bool {
	if s.tab == tabSettings && (s.settings.sheet != setSheetNone || s.settings.panOpen || s.settings.aboutOpen || s.media != nil) {
		return true
	}
	return s.tab == tabLive && s.live.importOpen
}

func (s *shell) tabPager() {
	tabs := s.dockTabs()
	n := len(tabs)
	pager := ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Overflow(style.Clip))
	pager.DragAxis(style.Horizontal).OnPointer(func(ev ui.PointerEvent) {
		s.onPagerPointer(ev, pager.Bounds().W, tabs)
	})
	// Each page is laid out in the viewport and slid with a pose. A wide
	// track would leave every page but the first outside the window, so
	// a sentinel would never count as in view. The height is set in
	// pixels because a stretched absolute box does not give its children
	// a definite height, and the page scroll would grow with its content.
	pager.Children(func() {
		for i, tab := range tabs {
			i, tab := i, tab
			ui.Box().Key(tab).Style(
				style.Position(style.Absolute), style.Left(0), style.Top(0),
				style.Width(func() float32 { w, _ := s.pagerSize(); return w }),
				style.Height(func() float32 { _, h := s.pagerSize(); return h }),
				ui.LivePose(func() style.Transform {
					w, _ := s.pagerSize()
					return style.Transform{X: (float32(i) - s.pageAt.Get()) * w}
				}),
			).Children(func() {
				ui.Show(func() bool { return s.pageVisible(i, n) }, func() { s.mountTab(tab) })
			})
		}
	})
}

// pagerSize is the page column's content box: the window inside the safe
// area. The dock is absolute, so it does not shrink this box.
func (s *shell) pagerSize() (float32, float32) {
	c := ui.Current()
	in := c.SafeArea().Get()
	size := c.Size().Get()
	return size.Width - in.Left - in.Right, size.Height - in.Top - in.Bottom
}

func (s *shell) mountTab(tab int) {
	switch tab {
	case tabLibrary:
		s.libraryView()
	case tabPrivate:
		s.privateLibrary(&s.private)
	case tabLive:
		s.liveView()
	case tabSettings:
		s.settingsView()
	default:
		s.homeView()
	}
}

// pageVisible mounts the pages the slide still shows. At rest that is
// the current page only, so a neighbor's text is not in the tree.
func (s *shell) pageVisible(i, n int) bool {
	at := s.pageAt.Get()
	goal := float32(s.pageGoal.Get())
	lo, hi := at, goal
	if hi < lo {
		lo, hi = hi, lo
	}
	first := int(math.Floor(float64(lo + pageMountSlop)))
	last := int(math.Ceil(float64(hi - pageMountSlop)))
	if first < 0 {
		first = 0
	}
	if last > n-1 {
		last = n - 1
	}
	if last < first {
		return i == clampPage(int(math.Round(float64(at))), n)
	}
	return i >= first && i <= last
}

func (s *shell) onPagerPointer(ev ui.PointerEvent, width float32, tabs []int) {
	n := len(tabs)
	if n == 0 {
		return
	}
	switch ev.Kind {
	case ui.PointerPress:
		if ev.Button != 0 {
			return
		}
		s.dragOn = true
		s.dragLocked = s.pagingLocked()
		s.dragX = ev.Window.X
		s.dragPage = s.pageAt.Peek()
		s.dragBase = clampPage(int(math.Round(float64(s.dragPage))), n)
	case ui.PointerMove:
		if !s.dragOn || s.dragLocked || width <= 0 {
			return
		}
		page := s.dragPage - (ev.Window.X-s.dragX)/width
		s.pageAt.Jump(rubberPage(page, n))
	case ui.PointerRelease:
		s.finishPagerDrag(width, tabs, false)
	case ui.PointerCancel:
		s.finishPagerDrag(width, tabs, true)
	}
}

// finishPagerDrag lands on the page where the flick would come to rest.
// UIScrollView's fast deceleration usually reaches the next page; a very
// fast flick can skip one.
func (s *shell) finishPagerDrag(width float32, tabs []int, cancel bool) {
	if !s.dragOn {
		return
	}
	n := len(tabs)
	base := s.dragBase
	if cancel || s.dragLocked || width <= 0 || n == 0 {
		s.selectTab(tabs[clampPage(base, n)])
		return
	}
	rest := s.pageAt.Peek() + projectPages(s.pageAt.Velocity())
	dest := clampPage(int(math.Round(float64(rest))), n)
	s.selectTab(tabs[dest])
}

// projectPages is how far a flick coasts, in pages. Velocity is pages per
// second; the page width cancels. The rate is per millisecond, as in
// Designing Fluid Interfaces: (v/1000) · rate / (1 − rate).
func projectPages(v float32) float32 {
	return v / 1000 * dockDecel / (1 - dockDecel)
}

func rubberPage(page float32, n int) float32 {
	if n <= 1 {
		return 0
	}
	last := float32(n - 1)
	if page < 0 {
		return -rubberOver(-page)
	}
	if page > last {
		return last + rubberOver(page-last)
	}
	return page
}

func rubberOver(x float32) float32 {
	c := float32(dockRubber)
	return 1 - 1/(x*c+1)
}

func clampPage(i, n int) int {
	if n <= 0 {
		return 0
	}
	if i < 0 {
		return 0
	}
	if i > n-1 {
		return n - 1
	}
	return i
}

func (s *shell) dockHidden() bool {
	if ui.Current().SafeArea().Get().Bottom > 120 {
		return true
	}
	if s.tab == tabSettings && (s.settings.sheet != setSheetNone || s.settings.panOpen || s.settings.aboutOpen || s.media != nil) {
		return true
	}
	return s.tab == tabLive && s.live.importOpen
}

func (s *shell) dock() {
	if s.dockHidden() {
		return
	}
	insets := ui.Current().SafeArea().Get()
	ui.Row().Style(
		style.Position(style.Absolute),
		style.Left(max(20, insets.Left)), style.Right(max(20, insets.Right)), style.Bottom(10+insets.Bottom),
		style.Gap(10), style.Align(style.Center),
	).Children(func() {
		s.dockPill(s.dockTabs())
		s.dockSearch()
	})
}

func (s *shell) dockPill(tabs []int) {
	n := len(tabs)
	pill := ui.Box().Style(
		style.Grow(1), style.Basis(0), style.Height(56),
		style.Radius(999), style.Padding(6),
	).Role(ui.RoleTabList)
	liquidGlassChrome(pill).Children(func() {
		ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Overflow(style.Clip), style.Radius(22)).Children(func() {
			ui.Box().Style(
				style.Position(style.Absolute), style.Top(0), style.Bottom(0), style.Left(0),
				style.Width(style.Percent(100/float32(n))),
				style.Background(colAccentSft), style.Radius(999),
				ui.LivePose(func() style.Transform {
					return style.Transform{XPercent: s.pageAt.Get() * 100}
				}),
			)
			ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
				for i, tab := range tabs {
					s.dockTab(i, tab)
				}
			})
		})
	})
}

func (s *shell) dockTab(i, tab int) {
	cell := ui.Row().Key(tab).Style(
		style.Grow(1), style.Basis(0), style.Height(44),
		style.Align(style.Center), style.Justify(style.Center),
	).Role(ui.RoleTab).Label(shellTabs[tab].label).Checked(func() bool {
		return s.pageGoal.Get() == i
	})
	cell.OnPress(func(down bool) {
		if down {
			s.selectTab(tab)
		}
		s.press(i, down)
	})
	cell.Children(func() {
		face := ui.Row().Style(
			style.Width(36), style.Height(36), style.Radius(999), style.NoShrink(true),
			style.Align(style.Center), style.Justify(style.Center),
			ui.LivePose(ui.AnimatedPose{Scale: s.pressScale[i]}),
			style.Background(func() style.Color {
				return style.RGBA(0, 0, 0, 0.32*pressDepth(s.pressScale[i].Get()))
			}),
			style.Shadow(func() style.BoxShadow { return pressInset(s.pressScale[i].Get()) }),
		)
		face.Children(func() { s.dockTabIcon(i, tab) })
	})
}

func (s *shell) dockTabIcon(i, tab int) {
	icon := ui.Box().Style(style.Width(22), style.Height(22), style.NoShrink(true))
	icon.Draw(func(paint *ui.Painter, r ui.Rect) {
		var path ui.Path
		path.Cap(ui.RoundCap).Join(ui.RoundJoin)
		shellTabs[tab].icon(&path, r)
		paint.StrokePath(&path, 1.8*22/24, s.dockIconColor(i))
	})
	ui.Watch(func() float32 { return s.pageAt.Get() }, func(float32, float32) { icon.Repaint() })
}

func (s *shell) dockIconColor(i int) style.Color {
	t := 1 - abs32(s.pageAt.Peek()-float32(i))
	if t < 0 {
		t = 0
	}
	if t > 1 {
		t = 1
	}
	return colMuted.Mix(colAccent, t)
}

func (s *shell) dockSearch() {
	orb := ui.Box().Style(style.Width(56), style.Height(56), style.Radius(999), style.NoShrink(true)).
		Role(ui.RoleButton).Label("搜索")
	liquidGlassChrome(orb).Style(
		ui.LivePose(ui.AnimatedPose{Scale: s.pressScale[4]}),
		style.Shadow(func() style.BoxShadow { return pressInset(s.pressScale[4].Get()) }),
	)
	orb.OnPress(func(down bool) { s.press(4, down) })
	orb.OnClick(s.action(s.openSearch))
	orb.Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			iconBox(22, colText, iconSearch)
		})
	})
}

func (s *shell) press(i int, down bool) {
	scale := s.pressScale[i]
	if scale == nil {
		return
	}
	if down {
		scale.Animate(dockPressScale, ui.Animation{Spring: pressInSpring})
		return
	}
	scale.Animate(1, ui.Animation{Spring: pressOutSpring})
}

func pressDepth(scale float32) float32 {
	d := (1 - scale) / 0.04
	if d < 0 {
		return 0
	}
	if d > 1 {
		return 1
	}
	return d
}

func pressInset(scale float32) style.BoxShadow {
	d := pressDepth(scale)
	if d == 0 {
		return style.BoxShadow{}
	}
	return style.BoxShadow{
		Y:     1 + 2*d,
		Blur:  3 + 7*d,
		Color: style.RGBA(0, 0, 0, 0.28+0.4*d),
		Inset: true,
	}
}

// headerGear is the settings button that replaces the settings tab once
// a media server is configured. It is absent before that, on purpose.
func (s *shell) headerGear() {
	if len(s.private.servers) == 0 {
		return
	}
	hit := ui.Row().Style(
		style.Width(36), style.Height(36), style.NoShrink(true),
		style.Align(style.Center), style.Justify(style.Center),
	).Role(ui.RoleButton).Label("设置")
	hit.OnClick(s.action(s.openSettingsFromGear))
	hit.Children(func() { iconBox(20, colText, iconGear) })
}

// gearRow is a slim right-aligned settings button with no page title,
// so Find keeps hitting the tab of the same name.
func (s *shell) gearRow() {
	if len(s.private.servers) == 0 {
		return
	}
	ui.Row().Style(
		style.Width(style.Fill), style.Padding(4, 16), style.NoShrink(true),
		style.Align(style.Center), style.Justify(style.End),
	).Children(func() { s.headerGear() })
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}
