package main

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"runtime"
	"strings"
	"testing"
	"time"

	mpv "github.com/arixbit/mygo-player"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/videoplayer"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestMPVOpenOptions(t *testing.T) {
	for _, tc := range []struct {
		name                              string
		live, online, metered, accelerate bool
	}{
		{"VOD", false, true, false, true},
		{"live", true, true, false, false},
		{"metered", false, true, true, false},
		{"unknown network", false, false, false, false},
	} {
		for _, autoplay := range []bool{false, true} {
			opts := mpvOpenOptions(autoplay, tc.live, mygo.NetworkStatus{Online: tc.online, Metered: tc.metered})
			if opts.Paused == autoplay || opts.NetworkAcceleration != tc.accelerate {
				t.Errorf("%s autoplay=%v: paused=%v acceleration=%v", tc.name, autoplay, opts.Paused, opts.NetworkAcceleration)
			}
		}
	}
}

func TestMPVPlaybackState(t *testing.T) {
	for _, tc := range []struct {
		state                 mpv.State
		ready, playing, ended bool
	}{
		{mpv.StateIdle, false, false, false},
		{mpv.StateLoading, false, false, false},
		{mpv.StatePlaying, true, true, false},
		{mpv.StatePaused, true, false, false},
		{mpv.StateBuffering, true, false, false},
		{mpv.StateEnded, true, false, true},
	} {
		s := mpv.Snapshot{
			State: tc.state, Position: 17 * time.Second, Duration: time.Minute,
			VideoWidth: 1280, VideoHeight: 720,
		}
		got := mpvState(s)
		if got.Ready != tc.ready || got.Playing != tc.playing || got.Ended != tc.ended ||
			got.Position != s.Position || got.Duration != s.Duration ||
			got.Width != 1280 || got.Height != 720 || got.Error != "" {
			t.Fatalf("%v: %+v", tc.state, got)
		}
	}
	st := mpvState(mpv.Snapshot{State: mpv.StateError, Err: errors.New("https://example.com/private")})
	if st.Ready || st.Playing || st.Ended || st.Error == "" || strings.Contains(st.Error, "example.com") {
		t.Fatalf("unexpected error state: %+v", st)
	}
}

type testMPVSurface struct {
	paused bool
	writes [][2]string
}

func (p *testMPVSurface) Snapshot() mpv.Snapshot { return mpv.Snapshot{Paused: p.paused} }
func (p *testMPVSurface) SetPropertyString(key, value string) error {
	p.writes = append(p.writes, [2]string{key, value})
	return nil
}

func TestAndroidPausedSurfaceResize(t *testing.T) {
	player := &testMPVSurface{}
	visible := ui.NewSignal(true)
	tt := ui.NewTester(func() {
		ui.Show(visible, func() {
			video := ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill))
			watchAndroidSurface(video, player)
		})
	}, 390, 220)
	tt.Resize(844, 390)
	tt.Advance(100 * time.Millisecond)
	if len(player.writes) != 0 {
		t.Fatalf("playing resize changed mpv properties: %v", player.writes)
	}

	player.paused = true
	tt.Resize(390, 390)
	tt.Resize(390, 220)
	tt.Advance(100 * time.Millisecond)
	if len(player.writes) != 1 || player.writes[0] != [2]string{"android-surface-size", "0x0"} {
		t.Fatalf("expected one redraw at the final size: %v", player.writes)
	}

	tt.Resize(844, 390)
	player.paused = false
	tt.Advance(100 * time.Millisecond)
	player.paused = true
	tt.Resize(390, 220)
	visible.Set(false)
	tt.Frame()
	tt.Advance(100 * time.Millisecond)
	if len(player.writes) != 1 {
		t.Fatalf("redraw after resume or unmount: %v", player.writes)
	}
}

func TestMPVResumeFrame(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 640, 480))
	if frame := encodeResumeFrame(img); len(frame) != 0 {
		t.Fatal("blank picture would replace the last resume frame")
	}
	draw.Draw(img, img.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	frame := encodeResumeFrame(img)
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(frame))
	if err != nil || len(frame) > 128<<10 || cfg.Width != 450 || cfg.Height != 337 {
		t.Fatalf("resume picture: %+v (%d bytes), %v", cfg, len(frame), err)
	}
}

type testVideoEngine struct {
	videoEngine
	views  int
	notify func(videoplayer.State)
	seek   time.Duration
	seeks  int
	closed bool
}

func (v *testVideoEngine) view() ui.Element {
	v.views++
	return ui.Box().Label("测试视频")
}

