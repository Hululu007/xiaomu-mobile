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
	notify func(videoplayer.State)
	seek   time.Duration
	closed bool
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
