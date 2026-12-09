package advisory

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type part struct {
	key    string
	locals []string
	tokens int
}

type builder struct {
	part
	text strings.Builder
	ids  map[string]int
}

func newPart() builder {
	return builder{ids: make(map[string]int)}
}

func (b *builder) add(token, local string) {
	b.tokens++
	if local == "" {
		fmt.Fprintf(&b.text, "%q;", token)
		return
	}
	id, ok := b.ids[local]
	if !ok {
		id = len(b.locals)
		b.ids[local] = id
		b.locals = append(b.locals, local)
	}
	fmt.Fprintf(&b.text, "#%d;", id)
}

func appendPart(parts []part, b *builder) []part {
	if b.tokens == 0 {
		return parts
	}
	b.key = b.text.String()
	parts = append(parts, b.part)
	*b = newPart()
	return parts
}

type cloneFunction struct {
	source
	function
}

type resemblance struct {
	left, right int
	percent     int
}

type anchors struct {
	lang, first, second string
}

func nearPairs(funcs []cloneFunction) []resemblance {
	seen := make(map[anchors][]int)
	checked := make(map[int]int)
	var results []resemblance
	for j, fn := range funcs {
		parts := fn.Parts
		for i := 1; i < len(parts); i++ {
			if parts[i-1].tokens+parts[i].tokens < 8 {
				continue
			}
			key := anchors{fn.lang, parts[i-1].key, parts[i].key}
			bucket := seen[key]
			for _, k := range bucket {
				if k == j || checked[k] == j+1 {
					continue
				}
				checked[k] = j + 1
				if similarity := alignedSimilarity(funcs[k].Parts, parts); similarity != 0 {
					results = append(results, resemblance{k, j, similarity})
				}
			}
			if len(bucket) == 0 || bucket[len(bucket)-1] != j {
				seen[key] = append(bucket, j)
			}
		}
	}
	slices.SortFunc(results, func(a, b resemblance) int {
		if n := cmp.Compare(b.percent, a.percent); n != 0 {
			return n
		}
		if n := cmp.Compare(a.left, b.left); n != 0 {
			return n
		}
		return cmp.Compare(a.right, b.right)
	})
	return results
}

func alignedSimilarity(a, b []part) int {
	if min(len(a), len(b)) < 3 || min(len(a), len(b))*4 < max(len(a), len(b))*3 {
		return 0
	}
	stride := len(b) + 1
	weights := make([]int, (len(a)+1)*stride)
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			k := i*stride + j
			w := max(weights[k+1], weights[k+stride])
			if a[i].key == b[j].key {
				w = max(w, a[i].tokens+weights[k+stride+1])
			}
			weights[k] = w
		}
	}
	if weights[0] < 18 {
		return 0
	}
	var aTokens, bTokens int
	for _, p := range a {
		aTokens += p.tokens
	}
	for _, p := range b {
		bTokens += p.tokens
	}
	similarity := weights[0] * 100 / max(aTokens, bTokens)
	if similarity < 75 || similarity == 100 {
		return 0
	}
	forward, back := make(map[string]string), make(map[string]string)
	matched := 0
	for i, j := 0, 0; i < len(a) && j < len(b); {
		k := i*stride + j
		if a[i].key == b[j].key && weights[k] == a[i].tokens+weights[k+stride+1] {
			matched++
			for index, name := range a[i].locals {
				other := b[j].locals[index]
				if (forward[name] != "" && forward[name] != other) || (back[other] != "" && back[other] != name) {
					return 0
				}
				forward[name], back[other] = other, name
			}
			i++
			j++
		} else if weights[k] == weights[k+stride] {
			i++
		} else {
			j++
		}
	}
	if matched < 3 {
		return 0
	}
	return similarity
}

type cpdRange struct {
	Name       string
	Start, End int
}

func (r cpdRange) inside(fn cloneFunction) bool {
	return r.Name == fn.path && fn.Start <= r.Start && r.End <= fn.End
}

type cpdPair struct {
	FirstFile, SecondFile cpdRange
}

type cpdReport struct {
	Statistics struct {
		Total struct {
			Percentage *float64
			Clones     int
		}
	}
	Duplicates []cpdPair
}

