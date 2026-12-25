package main

import (
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo/plugins/videoplayer"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/app"
	"github.com/arixbit/xiaomu-mobile/internal/logging"
	"github.com/arixbit/xiaomu-mobile/internal/store"
)

const (
	skipUndoNone = iota
	skipUndoIntro
	skipUndoOutro
)

const (
	skipNoticeDuration  = 6 * time.Second
	skipConfirmDuration = 4 * time.Second
)

type skipNoticeState struct {
	message     string
	actionLabel string
	undoKind    int
	prevEpIdx   int
	prevPos     float64
	expiresAt   time.Time
}

func playerSkipScope(p *playerState) (scopeKey, nameKey, entryKey string) {
	if p == nil || p.live {
		return "", "", ""
	}
	nameKey = store.NameKey(p.title)
	if nameKey == "" {
		return "", "", ""
	}
	if p.mediaSession != nil {
		serverID := p.mediaSession.Product.StorageServerID(p.mediaSession.ServerID)
		return app.MediaSkipScopeKey(p.title, serverID, p.mediaSeriesID), nameKey, serverID + ":" + p.mediaSeriesID
	}
	if src, ok := p.currentSource(); ok {
		ek := safeEntryKey(src.entry)
		return app.SiteSkipScopeKey(p.title, ek), nameKey, ek
	}
	return app.SiteSkipScopeKey(p.title, ""), nameKey, ""
}

func (s *shell) loadPlayerSkipState(p *playerState) {
	p.skipGlobalEnabled = true
	if s.svc != nil {
		_, _ = s.svc.GetSetting(app.SettingSkipIntroOutro, &p.skipGlobalEnabled)
	}
	s.reloadPlayerSkipMarker(p)
}

func (s *shell) reloadPlayerSkipMarker(p *playerState) {
	scopeKey, nameKey, entryKey := playerSkipScope(p)
	p.skipScopeKey = scopeKey
	p.skipMarker = store.SkipMarker{
		ScopeKey: scopeKey,
		NameKey:  nameKey,
		EntryKey: entryKey,
		Enabled:  true,
	}
	if scopeKey == "" || s.svc == nil {
		return
	}
	if m, found, err := s.svc.GetSkipMarker(scopeKey); err == nil && found {
		p.skipMarker = m
	}
}

func (p *playerState) hasSkipMarkers() bool {
	return p.skipMarker.IntroSec > 0 || p.skipMarker.OutroSec > 0
}

func (p *playerState) skipActive() bool {
	return p.skipGlobalEnabled && p.skipMarker.Enabled
}

func (s *shell) persistSkipMarker(m store.SkipMarker) {
	if s.svc == nil || m.ScopeKey == "" {
		return
	}
	go logging.Guard("saveSkipMarker", func() {
		_ = s.svc.SaveSkipMarker(m)
	})
}

func (s *shell) showSkipConfirm(p *playerState, msg string) {
	p.skipNotice = &skipNoticeState{
		message:   msg,
		expiresAt: time.Now().Add(skipConfirmDuration),
	}
}

func (s *shell) markIntroEnd(p *playerState) {
	if p == nil || p.live || !p.vp.Ready {
		if p != nil && !p.live {
			s.showSkipConfirm(p, "开始播放后再标记片头")
		}
		return
	}
	pos := p.vp.Position.Seconds()
	dur := p.vp.Duration.Seconds()
	if pos < 1 {
		s.showSkipConfirm(p, "播放超过 1 秒后再标记片头")
		return
	}
	if dur > 0 && pos >= dur-10 {
		s.showSkipConfirm(p, "当前位置接近结尾，无法设为片头")
		return
	}
	if p.skipMarker.OutroSec > 0 && dur > 0 && pos >= dur-p.skipMarker.OutroSec-5 {
		s.showSkipConfirm(p, "片头结束不能晚于片尾开始")
		return
	}
	scopeKey, nameKey, entryKey := playerSkipScope(p)
	p.skipScopeKey = scopeKey
	p.skipMarker.ScopeKey = scopeKey
	p.skipMarker.NameKey = nameKey
	p.skipMarker.EntryKey = entryKey
	p.skipMarker.IntroSec = math.Round(pos)
	p.skipMarker.Enabled = true
	p.skipIntroDone = true
	s.persistSkipMarker(p.skipMarker)
	s.showSkipConfirm(p, fmt.Sprintf("已记片头 %s，下集自动跳过", formatClock(time.Duration(p.skipMarker.IntroSec)*time.Second)))
}

