package prose

import "strings"

type quotedBlock struct {
	depth, listIndent int
	paragraph         string
	table             bool
	code              fence
	html              htmlBlock
}

func (q *quotedBlock) lazy(body string, indent int) bool {
	return q.paragraph != "" && body != "" && (indent >= 4 || !interruptsParagraph(body))
}

func (q *quotedBlock) skip(body string, col, base int) bool {
	depth, listIndent := 0, 0
	changedItem := false
	for col-base <= 3 && strings.HasPrefix(body, ">") {
		depth++
		body, col, base = quoteContent(body, col)
		quoteBase := base
		same := depth == q.depth && !changedItem
		if same && col-base < q.listIndent && body != "" {
			if q.lazy(body, col-base) {
				q.paragraph = body
				return true
			}
			same, changedItem = false, true
		}
		if same {
			base += q.listIndent
			if q.skipLiteral(body, col-base) {
				return true
			}
		}
		for col-base <= 3 && !isThematic(body) {
			width, ok := listWidth(body)
			if !ok {
				break
			}
			body, col, base = listContent(body, col, width)
			changedItem = true
		}
		listIndent = base - quoteBase
	}
	if !changedItem && depth < q.depth && q.lazy(body, col-base) {
		q.paragraph = body
		return true
	}
	if depth != q.depth || changedItem {
		*q = quotedBlock{depth: depth, listIndent: listIndent}
	}
	if depth == 0 {
		return false
	}
	q.scan(body, col-base)
	return true
}

func quoteContent(body string, col int) (string, int, int) {
	body = body[1:]
	base := col + 1
	pad, nextCol := indentation(body, base)
	if pad != 0 {
		base++
	}
	return body[pad:], nextCol, base
}

func (q *quotedBlock) skipLiteral(body string, indent int) bool {
	if q.code.size != 0 {
		if indent <= 3 && q.code.closes(body) {
			q.code = fence{}
		}
		return true
	}
	if q.html.active {
		if q.html.closes(body) {
			q.html = htmlBlock{}
		}
		return true
	}
	return false
}

func (q *quotedBlock) scan(body string, indent int) {
	switch {
	case body == "":
		q.paragraph, q.table = "", false
	case indent >= 4:
		if q.paragraph != "" {
			q.paragraph = body
		}
	case q.paragraph != "" && isSetext(body), atxHeading.MatchString(body), isThematic(body):
		q.paragraph, q.table = "", false
	default:
		if f := fenceAt(body); f.opens(body) {
			q.code = f
			q.paragraph, q.table = "", false
		} else if h := htmlBlockAt(body, q.paragraph == ""); h.active {
			if !h.closes(body) {
				q.html = h
			}
			q.paragraph, q.table = "", false
		} else if q.paragraph != "" && tableColumns(body, q.paragraph) != 0 {
			q.paragraph, q.table = "", true
		} else if !q.table {
			q.paragraph = body
		}
	}
}