func TestFullscreenTopInset(t *testing.T) {
	for _, tc := range []struct {
		goos      string
		size      ui.Size
		top, want float32
	}{
		{"ios", ui.Size{Width: 932, Height: 430}, 59, 0},
		{"ios", ui.Size{Width: 430, Height: 932}, 59, 59},
		{"ios", ui.Size{Width: 844, Height: 390}, 24, 0},
		{"android", ui.Size{Width: 844, Height: 390}, 24, 24},
		{"android", ui.Size{Width: 932, Height: 430}, 59, 59},
		{"darwin", ui.Size{Width: 932, Height: 430}, 59, 59},
	} {
		if got := fullscreenTopInset(tc.goos, tc.size, tc.top); got != tc.want {
			t.Errorf("%s %+v top %v: got %v, want %v", tc.goos, tc.size, tc.top, got, tc.want)
		}
	}
}

func TestFullscreenStageFollowsWindowRotation(t *testing.T) {
	p := &playerState{player: &testVideoEngine{}, rate: 1}
	p.vp = videoplayer.State{Ready: true, Width: 1280, Height: 720}
	p.dmPrefs.Enabled = true
	s := &shell{player: p}
	tt := ui.NewTester(s.view, 430, 932)
	tt.SetInsets(59, 0, 34, 0)
	check := func(stage ui.Rect) {
		t.Helper()
		if got, ok := tt.Find("弹幕画面"); !ok || got != stage {
			t.Errorf("danmaku bounds %+v, want %+v", got, stage)
		}
		want := fitRect(stage, p.vp.Width, p.vp.Height)
		near := func(a, b float32) bool {
			d := a - b
			return d >= -0.001 && d <= 0.001
		}
		if got, ok := tt.Find("测试视频"); !ok || !near(got.X, want.X) || !near(got.Y, want.Y) ||
			!near(got.W, want.W) || !near(got.H, want.H) {
			t.Errorf("video bounds %+v, want %+v", got, want)
		}
	}
	portrait := ui.Rect{Y: 59, W: 430, H: 430 * 9.0 / 16}
	check(portrait)
	p.fullscreen = true
	s.refresh()
	tt.Frame()
	check(ui.Rect{Y: 59, W: 430, H: 932 - 59})

	tt.Resize(932, 430)
	// Exercise the full window with the inset reported by MyGo on iOS.
	if runtime.GOOS == "ios" {
		tt.SetInsets(59, 59, 20, 59)
	} else {
		tt.SetInsets(0, 59, 20, 59)
	}
	check(ui.Rect{W: 932, H: 430})
	tt.FingerDown(ui.Point{X: 466, Y: 5})
	if p.pictureInput.started.IsZero() {
		t.Error("the picture should accept gestures at the top of the window")
	}
	tt.FingerCancel()
	for _, label := range []string{"退出全屏", "锁屏", "选集"} {
		if r, ok := tt.Find(label); !ok || r.X < 59 || r.X+r.W > 932-59 || r.Y+r.H > 430-20 {
			t.Errorf("%s outside safe bounds: %+v", label, r)
		}
	}
	if err := tt.Click("选集"); err != nil {
		t.Fatal(err)
	}
	check(ui.Rect{
		Y: landscapeHeaderBand, W: landscapePictureWidth(932, 59, 59),
		H: 430 - landscapeHeaderBand - landscapeFrameBottom(20),
	})
	if r, ok := tt.Find("关闭面板"); !ok || r.X+r.W > 932-59 || r.Y != landscapeHeaderTop {
		t.Errorf("drawer close button outside safe header: %+v", r)
	}
	if err := tt.Click("关闭面板"); err != nil {
		t.Fatal(err)
	}
	check(ui.Rect{W: 932, H: 430})

	tt.Resize(844, 390)
	tt.SetInsets(24, 24, 16, 36)
	top := float32(24)
	if runtime.GOOS == "ios" {
		top = 0
	}
	check(ui.Rect{Y: top, W: 844, H: 390 - top})
	checkHeader := func(label string) {
		t.Helper()
		if r, ok := tt.Find(label); !ok || r.Y != top+landscapeHeaderTop {
			t.Errorf("%s bounds %+v, want Y=%v", label, r, top+landscapeHeaderTop)
		}
	}
	checkHeader("退出全屏")
	if err := tt.Click("选集"); err != nil {
		t.Fatal(err)
	}
	checkHeader("关闭面板")
	if err := tt.Click("关闭面板"); err != nil {
		t.Fatal(err)
	}

	p.fullscreen = false
	s.refresh()
	tt.Resize(430, 932)
	tt.SetInsets(59, 0, 34, 0)
	check(portrait)
}

