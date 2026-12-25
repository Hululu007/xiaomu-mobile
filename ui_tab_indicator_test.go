package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/videoplayer"
	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/catalog"
)

func TestPortraitTabIndicatorSlidesAfterRefresh(t *testing.T) {
	s, _ := testShellWithStore(t)
	eA := testSiteEntry("src-a", "非凡资源")
	eB := testSiteEntry("src-b", "红牛资源")
	p := &playerState{
		title: "测试剧集",
		sources: []detailSource{
			{entry: eA, label: "非凡资源", latency: 120 * time.Millisecond},
			{entry: eB, label: "红牛资源", latency: 260 * time.Millisecond},
		},
		detail: catalog.Detail{
			Sources: []catalog.Source{{
				Name: "主线路",
				Episodes: []catalog.Episode{
					{Name: "EP1", ID: "ep1"},
					{Name: "EP2", ID: "ep2"},
				},
			}},
		},
		player: &spySkipEngine{},
		vp:     videoplayer.State{Ready: true, Playing: true, Duration: 2400 * time.Second},
	}
	s.player = p

	tt := ui.NewTester(s.view, 390, 844)
	// Simulate async player/detail updates rebuilding ui.Dynamic before tapping.
	s.refresh()
	tt.Frame()
	s.refresh()
	tt.Frame()

	assertAligned := func(step, accessLabel, wantText string) {
		t.Helper()
		for range 80 {
			tt.Frame()
		}
		if !tt.HasText(wantText) {
			t.Fatalf("%s: expected pane content %q to be visible", step, wantText)
		}
		node, ok := tt.Find(accessLabel)
		if !ok {
			t.Fatalf("%s: missing tab button %q", step, accessLabel)
		}
		wantX := node.Center().X
		gotX := s.portraitTabInd.Peek()
		if abs32(gotX-wantX) > 1.5 {
			t.Fatalf("%s: indicator X = %.2f, want %.2f (tab %q center); lag/misalignment detected",
				step, gotX, wantX, accessLabel)
		}
	}

	assertAligned("initial", "选集", "EP1")

	steps := []struct {
		click    string
		wantText string
	}{
		{"片源", "非凡资源"},
		{"播放设置", "播放倍速"},
		{"弹幕设置", "显示弹幕"},
		{"选集", "EP1"},
		{"播放设置", "播放倍速"},
		{"片源", "红牛资源"},
	}
	for _, st := range steps {
		if err := tt.Click(st.click); err != nil {
			t.Fatalf("Click %q: %v", st.click, err)
		}
		// Trigger an extra mid-animation refresh to verify the spring keeps moving.
		tt.Frame()
		s.refresh()
		assertAligned("click "+st.click, st.click, st.wantText)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("unexpected owned writes during portrait tab switching: %v", w)
	}
}

func TestDetailTabIndicatorSlidesAfterRefresh(t *testing.T) {
	s, _ := testShellWithStore(t)
	eA := testSiteEntry("src-a", "非凡资源")
	eB := testSiteEntry("src-b", "红牛资源")
	s.detail = &detailState{
		sources: []detailSource{
			{entry: eA, label: "非凡资源"},
			{entry: eB, label: "红牛资源"},
		},
		detail: catalog.Detail{
			Name:    "测试剧集",
			Content: "一段测试简介",
			Sources: []catalog.Source{{
				Name: "主线路",
				Episodes: []catalog.Episode{
					{Name: "EP1", ID: "ep1"},
					{Name: "EP2", ID: "ep2"},
				},
			}},
		},
	}

	tt := ui.NewTester(s.view, 390, 844)
	s.refresh()
	tt.Frame()

	assertAligned := func(step, label, wantText string) {
		t.Helper()
		for range 80 {
			tt.Frame()
		}
		if !tt.HasText(wantText) {
			t.Fatalf("%s: expected content %q", step, wantText)
		}
		node, ok := tt.Find(label)
		if !ok {
			t.Fatalf("%s: missing tab %q", step, label)
		}
		wantX := node.Center().X
		gotX := s.detailTabInd.Peek()
		if abs32(gotX-wantX) > 1.5 {
			t.Fatalf("%s: detail indicator X = %.2f, want %.2f (tab %q center)", step, gotX, wantX, label)
		}
	}

	assertAligned("initial", "选集", "EP1")
	for _, st := range []struct {
		click, wantText string
	}{
		{"片源", "非凡资源"},
		{"选集", "EP2"},
		{"片源", "红牛资源"},
	} {
		if err := tt.Click(st.click); err != nil {
			t.Fatalf("Click %q: %v", st.click, err)
		}
		tt.Frame()
		s.refresh()
		assertAligned("click "+st.click, st.click, st.wantText)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("unexpected owned writes during detail tab switching: %v", w)
	}
}
