package menu

import (
	"bufio"
	"io"
	"strings"
)

// item is one stdin line plus link pointers used during matching/paging.
type item struct {
	text       string
	left, right *item
	out         bool
}

// readItems reads lines from r until EOF, stripping a single trailing '\n'.
func readItems(r io.Reader) []*item {
	br := bufio.NewReaderSize(r, 64*1024)
	var items []*item
	for {
		line, err := br.ReadString('\n')
		if line != "" {
			items = append(items, &item{text: strings.TrimRight(line, "\n")})
		}
		if err != nil {
			break
		}
	}
	return items
}

// fcompare returns true if needle is found within haystack, honouring case
// folding when fold is set.
type cmpFns struct {
	fold        bool
	hasPrefix   func(s, prefix string) bool
	contains    func(s, sub string) bool
	equalNCase  func(a, b string, n int) bool
}

func makeCmp(fold bool) cmpFns {
	if fold {
		return cmpFns{
			fold: true,
			hasPrefix: func(s, p string) bool {
				if len(s) < len(p) {
					return false
				}
				return strings.EqualFold(s[:len(p)], p)
			},
			contains: func(s, sub string) bool {
				return strings.Contains(strings.ToLower(s), strings.ToLower(sub))
			},
			equalNCase: func(a, b string, n int) bool {
				if len(a) < n || len(b) < n {
					return false
				}
				return strings.EqualFold(a[:n], b[:n])
			},
		}
	}
	return cmpFns{
		hasPrefix:  strings.HasPrefix,
		contains:   strings.Contains,
		equalNCase: func(a, b string, n int) bool { return len(a) >= n && len(b) >= n && a[:n] == b[:n] },
	}
}

// matchList returns the filtered, ranked list of items for input text.
// Ranking mirrors dmenu's match():
//   1) exact matches first,
//   2) prefix matches on first token,
//   3) substring (any-token) matches last.
// Items where not all tokens are present are dropped entirely.
func matchList(items []*item, text string, cmp cmpFns) (head, tail *item) {
	tokens := strings.Fields(text) // matches strtok(text, " ")
	var first string
	if len(tokens) > 0 {
		first = tokens[0]
	}
	var (
		exact, pref, sub        *item
		exactT, prefT, subT     *item
	)
	for _, it := range items {
		if it == nil {
			continue
		}
		// All tokens must be contained.
		allMatch := true
		for _, t := range tokens {
			if !cmp.contains(it.text, t) {
				allMatch = false
				break
			}
		}
		if !allMatch {
			continue
		}
		switch {
		case len(tokens) == 0 || cmp.equalNCase(text, it.text, len(text)+1) || (cmp.equalNCase(text, it.text, len(text)) && len(text) == len(it.text)):
			exact, exactT = append3(exact, exactT, it)
		case cmp.hasPrefix(it.text, first):
			pref, prefT = append3(pref, prefT, it)
		default:
			sub, subT = append3(sub, subT, it)
		}
	}
	// Concatenate exact -> pref -> sub.
	head, tail = exact, exactT
	if pref != nil {
		if head == nil {
			head, tail = pref, prefT
		} else {
			tail.right = pref
			pref.left = tail
			tail = prefT
		}
	}
	if sub != nil {
		if head == nil {
			head, tail = sub, subT
		} else {
			tail.right = sub
			sub.left = tail
			tail = subT
		}
	}
	return head, tail
}

func append3(head, tail, it *item) (*item, *item) {
	it.left = tail
	it.right = nil
	if tail != nil {
		tail.right = it
	} else {
		head = it
	}
	return head, it
}
