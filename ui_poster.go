// Poster loading for remote cover images. Replaces ui/netimage: its
// cache abandons pictures that are not re-asked for within 2 seconds,
// which fits continuously-rendered views but not this app's
// render-on-update shell — slow CDNs lost the race and covers stayed
// placeholders. This loader shares in-flight downloads (browser UA +
// same-origin Referer for anti-hotlink CDNs), decodes, keeps the
// bitmap in memory, saves reusable originals on disk, and asks the
// shell to redraw when the cover lands.
// A visible failed cover gets one automatic retry after a cooldown.
package main

import (
	"container/list"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/logging"
)

type posterSource struct {
	rawURL, key string
	maxSide     int
	thumbnail   bool
}

type posterEntry struct {
	src     ui.ImageSource
	recent  *list.Element
	bytes   int
	retryAt time.Time
}

type posterCache struct {
	mu           sync.Mutex
	entries      map[string]*posterEntry
	client       *http.Client
	recent       list.List
	bytes        int
	pending      int
	thumbPending int
	requests     map[string]*posterRequest

	// UI thread only. Defer nearby covers until all visible ones have been considered.
	prefetch []func()

	diskDir string
	diskMu  sync.Mutex
}

type posterRequest struct {
	done chan struct{}
	data []byte
	err  error
}

var posters = &posterCache{
	entries: map[string]*posterEntry{},
	client:  &http.Client{Timeout: 30 * time.Second},
}

const posterUA = "Mozilla/5.0 (Linux; Android 13; Pixel 7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Mobile Safari/537.36"

const (
	posterCacheMaxEntries = 192
	posterCacheMaxBytes   = 32 << 20
	posterPrefetchMargin  = 120
	posterMaxLoads        = 4
	thumbnailMaxLoads     = 12
	posterMaxDecodes      = 4
	posterRetryDelay      = 5 * time.Second
)

// posterImage renders the cover at rawURL, or a placeholder box while
// it loads (or after it failed). maxSide bounds the decoded bitmap.
func posterImage(c *ui.Context, rawURL string, maxSide int) ui.Element {
	return posterImageWith(c, rawURL, rawURL, maxSide, nil)
}

// Keep the hero's decode separate from thumbnails of the same URL.
func largePosterImage(c *ui.Context, rawURL string) ui.Element {
	return posterImageWith(c, rawURL, "detail:"+rawURL, 1080, nil)
}

// load, when supplied, keeps authenticated artwork in the memory cache only.
func posterImageWith(c *ui.Context, rawURL, key string, maxSide int, load func() (ui.ImageSource, error)) ui.Element {
	source := posterSource{rawURL: rawURL, key: key, maxSide: maxSide}
	return posterImageFit(c, source, ui.Cover, nil, load)
}

func posterImageFit(
	c *ui.Context,
	source posterSource,
	fit ui.Fit,
	fallback ui.ImageSource,
	load func() (ui.ImageSource, error),
) ui.Element {
	rawURL, key := source.rawURL, source.key
	if rawURL == "" {
		if fallback != nil {
			return ui.Image(c, fallback).Fit(fit).Role(ui.RoleImage)
		}
		return ui.Box(c).Background(colPlaceholder).Role(ui.RoleImage)
	}
	posters.mu.Lock()
	entry := posters.entries[key]
	var src ui.ImageSource
	var retryAt time.Time
	if entry != nil {
		retryAt = entry.retryAt
		src = entry.src
		if entry.recent != nil {
			posters.recent.MoveToFront(entry.recent)
		}
	}
	if src == nil && load == nil && key != rawURL {
		if thumbnail := posters.entries[rawURL]; thumbnail != nil {
			src = thumbnail.src
		}
	}
	posters.mu.Unlock()
	if src == nil {
		src = fallback
	}

	var picture ui.Element
	if src != nil {
		picture = ui.Image(c, src).Fit(fit)
	} else {
		picture = ui.Box(c).Background(colPlaceholder)
	}
	picture.Role(ui.RoleImage)
	if entry != nil && retryAt.IsZero() {
		return picture
	}

	window := c.Services()
	if !retryAt.IsZero() {
		// Stop after one retry until this cover leaves and re-enters the view.
		retried := ui.Local(picture, key, func() bool { return false })
		if !picture.InView() {
			*retried = false
			return picture
		}
		if *retried {
			return picture
		}
		if wait := time.Until(retryAt); wait > 0 {
			c.After(wait)
			return picture
		}
		*retried = posters.start(source, window, load)
		return picture
	}

	if picture.InView() {
		posters.start(source, window, load)
	} else if picture.InViewMargin(posterPrefetchMargin) {
		posters.prefetch = append(posters.prefetch, func() {
			posters.start(source, window, load)
		})
	}
	return picture
}

// Only use spare slots. A later frame will reconsider the current scroll margin.
func (p *posterCache) prefetchNearby() {
	for _, start := range p.prefetch {
		start()
	}
	clear(p.prefetch)
	p.prefetch = p.prefetch[:0]
}

func (p *posterCache) start(
	source posterSource,
	window ui.Services,
	load func() (ui.ImageSource, error),
) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	// Completion redraws the view. Admit in display order on that frame
	// instead of queuing work for covers that may have scrolled away.
	pending, limit := &p.pending, posterMaxLoads
	if source.thumbnail {
		pending, limit = &p.thumbPending, thumbnailMaxLoads
	}
	if *pending >= limit {
		return false
	}

	entry := p.entries[source.key]
	if entry != nil {
		if entry.retryAt.IsZero() || time.Now().Before(entry.retryAt) {
			return false
		}
		p.recent.Remove(entry.recent)
	}

	p.entries[source.key] = &posterEntry{}
	*pending++
	go logging.Guard("fetchPoster", func() { p.fetch(source, window, load) })
	return true
}

