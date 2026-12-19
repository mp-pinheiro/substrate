package comments

import "github.com/mp-pinheiro/substrate/internal/lazyre"

var (
	pythonCoveragePragma = lazyre.MustCompile(`^(?i:pragma(?:[: \t])?[ \t]*no[ \t]*(?:cover|branch))(?:[ \t]+(?:-[ \t]+\S.*|\([^()\n]+\)))?$`)
	flowPragma           = lazyre.MustCompile(`^@(?:flow(?:[ \t]+strict(?:-local)?)?|noflow)$`)
	istanbulPragma       = lazyre.MustCompile(`^istanbul[ \t]+ignore[ \t]+(?:if|else|next|file)\b`)
)
