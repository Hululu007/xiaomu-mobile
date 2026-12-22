package importer

import (
	"context"
	"net/url"
	"sync"
	"time"

	"github.com/arixbit/xiaomu-mobile/internal/config"
	"github.com/arixbit/xiaomu-mobile/internal/logging"
	"github.com/arixbit/xiaomu-mobile/internal/store"
)

type Progress struct {
	Total, Added, Failed, Duplicate int
}

func (p Progress) Done() int { return p.Added + p.Failed + p.Duplicate }

// ImportLocal only adds new configs. Fetch up to four documents ahead, but
// commit in file order so slow lines don't change which config becomes current.
func ImportLocal(ctx context.Context, st *store.Store, root *config.Config, fetch config.Fetcher, progress func(Progress)) (Progress, error) {
	var p Progress
	configs, err := st.ListConfigs()
	if err != nil {
		return p, err
	}
	saved := make(map[string]bool)
	current := false
	for _, c := range configs {
		saved[c.URL] = true
		current = current || c.IsCurrent
	}
	if fetch == nil {
		fetch = config.HTTPFetcher(nil)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancel()

	type task struct {
		line  config.Line
		depth int
		ready chan *config.Config
	}
	var queue []task
	seen := make(map[string]bool)
	enqueue := func(lines []config.Line, depth int) {
		p.Total += len(lines)
		for _, line := range lines {
			u, err := url.Parse(line.URL)
			switch {
			case err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || depth > 4:
				p.Failed++
			case seen[line.URL] || saved[line.URL]:
				p.Duplicate++
			default:
				seen[line.URL] = true
				queue = append(queue, task{line: line, depth: depth})
			}
		}
	}
	if len(root.Lines) > 0 {
		enqueue(root.Lines, 1)
	} else {
		p.Total = 1
		ready := make(chan *config.Config, 1)
		ready <- root
		queue = append(queue, task{line: config.Line{Name: root.Line}, ready: ready})
	}
	report := func() {
		if progress != nil {
			progress(p)
		}
	}
	report()
	for len(queue) > 0 {
		if err := ctx.Err(); err != nil {
			return p, err
		}
		for i := range min(4, len(queue)) {
			if queue[i].ready != nil {
				continue
			}
			queue[i].ready = make(chan *config.Config, 1)
			job := queue[i]
			wg.Go(func() {
				defer close(job.ready)
				defer logging.Recover("localConfig", nil)
				child, stop := context.WithTimeout(ctx, 12*time.Second)
				defer stop()
				doc, err := config.Read(child, job.line.URL, fetch)
				if err == nil && child.Err() == nil {
					job.ready <- doc
				}
			})
		}
		job := queue[0]
		queue = queue[1:]
		doc := <-job.ready
		if err := ctx.Err(); err != nil {
			return p, err
		}
		switch {
		case doc == nil:
			p.Failed++
		case len(doc.Lines) > 0:
			// Count leaf configs instead of counting the enclosing depot too.
			p.Total--
			enqueue(doc.Lines, job.depth+1)
		case len(doc.Sites) == 0:
			p.Failed++
		case saved[doc.URL]:
			p.Duplicate++
		default:
			results, err := saveDoc(st, doc, job.line.Name, VOD)
			if err != nil {
				return p, err
			}
			saved[doc.URL] = true
			p.Added++
			if !current {
				if err := st.SetCurrentConfig(results[0].ConfigID); err != nil {
					return p, err
				}
				current = true
			}
		}
		report()
	}
	return p, nil
}
