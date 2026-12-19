package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/checkout"
	"github.com/mp-pinheiro/substrate/internal/vcs"
)

type options struct {
	verb     string
	name     string
	rev      string
	bookmark string
	checkout string
	json     bool
}

func parse(args []string) (options, error) {
	var opts options
	if len(args) == 0 {
		return opts, errors.New("usage: substrate workspace new|list|sync|done|bookmark|hook-create|hook-remove")
	}
	opts.verb, args = args[0], args[1:]
	flags := flag.NewFlagSet(opts.verb, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	switch opts.verb {
	case "new", "done", "bookmark":
		if len(args) == 0 || args[0] == "" || strings.HasPrefix(args[0], "-") {
			return opts, fmt.Errorf("workspace %s requires a name", opts.verb)
		}
		opts.name, args = args[0], args[1:]
	case "list", "sync", "hook-create", "hook-remove", "publication-bookmark", "default-branch":
	default:
		return opts, fmt.Errorf("unknown workspace command %q", opts.verb)
	}
	switch opts.verb {
	case "new":
		flags.StringVar(&opts.rev, "from", "", "")
		flags.StringVar(&opts.bookmark, "bookmark", "", "")
	case "sync":
		flags.StringVar(&opts.rev, "onto", "", "")
	case "bookmark":
		flags.StringVar(&opts.checkout, "checkout", "", "")
	}
	switch opts.verb {
	case "new", "list", "sync", "done":
		flags.BoolVar(&opts.json, "json", false, "")
	}
	if err := flags.Parse(args); err != nil {
		return opts, fmt.Errorf("parse workspace %s options: %w", opts.verb, err)
	}
	if flags.NArg() != 0 {
		return opts, fmt.Errorf("unexpected workspace argument %q", flags.Arg(0))
	}
	return opts, nil
}

type payload struct {
	Name         string `json:"name"`
	Cwd          string `json:"cwd"`
	WorktreePath string `json:"worktree_path"`
}

func Run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fail := func(code int, err error) int {
		_, _ = fmt.Fprintf(stderr, "workspace: %v\n", err)
		return code
	}
	opts, err := parse(args)
	if err != nil {
		return fail(2, err)
	}
	dir := opts.checkout
	var event payload
	if opts.verb == "hook-create" || opts.verb == "hook-remove" {
		if err := json.NewDecoder(stdin).Decode(&event); err != nil {
			return fail(2, fmt.Errorf("invalid Claude workspace hook payload: %w", err))
		}
		if opts.verb == "hook-create" {
			if event.Name == "" || !filepath.IsAbs(event.Cwd) {
				return fail(2, errors.New("WorktreeCreate requires name and absolute cwd"))
			}
			dir, opts.name = event.Cwd, event.Name
		} else {
			if !filepath.IsAbs(event.WorktreePath) {
				return fail(2, errors.New("WorktreeRemove requires an absolute worktree_path"))
			}
			dir = event.WorktreePath
		}
	}
	if dir == "" {
		dir, err = os.Getwd()
		if err != nil {
			return fail(2, err)
		}
	}
	r, err := open(ctx, dir)
	if err != nil {
		return fail(2, err)
	}
	if err := r.validateVersion(); err != nil {
		return fail(2, err)
	}
	if err := r.requireJJOnPath(); err != nil {
		return fail(1, err)
	}
	if opts.verb == "default-branch" {
		name, err := DefaultBranch(ctx, r.Repo)
		if err == nil {
			err = print(stdout, "%s\n", name)
		}
		if err != nil {
			return fail(1, err)
		}
		return 0
	}
	primary, err := r.primary(ctx)
	if err != nil {
		return fail(1, err)
	}
	backend := primary
	if primary.Kind != vcs.KindJJ && r.Kind == vcs.KindJJ {
		backend = r
	}
	layout, err := backend.prepareJJWorkspace(ctx)
	if err != nil {
		return fail(1, err)
	}
	registry, err := openWorkspaceRegistry(primary)
	if err != nil {
		return fail(1, err)
	}
	if err := r.runAction(ctx, opts, event, layout, registry, stdout); err != nil {
		return fail(1, err)
	}
	return 0
}

