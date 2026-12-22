package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/arixbit/xiaomu-mobile/internal/config"
	"github.com/arixbit/xiaomu-mobile/internal/importer"
)

func localJSON(t *testing.T, body string) *config.Config {
	t.Helper()
	path := filepath.Join(t.TempDir(), "我的配置.json")
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := config.ReadLocal(path)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestLocalImportSingleSnapshot(t *testing.T) {
	_, svc := newTestService(t)
	svc.fetch = func(context.Context, string) (config.Response, error) {
		t.Error("local snapshot should not fetch")
		return config.Response{}, errors.New("unexpected fetch")
	}
	doc := localJSON(t, "\ufeff"+twoSiteConfig)
	p, err := svc.ImportLocalConfig(t.Context(), doc, nil)
	if err != nil || p != (importer.Progress{Total: 1, Added: 1}) {
		t.Fatalf("import = %+v, %v", p, err)
	}
	c, err := svc.CurrentConfig()
	if err != nil || c.Name != "我的配置" || !strings.HasPrefix(c.URL, config.LocalPrefix) || strings.Contains(c.URL, c.Name) {
		t.Fatalf("snapshot = %+v, %v", c, err)
	}
	sites, err := svc.Sites(c.ID)
	if err != nil || len(sites) != 2 {
		t.Fatalf("sites = %+v, %v", sites, err)
	}
	if err := svc.RefreshConfig(t.Context(), c.ID); err == nil {
		t.Fatal("local config cannot be refreshed from the network")
	}
	p, err = svc.ImportLocalConfig(t.Context(), localJSON(t, twoSiteConfig), nil)
	if err != nil || p.Duplicate != 1 || p.Added != 0 {
		t.Fatalf("repeat = %+v, %v", p, err)
	}
}

func TestLocalImportLargeDepot(t *testing.T) {
	_, svc := newTestService(t)
	var lines []config.Line
	for i := range 148 {
		lines = append(lines, config.Line{Name: fmt.Sprintf("🚀线路%d", i), URL: fmt.Sprintf("https://example.com/线路/%d", i)})
	}
	raw, err := json.Marshal(map[string]any{"urls": lines})
	if err != nil {
		t.Fatal(err)
	}
	doc := localJSON(t, string(raw))
	var active, calls atomic.Int32
	gate := make(chan struct{})
	svc.fetch = func(ctx context.Context, raw string) (config.Response, error) {
		n := active.Add(1)
		defer active.Add(-1)
		if n > 4 {
			t.Errorf("too many concurrent requests: %d", n)
		}
		if calls.Add(1) == 4 {
			close(gate)
		}
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) < time.Second {
			t.Error("expected an independent request budget")
		}
		select {
		case <-gate:
		case <-ctx.Done():
			return config.Response{}, ctx.Err()
		}
		return config.Response{URL: raw, Status: 200, Body: []byte(twoSiteConfig)}, nil
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	last := -1
	p, err := svc.ImportLocalConfig(ctx, doc, func(p importer.Progress) {
		if p.Total != 148 || p.Done() != last+1 {
			t.Fatalf("unexpected progress after %d: %+v", last, p)
		}
		last = p.Done()
	})
	if err != nil || last != 148 || p.Added != 148 || calls.Load() != 148 {
		t.Fatalf("progress = %+v, last = %d, calls = %d, err = %v", p, last, calls.Load(), err)
	}
	rows, err := svc.Configs()
	if err != nil || len(rows) != 148 || !rows[0].IsCurrent || rows[0].Name != lines[0].Name || rows[147].Name != lines[147].Name {
		t.Fatalf("wrong order or current config, rows = %d, err = %v", len(rows), err)
	}
	t.Logf("lines=%d saved=%d requests=%d", p.Total, len(rows), calls.Load())
}

func TestLocalImportMixedDepot(t *testing.T) {
	_, svc := newTestService(t)
	svc.fetch = configFetcher(twoSiteConfig)
	orig, err := svc.ImportConfig(t.Context(), "https://example.com/old", true)
	if err != nil {
		t.Fatal(err)
	}
	doc := localJSON(t, `{"urls":[
		{"name":"已有","url":"https://example.com/old"},
		{"name":"新配置","url":" https://example.com/a "},
		{"name":"重复","url":"https://example.com/a"},
		{"url":"file:///private/other.json"}, {"url":""}, {"url":"relative.json"},
		{"url":"https://example.com/bad"}, {"url":"https://example.com/depot"},
		{"url":"https://example.com/alias"}
	]}`)
	svc.fetch = func(_ context.Context, u string) (config.Response, error) {
		switch u {
		case "https://example.com/depot":
			return config.Response{Status: 200, Body: []byte(`{"urls":[{"url":"./b"},{"url":"file:///private/data"},{"url":"./depot"}]}`)}, nil
		case "https://example.com/bad":
			return config.Response{Status: 404}, nil
		case "https://example.com/alias":
			u = "https://example.com/old"
		case "https://example.com/a", "https://example.com/b":
		default:
			t.Errorf("unexpected fetch %q", u)
		}
		return config.Response{URL: u, Status: 200, Body: []byte(twoSiteConfig)}, nil
	}
	p, err := svc.ImportLocalConfig(t.Context(), doc, nil)
	if err != nil || p != (importer.Progress{Total: 11, Added: 2, Duplicate: 4, Failed: 5}) {
		t.Fatalf("mixed = %+v, %v", p, err)
	}
	rows, err := svc.Configs()
	if err != nil || len(rows) != 3 || rows[0].ID != orig[0].ConfigID || !rows[0].IsCurrent || rows[0].Name != orig[0].Name || rows[1].Name != "新配置" {
		t.Fatalf("configs = %+v, %v", rows, err)
	}
}

func TestLocalImportCancelKeepsCommitted(t *testing.T) {
	_, svc := newTestService(t)
	doc := localJSON(t, `{"urls":[{"url":"https://example.com/a"},{"url":"https://example.com/b"}]}`)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var active atomic.Int32
	svc.fetch = func(ctx context.Context, u string) (config.Response, error) {
		active.Add(1)
		defer active.Add(-1)
		if strings.HasSuffix(u, "/b") {
			<-ctx.Done()
			return config.Response{}, ctx.Err()
		}
		return config.Response{Status: 200, Body: []byte(twoSiteConfig)}, nil
	}
	p, err := svc.ImportLocalConfig(ctx, doc, func(p importer.Progress) {
		if p.Added == 1 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) || p.Added != 1 || p.Done() != 1 || active.Load() != 0 {
		t.Fatalf("cancel = %+v, %v, active = %d", p, err, active.Load())
	}
	if rows, err := svc.Configs(); err != nil || len(rows) != 1 || !rows[0].IsCurrent {
		t.Fatalf("committed = %+v, %v", rows, err)
	}
}
