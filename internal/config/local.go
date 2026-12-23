package config

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/arixbit/xiaomu-mobile/internal/httpx"
)

// The picker returns a temporary copy. A single config keeps its site snapshot
// under a content identity, never a path that might expire or be reused.
const LocalPrefix = "local://"

func ReadLocal(filename string) (*Config, error) {
	const unreadable = "读取文件失败，请重新选择 JSON 文件"
	f, err := os.Open(filename)
	if err != nil {
		return nil, errors.New(unreadable)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New(unreadable)
	}
	body, exceeded, err := httpx.ReadLimit(f, info.Size(), maxBytes)
	if err != nil {
		return nil, errors.New(unreadable)
	}
	if exceeded {
		return nil, fmt.Errorf("配置文件不能超过 %d MB", maxBytes>>20)
	}
	body = bytes.TrimSpace(bytes.TrimPrefix(body, []byte("\xef\xbb\xbf")))
	const invalid = "请选择包含 urls 线路或 sites 影视站点的 JSON 配置"
	if !looksLikeJSON(body) {
		return nil, errors.New(invalid)
	}
	base := fmt.Sprintf("%s%x/config.json", LocalPrefix, sha256.Sum256(body))
	doc, err := parseDoc(base, Response{Body: body})
	if err != nil || len(doc.Sites)+len(doc.Lines) == 0 {
		return nil, errors.New(invalid)
	}
	doc.Line = strings.TrimSuffix(filepath.Base(filename), filepath.Ext(filename))
	if len(doc.Lines) == 0 {
		// The picker grants access to one file, not its siblings.
		for _, site := range doc.Sites {
			if localRef(site.API) || localRef(site.Jar) || localRef(site.Ext) {
				return nil, errors.New("本地配置引用了其他文件，请改用完整的网络地址")
			}
		}
		for _, parser := range doc.Parsers {
			if localRef(parser.URL) {
				return nil, errors.New("解析接口请使用完整的网络地址")
			}
		}
	}
	return doc, nil
}

func localRef(ref string) bool {
	ref = strings.ToLower(ref)
	return strings.Contains(ref, LocalPrefix) || strings.Contains(ref, "file://")
}