func (s *shell) markOutroStart(p *playerState) {
	if p == nil || p.live || !p.vp.Ready || p.vp.Duration <= 0 {
		if p != nil && !p.live {
			s.showSkipConfirm(p, "获取片长后再标记片尾")
		}
		return
	}
	pos := p.vp.Position.Seconds()
	dur := p.vp.Duration.Seconds()
	outroSec := dur - pos
	if pos < 10 {
		s.showSkipConfirm(p, "播放位置太靠前，无法设为片尾")
		return
	}
	if outroSec < 5 {
		s.showSkipConfirm(p, "已接近结尾，请稍往前标记片尾")
		return
	}
	if p.skipMarker.IntroSec > 0 && pos <= p.skipMarker.IntroSec+5 {
		s.showSkipConfirm(p, "片尾开始不能早于片头结束")
		return
	}
	scopeKey, nameKey, entryKey := playerSkipScope(p)
	p.skipScopeKey = scopeKey
	p.skipMarker.ScopeKey = scopeKey
	p.skipMarker.NameKey = nameKey
	p.skipMarker.EntryKey = entryKey
	p.skipMarker.OutroSec = math.Round(outroSec)
	p.skipMarker.Enabled = true
	p.skipOutroDone = true
	s.persistSkipMarker(p.skipMarker)
	s.showSkipConfirm(p, fmt.Sprintf("已记片尾（距结尾 %s），下集自动跳过", formatClock(time.Duration(p.skipMarker.OutroSec)*time.Second)))
}

func (s *shell) toggleShowSkipEnabled(p *playerState) {
	if p == nil || p.live {
		return
	}
	if p.skipActive() {
		p.skipMarker.Enabled = false
		s.showSkipConfirm(p, "已关闭本剧自动跳过")
	} else {
		p.skipMarker.Enabled = true
		if !p.skipGlobalEnabled {
			p.skipGlobalEnabled = true
			s.saveSetting(app.SettingSkipIntroOutro, true)
		}
		s.showSkipConfirm(p, "已开启本剧自动跳过")
	}
	if p.hasSkipMarkers() {
		s.persistSkipMarker(p.skipMarker)
	}
}

func (s *shell) clearSkipMarker(p *playerState) {
	if p == nil || p.live {
		return
	}
	scopeKey := p.skipScopeKey
	p.skipMarker.IntroSec = 0
	p.skipMarker.OutroSec = 0
	p.skipMarker.Enabled = true
	p.skipNotice = nil
	if s.svc != nil && scopeKey != "" {
		go logging.Guard("deleteSkipMarker", func() {
			_ = s.svc.DeleteSkipMarker(scopeKey)
		})
	}
	s.showSkipConfirm(p, "已清除本剧片头片尾标记")
}

// noteManualSeek prevents automatic intro/outro skipping from fighting an
// explicit user seek into the intro or outro region.
func (p *playerState) noteManualSeek(target time.Duration) {
	sec := target.Seconds()
	if p.skipMarker.IntroSec > 0 && sec < p.skipMarker.IntroSec {
		p.skipIntroDone = true
	}
	if p.skipMarker.OutroSec > 0 && p.vp.Duration > 0 && sec >= p.vp.Duration.Seconds()-p.skipMarker.OutroSec {
		p.skipOutroDone = true
	}
}

// maybeApplyAutoSkip checks whether the current playback position should
// automatically skip the remembered intro or outro. Returns true when it
// triggered a seek or episode change.
func (s *shell) maybeApplyAutoSkip(p *playerState, st videoplayer.State, now time.Time) bool {
	if p == nil || p.live || p.closing || s.playbackInactive || p.backgroundPaused ||
		!st.Ready || st.Ended || st.Error != "" || p.seekDragging || p.resumeTarget > 0 || p.needsResumeSeek() {
		return false
	}
	if !p.skipActive() {
		return false
	}
	pos := st.Position.Seconds()
	dur := st.Duration.Seconds()

	// 1. Intro auto-skip: only on fresh episode starts (startPos < 5s) when
	// playback is still inside the marked intro region.
	if !p.skipIntroDone && p.skipMarker.IntroSec > 0 && p.player != nil {
		if p.startPos < 5 && (dur <= 0 || p.skipMarker.IntroSec < dur-10) && pos < p.skipMarker.IntroSec-0.5 {
			p.skipIntroDone = true
			target := time.Duration(p.skipMarker.IntroSec * float64(time.Second))
			p.seekPlayback(p.player, target)
			p.skipNotice = &skipNoticeState{
				message:     fmt.Sprintf("已跳过片头 %s", formatClock(target)),
				actionLabel: "撤销",
				undoKind:    skipUndoIntro,
				prevPos:     pos,
				expiresAt:   now.Add(skipNoticeDuration),
			}
			return true
		}
	}

	// 2. Outro auto-skip: only while actively playing when a next episode exists.
	if !p.skipOutroDone && p.skipMarker.OutroSec > 0 && st.Playing && dur > 0 {
		line, ok := p.currentLine()
		if ok && p.epIdx+1 < len(line.Episodes) {
			outroStart := dur - p.skipMarker.OutroSec
			if outroStart > 10 && outroStart > p.skipMarker.IntroSec+5 && pos >= outroStart && pos < dur-1 {
				prevEpIdx := p.epIdx
				nextName := line.Episodes[p.epIdx+1].Name
				p.skipOutroDone = true
				msg := "已跳过片尾，进入下一集"
				if nextName != "" {
					msg = fmt.Sprintf("已跳过片尾，进入%s", nextName)
				}
				notice := &skipNoticeState{
					message:     msg,
					actionLabel: "撤销",
					undoKind:    skipUndoOutro,
					prevEpIdx:   prevEpIdx,
					prevPos:     pos,
					expiresAt:   now.Add(skipNoticeDuration),
				}
				s.switchPlayerEpisode(p.epIdx + 1)
				p.skipNotice = notice
				return true
			}
		}
	}
	return false
}

