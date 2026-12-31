package comments

import (
	"encoding/json"
	"strings"
	"sync/atomic"

	"github.com/mp-pinheiro/substrate/internal/lazyre"
)

var commonWarm = []*lazyre.Regexp{
	generatedAnnotation, shebang, docDeclPrefix, docMethodName, licenseTitle, licensedUnder, licenseURL,
	copyrightPrefix, vimModeline, commonControl,
}

var javascriptWarm = []*lazyre.Regexp{
	tsReference, jsxPragma, biomeFile, flowPragma, jsTestEnvironment, eslintBlock, jsSourceMap, jsControl,
	istanbulPragma, eslintLine, region,
}

func (s *Scanner) startWarm(groups map[scanGroup][]string) func() {
	if s.warming || len(s.sgArgs) == 0 {
		return func() {}
	}
	s.warming = true
	stop := warmRegexps(groups)
	return func() {
		stop()
		s.warming = false
	}
}

func warmRegexps(groups map[scanGroup][]string) func() {
	var stopped atomic.Bool
	var set [][]*lazyre.Regexp
	set = append(set, commonWarm)
	for group := range groups {
		switch strings.ToLower(group.lang) {
		case "javascript", "js", "jsx", "typescript", "ts", "tsx":
			set = append(set, javascriptWarm)
		}
	}
	go func() {
		licenseStarts()
		templateVerbs()
		_ = json.Unmarshal([]byte("{}"), new(sgMatch))
		for _, group := range set {
			for _, re := range group {
				if stopped.Load() {
					return
				}
				re.Get()
			}
		}
	}()
	return func() { stopped.Store(true) }
}
