package policy

import (
	"slices"
	"testing"
)

func TestLiteralCommitMessages(t *testing.T) {
	cases := []struct {
		name, command string
		messages      []string
	}{
		{"git-separated", `git commit -m 'fix: preserve retries' --message 'Do not retry auth failures.'`, []string{"fix: preserve retries", "Do not retry auth failures."}},
		{"git-attached-and-combined", `git -C '/path with spaces' -c core.editor=true commit -m'fix: preserve retries' -am 'Do not retry auth failures.' --message='Retry timeouts.' -sqm'Only retry once.'`, []string{"fix: preserve retries", "Do not retry auth failures.", "Retry timeouts.", "Only retry once."}},
		{"git-options-consuming-values", `git commit -Smy-key -t'-mtemplate' --author '-mignored' -C '--message=original' -m 'fix: preserve retries'`, []string{"fix: preserve retries"}},
		{"git-end-of-options", `git commit -m 'fix: preserve retries' -- --message='not a message' -m'not a message'`, []string{"fix: preserve retries"}},
		{"git-literal-special-characters", `git commit -m'fix: retain literal $name' -mfix:\ \*\? -m=equals`, []string{"fix: retain literal $name", "fix: *?", "=equals"}},
		{"jj-attached-and-separated", `jj -R"$target" --config ui.editor=true ci -im'fix: preserve retries' -m 'Do not retry auth failures.'; jj describe -r @ -m='docs: add example'; jj desc --message='docs: name the flag'`, []string{"fix: preserve retries", "Do not retry auth failures.", "docs: add example", "docs: name the flag"}},
		{"jj-commit-squash-and-split", `jj commit -m'fix: preserve retries'; jj squash --into @- --message 'fix: retry once'; jj split -o @- -m'fix: retry auth errors' auth.go`, []string{"fix: preserve retries", "fix: retry once", "fix: retry auth errors"}},
		{"jj-option-values-are-not-messages", `jj split --tool '-mignore' -r @ --repository "$repo" -m 'fix: preserve retries' -- -m`, []string{"fix: preserve retries"}},
		{"jj-new", `jj new -r @- -m 'fix: preserve retries'; jj new --after @ -m'fix: continue the stack'`, []string{"fix: preserve retries", "fix: continue the stack"}},
		{"jj-workspace-add", `jj -R '/path with spaces' workspace --config ui.paginate=never add --repository=. -r @ --name test --message='fix: preserve retries' ws; jj workspace add -m'fix: new checkout' other`, []string{"fix: preserve retries", "fix: new checkout"}},
		{"jj-metaedit", `jj metaedit --author 'Dev <dev@example.test>' -r @ --message 'fix: preserve retries'; jj metaedit -m'fix: add coverage'`, []string{"fix: preserve retries", "fix: add coverage"}},
		{"git-merge", `git -C . merge --no-ff --into-name main -s ort -qm'fix: preserve retries' topic; git merge --message 'fix: join the stacks' topic`, []string{"fix: preserve retries", "fix: join the stacks"}},
		{"git-commit-tree", `git commit-tree HEAD^{tree} -p HEAD -m 'fix: preserve retries' -m'Add a control.'; git commit-tree -m=literal -pHEAD HEAD^{tree}`, []string{"fix: preserve retries", "Add a control.", "=literal"}},
		{"not-message-forms", `jj workspace rename -m 'not a message'; git commit-tree HEAD^{tree} --message 'not a valid option'; git merge -X'-mnot-a-message' -- -m`, nil},
		{"dynamic-values", `git commit -m "$message" --message="$message" -m"$body" -m 'fix: preserve retries'`, []string{"fix: preserve retries"}},
		{"substitution-and-group", `(jj desc -m $'fix: preserve retries\n\nDo not retry auth failures.'); echo "$(git commit -m 'fix: consider auth errors')"`, []string{"fix: preserve retries\n\nDo not retry auth failures.", "fix: consider auth errors"}},
		{"unrelated-arguments", `git log --grep '-mfix: not a message'; jj log -m 'not a message'; echo "git commit -m 'not a message'"`, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := LiteralCommitMessages(tc.command); !slices.Equal(got, tc.messages) {
				t.Fatalf("LiteralCommitMessages(%q) = %q, want %q", tc.command, got, tc.messages)
			}
		})
	}
}
