package menu

import "testing"

func itemsFrom(texts ...string) []*item {
	out := make([]*item, len(texts))
	for i, t := range texts {
		out[i] = &item{text: t}
	}
	return out
}

func collect(head *item) []string {
	var out []string
	for it := head; it != nil; it = it.right {
		out = append(out, it.text)
	}
	return out
}

func TestMatchRanking(t *testing.T) {
	items := itemsFrom("banana", "apple", "ban", "raspberry", "applepie")
	cmp := makeCmp(false)
	// Typing "ban": exact "ban" should be first, prefix "banana" second.
	head, _ := matchList(items, "ban", cmp)
	got := collect(head)
	want := []string{"ban", "banana"}
	if !equalSlice(got, want) {
		t.Errorf("matchList ban -> %v, want %v", got, want)
	}
}

func TestMatchTokens(t *testing.T) {
	items := itemsFrom("happy days", "lay you down", "carpet", "play yay")
	cmp := makeCmp(false)
	// Tokens "a" and "y": every item must contain both.
	head, _ := matchList(items, "a y", cmp)
	got := collect(head)
	// "carpet" has 'a' but no 'y', so it gets dropped.
	want := []string{"happy days", "lay you down", "play yay"}
	if !equalSlice(got, want) {
		t.Errorf("matchList tokens -> %v, want %v", got, want)
	}
}

func TestMatchCaseInsensitive(t *testing.T) {
	items := itemsFrom("Apple", "Banana", "Carrot")
	cmp := makeCmp(true)
	head, _ := matchList(items, "ban", cmp)
	got := collect(head)
	want := []string{"Banana"}
	if !equalSlice(got, want) {
		t.Errorf("matchList case-i -> %v, want %v", got, want)
	}
}

func equalSlice(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
