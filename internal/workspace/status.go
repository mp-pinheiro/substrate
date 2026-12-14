package workspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/lifecycle"
	"github.com/mp-pinheiro/substrate/internal/vcs"
)

type status struct {
	Record
	Ahead    int      `json:"ahead"`
	Behind   int      `json:"behind"`
	Stale    bool     `json:"stale"`
	Sessions []string `json:"sessions"`
	Unpushed int      `json:"unpushed"`
}

func pendingSessions(root string, ledgers []lifecycle.SessionCheckout, changes []vcs.Change) []string {
	sessions := []string{}
	for _, ledger := range ledgers {
		if ledger.Root != root || len(ledger.OwnedPaths) == 0 {
			continue
		}
		for _, path := range ledger.OwnedPaths {
			if changes == nil || slices.ContainsFunc(changes, func(c vcs.Change) bool { return c.Path == path }) {
				sessions = append(sessions, ledger.Session)
				break
			}
		}
	}
	slices.Sort(sessions)
	return slices.Compact(sessions)
}

func (r repository) list(ctx context.Context, outsideMeta string) ([]status, error) {
	registered, err := records(r.meta)
	if err != nil {
		return nil, err
	}
	items := make([]status, 0, len(registered))
	if len(registered) == 0 {
		return items, nil
	}
	ledgers, err := lifecycle.SessionCheckouts(r.meta, "")
	if err != nil {
		return nil, fmt.Errorf("inspect workspace ledgers: %w", err)
	}
	if outsideMeta != "" {
		outside, err := lifecycle.SessionCheckouts(outsideMeta, "")
		if err != nil {
			return nil, fmt.Errorf("inspect outside workspace ledgers: %w", err)
		}
		if len(ledgers) == 0 {
			ledgers = outside
		} else {
			ledgers = append(ledgers, outside...)
		}
	}
	trunk, err := r.trunk(ctx)
	if err != nil {
		return nil, err
	}
	for _, rec := range registered {
		item, err := r.inspect(ctx, rec, trunk, ledgers)
		if err != nil {
			return nil, fmt.Errorf("inspect %s: %w", rec.Name, err)
		}
		items = append(items, item)
	}
	return items, nil
}

func (r repository) inspect(ctx context.Context, rec Record, trunk string, ledgers []lifecycle.SessionCheckout) (status, error) {
	item := status{Record: rec, Sessions: pendingSessions(rec.Path, ledgers, nil)}
	if _, err := os.Stat(rec.Path); errors.Is(err, os.ErrNotExist) {
		item.Stale = true
		return item, nil
	} else if err != nil {
		return item, fmt.Errorf("inspect workspace path: %w", err)
	}
	target, err := r.sameCheckout(ctx, rec.Path)
	if err != nil {
		return item, err
	}
	item.Stale, err = target.isStale(ctx)
	if err != nil {
		return item, err
	}
	if !item.Stale && len(item.Sessions) != 0 {
		changes, err := target.LiteralChanges(ctx)
		if err != nil {
			return item, fmt.Errorf("inspect working-copy changes: %w", err)
		}
		if len(changes) == 0 {
			item.Sessions = []string{}
		} else {
			item.Sessions = pendingSessions(rec.Path, ledgers, changes)
		}
	}
	tip, err := target.tip(ctx)
	if err != nil {
		return item, err
	}
	item.Ahead, item.Behind, err = target.distance(ctx, tip, trunk)
	if err != nil {
		return item, err
	}
	item.Unpushed, err = target.unpushed(ctx, rec, tip, trunk)
	return item, err
}

func (r repository) isStale(ctx context.Context) (bool, error) {
	if r.Kind != vcs.KindJJ {
		return false, nil
	}
	disk, err := r.run(ctx, "--ignore-working-copy", "debug", "working-copy")
	if err != nil {
		return false, err
	}
	_, rest, ok := strings.Cut(disk, `Current operation: OperationId("`)
	op, _, closed := strings.Cut(rest, `")`)
	if !ok || !closed {
		return false, errors.New("could not read the jj working copy operation")
	}
	previous, err := r.run(ctx, "--at-operation="+op, "log", "-r", "@", "--no-graph", "-T", "commit_id")
	if err != nil {
		return false, err
	}
	current, err := r.jjRevision(ctx, "@")
	return previous != current, err
}

func (r repository) trunkRef(trunk string) string {
	if r.Kind == vcs.KindGit {
		return "refs/heads/" + trunk
	}
	return trunk
}

func (r repository) distance(ctx context.Context, tip, trunk string) (int, int, error) {
	trunk = r.trunkRef(trunk)
	if r.Kind == vcs.KindJJ {
		ahead, err := r.countJJ(ctx, trunk+".."+tip)
		if err != nil {
			return 0, 0, err
		}
		behind, err := r.countJJ(ctx, tip+".."+trunk)
		return ahead, behind, err
	}
	out, err := r.run(ctx, "rev-list", "--left-right", "--count", tip+"..."+trunk)
	if err != nil {
		return 0, 0, err
	}
	fields := strings.Fields(out)
	if len(fields) != 2 {
		return 0, 0, fmt.Errorf("invalid git ahead/behind count %q", out)
	}
	ahead, aheadErr := strconv.Atoi(fields[0])
	behind, behindErr := strconv.Atoi(fields[1])
	return ahead, behind, errors.Join(aheadErr, behindErr)
}

func (r repository) unpushed(ctx context.Context, rec Record, tip, trunk string) (int, error) {
	trunk = r.trunkRef(trunk)
	if r.Kind == vcs.KindJJ {
		exclude := fmt.Sprintf("present(%s) | remote_bookmarks()", rec.Base)
		if !rec.Trunk {
			exclude += " | " + trunk
		}
		return r.countJJ(ctx, fmt.Sprintf("(%s)..(%s | bookmarks(exact:%s))", exclude, tip, strconv.Quote(rec.Bookmark)))
	}
	args := []string{"rev-list", "--count", "--ignore-missing", tip}
	bookmarkTip, err := r.branchRevision(ctx, rec.Bookmark)
	if err != nil {
		return 0, err
	}
	if bookmarkTip != "" && bookmarkTip != tip {
		args = append(args, bookmarkTip)
	}
	args = append(args, "--not", rec.Base, "--remotes")
	if !rec.Trunk {
		args = append(args, trunk)
	}
	out, err := r.run(ctx, args...)
	if err != nil {
		return 0, err
	}
	count, err := strconv.Atoi(out)
	if err != nil {
		return 0, fmt.Errorf("parse unpushed commit count: %w", err)
	}
	return count, nil
}

func (r repository) countJJ(ctx context.Context, revisions string) (int, error) {
	out, err := r.run(ctx, "--ignore-working-copy", "log", "--no-graph", "--template", `"x"`, "--revisions="+revisions)
	return len(out), err
}
