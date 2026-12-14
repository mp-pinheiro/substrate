package comments

import "regexp"

var (
	pythonCoveragePragma = regexp.MustCompile(`^(?i:pragma(?:[: \t])?[ \t]*no[ \t]*(?:cover|branch))(?:[ \t]+(?:-[ \t]+\S.*|\([^()\n]+\)))?$`)
	flowPragma           = regexp.MustCompile(`^@(?:flow(?:[ \t]+strict(?:-local)?)?|noflow)$`)
	istanbulPragma       = regexp.MustCompile(`^istanbul[ \t]+ignore[ \t]+(?:if|else|next|file)\b`)
)