type result struct {
	Path     string `json:"path"`
	Name     string `json:"name"`
	Bookmark string `json:"bookmark"`
	Base     string `json:"base"`
}

func encode(out io.Writer, value any) error {
	if err := json.NewEncoder(out).Encode(value); err != nil {
		return fmt.Errorf("write workspace JSON: %w", err)
	}
	return nil
}

func print(out io.Writer, format string, args ...any) error {
	if _, err := fmt.Fprintf(out, format, args...); err != nil {
		return fmt.Errorf("write workspace output: %w", err)
	}
	return nil
}

func (r repository) runAction(ctx context.Context, opts options, event payload, layout jjWorkspaceLayout, registry workspaceRegistry, out io.Writer) error {
	primary := registry.primary
	switch opts.verb {
	case "new", "hook-create":
		rec, err := r.create(ctx, primary, opts, layout)
		if err != nil {
			return err
		}
		if opts.json {
			return encode(out, result{rec.Path, rec.Name, rec.Bookmark, rec.Base})
		}
		return print(out, "%s\n", rec.Path)
	case "bookmark":
		rec, err := r.adopt(ctx, primary, opts.name)
		if err != nil {
			return err
		}
		return print(out, "%s publishes to %s\n", rec.Path, rec.Bookmark)
	case "publication-bookmark":
		rec, exists, err := Load(primary.meta, r.Root)
		if err != nil || !exists {
			return err
		}
		return print(out, "%s\n", rec.Bookmark)
	case "list":
		items, err := primary.list(ctx, registry.outsideMeta)
		if err != nil {
			return err
		}
		if opts.json {
			return encode(out, items)
		}
		for _, item := range items {
			if err := print(out, "%s at %s (%s, ahead %d, behind %d, stale %t, unpushed %d, sessions [%s])\n", item.Name, item.Path, item.Bookmark, item.Ahead, item.Behind, item.Stale, item.Unpushed, strings.Join(item.Sessions, ", ")); err != nil {
				return err
			}
		}
		return nil
	case "sync":
		result, err := r.sync(ctx, primary.meta, opts.rev)
		if opts.json {
			return errors.Join(err, encode(out, result))
		}
		if result.Output != "" {
			if printErr := print(out, "%s\n", result.Output); printErr != nil {
				return errors.Join(err, printErr)
			}
		}
		if err == nil {
			return print(out, "%s synced onto %s; gate passed\n", result.Path, result.Onto)
		}
		return err
	case "done", "hook-remove":
		return r.runDone(ctx, primary, opts, event, out)
	}
	return nil
}

func (r repository) runDone(ctx context.Context, primary repository, opts options, event payload, out io.Writer) error {
	var rec Record
	if opts.verb == "hook-remove" {
		if r.Root != checkout.Canonical(event.WorktreePath) {
			return errors.New("worktree_path must be the root of the checkout")
		}
		var err error
		rec, err = r.recorded(primary.meta)
		if err != nil {
			return err
		}
	} else {
		all, err := records(primary.meta)
		if err != nil {
			return err
		}
		for _, record := range all {
			if record.Name == opts.name {
				rec = record
				break
			}
		}
		if rec.Name == "" {
			return fmt.Errorf("no registered workspace named %s", opts.name)
		}
	}
	if err := primary.done(ctx, rec); err != nil {
		return err
	}
	if opts.json {
		return encode(out, result{rec.Path, rec.Name, rec.Bookmark, rec.Base})
	}
	if opts.verb == "done" {
		return print(out, "removed workspace %s at %s\n", rec.Name, rec.Path)
	}
	return nil
}
