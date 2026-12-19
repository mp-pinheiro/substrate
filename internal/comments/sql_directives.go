package comments

import (
	"strings"

	"github.com/mp-pinheiro/substrate/internal/lazyre"
)

var (
	gooseAnnotation  = lazyre.MustCompile(`^--[ \t]*\+goose[ \t]+(?i:up|down|statementbegin|statementend|no transaction|envsub on|envsub off)$`)
	dbmateAnnotation = lazyre.MustCompile(`^--[ \t]*migrate:(?:up|down)(?:[ \t]+transaction:(?:true|false))?$`)
	sqlcAnnotation   = lazyre.MustCompile(`^-- name: [\pL_][\pL\p{Nd}_]* :(?:one|many|exec|execrows|execlastid|execresult|copyfrom|batchexec|batchmany|batchone)$`)
)

func sqlToolAnnotation(line string) bool {
	if !strings.HasPrefix(line, "--") {
		return false
	}
	line = strings.TrimRight(line, " \t\r")
	return gooseAnnotation.MatchString(line) || dbmateAnnotation.MatchString(line) || sqlcAnnotation.MatchString(line)
}
