package comments

import (
	"context"
	"crypto/sha256"
	"os"

	"github.com/mp-pinheiro/substrate/internal/config"
)

type Source struct {
	Name    string
	Content []byte
}

type primedKey struct {
	lang string
	sum  [sha256.Size]byte
}

func (s *Scanner) Prime(ctx context.Context, lm *config.LangMap, sources []Source) {
	s.primed = nil
	if !s.Scoped || len(s.sgArgs) == 0 || s.checkPolicy() != nil {
		return
	}
	var jobs []scanJob
	var keys []primedKey
	defer func() {
		for _, job := range jobs {
			_ = os.Remove(job.path)
		}
	}()
	for _, source := range sources {
		entry, ok := s.cfg.ScopedEntryForChange(lm, source.Name, source.Content, nil)
		if !ok || entry.Mode != "ast" || entry.ASTLang == "" {
			continue
		}
		path, err := stageSourceAST(source.Name, source.Content)
		if err != nil {
			return
		}
		jobs = append(jobs, sourceJob(path, entry, source.Content))
		keys = append(keys, primedKey{lang: entry.ASTLang, sum: sha256.Sum256(source.Content)})
	}
	if len(jobs) < 2 {
		return
	}
	astSet, err := s.extractAST(ctx, jobs, true)
	if err != nil {
		return
	}
	s.primed = make(map[primedKey][]sgMatch, len(jobs))
	for i, job := range jobs {
		s.primed[keys[i]] = astSet[job.path]
	}
}
