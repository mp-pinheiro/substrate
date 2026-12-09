package advisory

import "strings"

func jsParts(data []byte, fn span, nodes []sgNode) []part {
	var body span
	for _, n := range nodes {
		if n.Range.Bytes.Start >= fn.End {
			return nil
		}
		if n.RuleID == "body" && len(n.MetaVariables.Multi.Secondary) != 0 && n.MetaVariables.Multi.Secondary[0].Range.Bytes == fn {
			body = n.Range.Bytes
			break
		}
	}
	if body.End == 0 {
		return nil
	}
	var cuts []int
	bindings := make(map[string]struct{})
	refs := make(map[int]string)
	var control span
	for _, n := range nodes {
		p := n.Range.Bytes
		if p.Start >= body.End {
			break
		}
		if !body.contains(p) {
			continue
		}
		switch n.RuleID {
		case "function", "anonymous", "class", "unsafe-tokenization":
			return nil
		case "branch", "alternative", "statement":
			cuts = append(cuts, p.Start, p.End)
			if (n.RuleID != "statement" || strings.HasPrefix(n.Text, "try")) && !control.contains(p) {
				control = p
			}
		case "binding":
			if _, exists := bindings[n.Text]; exists || control.contains(p) {
				return nil
			}
			bindings[n.Text] = struct{}{}
		case "identifier":
			refs[p.Start] = n.Text
		}
	}
	for pos, name := range refs {
		if _, declared := bindings[name]; !declared {
			delete(refs, pos)
		}
	}
	return tokenParts(data, body.Start+1, body.End-1, cuts, refs)
}
