// GitHub publishes mobile releases. CNB mirrors complete, tested builds.
package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Version is the app version. mygo.json's version field is the
// build manifest's copy; keep the two in step when releasing.
const Version = "0.1.11"

// The releases list includes published prereleases used to distribute betas.
const updateLatestURL = "https://api.github.com/repos/arixbit/xiaomu-mobile/releases?per_page=20"

const cnbReleases = "https://cnb.cool/arixbit/xiaomu-releases/-/releases"
const cnbDownload = cnbReleases + "/download/mobile-v"

// UpdateInfo is the result of a CheckUpdate call.
type UpdateInfo struct {
	HasUpdate     bool
	HasPackage    bool   // release includes an installer for this platform
	LatestVersion string // release tag without the leading "v"
	Notes         string // release body, may be empty
	DownloadURL   string // APK direct link, or the release page when no APK asset
	ReleaseURL    string // release page
}

type ghRelease struct {
	TagName    string         `json:"tag_name"`
	Draft      bool           `json:"draft"`
	Prerelease bool           `json:"prerelease"`
	Body       string         `json:"body"`
	HTMLURL    string         `json:"html_url"`
	Assets     []releaseAsset `json:"assets"`
}

type releaseAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

// CheckUpdate prefers the matching CNB mirror, without letting an old
// mirror hide a new GitHub release or a platform-specific prerelease.
func (s *Service) CheckUpdate(ctx context.Context) (UpdateInfo, error) {
	if s.updateURL != "" {
		return checkUpdate(ctx, "", s.updateURL, runtime.GOOS)
	}
	return checkUpdate(ctx, cnbReleases+"?page_size=20", updateLatestURL, runtime.GOOS)
}

func checkUpdate(ctx context.Context, mirrorURL, githubURL, platform string) (UpdateInfo, error) {
	var mirrors []ghRelease
	if mirrorURL != "" {
		mirrors, _ = fetchReleases(ctx, mirrorURL, "application/json", 4*time.Second)
	}
	if ctx.Err() != nil {
		return UpdateInfo{}, ctx.Err()
	}
	// A complete mirror at least as new as this install can answer
	// on its own. Give GitHub a short chance to report a newer build.
	mirror := mirrorUpdate(mirrors, platform)
	timeout := 11 * time.Second
	if mirror.HasPackage {
		timeout = 2 * time.Second
	}
	releases, err := fetchReleases(ctx, githubURL, "application/vnd.github+json", timeout)
	if ctx.Err() != nil {
		return UpdateInfo{}, ctx.Err()
	}
	if err != nil {
		if mirror.HasPackage {
			return mirror, nil
		}
		return UpdateInfo{}, err
	}
	// A successful empty or draft-only list is authoritative too.
	official := availableUpdate(releases, platform)
	if official.HasPackage {
		for _, rel := range mirrors {
			if rel.TagName != "mobile-v"+official.LatestVersion {
				continue
			}
			if match := mirrorUpdate([]ghRelease{rel}, platform); match.HasPackage {
				match.Notes = official.Notes
				return match, nil
			}
		}
	}
	return official, nil
}

func fetchReleases(ctx context.Context, endpoint, accept string, timeout time.Duration) ([]ghRelease, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", "xiaomu-mobile/"+Version)
	client := &http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("update check: request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("update check: HTTP %d", resp.StatusCode)
	}
	var releases []ghRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&releases); err != nil {
		return nil, err
	}
	return releases, nil
}

func mobileVersion(version string) bool {
	return strings.Count(version, ".") == 2 && numericReleaseVersion(version)
}

// A mirror is usable only as a set. Never use a CDN link from metadata.
func mirrorUpdate(releases []ghRelease, platform string) UpdateInfo {
	var best UpdateInfo
	for _, rel := range releases {
		v, ok := strings.CutPrefix(rel.TagName, "mobile-v")
		if !ok || rel.Draft || rel.Prerelease || !mobileVersion(v) ||
			compareVersions(v, Version) < 0 ||
			compareVersions(v, best.LatestVersion) <= 0 {
			continue
		}
		base := cnbDownload + v + "/"
		apk, ipa := "xiaomu-"+v+".apk", "xiaomu-"+v+".ipa"
		assets := make(map[string]string)
		for _, asset := range rel.Assets {
			assets[asset.Name] = asset.BrowserDownloadURL
		}
		if assets[apk] != base+apk || assets[ipa] != base+ipa || assets["SHA256SUMS"] != base+"SHA256SUMS" {
			continue
		}
		page := cnbReleases + "/tag/" + rel.TagName
		best = UpdateInfo{HasUpdate: compareVersions(v, Version) > 0, HasPackage: true, LatestVersion: v,
			Notes: rel.Body, ReleaseURL: page, DownloadURL: base + apk}
		if platform == "ios" {
			best.DownloadURL = page
		}
	}
	return best
}

// A newer release for just one platform must not hide an available
// update for the other. Keep the release page as a manual fallback.
func availableUpdate(releases []ghRelease, platform string) UpdateInfo {
	suffix := ".apk"
	if platform == "ios" {
		suffix = ".ipa"
	}
	var latest, available UpdateInfo
	for _, rel := range releases {
		version := strings.TrimPrefix(strings.TrimSpace(rel.TagName), "v")
		if rel.Draft || !numericReleaseVersion(version) {
			continue
		}
		info := UpdateInfo{
			HasUpdate:     compareVersions(version, Version) > 0,
			LatestVersion: version,
			Notes:         rel.Body,
			DownloadURL:   rel.HTMLURL,
			ReleaseURL:    rel.HTMLURL,
		}
		for _, a := range rel.Assets {
			if a.BrowserDownloadURL == "" {
				continue
			}
			name := strings.ToLower(a.Name)
			if strings.HasSuffix(name, ".apk") && info.DownloadURL == rel.HTMLURL {
				info.DownloadURL = a.BrowserDownloadURL
			}
			if strings.HasSuffix(name, suffix) {
				info.HasPackage = true
			}
		}
		if latest.LatestVersion == "" || compareVersions(version, latest.LatestVersion) > 0 {
			latest = info
		}
		if info.HasUpdate && info.HasPackage && compareVersions(version, available.LatestVersion) > 0 {
			available = info
		}
	}
	if available.HasUpdate {
		return available
	}
	return latest
}

func numericReleaseVersion(version string) bool {
	parts := strings.Split(version, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return false
	}
	for _, part := range parts {
		if strings.Trim(part, "0123456789") != "" {
			return false
		}
		if _, err := strconv.Atoi(part); err != nil {
			return false
		}
	}
	return true
}

// compareVersions compares dotted numeric versions ("0.0.2" vs
// "0.0.1"); missing or non-numeric segments count as 0. Returns
// -1, 0 or 1.
func compareVersions(a, b string) int {
	as := strings.Split(a, ".")
	bs := strings.Split(b, ".")
	for i := 0; i < len(as) || i < len(bs); i++ {
		av, bv := 0, 0
		if i < len(as) {
			av, _ = strconv.Atoi(strings.TrimSpace(as[i]))
		}
		if i < len(bs) {
			bv, _ = strconv.Atoi(strings.TrimSpace(bs[i]))
		}
		if av != bv {
			if av < bv {
				return -1
			}
			return 1
		}
	}
	return 0
}
