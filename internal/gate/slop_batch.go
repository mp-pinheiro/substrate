package gate

import (
	"context"

	"github.com/mp-pinheiro/substrate/internal/comments"
	"github.com/mp-pinheiro/substrate/internal/config"
	"github.com/mp-pinheiro/substrate/internal/slop"
)

const slopBatchFiles = 256

type slopSource struct {
	data  []byte
	found bool
	err   error
}

type slopBatch map[string]slopSource

func readSlopBatch(files []string, wanted func(string) bool, read func(string) ([]byte, bool, error)) slopBatch {
	batch := make(slopBatch, len(files))
	for _, rel := range files {
		if !wanted(rel) {
			continue
		}
		data, found, err := read(rel)
		batch[rel] = slopSource{data: data, found: found, err: err}
		if err != nil {
			break
		}
	}
	return batch
}

func (b slopBatch) prime(ctx context.Context, scanner **comments.Scanner, cfg *config.Config, lm *config.LangMap) {
	sources := make([]comments.Source, 0, len(b))
	for rel, source := range b {
		if source.err != nil {
			return
		}
		if source.found && slop.Classify(cfg, lm, rel, source.data) == slop.KindSource {
			sources = append(sources, comments.Source{Name: rel, Content: source.data})
		}
	}
	if len(sources) == 0 {
		return
	}
	if *scanner == nil {
		*scanner = slop.NewScanner(cfg)
	}
	(*scanner).Prime(ctx, lm, sources)
}