func TestPlayerProgressAndControlsKeepVideoMounted(t *testing.T) {
	p := &playerState{rate: 1, releaseAwake: func() {}}
	s := &shell{player: p}
	engine := &testVideoEngine{}
	s.attachEngine(p, engine, true)
	defer s.teardownEngine(p)
	state := videoplayer.State{Ready: true, Playing: true, Duration: time.Minute}
	engine.notify(state)
	tt := ui.NewTester(func() {
		p.controlsUntil = ui.Current().Now().Add(time.Second)
		s.view()
	}, 390, 844)
	tt.Frame()
	state.Position = 2 * time.Second
	engine.notify(state)
	tt.Frame()
	if !tt.HasText("0:02/1:00") || engine.views != 1 {
		t.Fatalf("progress should update in place, views=%d, texts=%v", engine.views, tt.Texts())
	}
	tt.Advance(1100 * time.Millisecond)
	if _, shown := tt.Find("播放进度"); shown || engine.views != 1 {
		t.Fatalf("hiding controls should keep video mounted, shown=%v views=%d", shown, engine.views)
	}
	state.Playing = false
	engine.notify(state)
	tt.Frame()
	if _, shown := tt.Find("播放进度"); !shown || engine.views != 1 {
		t.Fatalf("pausing should restore controls in place, shown=%v views=%d", shown, engine.views)
	}
}

func (v *testVideoEngine) OnState(fn func(videoplayer.State)) { v.notify = fn }
func (v *testVideoEngine) Seek(pos time.Duration)             { v.seek, v.seeks = pos, v.seeks+1 }
func (v *testVideoEngine) Destroy()                           { v.closed = true }

func TestPlayerSliderCommitsOnRelease(t *testing.T) {
	p := &playerState{rate: 1, releaseAwake: func() {}}
	s := &shell{player: p}
	engine := &testVideoEngine{}
	s.attachEngine(p, engine, true)
	defer s.teardownEngine(p)
	state := videoplayer.State{Ready: true, Playing: true, Duration: time.Minute}
	engine.notify(state)
	tt := ui.NewTester(func() {
		p.controlsUntil = ui.Current().Now().Add(time.Second)
		s.view()
	}, 390, 844)
	r, ok := tt.Find("播放进度")
	if !ok {
		t.Fatal("missing progress slider")
	}
	at := func(f float32) ui.Point {
		return ui.Point{X: r.X + 7 + (r.W-14)*f, Y: r.Y + r.H/2}
	}

	tt.FingerDown(at(0.1))
	for i := 1; i <= 12; i++ {
		tt.FingerMove(at(float32(i) / 24))
	}
	if engine.seeks != 0 {
		t.Fatalf("drag issued %d seeks before release", engine.seeks)
	}
	preview := p.seekValue.Peek()
	// Neither native progress nor the controls timer may steal the drag.
	state.Position = 5 * time.Second
	engine.notify(state)
	tt.Advance(1100 * time.Millisecond)
	if p.seekValue == nil || p.seekValue.Peek() != preview || preview < 29 || preview > 31 {
		t.Fatalf("lost drag preview: %v", tt.Texts())
	}
	tt.FingerUp(at(0.75))
	if engine.seeks != 1 || (engine.seek-45*time.Second).Abs() > time.Second {
		t.Fatalf("release issued %d seeks, last %v, want one at 45s", engine.seeks, engine.seek)
	}

	tt.FingerDown(at(0.2))
	state.Position = 46 * time.Second
	engine.notify(state)
	tt.FingerCancel()
	if engine.seeks != 1 || !tt.HasText("0:46/1:00") {
		t.Fatalf("cancel: seeks=%d texts=%v, want unchanged count and latest progress", engine.seeks, tt.Texts())
	}
	tt.FingerDown(at(0.25))
	tt.FingerUp(at(0.25))
	if engine.seeks != 2 || (engine.seek-15*time.Second).Abs() > time.Second {
		t.Fatalf("tap: seeks=%d last=%v, want second seek at 15s", engine.seeks, engine.seek)
	}
	if err := tt.Focus("播放进度"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyHome)
	if engine.seeks != 3 || engine.seek != 0 {
		t.Fatalf("Home: seeks=%d last=%v, want third seek at zero", engine.seeks, engine.seek)
	}
}

func TestPlayerEngineResumeAndLateCallbacks(t *testing.T) {
	p := &playerState{startPos: 21}
	s := &shell{win: &mygo.Window{}, player: p}
	first, next := &testVideoEngine{}, &testVideoEngine{}
	s.attachEngine(p, first, false)
	first.notify(mpvState(mpv.Snapshot{State: mpv.StateLoading}))
	if first.seek != 0 {
		t.Fatal("seek before file loaded")
	}
	first.notify(mpvState(mpv.Snapshot{State: mpv.StatePaused, Duration: time.Minute}))
	if first.seek != 21*time.Second || p.canRecordPosition() {
		t.Fatal("resume seek must precede progress writes")
	}
	first.notify(mpvState(mpv.Snapshot{State: mpv.StatePaused, Position: first.seek, Duration: time.Minute}))
	if !p.canRecordPosition() {
		t.Fatal("progress still blocked after resume")
	}
	s.teardownEngine(p)
	if !first.closed || p.player != nil {
		t.Fatal("old engine was not released")
	}
	s.attachEngine(p, next, false)
	defer s.teardownEngine(p)
	first.notify(mpvState(mpv.Snapshot{State: mpv.StateEnded}))
	if p.vp.Ended || p.player != next {
		t.Fatal("an old EOF reached the new episode")
	}
}