// undoLastSkip reverses the most recent automatic intro or outro skip and
// suppresses re-triggering for the remainder of that episode.
func (s *shell) undoLastSkip(p *playerState) {
	if p == nil || p.skipNotice == nil || p.closing {
		return
	}
	n := p.skipNotice
	p.skipNotice = nil
	switch n.undoKind {
	case skipUndoIntro:
		p.skipIntroDone = true
		if p.player != nil {
			p.seekPlayback(p.player, time.Duration(n.prevPos*float64(time.Second)))
		}
	case skipUndoOutro:
		line, ok := p.currentLine()
		if !ok || n.prevEpIdx < 0 || n.prevEpIdx >= len(line.Episodes) {
			return
		}
		s.teardownEngine(p)
		p.epIdx = n.prevEpIdx
		p.startPos = n.prevPos
		p.skipIntroDone = true
		p.skipOutroDone = true
		p.failoverUsed = false
		s.openEpisode(p, true)
	}
}

func introChipLabel(sec float64) string {
	if sec > 0 {
		return "片头 " + formatClock(time.Duration(sec)*time.Second)
	}
	return "设片头"
}

func outroChipLabel(sec float64) string {
	if sec > 0 {
		return "片尾 -" + formatClock(time.Duration(sec)*time.Second)
	}
	return "设片尾"
}

