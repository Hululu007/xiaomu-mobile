package main

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"strings"
	"testing"
	"time"

	mpv "github.com/arixbit/mygo-player"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/videoplayer"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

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
	closed bool
}

func (v *testVideoEngine) view() ui.Element {
	v.views++
	return ui.Box()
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
func (v *testVideoEngine) Seek(pos time.Duration)             { v.seek = pos }
func (v *testVideoEngine) Destroy()                           { v.closed = true }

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