func (p *posterCache) fetch(source posterSource, window ui.Services, load func() (ui.ImageSource, error)) {
	var src ui.ImageSource
	var err error
	defer func() {
		p.finish(source, src, err != nil)
		window.Invalidate()
	}()
	if load == nil {
		src, err = p.download(source.rawURL, source.maxSide)
	} else {
		src, err = load()
	}
	if err != nil {
		attrs := []slog.Attr{logging.Err(err)}
		if u, perr := url.Parse(source.rawURL); perr == nil {
			attrs = append(attrs, logging.URL(u))
		}
		logging.Warn(context.Background(), "poster load failed", attrs...)
	}
}

func (p *posterCache) finish(source posterSource, src ui.ImageSource, failed bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if source.thumbnail {
		p.thumbPending--
	} else {
		p.pending--
	}
	key := source.key
	if e := p.entries[key]; e != nil {
		e.src = src
		if failed {
			e.retryAt = time.Now().Add(posterRetryDelay)
		}
		if bmp, ok := src.(*ui.Bitmap); ok {
			w, h := bmp.Size()
			e.bytes = w * h * 4
		}
		p.bytes += e.bytes
		e.recent = p.recent.PushFront(key)
		for p.recent.Len() > posterCacheMaxEntries || p.bytes > posterCacheMaxBytes {
			last := p.recent.Back()
			key := last.Value.(string)
			p.bytes -= p.entries[key].bytes
			delete(p.entries, key)
			p.recent.Remove(last)
		}
	}
}

func (p *posterCache) download(rawURL string, maxSide int) (ui.ImageSource, error) {
	// The hero and thumbnail use separate decoded sizes of the same original.
	p.mu.Lock()
	if request := p.requests[rawURL]; request != nil {
		p.mu.Unlock()
		<-request.done
		if request.err != nil {
			return nil, request.err
		}
		return decodePoster(request.data, maxSide)
	}
	request := &posterRequest{done: make(chan struct{}), err: errors.New("poster download interrupted")}
	if p.requests == nil {
		p.requests = make(map[string]*posterRequest)
	}
	p.requests[rawURL] = request
	p.mu.Unlock()

	defer func() {
		p.mu.Lock()
		delete(p.requests, rawURL)
		close(request.done)
		p.mu.Unlock()
	}()
	data, src, err := p.loadPoster(rawURL, maxSide)
	request.data, request.err = data, err
	return src, err
}

var doubanPublicPoster = regexp.MustCompile(
	`^https://img9\.doubanio\.com/view/photo/[sm]_ratio_poster/public/p[0-9]+\.jpg$`,
)

func (p *posterCache) loadPoster(rawURL string, maxSide int) ([]byte, ui.ImageSource, error) {
	path := p.posterDiskPath(rawURL)
	if data := readPosterFile(path); data != nil {
		if src, err := decodePoster(data, maxSide); err == nil {
			return data, src, nil
		}
	}
	data, expires, err := p.fetchPosterBytes(rawURL)
	if err != nil {
		return nil, nil, err
	}
	src, err := decodePoster(data, maxSide)
	// img9 sometimes serves an HTML page with HTTP 200. Keep the original cache key.
	if err != nil && doubanPublicPoster.MatchString(rawURL) &&
		strings.HasPrefix(http.DetectContentType(data), "text/html") {
		alternate := strings.Replace(rawURL, "img9.", "img3.", 1)
		data, expires, err = p.fetchPosterBytes(alternate)
		if err != nil {
			return nil, nil, err
		}
		src, err = decodePoster(data, maxSide)
	}
	if err == nil && path != "" && !expires.IsZero() {
		p.savePosterFile(path, data, expires)
	}
	return data, src, err
}

const posterBodyLimit = 12 << 20

func (p *posterCache) fetchPosterBytes(rawURL string) ([]byte, time.Time, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, time.Time{}, err
	}
	req.Header.Set("User-Agent", posterUA)
	if u, err := url.Parse(rawURL); err == nil && u.Host != "" {
		req.Header.Set("Referer", u.Scheme+"://"+u.Host+"/")
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, time.Time{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, time.Time{}, &posterHTTPError{status: resp.StatusCode}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, posterBodyLimit+1))
	if err != nil {
		return nil, time.Time{}, err
	}
	if len(data) > posterBodyLimit {
		return nil, time.Time{}, errors.New("poster response exceeds size limit")
	}
	return data, posterExpiry(resp.Header, time.Now()), nil
}

// Bound pixel buffers across both download pools, including disk cache hits.
var posterDecodes = make(chan struct{}, posterMaxDecodes)

func decodePoster(data []byte, maxSide int) (ui.ImageSource, error) {
	posterDecodes <- struct{}{}
	defer func() { <-posterDecodes }()

	if maxSide <= 0 {
		maxSide = 450
	}
	if bmp, err := ui.DecodeBitmapScaled(data, maxSide); err == nil {
		return bmp, nil
	}
	return ui.DecodeImage(data)
}

type posterHTTPError struct{ status int }

func (e *posterHTTPError) Error() string {
	return "poster HTTP " + strings.TrimSpace(http.StatusText(e.status)) +
		" (" + itoa(e.status) + ")"
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [8]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