// portraitSkipPane renders the clean v8 intro/outro skip pane in portrait mode.
func (s *shell) portraitSkipPane(p *playerState) {
	if p.live {
		return
	}
	dur := p.vp.Duration.Seconds()
	pos := p.vp.Position.Seconds()
	introFrac, outroFrac, nowFrac := 0.0, 0.0, 0.0
	if dur > 0 {
		introFrac = min(0.45, max(0, p.skipMarker.IntroSec/dur))
		outroFrac = min(0.45, max(0, p.skipMarker.OutroSec/dur))
		nowFrac = min(0.99, max(0, pos/dur))
	}
	ui.Column().Style(style.Width(style.Fill), style.Padding(4, 16, 12, 16), style.Gap(12)).Children(func() {
		// Minimal 4pt timeline track showing intro/outro intervals and current position.
		ui.Box().Style(style.Width(style.Fill), style.Height(6)).Draw(func(paint *ui.Painter, r ui.Rect) {
			y := r.Y + (r.H-4)/2
			paint.Fill(ui.Rect{X: r.X, Y: y, W: r.W, H: 4}, style.RGBA(255, 255, 255, 0.12), 2)
			if introFrac > 0 {
				paint.Fill(ui.Rect{X: r.X, Y: y, W: r.W * float32(introFrac), H: 4}, colAccent, 2)
			}
			if outroFrac > 0 {
				w := r.W * float32(outroFrac)
				paint.Fill(ui.Rect{X: r.X + r.W - w, Y: y, W: w, H: 4}, colGold, 2)
			}
			if dur > 0 {
				paint.Fill(ui.Rect{X: r.X + r.W*float32(nowFrac) - 1.5, Y: r.Y, W: 3, H: r.H}, style.RGB(255, 255, 255), 1.5)
			}
		})
		introMeta := "片头 未设"
		if p.skipMarker.IntroSec > 0 {
			introMeta = "片头 " + formatClock(time.Duration(p.skipMarker.IntroSec)*time.Second)
		}
		outroMeta := "片尾 未设"
		if p.skipMarker.OutroSec > 0 {
			outroMeta = "片尾 -" + formatClock(time.Duration(p.skipMarker.OutroSec)*time.Second)
		}
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
			ui.Text(introMeta).Style(style.FontSize(12), style.TextColor(colMuted))
			ui.Box().Style(style.Grow(1), style.Basis(0))
			if dur > 0 {
				ui.Text(formatClock(p.vp.Position)+" / "+formatClock(p.vp.Duration)).Style(style.FontSize(11.5), style.TextColor(colFaint))
				ui.Box().Style(style.Grow(1), style.Basis(0))
			}
			ui.Text(outroMeta).Style(style.FontSize(12), style.TextColor(colMuted))
		})
		ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Padding(2, 0, 4, 0)).Children(func() {
			introLabel := "设当前为片头"
			if p.skipMarker.IntroSec > 0 {
				introLabel = "更新片头 " + formatClock(time.Duration(p.skipMarker.IntroSec)*time.Second)
			}
			outroLabel := "设当前为片尾"
			if p.skipMarker.OutroSec > 0 {
				outroLabel = "更新片尾 -" + formatClock(time.Duration(p.skipMarker.OutroSec)*time.Second)
			}
			skipActionPill(introLabel, p.skipMarker.IntroSec > 0).OnClick(s.action(func() {
				s.markIntroEnd(p)
			}))
			skipActionPill(outroLabel, p.skipMarker.OutroSec > 0).OnClick(s.action(func() {
				s.markOutroStart(p)
			}))
		})
		ui.Row().Style(style.Width(style.Fill), style.MinHeight(46), style.Align(style.Center), style.BorderColor(colLineSoft), style.BorderWidth(1, 0, 0, 0)).Children(func() {
			ui.Text("本剧自动跳过").Style(style.FontSize(13.5), style.TextColor(colText), style.Grow(1), style.Basis(0))
			switchControl(p.skipActive()).Role(ui.RoleCheckBox).Label("本剧自动跳过").Checked(p.skipActive()).OnClick(s.action(func() {
				s.toggleShowSkipEnabled(p)
			}))
		})
		if p.hasSkipMarkers() {
			clearRow := ui.Row().Style(style.Width(style.Fill), style.MinHeight(44), style.Align(style.Center), style.BorderColor(colLineSoft), style.BorderWidth(1, 0, 0, 0)).Role(ui.RoleButton).Label("清除标记")
			clearRow.Children(func() {
				ui.Text("清除标记").Style(style.FontSize(13.5), style.TextColor(colMuted), style.Grow(1), style.Basis(0))
				ui.Text("清除").Style(style.FontSize(12), style.TextColor(colFaint))
			})
			clearRow.OnClick(s.action(func() {
				s.clearSkipMarker(p)
			}))
		}
	})
}

func skipActionPill(label string, on bool) ui.Element {
	bg, fg, brd := colFlat, colText, colLine
	if on {
		bg, fg, brd = colAccentSft, colAccentLt, colAccentBrd
	}
	btn := ui.Row().Style(
		style.Grow(1), style.Basis(0), style.MinWidth(0), style.Height(40),
		style.Align(style.Center), style.Justify(style.Center),
		style.Background(bg), style.BorderWidth(1), style.BorderColor(brd),
		style.Radius(999), style.Padding(0, 12),
	).Role(ui.RoleButton).Label(label)
	btn.Children(func() {
		ui.Text(label).Style(style.FontSize(12.5), style.FontWeight(style.Bold), style.TextColor(fg), style.SingleLine(true), style.MaxLines(1))
	})
	return btn
}

// landscapeSkipControls renders compact one-tap intro/outro controls inside the fullscreen More drawer.
func (s *shell) landscapeSkipControls(p *playerState) {
	if p.live {
		return
	}
	ui.Text("片头片尾").Style(style.FontSize(12), style.TextColor(colMuted), style.Padding(8, 0, 4, 0))
	ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(6)).Children(func() {
		chip(introChipLabel(p.skipMarker.IntroSec), p.skipMarker.IntroSec > 0).Role(ui.RoleButton).OnClick(s.action(func() {
			s.markIntroEnd(p)
		}))
		chip(outroChipLabel(p.skipMarker.OutroSec), p.skipMarker.OutroSec > 0).Role(ui.RoleButton).OnClick(s.action(func() {
			s.markOutroStart(p)
		}))
		if p.hasSkipMarkers() {
			toggleText := "跳过：关"
			if p.skipActive() {
				toggleText = "跳过：开"
			}
			chip(toggleText, p.skipActive()).Role(ui.RoleButton).OnClick(s.action(func() {
				s.toggleShowSkipEnabled(p)
			}))
			chip("清除", false).Role(ui.RoleButton).OnClick(s.action(func() {
				s.clearSkipMarker(p)
			}))
		}
	})
}
