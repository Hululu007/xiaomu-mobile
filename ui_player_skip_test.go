package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/videoplayer"
	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/catalog"
	"github.com/arixbit/xiaomu-mobile/internal/store"
)

type spySkipEngine struct {
	testVideoEngine
	seeks []time.Duration
}

func (e *spySkipEngine) Seek(pos time.Duration) {
	e.seek = pos
	e.seeks = append(e.seeks, pos)
}
func (e *spySkipEngine) Play()                           {}
func (e *spySkipEngine) Pause()                          {}
func (e *spySkipEngine) SetRate(float64)                 {}
func (e *spySkipEngine) SetVolume(float64)               {}
func (e *spySkipEngine) Destroy()                        { e.closed = true }
func (e *spySkipEngine) OnState(func(videoplayer.State)) {}

func TestMarkIntroOutroAndSourceIsolation(t *testing.T) {
	s, _ := testShellWithStore(t)
	eA := testSiteEntry("src-a", "源A")
	eB := testSiteEntry("src-b", "源B")
	eng := &spySkipEngine{}
	p := &playerState{
		title:             "《长剧》",
		sources:           []detailSource{{entry: eA, label: "源A"}, {entry: eB, label: "源B"}},
		srcIdx:            0,
		detail:            catalog.Detail{Sources: []catalog.Source{{Name: "默认", Episodes: []catalog.Episode{{Name: "第1集"}, {Name: "第2集"}}}}},
		player:            eng,
		vp:                videoplayer.State{Ready: true, Playing: true, Position: 95 * time.Second, Duration: 2700 * time.Second},
		skipGlobalEnabled: true,
	}
	s.player = p
	s.reloadPlayerSkipMarker(p)

	tt := ui.NewTester(s.view, 390, 844)
	if err := tt.Click("片头尾"); err != nil {
		t.Fatalf("Click 片头尾: %v", err)
	}
	if !tt.HasText("设当前为片头") || !tt.HasText("设当前为片尾") {
		t.Fatal("portrait skip pane should show 设当前为片头 and 设当前为片尾 buttons")
	}
	if err := tt.Click("设当前为片头"); err != nil {
		t.Fatalf("Click 设当前为片头: %v", err)
	}
	if p.skipMarker.IntroSec != 95 {
		t.Fatalf("IntroSec = %v, want 95", p.skipMarker.IntroSec)
	}
	if !tt.HasText("更新片头 1:35") {
		t.Fatal("intro button should display marked timestamp 更新片头 1:35")
	}

	// Move to 43:00 of 45:00 and mark outro (-2:00 from end).
	p.vp.Position = 2580 * time.Second
	s.refresh()
	tt.Frame()
	if err := tt.Click("设当前为片尾"); err != nil {
		t.Fatalf("Click 设当前为片尾: %v", err)
	}
	if p.skipMarker.OutroSec != 120 {
		t.Fatalf("OutroSec = %v, want 120", p.skipMarker.OutroSec)
	}
	if !tt.HasText("更新片尾 -2:00") {
		t.Fatal("outro button should display marked remaining duration 更新片尾 -2:00")
	}

	time.Sleep(50 * time.Millisecond)

	// Source B must NOT inherit Source A's skip marker.
	p.srcIdx = 1
	s.reloadPlayerSkipMarker(p)
	if p.skipMarker.IntroSec != 0 || p.skipMarker.OutroSec != 0 {
		t.Fatalf("source B should start without source A's markers: %+v", p.skipMarker)
	}

	// Switching back to Source A restores the persisted markers.
	p.srcIdx = 0
	s.reloadPlayerSkipMarker(p)
	if p.skipMarker.IntroSec != 95 || p.skipMarker.OutroSec != 120 || !p.skipMarker.Enabled {
		t.Fatalf("source A markers did not persist: %+v", p.skipMarker)
	}
}

