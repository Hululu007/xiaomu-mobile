package proxy

import (
	"bytes"
	"context"
	"crypto/rand"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/arixbit/xiaomu-mobile/internal/httpx"
)

func TestSessionRoutingHeadersRefreshAndHLS(t *testing.T) {
	const mediaPlaylist = "#EXTM3U\n#EXTINF:5.0,\nseg0.ts\n"
	var expired atomic.Bool
	expired.Store(true)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "sid=fresh" && expired.Load() && r.URL.Path == "/old.m3u8" {
			http.Error(w, "expired", http.StatusForbidden)
			return
		}
		switch r.URL.Path {
		case "/fresh.m3u8":
			if r.Header.Get("Cookie") != "sid=fresh" || r.Header.Get("Referer") != "https://pan.example.com/" {
				http.Error(w, "bad headers", http.StatusForbidden)
				return
			}
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = io.WriteString(w, mediaPlaylist)
		case "/seg0.ts":
			if r.Header.Get("Cookie") != "sid=fresh" {
				http.Error(w, "missing cookie on segment", http.StatusForbidden)
				return
			}
			_, _ = w.Write([]byte("SEGMENT-BYTES"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	p, err := Start(map[string]string{"Referer": "https://other.example.com/"})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	id, localURL := p.RegisterSession(SessionConfig{
		URL:      upstream.URL + "/old.m3u8",
		Headers:  map[string]string{"Cookie": "sid=old", "Referer": "https://pan.example.com/"},
		Filename: "4k.m3u8",
		Refresh: func(context.Context) (string, map[string]string, error) {
			expired.Store(false)
			return upstream.URL + "/fresh.m3u8", map[string]string{
				"Cookie":  "sid=fresh",
				"Referer": "https://pan.example.com/",
			}, nil
		},
	})
	if !strings.HasSuffix(localURL, "/4k.m3u8") {
		t.Fatalf("expected filename preserved in local URL, got %s", localURL)
	}

	resp, err := http.Get(localURL)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status=%d body=%s", resp.StatusCode, body)
	}
	var segURL string
	for _, line := range strings.Split(string(body), "\n") {
		if strings.HasPrefix(line, "http://") {
			segURL = strings.TrimSpace(line)
		}
	}
	if !strings.Contains(segURL, "/s/"+id+"/sub?url=") {
		t.Fatalf("segment URL did not stay in session route: %s", segURL)
	}

	segResp, err := http.Get(segURL)
	if err != nil {
		t.Fatal(err)
	}
	segData, _ := io.ReadAll(segResp.Body)
	segResp.Body.Close()
	if segResp.StatusCode != http.StatusOK || string(segData) != "SEGMENT-BYTES" {
		t.Fatalf("segment status=%d data=%q", segResp.StatusCode, segData)
	}
	if got, ok := p.SessionBytesDownloaded(id); !ok || got != int64(len(mediaPlaylist)+len(segData)) {
		t.Fatalf("counted %d bytes, want only the successful upstream playlist and segment", got)
	}

	p.RemoveSession(id)
	if _, ok := p.SessionBytesDownloaded(id); ok {
		t.Fatal("the removed session's counter should be unavailable")
	}
	gone, err := http.Get(localURL)
	if err != nil {
		t.Fatal(err)
	}
	gone.Body.Close()
	if gone.StatusCode != http.StatusNotFound {
		t.Fatalf("removed session returned %d, want 404", gone.StatusCode)
	}
}

func TestSessionPlayerRangesAndSeek(t *testing.T) {
	payload := make([]byte, 3*1024*1024+12345)
	_, _ = rand.Read(payload)

	var requests atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get("Cookie") != "token=ok" {
			http.Error(w, "unauthorized", http.StatusForbidden)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Content-Type", "video/mp4")
		http.ServeContent(w, r, "movie.mp4", time.Unix(100, 0), bytes.NewReader(payload))
	}))
	defer upstream.Close()

	p, err := Start(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	id, localURL := p.RegisterSession(SessionConfig{
		URL:      upstream.URL + "/movie.mp4",
		Headers:  map[string]string{"Cookie": "token=ok"},
		Filename: "4K原画.mp4",
	})

	// The player owns prefetch. One request here must stay one upstream read.
	resp, err := http.Get(localURL)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || !bytes.Equal(got, payload) || resp.Header.Get("ETag") != `"v1"` || resp.Header.Get("Last-Modified") == "" {
		t.Fatalf("full stream: status=%d len=%d tag=%q modified=%q", resp.StatusCode, len(got), resp.Header.Get("ETag"), resp.Header.Get("Last-Modified"))
	}

	// A changed validator must return the full new representation so the
	// player can reject it instead of joining bytes from different files.
	req, _ := http.NewRequest(http.MethodGet, localURL, nil)
	req.Header.Set("Range", "bytes=1500000-")
	for _, tc := range []struct {
		tag    string
		status int
		want   []byte
	}{
		{`"v1"`, http.StatusPartialContent, payload[1500000:]},
		{`"old"`, http.StatusOK, payload},
	} {
		req.Header.Set("If-Range", tc.tag)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != tc.status || !bytes.Equal(got, tc.want) {
			t.Fatalf("If-Range %s: status=%d len=%d err=%v, want %d and %d bytes", tc.tag, resp.StatusCode, len(got), err, tc.status, len(tc.want))
		}
	}
	if got := requests.Load(); got != 3 {
		t.Fatalf("three player reads produced %d upstream requests", got)
	}
	want := int64(2*len(payload) + len(payload[1500000:]))
	if got, ok := p.SessionBytesDownloaded(id); !ok || got != want {
		t.Fatalf("counted %d bytes, want %d across the player requests", got, want)
	}
}

func TestSessionKeepsPlayerRangeConnectionsIndependent(t *testing.T) {
	// Keep one block open while the next is requested. The player uses
	// separate connections so a stalled transfer need not block the rest.
	release := make(chan struct{})
	peers := make(chan string, 2)
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("ETag", `"v1"`)
		if r.Header.Get("If-Range") == "" {
			if r.ProtoMajor != 2 {
				t.Errorf("ordinary media read lost HTTP/2: %s", r.Proto)
			}
			_, _ = io.WriteString(w, strings.Repeat("a", 128))
			return
		}
		peers <- r.RemoteAddr
		w.Header().Set("Content-Length", "1024")
		w.Header().Set("Content-Range", "bytes "+strings.TrimPrefix(r.Header.Get("Range"), "bytes=")+"/3072")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = io.WriteString(w, strings.Repeat("x", 128))
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	upstream.EnableHTTP2 = true
	upstream.StartTLS()
	defer upstream.Close()
	p, err := Start(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	defer close(release)
	for _, client := range []*http.Client{p.client, p.rangeClient} {
		tr := client.Transport.(*httpx.TracingRoundTripper).Base.(*http.Transport)
		tr.TLSClientConfig.RootCAs = upstream.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	}
	_, local := p.RegisterSession(SessionConfig{URL: upstream.URL + "/movie.mp4"})
	c := http.Client{Timeout: 2 * time.Second}
	for _, part := range []string{"", "bytes=1024-2047", "bytes=2048-3071"} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, local, nil)
		if err != nil {
			t.Fatal(err)
		}
		if part != "" {
			req.Header.Set("Range", part)
			req.Header.Set("If-Range", `"v1"`)
		}
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if part == "" {
			_, _ = io.Copy(io.Discard, resp.Body)
			continue
		}
		if resp.StatusCode != http.StatusPartialContent {
			t.Fatalf("%s status = %d", part, resp.StatusCode)
		}
	}
	if <-peers == <-peers {
		t.Fatal("parallel player ranges shared one upstream TCP connection")
	}
}

