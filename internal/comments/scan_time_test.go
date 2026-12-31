package comments

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mp-pinheiro/substrate/internal/config"
)

func TestScanCostGrowsWithTheFile(t *testing.T) {
	doc := fixtureSlash + "** The registry owns the value. */\n"
	for _, tc := range []struct {
		profile, name, head, line, tail string
		repetitions                     int
	}{
		{"python", "statements.py", "", "f(1)\n", "", 20000},
		{"python", "attributes.py", "", "v = 1\n'''Doc.'''\n", "", 3000},
		{"python", "class.py", "class A:\n", "    v = 1\n    '''Doc.'''\n", "", 3000},
		{"python", "initializer.py", "class A:\n    def __init__(self):\n", "        self.v = 1\n        '''Doc.'''\n", "", 3000},
		{"typescript", "expressions.ts", "function f() {\n", "  " + doc + "  v();\n", "}\n", 3000},
		{"typescript", "declarations.ts", "function f() {\n", "  " + doc + "  const v = 1;\n", "}\n", 20000},
		{"typescript", "interface.ts", "interface A {\n", "  " + doc + "  a: string;\n", "}\n", 20000},
		{"typescript", "chain.ts", "f()\n", "  .g(" + fixtureSlash + "* stage */ 1)\n", "", 20000},
		{"typescript", "imports.ts", "const a = {\n", "  b: () => import(" + fixtureSlash + "* webpackChunkName: 'b' */ './b'),\n", "};\n", 20000},
		{"go", "body.go", "package a\n\nfunc f() {\n", "\t" + doc, "}\n", 3000},
		{"cpp", "body.cpp", "void f() {\n", "  " + doc, "}\n", 3000},
		{"cpp", "namespaces.cpp", "", "namespace a {}\n" + fixtureSlash + "/ namespace a\n", "", 20000},
		{"lua", "docs.lua", "", "-" + "-- The registry owns the value.\nlocal v = 1\n", "", 3000},
		{"lua", "block.lua", "", "-" + "-- The registry owns the value.\n", "local v = 1\n", 3000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scanner, lm, root := profileScanner(t, tc.profile)
			scanner.cfg.Comment.Policy, scanner.cfg.Comment.DocComments = config.PolicyDirectives, config.DocCommentsAllowed
			path, output, recorder := filepath.Join(root, tc.name), filepath.Join(root, "output"), filepath.Join(root, "recorder")
			script := "#!/bin/sh\n'" + scanner.sgArgs[0] + "' \"$@\" | tee '" + output + "'\n"
			if err := os.WriteFile(recorder, []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			scanner.sgArgs[0] = recorder
			scan := func(repetitions int) int64 {
				if err := os.WriteFile(path, []byte(tc.head+strings.Repeat(tc.line, repetitions)+tc.tail), 0o600); err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				if _, err := scanner.ScanFiles(ctx, lm, []string{path}); err != nil {
					t.Fatalf("%d repetitions did not scan in time: %v", repetitions, err)
				}
				info, err := os.Stat(output)
				if err != nil {
					t.Fatal(err)
				}
				return info.Size()
			}
			if short, long := scan(200), scan(800); long > 6*short {
				t.Fatalf("ast-grep printed %d bytes for 200 repetitions and %d bytes for 800", short, long)
			}
			scan(tc.repetitions)
		})
	}
}
