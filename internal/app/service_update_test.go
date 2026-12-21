package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// bumpVersion returns v with its last numeric segment incremented,
// so the tests stay valid when Version moves.
func bumpVersion(v string) string {
	parts := strings.Split(v, ".")
	n, _ := strconv.Atoi(parts[len(parts)-1])
	parts[len(parts)-1] = strconv.Itoa(n + 1)
	return strings.Join(parts, ".")
}

// releaseServer fakes the GitHub releases endpoint with made-up
// release data only. It also records the request headers.
func releaseServer(t *testing.T, status int, payload any, gotHeaders *http.Header) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if gotHeaders != nil {
			*gotHeaders = r.Header.Clone()
		}
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(payload)
	}))
	t.Cleanup(server.Close)
	return server
}

func updateTestService(t *testing.T, server *httptest.Server) *Service {
	t.Helper()
	_, s := newTestService(t)
	s.updateURL = server.URL + "/repos/arixbit/xiaomu-mobile/releases"
	return s
}

func TestCheckUpdateHasUpdate(t *testing.T) {
	t.Run("APK only", func(t *testing.T) { checkUpdateHasUpdate(t, false) })
	t.Run("APK and IPA", func(t *testing.T) { checkUpdateHasUpdate(t, true) })
}

func checkUpdateHasUpdate(t *testing.T, withIPA bool) {
	t.Helper()
	latest := bumpVersion(Version)
	assets := []map[string]any{
		{"name": "xiaomu-" + latest + ".ipa", "browser_download_url": "https://example.com/dl/xiaomu-" + latest + ".ipa"},
		{"name": "xiaomu-" + latest + ".apk", "browser_download_url": "https://example.com/dl/xiaomu-" + latest + ".apk"},
		{"name": "SHA256SUMS", "browser_download_url": "https://example.com/dl/SHA256SUMS"},
	}
	if !withIPA {
		assets = assets[1:]
	}
	var headers http.Header
	server := releaseServer(t, http.StatusOK, []map[string]any{{"tag_name": "v" + Version}, {
		"tag_name": "v" + bumpVersion(latest), "draft": true,
	}, {"tag_name": "v9.9.9-dev"}, {
		"tag_name":   "v" + latest,
		"prerelease": true,
		"name":       "小幕 v" + latest,
		"body":       "修了几个问题。",
		"html_url":   "https://example.com/releases/v" + latest,
		"assets":     assets,
	}}, &headers)
	s := updateTestService(t, server)

	info, err := s.CheckUpdate(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !info.HasUpdate {
		t.Fatalf("HasUpdate = false, want true (latest %s, current %s)", latest, Version)
	}
	if info.LatestVersion != latest {
		t.Fatalf("LatestVersion = %q, want %q", info.LatestVersion, latest)
	}
	if info.Notes != "修了几个问题。" {
		t.Fatalf("Notes = %q", info.Notes)
	}
	if info.DownloadURL != "https://example.com/dl/xiaomu-"+latest+".apk" {
		t.Fatalf("DownloadURL = %q, want the APK asset", info.DownloadURL)
	}
	if info.ReleaseURL != "https://example.com/releases/v"+latest {
		t.Fatalf("ReleaseURL = %q", info.ReleaseURL)
	}
	if got := headers.Get("Accept"); got != "application/vnd.github+json" {
		t.Fatalf("Accept header = %q", got)
	}
	if got := headers.Get("User-Agent"); got != "xiaomu-mobile/"+Version {
		t.Fatalf("User-Agent header = %q", got)
	}
}

func TestCheckUpdateNoAPKAssetFallsBackToReleasePage(t *testing.T) {
	latest := bumpVersion(Version)
	server := releaseServer(t, http.StatusOK, []map[string]any{{
		"tag_name": "v" + latest,
		"html_url": "https://example.com/releases/v" + latest,
		"assets":   []map[string]any{},
	}}, nil)
	s := updateTestService(t, server)

	info, err := s.CheckUpdate(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !info.HasUpdate || info.HasPackage || info.DownloadURL != info.ReleaseURL {
		t.Fatalf("info = %+v, want HasUpdate with DownloadURL = release page", info)
	}
}

func TestAvailableUpdateByPlatform(t *testing.T) {
	var releases []ghRelease
	if err := json.Unmarshal([]byte(`[
		{"tag_name":"v99.3.0","assets":[{"name":"xiaomu.ipa","browser_download_url":""}]},
		{"tag_name":"v99.2.0","html_url":"https://example.com/new","assets":[
			{"name":"xiaomu.APK","browser_download_url":"https://example.com/new.apk"}]},
		{"tag_name":"v99.1.0","html_url":"https://example.com/both","assets":[
			{"name":"xiaomu.apk","browser_download_url":"https://example.com/both.apk"},
			{"name":"xiaomu.ipa","browser_download_url":"https://example.com/both.ipa"}]}
	]`), &releases); err != nil {
		t.Fatal(err)
	}
	android := availableUpdate(releases, "android")
	if !android.HasPackage || android.LatestVersion != "99.2.0" || android.DownloadURL != "https://example.com/new.apk" {
		t.Fatalf("expected newest Android package, got %+v", android)
	}
	ios := availableUpdate(releases, "ios")
	if !ios.HasPackage || ios.LatestVersion != "99.1.0" || ios.ReleaseURL != "https://example.com/both" {
		t.Fatalf("expected newest release containing an IPA, got %+v", ios)
	}
	if info := availableUpdate(releases[:2], "ios"); info.HasPackage {
		t.Fatalf("APK or missing download URL should not advertise an IPA: %+v", info)
	}
}

func TestCheckUpdateUpToDate(t *testing.T) {
	server := releaseServer(t, http.StatusOK, []map[string]any{{
		"tag_name": "v" + Version,
		"html_url": "https://example.com/releases/v" + Version,
		"assets": []map[string]any{
			{"name": "xiaomu.apk", "browser_download_url": "https://example.com/dl/xiaomu.apk"},
		},
	}}, nil)
	s := updateTestService(t, server)

	info, err := s.CheckUpdate(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if info.HasUpdate {
		t.Fatalf("HasUpdate = true for the running version %s", Version)
	}
	if info.LatestVersion != Version {
		t.Fatalf("LatestVersion = %q, want %q", info.LatestVersion, Version)
	}
}

func TestCheckUpdateFailure(t *testing.T) {
	t.Run("http 500", func(t *testing.T) {
		server := releaseServer(t, http.StatusInternalServerError, nil, nil)
		s := updateTestService(t, server)
		if _, err := s.CheckUpdate(context.Background()); err == nil {
			t.Fatal("want error on HTTP 500")
		}
	})
	t.Run("unreachable", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		url := server.URL
		server.Close() // nothing listens there anymore
		_, s := newTestService(t)
		s.updateURL = url
		if _, err := s.CheckUpdate(context.Background()); err == nil {
			t.Fatal("want error when the endpoint is unreachable")
		}
	})
	t.Run("bad json", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("not json"))
		}))
		t.Cleanup(server.Close)
		s := updateTestService(t, server)
		if _, err := s.CheckUpdate(context.Background()); err == nil {
			t.Fatal("want error on malformed JSON")
		}
	})
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.0.2", "0.0.1", 1},
		{"0.0.1", "0.0.1", 0},
		{"0.0.1", "0.0.2", -1},
		{"0.1", "0.0.9", 1},
		{"1.0.0", "0.9.9", 1},
		{"0.0", "0.0.0", 0},
		{"", "0.0.1", -1},
	}
	for _, tc := range cases {
		if got := compareVersions(tc.a, tc.b); got != tc.want {
			t.Errorf("compareVersions(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func mirrorFixture(v string) ghRelease {
	release := ghRelease{TagName: "mobile-v" + v}
	for _, name := range []string{"xiaomu-" + v + ".apk", "xiaomu-" + v + ".ipa", "SHA256SUMS"} {
		release.Assets = append(release.Assets, releaseAsset{Name: name, BrowserDownloadURL: cnbDownload + v + "/" + name})
	}
	return release
}

func TestMirrorWithGitHubOffline(t *testing.T) {
	offline := releaseServer(t, http.StatusServiceUnavailable, nil, nil)
	current := mirrorFixture(Version)
	next := mirrorFixture(bumpVersion(Version))
	for _, tc := range []struct {
		name    string
		release ghRelease
		want    string
	}{
		{"current", current, Version},
		{"newer", next, bumpVersion(Version)},
		{"old", mirrorFixture("0.0.1"), ""},
		{"desktop", ghRelease{TagName: "desktop-v9.9.9", Assets: next.Assets}, ""},
		{"incomplete", ghRelease{TagName: current.TagName, Assets: current.Assets[:2]}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var headers http.Header
			server := releaseServer(t, http.StatusOK, []ghRelease{tc.release}, &headers)
			info, err := checkUpdate(context.Background(), server.URL, offline.URL, "android")
			if headers.Get("Accept") != "application/json" || (err != nil) != (tc.want == "") || info.LatestVersion != tc.want || info.HasUpdate != (tc.want == bumpVersion(Version)) {
				t.Fatalf("info=%+v, err=%v", info, err)
			}
		})
	}
}

func TestMirrorSelection(t *testing.T) {
	v := bumpVersion(Version)
	mirror := mirrorFixture(v)
	cnb := releaseServer(t, http.StatusOK, []ghRelease{mirror}, nil)
	gh := func(version string) *httptest.Server {
		return releaseServer(t, http.StatusOK, []ghRelease{{
			TagName: "v" + version, Body: "official", HTMLURL: "https://example.com/release",
			Assets: []releaseAsset{{"app.apk", "https://example.com/app.apk"}, {"app.ipa", "https://example.com/app.ipa"}},
		}}, nil)
	}
	same := gh(v)
	multiple := releaseServer(t, http.StatusOK, []ghRelease{mirrorFixture(bumpVersion(v)), mirror}, nil)
	offline := releaseServer(t, http.StatusServiceUnavailable, nil, nil)
	if info, err := checkUpdate(context.Background(), multiple.URL, offline.URL, "android"); err != nil || info.LatestVersion != bumpVersion(v) {
		t.Fatalf("highest offline mirror: %+v, err=%v", info, err)
	}
	page := "https://cnb.cool/arixbit/xiaomu-releases/-/releases/tag/mobile-v" + v
	for _, platform := range []string{"android", "ios"} {
		info, err := checkUpdate(context.Background(), multiple.URL, same.URL, platform)
		want := page
		if platform == "android" {
			want = cnbDownload + v + "/xiaomu-" + v + ".apk"
		}
		if err != nil || info.Notes != "official" || !info.HasUpdate || !info.HasPackage || info.ReleaseURL != page || info.DownloadURL != want {
			t.Fatalf("%s mirror: %+v, err=%v", platform, info, err)
		}
	}
	newer := gh(bumpVersion(v))
	for _, server := range []*httptest.Server{cnb, releaseServer(t, 200, []ghRelease{}, nil), releaseServer(t, 503, nil, nil)} {
		info, err := checkUpdate(context.Background(), server.URL, newer.URL, "android")
		if err != nil || info.LatestVersion != bumpVersion(v) || info.DownloadURL != "https://example.com/app.apk" {
			t.Fatalf("GitHub fallback: %+v, err=%v", info, err)
		}
	}
}

func TestMirrorRejectsInvalidReleases(t *testing.T) {
	for name, change := range map[string]func(*ghRelease){
		"draft":         func(r *ghRelease) { r.Draft = true },
		"prerelease":    func(r *ghRelease) { r.Prerelease = true },
		"short":         func(r *ghRelease) { r.TagName = "mobile-v99.1" },
		"desktop":       func(r *ghRelease) { r.TagName = "desktop-v99.1.2" },
		"no apk":        func(r *ghRelease) { r.Assets = r.Assets[1:] },
		"no ipa":        func(r *ghRelease) { r.Assets[1] = r.Assets[0] },
		"no sums":       func(r *ghRelease) { r.Assets = r.Assets[:2] },
		"other version": func(r *ghRelease) { r.Assets[0] = mirrorFixture("99.1.1").Assets[0] },
		"wrong host":    func(r *ghRelease) { r.Assets[2].BrowserDownloadURL = "https://example.com/SHA256SUMS" },
		"signed":        func(r *ghRelease) { r.Assets[1].BrowserDownloadURL += "?sig=private" },
	} {
		r := mirrorFixture("99.1.2")
		change(&r)
		if info := mirrorUpdate([]ghRelease{r}, "ios"); info.LatestVersion != "" {
			t.Errorf("accepted %s", name)
		}
	}
}

func TestMirrorShortWaitAndCancellation(t *testing.T) {
	cnb := releaseServer(t, 200, []ghRelease{mirrorFixture(Version)}, nil)
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer slow.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	info, err := checkUpdate(ctx, cnb.URL, slow.URL, "ios")
	if err != nil || info.LatestVersion != Version || info.HasUpdate {
		t.Fatalf("slow GitHub: %+v, err=%v", info, err)
	}
	stop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { cancel() }))
	defer stop.Close()
	if _, err := checkUpdate(ctx, cnb.URL, stop.URL, "ios"); err != context.Canceled {
		t.Fatalf("cancellation: %v", err)
	}
}

func TestMirrorCannotOverrideEmptyGitHubReleaseList(t *testing.T) {
	v := bumpVersion(Version)
	cnb := releaseServer(t, http.StatusOK, []ghRelease{mirrorFixture(v)}, nil)
	for name, releases := range map[string][]ghRelease{
		"empty":       {},
		"draft only":  {{TagName: "v" + v, Draft: true}},
		"invalid tag": {{TagName: "v" + v + "-dev"}},
	} {
		t.Run(name, func(t *testing.T) {
			github := releaseServer(t, http.StatusOK, releases, nil)
			info, err := checkUpdate(context.Background(), cnb.URL, github.URL, "android")
			if err != nil || info != (UpdateInfo{}) {
				t.Fatalf("no published GitHub release: info=%+v err=%v", info, err)
			}
		})
	}
}
