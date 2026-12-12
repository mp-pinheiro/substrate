package baselinemerge

import (
	"strings"
	"testing"
)

func TestParseGitConflicts(t *testing.T) {
	stage := func(oid, num, file string) string {
		return "100644 " + oid + " " + num + "\t" + file + "\x00"
	}
	for _, tc := range []struct {
		name  string
		index string
		want  gitConflicts
	}{
		{name: "clean"},
		{
			name:  "add add",
			index: stage("ours-oid", "2", baselinePath) + stage("their-oid", "3", baselinePath),
			want:  gitConflicts{baseline: true, ours: "ours-oid", theirs: "their-oid"},
		},
		{
			name:  "deleted on ours with unrelated conflict",
			index: stage("base-oid", "1", baselinePath) + stage("their-oid", "3", baselinePath) + stage("different", "2", "notes\n"+baselinePath),
			want:  gitConflicts{baseline: true, other: true, theirs: "their-oid"},
		},
		{
			name:  "unrelated lookalike",
			index: stage("unrelated", "2", "nested/"+baselinePath),
			want:  gitConflicts{other: true},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseGitConflicts(tc.index); got != tc.want {
				t.Fatalf("git conflicts = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestDiscardedAcceptanceContext(t *testing.T) {
	const trunk = `{"accepted":{"dup_pct":{"from":1.1,"to":1.2,"at":"2026-01-02","reason":"trunk review"}}}`
	for _, tc := range []struct {
		name   string
		branch string
		want   string
	}{
		{
			name:   "carried trunk record",
			branch: `{"accepted":{"dup_pct":{"at":"2026-01-02","from":1.1,"reason":"trunk review","to":1.2}}}`,
		},
		{
			name:   "superseded branch record",
			branch: `{"accepted":{"dup_pct":{"from":1.2,"to":1.25,"at":"2026-01-03","reason":"branch review"}}}`,
			want:   "Earlier branch acceptance for \"dup_pct\" (1.2 to 1.25 on 2026-01-03) was not applied. Reason \"branch review\"\n",
		},
		{
			name:   "new branch record",
			branch: `{"accepted":{"size":{"from":3,"to":7,"at":"2026-01-03","reason":"branch size review"}}}`,
			want:   "Earlier branch acceptance for \"size\" (3 to 7 on 2026-01-03) was not applied. Reason \"branch size review\"\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out strings.Builder
			reportDiscarded(&out, []byte(trunk), []byte(tc.branch))
			if got := out.String(); got != tc.want {
				t.Fatalf("acceptance context = %q, want %q", got, tc.want)
			}
		})
	}
}
