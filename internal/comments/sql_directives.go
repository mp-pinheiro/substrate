package comments

import (
	"regexp"
	"strings"
)

var (
	gooseAnnotation  = regexp.MustCompile(`^--[ \t]*\+goose[ \t]+(?i:up|down|statementbegin|statementend|no transaction|envsub on|envsub off)$`)
	dbmateAnnotation = regexp.MustCompile(`^--[ \t]*migrate:(?:up|down)(?:[ \t]+transaction:(?:true|false))?$`)
	sqlcAnnotation   = regexp.MustCompile(`^-- name: [\pL_][\pL\p{Nd}_]* :(?:one|many|exec|execrows|execlastid|execresult|copyfrom|batchexec|batchmany|batchone)$`)
)

func sqlToolAnnotation(line string) bool {
	if !strings.HasPrefix(line, "--") {
		return false
	}
	line = strings.TrimRight(line, " \t\r")
	return gooseAnnotation.MatchString(line) || dbmateAnnotation.MatchString(line) || sqlcAnnotation.MatchString(line)
}