func TestPreviewExcludesDownloadBytesAndCachesVODPlaylist(t *testing.T) {
	const vodPlaylist = "#EXTM3U\n#EXT-X-TARGETDURATION:4\n#EXTINF:4,\nseg0.ts\n#EXT-X-ENDLIST\n"
	payload := make([]byte, 2*1024*1024+4096)
	_, _ = rand.Read(payload)

	var mp4Reqs, vodM3U8Reqs, liveM3U8Reqs atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/movie.mp4":
			mp4Reqs.Add(1)
			w.Header().Set("Content-Type", "video/mp4")
			http.ServeContent(w, r, "movie.mp4", time.Unix(0, 0), bytes.NewReader(payload))
		case "/vod.m3u8":
			vodM3U8Reqs.Add(1)
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = io.WriteString(w, vodPlaylist)
		case "/live.m3u8":
			liveM3U8Reqs.Add(1)
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = io.WriteString(w, "#EXTM3U\n#EXT-X-TARGETDURATION:4\n#EXTINF:4,\nseg0.ts\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	p, err := Start(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	// 1. Preview requests do not contribute to the playback download meter.
	mp4ID, mp4URL := p.RegisterSession(SessionConfig{
		URL:      upstream.URL + "/movie.mp4",
		Filename: "movie.mp4",
	})
	resp, err := http.Get(mp4URL + "?preview=1")
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusOK || !bytes.Equal(body, payload) {
		t.Fatalf("preview direct stream failed: status=%d err=%v len=%d", resp.StatusCode, err, len(body))
	}
	if got := mp4Reqs.Load(); got != 1 {
		t.Fatalf("preview upstream requests=%d, want 1", got)
	}

	// 2. VOD playlist (#EXT-X-ENDLIST) is cached across main + preview requests
	// and invalidated when session is removed.
	vodID, vodURL := p.RegisterSession(SessionConfig{
		URL:      upstream.URL + "/vod.m3u8",
		Filename: "vod.m3u8",
	})
	for _, u := range []string{vodURL, vodURL, vodURL + "?preview=1"} {
		r, err := http.Get(u)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(r.Body)
		r.Body.Close()
		if r.StatusCode != http.StatusOK || !strings.Contains(string(b), "#EXT-X-ENDLIST") {
			t.Fatalf("vod playlist failed for %s: status=%d body=%s", u, r.StatusCode, b)
		}
	}
	if got := vodM3U8Reqs.Load(); got != 1 {
		t.Fatalf("VOD playlist not cached: upstream hits=%d, want 1", got)
	}
	if got, ok := p.SessionBytesDownloaded(vodID); !ok || got != int64(len(vodPlaylist)) {
		t.Fatalf("counted %d bytes, want only one upstream playlist read", got)
	}
	if got, ok := p.SessionBytesDownloaded(mp4ID); !ok || got != 0 {
		t.Fatalf("counted %d bytes for the session that only served a preview", got)
	}
	p.RemoveSession(vodID)

	// 3. Live playlist (no #EXT-X-ENDLIST / #EXT-X-STREAM-INF) is NEVER cached.
	liveURL := p.Wrap(upstream.URL + "/live.m3u8")
	for range 2 {
		r, err := http.Get(liveURL)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.ReadAll(r.Body)
		r.Body.Close()
	}
	if got := liveM3U8Reqs.Load(); got != 2 {
		t.Fatalf("live playlist was wrongly cached: upstream hits=%d, want 2", got)
	}
}

func TestPlayerRangeCancellationStopsUpstream(t *testing.T) {
	canceled := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1048576")
		w.Header().Set("Content-Range", "bytes 1048576-2097151/4194304")
		w.WriteHeader(http.StatusPartialContent)
		w.Write(make([]byte, 32<<10))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(canceled)
	}))
	defer upstream.Close()

	p, err := Start(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	_, local := p.RegisterSession(SessionConfig{URL: upstream.URL + "/movie.mp4"})
	req, _ := http.NewRequest(http.MethodGet, local, nil)
	req.Header.Set("Range", "bytes=1048576-2097151")
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("upstream still serving abandoned player range")
	}
}
