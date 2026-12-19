package comments

import (
	"go/ast"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mp-pinheiro/substrate/internal/lazyre"
)

var goExampleOutputPrefix = lazyre.MustCompile(`(?i)^[[:space:]]*(unordered )?output:`)

func goExampleOutputGroup(file *ast.File, f *ast.FuncDecl) *ast.CommentGroup {
	if f.Recv != nil || f.Body == nil || len(f.Type.Params.List) != 0 || f.Type.Results != nil && len(f.Type.Results.List) != 0 {
		return nil
	}
	suffix, ok := strings.CutPrefix(f.Name.Name, "Example")
	if !ok {
		return nil
	}
	first, _ := utf8.DecodeRuneInString(suffix)
	if unicode.IsLower(first) {
		return nil
	}
	i := sort.Search(len(file.Comments), func(i int) bool { return file.Comments[i].End() > f.Body.End() })
	if i > 0 {
		group := file.Comments[i-1]
		if group.Pos() >= f.Body.Pos() && goExampleOutputPrefix.MatchString(group.Text()) {
			return group
		}
	}
	return nil
}
