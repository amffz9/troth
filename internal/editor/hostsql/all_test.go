package hostsql

import "testing"

func TestFragmentsFindsEveryString(t *testing.T) {
	src := `<?php
$a = "SELECT Id FROM Orders WHERE Id = $id";
echo 'hello';
$b = 'SELECT 1 ' . 'FROM Lines';
`
	fragments := PHP.Fragments(src)
	var texts []string
	for _, f := range fragments {
		texts = append(texts, f.SQL)
	}
	want := []string{"SELECT Id FROM Orders WHERE Id = ?", "hello", "SELECT 1 FROM Lines"}
	if len(texts) != len(want) {
		t.Fatalf("fragments: %q", texts)
	}
	for i := range want {
		if texts[i] != want[i] {
			t.Errorf("fragment %d: %q, want %q", i, texts[i], want[i])
		}
	}
}

// A word of the SQL is found again in the source, also in the second of two
// strings that were joined.
func TestSourceSpans(t *testing.T) {
	src := `<?php $b = 'SELECT 1 ' . 'FROM Lines';`
	f := PHP.Fragments(src)[0]
	from := len("SELECT 1 ")
	spans := f.SourceSpans(from, from+len("FROM"))
	if len(spans) != 1 || src[spans[0].From:spans[0].To] != "FROM" {
		t.Errorf("FROM: %+v", spans)
	}
	// "1 FROM" lies in both strings: one span for each.
	spans = f.SourceSpans(from-2, from+4)
	if len(spans) != 2 || src[spans[0].From:spans[0].To] != "1 " || src[spans[1].From:spans[1].To] != "FROM" {
		t.Errorf("across the strings: %+v", spans)
	}
}