func (r repo) comparison(path string) (*cpdReport, error) {
	if path == "" {
		return nil, nil
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(r.root, path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read jscpd report %s: %w", path, err)
	}
	var result cpdReport
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("decode jscpd report %s: %w", path, err)
	}
	if result.Statistics.Total.Percentage == nil || result.Duplicates == nil {
		return nil, fmt.Errorf("incomplete jscpd report")
	}
	for i := range result.Duplicates {
		row := &result.Duplicates[i]
		for _, loc := range []*cpdRange{&row.FirstFile, &row.SecondFile} {
			if loc.Name == "" || loc.Start < 1 || loc.End < loc.Start {
				return nil, fmt.Errorf("invalid range in jscpd report")
			}
			if filepath.IsAbs(loc.Name) {
				rel, err := filepath.Rel(r.root, loc.Name)
				if err != nil {
					return nil, fmt.Errorf("make jscpd source path %s relative to %s: %w", loc.Name, r.root, err)
				}
				loc.Name = rel
			} else {
				loc.Name = filepath.Clean(loc.Name)
			}
		}
	}
	return &result, nil
}

func (r repo) nearMiss(ctx context.Context, out *bytes.Buffer, report string) error {
	tracked, err := r.git(ctx, "ls-files", "-z", "--cached")
	if err != nil {
		return err
	}
	untracked, err := r.untracked(ctx)
	if err != nil {
		return err
	}
	paths := append(nulFields(tracked), untracked...)
	slices.Sort(paths)
	var sources []source
	var inputs []*parseInput
	unavailable := 0
	for _, path := range slices.Compact(paths) {
		src, ok := r.source(path)
		if !ok || !slices.Contains([]string{"go", "javascript", "typescript", "tsx"}, src.lang) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(r.root, path))
		if err != nil {
			unavailable++
			continue
		}
		sources = append(sources, src)
		inputs = append(inputs, &parseInput{lang: src.lang, data: data})
	}
	parseAll(ctx, inputs, true)
	var functions []cloneFunction
	parsed := 0
	for i, p := range inputs {
		if p.err != nil {
			unavailable++
			continue
		}
		parsed++
		for _, fn := range p.functions {
			if len(fn.Parts) >= 3 {
				functions = append(functions, cloneFunction{sources[i], fn})
			}
		}
	}
	found := nearPairs(functions)
	cpd, compareErr := r.comparison(report)
	fmt.Fprintln(out, "\n## Near-miss duplicates\n\nAdvisory only. Go and JavaScript/TypeScript function bodies with inserted or edited statements; local renames are normalized. Similar code can behave differently. jscpd remains the separate blocking check.")
	fmt.Fprintf(out, "\nScanned %d files and %d eligible function bodies; %d files unavailable.\n", parsed, len(functions), unavailable)
	if cpd == nil {
		fmt.Fprintln(out, "\njscpd comparison unavailable; candidates are unclassified.")
	} else {
		fmt.Fprintf(out, "\njscpd: %.2f%% duplication across %d reported clusters. A pair is already covered when both function ranges contain a matching jscpd pair.\n", *cpd.Statistics.Total.Percentage, cpd.Statistics.Total.Clones)
	}
	covered, shown := 0, 0
	var rows strings.Builder
	for _, pair := range found {
		a, b := functions[pair.left], functions[pair.right]
		if cpd != nil && slices.ContainsFunc(cpd.Duplicates, func(p cpdPair) bool {
			return (p.FirstFile.inside(a) && p.SecondFile.inside(b)) || (p.FirstFile.inside(b) && p.SecondFile.inside(a))
		}) {
			covered++
			continue
		}
		if shown == 20 {
			continue
		}
		shown++
		fmt.Fprintf(&rows, "| %d%% | %s %s | %s %s |\n", pair.percent, markdown(a.Name), location(a), markdown(b.Name), location(b))
	}
	if cpd == nil {
		fmt.Fprintf(out, "\nSummary: %d candidate pairs. Showing %d.\n", len(found), shown)
	} else {
		fmt.Fprintf(out, "\nSummary: %d candidate pairs; %d already covered; %d extra. Showing %d extras.\n", len(found), covered, len(found)-covered, shown)
	}
	if shown > 0 {
		fmt.Fprintln(out, "\n| Similarity | First function | Second function |\n| ---: | --- | --- |")
		out.WriteString(rows.String())
	}
	if compareErr != nil {
		fmt.Fprintln(out, "\nThe supplied jscpd JSON could not be read as a complete report.")
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("analyze near-miss duplicates: %w", err)
	}
	return nil
}

func location(f cloneFunction) string {
	return markdown(fmt.Sprintf("%s:%d-%d", f.path, f.Start, f.End))
}
