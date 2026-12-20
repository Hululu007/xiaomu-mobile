// Update check （检查更新）: ask GitHub for the latest release of
// this repo and compare it with the running version. Distribution
// is APK-direct / unsigned-IPA (no stores). Android downloads the
// APK and hands it to the system installer; other platforms open
// the release link.
package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Version is the app version. mygo.json's version field is the
// build manifest's copy; keep the two in step when releasing.
const Version = "0.1.10"

// The releases list includes published prereleases used to distribute betas.
const updateLatestURL = "https://api.github.com/repos/arixbit/xiaomu-mobile/releases?per_page=20"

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
	TagName string `json:"tag_name"`
	Draft   bool   `json:"draft"`
	Body    string `json:"body"`
	HTMLURL string `json:"html_url"`
	Assets  []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
	} `json:"assets"`
}

// CheckUpdate compares published GitHub releases with Version.
// Network and API failures return an error for the UI to report.
func (s *Service) CheckUpdate(ctx context.Context) (UpdateInfo, error) {
	url := s.updateURL
	if url == "" {
		url = updateLatestURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return UpdateInfo{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "xiaomu-mobile/"+Version)
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return UpdateInfo{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return UpdateInfo{}, fmt.Errorf("update check: HTTP %d", resp.StatusCode)
	}
	var releases []ghRelease
	if err := json.NewDecoder(resp.Body).Decode(&releases); err != nil {
		return UpdateInfo{}, err
	}
	return availableUpdate(releases, runtime.GOOS), nil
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
