package main

import (
	"runtime"
	"time"

	mpv "github.com/arixbit/mygo-player"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/videoplayer"
	"github.com/egoist/mygo/ui"
)

// Both engines consume the same loopback URL. The page owns the playback
// intent, resume point and screen wake assertion across startup failures.
type videoEngine interface {
	picturePlayback
	Play()
	SetVolume(float64)
	Destroy()
	OnState(func(videoplayer.State))
	view() ui.Element
	resumeFrame(width, height int) []byte
}

type systemVideo struct{ *videoplayer.Player }

func openSystemVideo(win *mygo.Window, url string, autoplay bool) (*systemVideo, error) {
	player, err := videoplayer.New(win, url, videoplayer.Options{AutoPlay: autoplay})
	if err != nil {
		return nil, err
	}
	return &systemVideo{player}, nil
}

func (v *systemVideo) view() ui.Element            { return ui.WebView(v.Player) }
func (v *systemVideo) resumeFrame(w, h int) []byte { return captureResumeFrame(w, h) }

type mpvVideo struct {
	*mpv.Player
	onState func(videoplayer.State) // UI thread only
}

func openVideo(win *mygo.Window, url string, autoplay bool) (videoEngine, error) {
	if runtime.GOOS == "ios" || runtime.GOOS == "android" {
		if video, err := openMPV(win, url, autoplay); err == nil {
			return video, nil
		}
	}
	return openSystemVideo(win, url, autoplay)
}

func openMPV(win *mygo.Window, url string, autoplay bool) (*mpvVideo, error) {
	v := &mpvVideo{}
	preventSleep := false
	player, err := mpv.New(mpv.Options{
		PreventSleep: &preventSleep,
		ExtraOptions: map[string]string{"sid": "no", "sub-auto": "no"},
		OnStateChange: func() {
			// Close waits for the mpv event loop. Never make that loop wait
			// for the UI thread, even when Open reports a change inline.
			win.Update(func() {
				if v.onState != nil {
					v.onState(mpvState(v.Snapshot()))
				}
			})
		},
	})
	if err != nil {
		return nil, err
	}
	v.Player = player
	if err := player.Open(url, mpv.OpenOptions{Paused: !autoplay}); err != nil {
		_ = player.Close()
		return nil, err
	}
	return v, nil
}

func mpvState(s mpv.Snapshot) videoplayer.State {
	st := videoplayer.State{
		Position: s.Position, Duration: s.Duration,
		Width: s.VideoWidth, Height: s.VideoHeight,
	}
	switch s.State {
	case mpv.StatePlaying, mpv.StatePaused, mpv.StateBuffering, mpv.StateEnded:
		st.Ready = true
		st.Playing = s.State == mpv.StatePlaying
		st.Ended = s.State == mpv.StateEnded
	case mpv.StateError:
		// A demuxer error may contain a source URL. Keep it out of the UI.
		st.Error = "播放失败，检查网络后重试"
	}
	return st
}

func (v *mpvVideo) view() ui.Element {
	video := mpv.View(v.Player)
	if runtime.GOOS == "android" {
		watchAndroidSurface(video, v.Player)
	}
	return video
}

// A paused SurfaceView can still hold the old buffer after rotation.
// Once Android has applied the new layout, 0x0 asks libmpv to read the
// native window size and redraw the same frame without seeking.
func watchAndroidSurface(video ui.Element, player interface {
	Snapshot() mpv.Snapshot
	SetPropertyString(string, string) error
}) {
	c := ui.Current()
	ui.Watch(video.Size().Get, func(size, _ ui.Size) {
		if size.Width <= 0 || size.Height <= 0 || !player.Snapshot().Paused {
			return
		}
		ui.OnCleanup(c.After(50*time.Millisecond, func() {
			if player.Snapshot().Paused && !c.WindowHidden().Peek() {
				_ = player.SetPropertyString("android-surface-size", "0x0")
			}
		}))
	})
}

func (v *mpvVideo) OnState(fn func(videoplayer.State)) { v.onState = fn }
func (v *mpvVideo) Play()                              { _ = v.Player.Play() }
func (v *mpvVideo) Pause()                             { _ = v.Player.Pause() }
func (v *mpvVideo) Seek(pos time.Duration)             { _ = v.Player.Seek(pos) }
func (v *mpvVideo) SetVolume(level float64)            { _ = v.Player.SetVolume(level * 100) }

func (v *mpvVideo) SetRate(rate float64) {
	// The native rate control also resumes after a hold-to-rewind pause.
	if err := v.SetSpeed(rate); err == nil {
		if s := v.Snapshot(); s.Paused && !s.EOF {
			v.Play()
		}
	}
}

func (v *mpvVideo) Destroy() {
	v.onState = nil
	_ = v.Close()
}
