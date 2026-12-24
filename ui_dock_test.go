package main

import (
	"math"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/store"
)

func TestDockSpringsStayLocked(t *testing.T) {
	w := 2 * math.Pi / smoothPeriod
	for _, tc := range []struct {
		name string
		got  ui.SpringOptions
		k, c float64
	}{
		{"page", dockSpring, w * w, 2 * w},
		{"press in", pressInSpring, 700, 50},
		{"press out", pressOutSpring, 380, 12},
	} {
		if tc.got.Stiffness != tc.k || tc.got.Damping != tc.c || tc.got.Mass != 0 || tc.got.Duration != 0 || tc.got.Bounce != 0 {
			t.Errorf("%s spring = %+v, want stiffness %v damping %v and mass 1", tc.name, tc.got, tc.k, tc.c)
		}
	}
	if dockPressScale != 0.96 || dockRubber != 0.55 || dockDecel != 0.99 {
		t.Fatalf("press scale %v rubber %v decel %v", dockPressScale, dockRubber, dockDecel)
	}
	// One page past the end shows 1 − 1/(c+1), and a two-page pull still
	// stays short of a full extra page.
	c := float32(dockRubber)
	if got, want := rubberOver(1), 1-1/(c+1); got != want {
		t.Fatalf("rubber over one page = %v, want %v", got, want)
	}
	if rubberOver(2) >= 1 {
		t.Fatal("rubber band reached a full page")
	}
	// 1000 pages/second coasts (1000/1000)·0.99/0.01 pages.
	if got, want := projectPages(1000), float32(0.99/0.01); got != want {
		t.Fatalf("project = %v, want %v", got, want)
	}
}

func TestDockPressCompressesThenOvershoots(t *testing.T) {
	s := fakeShell()
	tt := ui.NewTester(s.view, 390, 844)
	tab, ok := tt.Find("主页")
	if !ok {
		t.Fatal("missing home tab")
	}
	p := tab.Center()
	tt.FingerDown(p)
	for range 20 {
		tt.Frame()
	}
	held := s.pressScale[0].Peek()
	if held > 0.97 || held < dockPressScale {
		t.Fatalf("a held press should rest near %.2f, scale %v", dockPressScale, held)
	}
	tt.FingerUp(p)
	peak := held
	for range 50 {
		tt.Frame()
		if v := s.pressScale[0].Peek(); v > peak {
			peak = v
		}
	}
	if peak < 1.01 {
		t.Fatalf("release should overshoot past 1, peak %v", peak)
	}
	if v := s.pressScale[0].Peek(); v < 0.99 || v > 1.01 {
		t.Fatalf("press should settle near 1, scale %v", v)
	}
}

func TestDockSearchOpensTheSearchPage(t *testing.T) {
	s := fakeShell()
	tt := ui.NewTester(s.view, 390, 844)
	if err := tt.Click("搜索"); err != nil || !s.search.open || !tt.HasText("热门搜索") {
		t.Fatalf("search orb did not open search: %v open=%v", err, s.search.open)
	}
	if tt.HasExactText("主页") {
		t.Fatal("the dock should leave while search is open")
	}
}

func TestDockSwipeChangesOnePageAndVerticalDoesNot(t *testing.T) {
	s := fakeShell()
	tt := ui.NewTester(s.view, 390, 844)
	tt.FingerDown(ui.Point{X: 300, Y: 420})
	tt.FingerMove(ui.Point{X: 40, Y: 420})
	tt.FingerUp(ui.Point{X: 40, Y: 420})
	if s.tab != tabLibrary {
		t.Fatalf("a horizontal drag should open the next page, tab %d", s.tab)
	}

	tt.FingerDown(ui.Point{X: 180, Y: 420})
	tt.FingerMove(ui.Point{X: 180, Y: 200})
	tt.FingerUp(ui.Point{X: 180, Y: 200})
	if s.tab != tabLibrary || !tt.HasText("豆瓣榜单") {
		t.Fatalf("a vertical drag should scroll the page, tab %d", s.tab)
	}
}

func TestDockFastSwipeStopsAtAdjacentPage(t *testing.T) {
	for _, tc := range []struct {
		from, want int
		start, end float32
	}{
		{tabHome, tabLibrary, 350, 40},
		{tabSettings, tabLive, 40, 350},
	} {
		s := fakeShell()
		s.tab = tc.from
		tt := ui.NewTester(s.view, 390, 844)
		tt.FingerDown(ui.Point{X: tc.start, Y: 420})
		tt.FingerMove(ui.Point{X: 195, Y: 420})
		tt.Frame()
		tt.FingerMove(ui.Point{X: tc.end, Y: 420})
		tt.FingerUp(ui.Point{X: tc.end, Y: 420})
		if s.tab != tc.want {
			t.Errorf("fast swipe from %d landed on %d, want %d", tc.from, s.tab, tc.want)
		}
		base := float32(s.dockIndex(tc.from))
		for range 60 {
			tt.Frame()
			if at := s.pageAt.Peek(); abs32(at-base) > 1.001 {
				t.Fatalf("fast swipe from page %v overshot to %v", base, at)
			}
		}
	}
}

func TestContinueWatchingStripKeepsThePage(t *testing.T) {
	s := fakeShell()
	for range 4 {
		s.home.cw = append(s.home.cw, cwCard{Title: "继续影片"})
	}
	tt := ui.NewTester(s.view, 320, 700)
	strip, ok := tt.Find("继续影片")
	if !ok {
		t.Fatal("continue-watching card missing")
	}
	y := strip.Y + strip.H/2
	tt.FingerDown(ui.Point{X: 260, Y: y})
	tt.FingerMove(ui.Point{X: 40, Y: y})
	tt.FingerUp(ui.Point{X: 40, Y: y})
	if s.tab != tabHome {
		t.Fatal("a horizontal strip should take the drag")
	}
}

func TestSettingsGearReturnsToThePageItLeft(t *testing.T) {
	s := fakeShell()
	s.tab = tabLibrary
	s.private.servers = []store.MediaServer{{ID: 1, ServerName: "家里的库", Username: "本人"}}
	tt := ui.NewTester(s.view, 390, 844)
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	if s.tab != tabSettings || !tt.HasText("影视源") || tt.HasText("豆瓣榜单") {
		t.Fatal("the gear should open settings over the page")
	}
	if s.pageGoal.Peek() != s.dockIndex(tabLibrary) {
		t.Fatal("the dock indicator should stay on the page the gear left")
	}
	tt.Key(0, ui.KeyBack)
	if s.tab != tabLibrary || !tt.HasText("豆瓣榜单") || !tt.HasText("我的追剧") {
		t.Fatal("back from the gear should return to the library")
	}
}