func TestAutoSkipIntroAndOneTapUndo(t *testing.T) {
	s, _ := testShellWithStore(t)
	eA := testSiteEntry("src-a", "源A")
	eng := &spySkipEngine{}
	p := &playerState{
		title:             "长剧",
		sources:           []detailSource{{entry: eA, label: "源A"}},
		detail:            catalog.Detail{Sources: []catalog.Source{{Name: "默认", Episodes: []catalog.Episode{{Name: "第1集"}, {Name: "第2集"}}}}},
		epIdx:             1,
		startPos:          0,
		player:            eng,
		skipGlobalEnabled: true,
		skipMarker:        store.SkipMarker{IntroSec: 90, Enabled: true},
	}
	s.player = p

	st := videoplayer.State{Ready: true, Playing: true, Position: 2 * time.Second, Duration: 2700 * time.Second}
	p.vp = st
	if !s.maybeApplyAutoSkip(p, st, time.Now()) {
		t.Fatal("expected intro auto-skip to fire on fresh episode start")
	}
	if len(eng.seeks) != 1 || eng.seeks[0] != 90*time.Second {
		t.Fatalf("expected seek to 90s, got %v", eng.seeks)
	}
	if p.skipNotice == nil || p.skipNotice.undoKind != skipUndoIntro {
		t.Fatalf("expected intro undo notice, got %+v", p.skipNotice)
	}

	// Stage shows toast with "撤销"; tapping it seeks back to 2s and suppresses re-skip.
	tt := ui.NewTester(s.view, 390, 844)
	if !tt.HasText("已跳过片头 1:30") || !tt.HasText("撤销") {
		t.Fatal("expected stage toast with 已跳过片头 1:30 and 撤销")
	}
	if err := tt.Click("撤销"); err != nil {
		t.Fatalf("Click 撤销: %v", err)
	}
	if len(eng.seeks) != 2 || eng.seeks[1] != 2*time.Second {
		t.Fatalf("undo should seek back to 2s, got %v", eng.seeks)
	}
	if s.maybeApplyAutoSkip(p, st, time.Now()) {
		t.Fatal("intro skip must not re-fire after user undid it on this episode")
	}
}

func TestIntroSkipDoesNotOverrideResume(t *testing.T) {
	s, _ := testShellWithStore(t)
	eng := &spySkipEngine{}
	p := &playerState{
		title:             "长剧",
		startPos:          30, // resumed at 0:30 inside intro
		seeked:            true,
		player:            eng,
		skipGlobalEnabled: true,
		skipMarker:        store.SkipMarker{IntroSec: 90, Enabled: true},
	}
	st := videoplayer.State{Ready: true, Playing: true, Position: 30 * time.Second, Duration: 2700 * time.Second}
	if s.maybeApplyAutoSkip(p, st, time.Now()) {
		t.Fatal("intro skip should not override a mid-episode resume position")
	}
	if len(eng.seeks) != 0 {
		t.Fatalf("unexpected seek on resume: %v", eng.seeks)
	}
}

func TestAutoSkipOutroAdvancesAndUndoes(t *testing.T) {
	s, _ := testShellWithStore(t)
	eA := testSiteEntry("src-a", "源A")
	eng := &spySkipEngine{}
	p := &playerState{
		title:   "长剧",
		sources: []detailSource{{entry: eA, label: "源A"}},
		detail: catalog.Detail{
			Sources: []catalog.Source{{
				Name:     "默认",
				Episodes: []catalog.Episode{{Name: "第1集", ID: "ep1"}, {Name: "第2集", ID: "ep2"}},
			}},
		},
		epIdx:             0,
		player:            eng,
		skipGlobalEnabled: true,
		skipMarker:        store.SkipMarker{IntroSec: 90, OutroSec: 120, Enabled: true},
		skipIntroDone:     true,
	}
	s.player = p

	st := videoplayer.State{Ready: true, Playing: true, Position: 2582 * time.Second, Duration: 2700 * time.Second}
	p.vp = st
	if !s.maybeApplyAutoSkip(p, st, time.Now()) {
		t.Fatal("expected outro auto-skip to advance to next episode")
	}
	if p.epIdx != 1 {
		t.Fatalf("epIdx = %d, want 1", p.epIdx)
	}
	if p.skipNotice == nil || p.skipNotice.undoKind != skipUndoOutro || p.skipNotice.prevEpIdx != 0 {
		t.Fatalf("expected outro undo notice for ep 0, got %+v", p.skipNotice)
	}

	// Undo returns to episode 0 at 2582s with both skip flags suppressed.
	s.undoLastSkip(p)
	if p.epIdx != 0 || p.startPos != 2582 || !p.skipIntroDone || !p.skipOutroDone {
		t.Fatalf("after outro undo: epIdx=%d startPos=%v introDone=%v outroDone=%v",
			p.epIdx, p.startPos, p.skipIntroDone, p.skipOutroDone)
	}

	// On the last episode, outro skip does nothing (never cuts off finale).
	p.epIdx = 1
	p.skipOutroDone = false
	if s.maybeApplyAutoSkip(p, st, time.Now()) {
		t.Fatal("outro skip must not fire on the last episode")
	}
}

func TestSkipToggleClearAndFullscreenUI(t *testing.T) {
	s, _ := testShellWithStore(t)
	eA := testSiteEntry("src-a", "源A")
	p := &playerState{
		title:             "长剧",
		sources:           []detailSource{{entry: eA, label: "源A"}},
		detail:            catalog.Detail{Sources: []catalog.Source{{Name: "默认", Episodes: []catalog.Episode{{Name: "第1集"}, {Name: "第2集"}}}}},
		player:            &spySkipEngine{},
		vp:                videoplayer.State{Ready: true, Playing: true, Position: 60 * time.Second, Duration: 2400 * time.Second},
		skipGlobalEnabled: true,
		skipMarker:        store.SkipMarker{ScopeKey: "site:长剧\x00" + eA.Key(), IntroSec: 60, Enabled: true},
		skipScopeKey:      "site:长剧\x00" + eA.Key(),
	}
	s.player = p

	// Portrait toggle & clear inside 片头尾 tab.
	tt := ui.NewTester(s.view, 390, 844)
	if err := tt.Click("片头尾"); err != nil {
		t.Fatalf("Click 片头尾: %v", err)
	}
	if err := tt.Click("本剧自动跳过"); err != nil {
		t.Fatalf("Click 本剧自动跳过: %v", err)
	}
	if p.skipActive() {
		t.Fatal("toggling skip off should disable skip")
	}
	if err := tt.Click("清除标记"); err != nil {
		t.Fatalf("Click 清除标记: %v", err)
	}
	if p.hasSkipMarkers() || !tt.HasText("设当前为片头") {
		t.Fatal("clearing skip should reset markers and button label")
	}

	// Single-episode movie hides 选集 and 片头尾, defaulting to 片源.
	movie := &playerState{
		title:   "示例电影",
		sources: []detailSource{{entry: eA, label: "源A"}},
		detail: catalog.Detail{Sources: []catalog.Source{
			{Name: "主线路", Episodes: []catalog.Episode{{Name: "HD"}}},
			{Name: "备用线", Episodes: []catalog.Episode{{Name: "HD"}}},
		}},
		player: &spySkipEngine{},
	}
	s.player = movie
	s.refresh()
	tt.Frame()
	if tt.HasText("选集") || tt.HasText("片头尾") || !tt.HasText("片源") || !tt.HasText("源A") || !tt.HasText("主线路") {
		t.Fatal("single-episode movie should hide 选集/片头尾 and default to 片源 with sources and lines")
	}
	s.player = p
	s.refresh()
	tt.Frame()

	// Fullscreen More drawer exposes 片头片尾 controls.
	p.fullscreen = true
	p.panel = panelMore
	s.refresh()
	tt.Resize(844, 390)
	tt.SetInsets(0, 24, 12, 36)
	tt.Scroll(ui.Point{X: 730, Y: 210}, 0, 2000)
	if !tt.HasText("片头片尾") || !tt.HasText("设片头") || !tt.HasText("设片尾") {
		t.Fatal("fullscreen More drawer should expose 片头片尾 mark buttons")
	}
}

func TestSkipMarkGuardrailsAndManualSeek(t *testing.T) {
	s, _ := testShellWithStore(t)
	p := &playerState{
		title:             "长剧",
		vp:                videoplayer.State{Ready: true, Position: 0, Duration: 2400 * time.Second},
		skipGlobalEnabled: true,
		skipMarker:        store.SkipMarker{IntroSec: 90, OutroSec: 120, Enabled: true},
	}

	// Reject intro at 0s.
	s.markIntroEnd(p)
	if p.skipMarker.IntroSec != 90 {
		t.Fatalf("0s should not overwrite intro marker: %v", p.skipMarker.IntroSec)
	}
	// Reject outro before 10s.
	p.vp.Position = 5 * time.Second
	s.markOutroStart(p)
	if p.skipMarker.OutroSec != 120 {
		t.Fatalf("5s should not overwrite outro marker: %v", p.skipMarker.OutroSec)
	}
	// Manual seek into outro suppresses outro skip for this episode.
	p.noteManualSeek(2300 * time.Second)
	if !p.skipOutroDone {
		t.Fatal("manual seek into outro should suppress outro auto-skip")
	}
	// Manual seek into intro suppresses intro skip for this episode.
	p.noteManualSeek(20 * time.Second)
	if !p.skipIntroDone {
		t.Fatal("manual seek into intro should suppress intro auto-skip")
	}
}
